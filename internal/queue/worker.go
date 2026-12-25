package queue

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/store/db"
	"github.com/opalehq/fret/internal/transfer"
)

const workSuffix = ".fret" // file being carried, renamed on delivery

// work carries a file: probe, preparation, transfer, inspection on arrival, delivery.
func (m *Manager) work(ctx context.Context, j *job) {
	var final string
	defer func() {
		m.mu.Lock()
		delete(m.jobs, j.fileID)
		if final != "" && m.reserved[final] == j.fileID {
			delete(m.reserved, final)
		}
		m.publishStateLocked()
		m.mu.Unlock()
		close(j.done)
		m.Wake()
	}()

	status := core.StatusResolving
	fail := func(err error) { m.handleFailure(ctx, j, status, err) }

	f, err := m.st.GetFile(ctx, j.fileID)
	if err != nil {
		fail(err)
		return
	}
	pkg, err := m.st.GetPackage(ctx, f.PackageID)
	if err != nil {
		fail(err)
		return
	}

	// 1. Resolution: forwarder, premium account, free mode or direct link.
	res, err := m.resolver.Resolve(ctx, f.Url, pkg.Password)
	if err != nil {
		fail(err)
		return
	}
	if res.Folder != nil {
		m.unfold(ctx, j, f, pkg, res.Folder)
		return
	}
	if res.Via != "" {
		ev := msg("debrided", "Unlocked by "+res.Via, "via", res.Via)
		_ = m.st.AddFileEvent(ctx, db.AddFileEventParams{
			FileID: f.ID, Status: string(core.StatusResolving), Message: ev.Text, Code: ev.Code, Args: ev.argsJSON(), CreatedAt: m.now().Unix(),
		})
	}

	// 2. Probe: size, range support, suggested name.
	probe := m.opts.Client.Probe
	if res.NoRanges {
		probe = m.opts.Client.ProbeWhole
	}
	info, err := probe(ctx, res.URL, res.Header)
	if err != nil {
		fail(err)
		return
	}
	if res.Direct && strings.HasPrefix(strings.ToLower(info.ContentType), "text/html") {
		// A hoster link without a plugin returns its web page: downloading it would make no sense.
		fail(plugin.Errorf(plugin.ErrUnsupported, "this link leads to a web page, not a file: no carrier or forwarder supports it"))
		return
	}
	if !res.Direct && strings.HasPrefix(strings.ToLower(info.ContentType), "text/html") && !expectsPage(f, res, info) {
		// The service promised a file and its server sends a page (limit reached, link expired).
		fail(plugin.Errorf(plugin.ErrTemporary, "the server sent a web page instead of the file"))
		return
	}
	if info.Size < 0 && res.Size > 0 {
		info.Size = res.Size
	}

	// 3. Name and delivery path: the service name first, then the server's, then the link's.
	name := SafeName(res.Filename)
	if name == "" {
		name = SafeName(info.Filename)
	}
	if name == "" {
		name = f.Name
	}
	if name == "" {
		name = "parcel-" + core.ParcelNumber(f.ID)
	}
	f.Name = name
	if pkg.AutoAisle == 1 {
		if err := m.sortPackage(ctx, f); err != nil {
			fail(err)
			return
		}
	}
	final, err = m.finalPath(ctx, f)
	if err != nil {
		fail(transferPermanent(err))
		return
	}
	if err := os.MkdirAll(filepath.Dir(final), 0o750); err != nil {
		fail(transferPermanent(fmt.Errorf("creating the warehouse folder: %w", err)))
		return
	}
	if dup := m.reserve(final, j.fileID); dup != 0 {
		final = ""
		n := core.ParcelNumber(dup)
		m.finish(ctx, j, status, core.StatusDuplicate, msg("duplicate_transit", "Already in transit as "+n, "number", n), "")
		return
	}
	if fileExists(final) {
		m.finish(ctx, j, status, core.StatusDuplicate, msg("duplicate_disk", "Already in the warehouse: "+name, "name", name), "")
		return
	}
	now := m.now().Unix()
	if err := m.st.SetFileInfo(ctx, db.SetFileInfoParams{
		Name: name, Size: info.Size, Hoster: f.Hoster, Debrid: res.Via, ResolvedUrl: info.URL,
		Etag: info.ETag, LastModified: info.LastModified, UpdatedAt: now, ID: f.ID,
	}); err != nil {
		fail(err)
		return
	}

	// 4. Segments: resume if the saved state still matches the remote file.
	work := final + workSuffix
	service := f.Hoster
	if res.Via != "" {
		service = res.Via
	}
	conns := m.connections(info, res.MaxSegments, service)
	segs, err := m.prepareSegments(ctx, f, info, work, conns)
	if err != nil {
		fail(err)
		return
	}

	// 5. Transport.
	if err := m.transition(ctx, f.ID, core.StatusDownloading, msg("transit", "In transit"), update{}); err != nil {
		fail(err)
		return
	}
	status = core.StatusDownloading
	dl := &transfer.Job{
		URL: info.URL, Path: work, Size: info.Size, Segments: segs, Limiter: m.limiter,
		Connections: conns, NoRanges: !info.AcceptRanges, Header: res.Header, Decrypt: res.Decrypt, IfRange: info.Validator(),
	}
	j.dl.Store(dl)
	err = m.opts.Client.Download(ctx, dl)
	m.persist(context.WithoutCancel(ctx), j, true)
	if n := dl.Limit(); n > 0 {
		m.limits.learn(service, n, m.now())
		m.log.Info("connection limit learned", "service", service, "connections", n)
	}
	if err != nil {
		if transfer.KindOf(err) == transfer.KindRange && context.Cause(ctx) == nil {
			// The server no longer allows resuming, or the file changed since the probe: start over from zero.
			_ = m.st.DeleteSegments(ctx, f.ID)
			_ = os.Remove(work)
		}
		fail(err)
		return
	}

	// 6. Inspection on arrival, then delivery into the warehouse.
	if err := m.transition(ctx, f.ID, core.StatusVerifying, msg("verifying", "Inspection on arrival"), update{}); err != nil {
		fail(err)
		return
	}
	status = core.StatusVerifying
	stat, err := os.Stat(work)
	switch {
	case err != nil:
		m.finish(ctx, j, status, core.StatusCorrupted, msg("missing_at_reception", "Parcel missing on arrival"), err.Error())
		return
	case info.Size >= 0 && stat.Size() != info.Size:
		sizeMsg := fmt.Sprintf("Wrong weight: %d bytes received out of %d", stat.Size(), info.Size)
		m.finish(ctx, j, status, core.StatusCorrupted, msg("damaged", "Damaged parcel"), sizeMsg)
		return
	}
	if fileExists(final) {
		m.finish(ctx, j, status, core.StatusDuplicate, msg("duplicate_disk", "Already in the warehouse: "+name, "name", name), "")
		return
	}
	if err := os.Rename(work, final); err != nil {
		m.finish(ctx, j, status, core.StatusCorrupted, msg("delivery_failed", "Delivery failed"), err.Error())
		return
	}
	bg := context.WithoutCancel(ctx)
	_ = m.st.DeleteSegments(bg, f.ID)
	_ = m.st.SetFileReceived(bg, db.SetFileReceivedParams{Received: stat.Size(), UpdatedAt: m.now().Unix(), ID: f.ID})
	if info.Size < 0 {
		_ = m.st.SetFileInfo(bg, db.SetFileInfoParams{Name: name, Size: stat.Size(), Hoster: f.Hoster, Debrid: res.Via, ResolvedUrl: info.URL, Etag: info.ETag, LastModified: info.LastModified, UpdatedAt: m.now().Unix(), ID: f.ID})
	}
	m.finish(ctx, j, status, core.StatusFinished, msg("delivered", "Delivered to the warehouse"), "")
	m.log.Info("file delivered", "file", core.ParcelNumber(f.ID), "name", name, "size", stat.Size())
	m.signalUnpack(f.PackageID)
}

