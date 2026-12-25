package queue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/store/db"
	"github.com/opalehq/fret/internal/unpack"
)

const unpackSettingsKey = "unpack.settings"

// UnpackSettings configure the unpacking of delivered archives.
type UnpackSettings struct {
	Auto           bool     `json:"auto"`           // unpack as soon as an archive is complete
	DeleteArchives bool     `json:"deleteArchives"` // "Discard the boxes" after a successful unpacking
	Passwords      []string `json:"passwords"`      // passwords tried after the package one
}

// DefaultUnpackSettings: automatic unpacking, archives kept.
var DefaultUnpackSettings = UnpackSettings{Auto: true, Passwords: []string{}}

// Validate bounds the password list.
func (s UnpackSettings) Validate() error {
	if len(s.Passwords) > 50 {
		return &SettingsError{"50 passwords at most"}
	}
	for _, p := range s.Passwords {
		if len(p) > 200 {
			return &SettingsError{"a password is limited to 200 characters"}
		}
	}
	return nil
}

// UnpackSettings returns the unpacking settings.
func (m *Manager) UnpackSettings() UnpackSettings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unpackSettings
}

// UpdateUnpackSettings stores the unpacking settings. Turning automatic unpacking on
// re-examines packages already delivered.
func (m *Manager) UpdateUnpackSettings(ctx context.Context, s UnpackSettings) (UnpackSettings, error) {
	clean := s.Passwords[:0:0]
	for _, p := range s.Passwords {
		if p = strings.TrimSpace(p); p != "" {
			clean = append(clean, p)
		}
	}
	s.Passwords = clean
	if err := s.Validate(); err != nil {
		return UnpackSettings{}, err
	}
	if err := m.st.SaveJSON(ctx, unpackSettingsKey, s); err != nil {
		return UnpackSettings{}, err
	}
	m.mu.Lock()
	m.unpackSettings = s
	m.mu.Unlock()
	if s.Auto {
		m.scanUnpack(ctx)
	}
	return s, nil
}

// unpackRequest asks for a package to be examined; force overrides the automatic setting (manual retry).
type unpackRequest struct {
	pkgID int64
	force bool
}

// signalUnpack asks the unpacker to examine a package.
func (m *Manager) signalUnpack(pkgID int64) {
	if !m.requestUnpack(unpackRequest{pkgID: pkgID}) {
		// Queue full: the full scan at the next start or setting change will catch up.
		m.log.Warn("unpack queue full", "package", pkgID)
	}
}

// requestUnpack queues a request, or returns false when the queue is full. The package is held in the
// register until the unpacker is done with it.
func (m *Manager) requestUnpack(r unpackRequest) bool {
	m.hold(r.pkgID)
	select {
	case m.unpackQueue <- r:
		return true
	default:
		m.release(r.pkgID)
		return false
	}
}

// scanUnpack signals every package with deliveries not unpacked yet.
func (m *Manager) scanUnpack(ctx context.Context) {
	ids, err := m.st.ListUnpackCandidates(ctx)
	if err != nil {
		m.log.Error("unpack scan", "err", err)
		return
	}
	for _, id := range ids {
		m.signalUnpack(id)
	}
}

// runUnpacker unpacks the signalled packages, one at a time, until ctx is cancelled.
func (m *Manager) runUnpacker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case req := <-m.unpackQueue:
			if req.force || m.UnpackSettings().Auto {
				m.unpackPackage(ctx, req.pkgID, req.force)
			}
			m.release(req.pkgID)
		}
	}
}

// unpackPackage unpacks the complete archives of a package. Usenet clients unpack by themselves: the
// archives they leave are only unpacked on request.
func (m *Manager) unpackPackage(ctx context.Context, pkgID int64, force bool) {
	pkg, err := m.st.GetPackage(ctx, pkgID)
	if err != nil {
		return // package deleted meanwhile
	}
	files, err := m.st.ListPackageFiles(ctx, pkgID)
	if err != nil {
		m.log.Error("unpacking: reading the package", "package", pkgID, "err", err)
		return
	}
	// Archives are looked for folder by folder: a consignment keeps its tree.
	byName := map[string]map[string]db.File{} // subfolder → name → file
	var subdirs []string
	for _, f := range files {
		if f.Name == "" {
			continue
		}
		if f.ClientID > 0 {
			if core.Status(f.Status) == core.StatusFinished && f.Archives > 0 && f.Unpacked == 0 && f.UnpackError == "" &&
				(force || f.Placed != placedMove) && ctx.Err() == nil {
				m.unpackEntrusted(ctx, pkg, f)
			}
			continue
		}
		if byName[f.Subdir] == nil {
			byName[f.Subdir] = map[string]db.File{}
			subdirs = append(subdirs, f.Subdir)
		}
		byName[f.Subdir][f.Name] = f
	}
	for _, sub := range subdirs {
		m.unpackFolder(ctx, pkg, sub, byName[sub])
	}
}