// reserve reserves a delivery path; it returns the file already holding it, or 0.
func (m *Manager) reserve(path string, id int64) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if other, ok := m.reserved[path]; ok && other != id {
		return other
	}
	m.reserved[path] = id
	return 0
}

// connections returns how many connections may carry a file: the setting, the limit announced by
// the service, the one learned from it, and what the size deserves.
func (m *Manager) connections(info transfer.Info, maxByService int, service string) int {
	m.mu.Lock()
	n := m.settings.Segments
	m.mu.Unlock()
	if maxByService > 0 {
		n = min(n, maxByService)
	}
	if learned := m.limits.get(service, m.now()); learned > 0 {
		n = min(n, learned)
	}
	return transfer.Connections(info.Size, info.AcceptRanges, n, m.opts.MinSegmentSize)
}

// prepareSegments resumes the saved segments if they are still valid, otherwise creates new ones.
func (m *Manager) prepareSegments(ctx context.Context, f db.File, info transfer.Info, work string, conns int) ([]transfer.Segment, error) {
	saved, err := m.st.ListSegments(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	if len(saved) > 0 && info.AcceptRanges && f.Size == info.Size && fileExists(work) {
		if !versionChanged(f, info) {
			segs := make([]transfer.Segment, len(saved))
			for i, s := range saved {
				segs[i] = transfer.NewSegment(s.Start, s.End, s.Received)
			}
			return segs, nil
		}
		// Same size but another version: resuming would mix two files in one.
		ev := msg("source_changed", "The sender changed the file: starting over")
		_ = m.st.AddFileEvent(ctx, db.AddFileEventParams{
			FileID: f.ID, Status: string(core.StatusResolving), Message: ev.Text, Code: ev.Code, CreatedAt: m.now().Unix(),
		})
		m.log.Info("remote file changed, starting over", "file", core.ParcelNumber(f.ID))
	}

	segs := transfer.Plan(info.Size, info.AcceptRanges, conns, m.opts.MinSegmentSize)
	_ = os.Remove(work)
	err = m.st.Tx(ctx, func(q *db.Queries) error {
		if err := saveSegments(ctx, q, f.ID, segs); err != nil {
			return err
		}
		return q.SetFileReceived(ctx, db.SetFileReceivedParams{Received: 0, UpdatedAt: m.now().Unix(), ID: f.ID})
	})
	return segs, err
}

// versionChanged reports whether the probe found another version of the file than the one the
// saved segments come from: the ETag when both have one, otherwise Last-Modified. A version unknown
// on either side (server without validators, parcel started before Fret saved them) does not count
// as a change, so the resume goes on as before.
func versionChanged(f db.File, info transfer.Info) bool {
	switch {
	case f.Etag != "" && info.ETag != "":
		return f.Etag != info.ETag
	case f.LastModified != "" && info.LastModified != "":
		return f.LastModified != info.LastModified
	default:
		return false
	}
}

// expectsPage reports whether a web page is what the parcel holds: its weight is the announced
// one or, when no weight was announced, its name is that of a page.
func expectsPage(f db.File, res Resolution, info transfer.Info) bool {
	if res.Size > 0 {
		return info.Size == res.Size
	}
	name := cmp.Or(res.Filename, info.Filename)
	if name == "" {
		name = f.Url
		if u, err := url.Parse(f.Url); err == nil {
			name = u.Path
		}
	}
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".html" || ext == ".htm"
}

// handleFailure decides what happens after an interruption: pause, back to the queue, return to sender
// or a new attempt later (missed delivery).
func (m *Manager) handleFailure(ctx context.Context, j *job, from core.Status, err error) {
	bg := context.WithoutCancel(ctx)
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errDeleted):
		return
	case errors.Is(cause, errPaused):
		m.finish(ctx, j, from, core.StatusPaused, msg("paused", "Held at the dock"), "")
		return
	case errors.Is(cause, errClosed):
		m.finish(ctx, j, from, core.StatusQueued, msg("requeued_closed", "Back at the dock: dock closed"), "")
		return
	case errors.Is(cause, errShutdown):
		m.finish(ctx, j, from, core.StatusQueued, msg("requeued_shutdown", "Back at the dock: Fret shutting down"), "")
		return
	}

	f, gerr := m.st.GetFile(bg, j.fileID)
	if gerr != nil {
		m.log.Error("file failure", "file", j.fileID, "err", err)
		return
	}

	// Carrier and forwarder errors.
	var perr *plugin.Error
	if errors.As(err, &perr) {
		switch perr.Kind {
		case plugin.ErrOffline:
			m.finish(ctx, j, from, core.StatusOffline, msg("returned", "Return to sender"), err.Error())
			return
		case plugin.ErrWait:
			at := m.now().Add(max(perr.Wait, m.opts.MinWait))
			ev := msg("customs", fmt.Sprintf("Held at customs until %s", at.Local().Format("15:04")), "until", isoTime(at))
			if terr := m.transition(bg, j.fileID, core.StatusWaiting, ev, update{Error: err.Error(), WaitUntil: at.Unix()}); terr != nil {
				m.log.Error("customs", "file", j.fileID, "err", terr)
			}
			return
		case plugin.ErrPassword:
			m.finish(ctx, j, from, core.StatusPaused, msg("password_required", "Held: password required"), err.Error())
			return
		case plugin.ErrPremium:
			m.finish(ctx, j, from, core.StatusPaused, msg("premium_only", "Held: subscribers only"), err.Error()+". Add a premium account or a forwarder, then release the parcel.")
			return
		case plugin.ErrUnsupported, plugin.ErrPermanent, plugin.ErrAuth, plugin.ErrQuota:
			m.finish(ctx, j, from, core.StatusPaused, msg("blocked", "Held: action needed"), err.Error())
			return
		}
	}

	switch transfer.KindOf(err) {
	case transfer.KindOffline:
		m.finish(ctx, j, from, core.StatusOffline, msg("returned", "Return to sender"), err.Error())
	case transfer.KindPermanent:
		m.finish(ctx, j, from, core.StatusPaused, msg("blocked", "Held: action needed"), err.Error())
	default:
		attempts := f.Attempts + 1
		if attempts >= m.opts.MaxAttempts {
			n := fmt.Sprint(attempts)
			ev := msg("abandoned", "Given up after "+n+" attempts", "count", n)
			if terr := m.transition(bg, j.fileID, core.StatusPaused, ev, update{Error: err.Error(), Attempts: &attempts}); terr != nil {
				m.log.Error("giving up a file", "file", j.fileID, "err", terr)
			}
			return
		}
		delay := m.opts.RetryBase << (attempts - 1)
		if delay <= 0 || delay > m.opts.RetryMax {
			delay = m.opts.RetryMax
		}
		delay = max(delay, plugin.WaitOf(err)) // a service asking to slow down is listened to
		at := m.now().Add(delay)
		ev := msg("retry", fmt.Sprintf("Missed delivery: next attempt at %s", at.Local().Format("15:04:05")), "at", isoTime(at))
		if terr := m.transition(bg, j.fileID, core.StatusRetrying, ev, update{Error: err.Error(), Attempts: &attempts, WaitUntil: at.Unix()}); terr != nil {
			m.log.Error("retrying a file", "file", j.fileID, "err", terr)
		}
		m.log.Info("missed delivery", "file", core.ParcelNumber(j.fileID), "attempt", attempts, "retry_in", delay.Round(time.Second), "err", err)
	}
}

// finish applies an end-of-journey (or interruption) status from status from.
func (m *Manager) finish(ctx context.Context, j *job, from, to core.Status, ev Msg, errMsg string) {
	bg := context.WithoutCancel(ctx)
	u := update{Error: errMsg}
	if to == core.StatusQueued || to == core.StatusFinished {
		zero := int64(0)
		u.Attempts = &zero
	}
	u.Delivered = to == core.StatusFinished
	// Verifying cannot go back to the queue: an interruption during inspection redoes it at restart.
	if from == core.StatusVerifying && (to == core.StatusQueued || to == core.StatusPaused) {
		return
	}
	if err := m.transition(bg, j.fileID, to, ev, u); err != nil && !errors.Is(err, ErrNotFound) {
		m.log.Error("status change", "file", j.fileID, "from", from, "to", to, "err", err)
	}
}

func transferPermanent(err error) error {
	return &transfer.Error{Kind: transfer.KindPermanent, Err: err}
}