// unpackFolder unpacks the complete archives of one folder of a package.
func (m *Manager) unpackFolder(ctx context.Context, pkg db.Package, subdir string, byName map[string]db.File) {
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, set := range unpack.Detect(names) {
		vols := make([]db.File, 0, len(set.Volumes))
		ready := true
		for _, v := range set.Volumes {
			f := byName[v]
			// Every volume must be delivered, not unpacked yet, without a previous failure.
			if core.Status(f.Status) != core.StatusFinished || f.Unpacked != 0 || f.UnpackError != "" {
				ready = false
				break
			}
			vols = append(vols, f)
		}
		if !ready {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		m.unpackSet(ctx, pkg, subdir, set, vols)
	}
}

// unpackSet unpacks an archive: tries the passwords, then updates all its volumes.
func (m *Manager) unpackSet(ctx context.Context, pkg db.Package, subdir string, set unpack.Set, vols []db.File) {
	bg := context.WithoutCancel(ctx)
	for _, f := range vols {
		if err := m.transition(bg, f.ID, core.StatusExtracting, msg("unpacking", "Unpacking "+set.Name, "name", set.Name), update{}); err != nil {
			m.log.Error("unpacking: status change", "file", f.ID, "err", err)
			return
		}
	}

	dir := filepath.Join(m.root, filepath.FromSlash(pkg.DestDir), filepath.FromSlash(subdir))
	res, err := m.extract(ctx, pkg, set, dir)

	now := m.now().Unix()
	switch {
	case err == nil:
		// What the unpacking placed is recorded, so that deleting the shipment's files removes it.
		for _, it := range res.Items {
			rel := filepath.ToSlash(filepath.Join(pkg.DestDir, subdir, it))
			if aerr := m.st.AddUnpackedItem(bg, db.AddUnpackedItemParams{PackageID: pkg.ID, Path: rel}); aerr != nil {
				m.log.Error("unpacking: recording the unpacked items", "package", pkg.ID, "err", aerr)
			}
		}
		ev := msg("unpacked", fmt.Sprintf("Unpacked: %d file%s", res.Files, plural(res.Files)), "count", fmt.Sprint(res.Files))
		for _, f := range vols {
			_ = m.st.SetFileUnpack(bg, db.SetFileUnpackParams{Unpacked: 1, UpdatedAt: now, ID: f.ID})
			_ = m.transition(bg, f.ID, core.StatusFinished, ev, update{})
		}
		if m.UnpackSettings().DeleteArchives {
			for _, f := range vols {
				if rerr := os.Remove(filepath.Join(dir, f.Name)); rerr == nil {
					ev := msg("cartons", "Boxes discarded")
					_ = m.st.AddFileEvent(bg, db.AddFileEventParams{FileID: f.ID, Status: string(core.StatusFinished), Message: ev.Text, Code: ev.Code, CreatedAt: now})
				}
			}
		}
		m.log.Info("archive unpacked", "archive", set.First, "files", res.Files, "bytes", res.Bytes)
	case ctx.Err() != nil:
		// Fret shutting down: startup recovery will set the volumes back to delivered and examine again.
		return
	default:
		reason := unpackReason(err)
		to := core.StatusFinished
		if errors.Is(err, unpack.ErrCorrupt) {
			to = core.StatusCorrupted
		}
		for _, f := range vols {
			_ = m.st.SetFileUnpack(bg, db.SetFileUnpackParams{UnpackError: reason, UpdatedAt: now, ID: f.ID})
			_ = m.transition(bg, f.ID, to, msg("unpack_failed", "Unpacking failed"), update{Error: reason})
		}
		m.log.Warn("unpacking failed", "archive", set.First, "err", err)
	}
}

// extract unpacks an archive where it is, trying the password of the package, then the known ones.
func (m *Manager) extract(ctx context.Context, pkg db.Package, set unpack.Set, dir string) (res unpack.Result, err error) {
	passwords := []string{pkg.Password}
	for _, p := range m.UnpackSettings().Passwords {
		if p != pkg.Password {
			passwords = append(passwords, p)
		}
	}
	if pkg.Password != "" {
		passwords = append(passwords, "")
	}
	for _, pw := range passwords {
		res, err = unpack.Extract(ctx, set, dir, dir, pw, nil)
		if !errors.Is(err, unpack.ErrPassword) {
			break
		}
	}
	return res, err
}

func unpackReason(err error) string {
	switch {
	case errors.Is(err, unpack.ErrPassword):
		return "missing or wrong password: set it, then unpack again"
	case errors.Is(err, unpack.ErrMissingVolume):
		return "missing volume: " + err.Error()
	case errors.Is(err, unpack.ErrUnsupported):
		return err.Error()
	case errors.Is(err, unpack.ErrCorrupt):
		return "damaged archive: " + err.Error()
	}
	return "unpacking failed: " + err.Error()
}

func plural(n int) string {
	if n > 1 {
		return "s"
	}
	return ""
}

// UnpackPackage unpacks a package again, with a new password if one is given.
func (m *Manager) UnpackPackage(ctx context.Context, id int64, password *string) error {
	m.hold(id)
	defer m.release(id)
	if _, err := m.st.GetPackage(ctx, id); err != nil {
		return ErrNotFound
	}
	if password != nil {
		if len(*password) > 200 {
			return &InputError{"the password is limited to 200 characters"}
		}
		if err := m.st.SetPackagePassword(ctx, db.SetPackagePasswordParams{Password: *password, ID: id}); err != nil {
			return err
		}
	}
	if err := m.st.ClearPackageUnpackErrors(ctx, id); err != nil {
		return err
	}
	// Volumes judged damaged while unpacking become delivered again for a new attempt.
	files, err := m.st.ListPackageFiles(ctx, id)
	if err != nil {
		return err
	}
	for _, f := range files {
		if core.Status(f.Status) == core.StatusCorrupted && f.Received > 0 && f.Received == f.Size {
			m.forceStatus(ctx, f, core.StatusFinished, msg("unpack_retry", "Unpacking again"))
			m.publishFile(ctx, f.ID)
		}
	}
	if !m.requestUnpack(unpackRequest{pkgID: id, force: true}) {
		return &InputError{"the unpacker is busy, try again in a moment"}
	}
	// How it ends is news. The package is still held here: nothing is reported before that.
	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	return m.st.SetPackageNotify(ctx, db.SetPackageNotifyParams{Notify: 1, ID: id})
}
