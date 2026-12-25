package queue

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/store/db"
)

// Torrents given to a forwarder. The parcel waits there without a dock door, whatever the dock hours; once
// the torrent is ready, each of its files becomes a parcel that leaves through a door like any other link.

// Forwarders is what the dock needs from the forwarders that download torrents. An id is that of an account.
type Forwarders interface {
	// Default returns the account given the torrents when none is chosen, 0 if there is none.
	Default(ctx context.Context) int64
	// Forwarder returns the service of an account, "" when it cannot be used any more.
	Forwarder(ctx context.Context, id int64) (name, title string)
	Add(ctx context.Context, id int64, src plugin.TorrentSource) (string, error)
	Torrent(ctx context.Context, id int64, remote string) (plugin.Torrent, error)
	Select(ctx context.Context, id int64, remote string, refs []string) error
	Remove(ctx context.Context, id int64, remote string) error
}

// Who carries the torrents when both a forwarder and a torrent client can (Settings.TorrentsBy).
const (
	TorrentsByForwarder = "forwarder"
	TorrentsByClient    = "client"
)

// chooseDone follows chooseWaiting at a forwarder: the choice is kept here until the forwarder can use it.
const chooseDone = 3

const (
	// forwardSpacing bounds the requests about torrents: two a second, all of them together.
	forwardSpacing = 500 * time.Millisecond
	// forwardAgain is the wait after a forwarder gave no usable answer.
	forwardAgain = 30 * time.Second
	// forwardRemove bounds the wait for a forwarder when a parcel is deleted.
	forwardRemove = 10 * time.Second
)

// torrentCarrier returns who is given the torrents of a package: a forwarder account, or a client.
func (m *Manager) torrentCarrier(ctx context.Context, in NewPackage) (account, client int64, err error) {
	client = m.carrier(in, clients.KindTorrent)
	chosen := false
	for _, id := range in.Clients {
		chosen = chosen || id == client
	}
	if in.Forwarder != 0 {
		if chosen && client != 0 {
			return 0, 0, &InputError{"choose a forwarder or a torrent client, not both"}
		}
		if m.opts.Forwarders != nil {
			if name, _ := m.opts.Forwarders.Forwarder(ctx, in.Forwarder); name != "" {
				return in.Forwarder, 0, nil
			}
		}
		return 0, 0, &InputError{"unknown forwarder, or one that takes no torrents"}
	}
	if client != 0 && (chosen || m.Settings().TorrentsBy == TorrentsByClient) || m.opts.Forwarders == nil {
		return 0, client, nil
	}
	if account = m.opts.Forwarders.Default(ctx); account != 0 {
		return account, 0, nil
	}
	return 0, client, nil
}

// runForwarders hands torrents over and follows them until ctx is cancelled.
func (m *Manager) runForwarders(ctx context.Context) {
	if m.opts.Forwarders == nil {
		return
	}
	t := time.NewTicker(m.opts.ClientInterval)
	defer t.Stop()
	due := map[int64]time.Time{}
	for {
		m.followForwarders(ctx, due)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Manager) followForwarders(ctx context.Context, due map[int64]time.Time) {
	files, err := m.st.ListForwardedFiles(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.log.Error("reading the torrents given to forwarders", "err", err)
		}
		return
	}
	every := max(m.opts.ForwardInterval, time.Duration(len(files))*min(forwardSpacing, m.opts.ForwardInterval))
	alive := map[int64]bool{}
	for _, f := range files {
		alive[f.ID] = true
		if ctx.Err() != nil {
			return
		}
		if core.Status(f.Status) == core.StatusDownloading && time.Now().Before(due[f.ID]) {
			continue
		}
		wait := m.followTorrent(ctx, f.ID)
		if core.Status(f.Status) == core.StatusQueued {
			continue // read at the next turn: a torrent others asked for is ready at once
		}
		due[f.ID] = time.Now().Add(max(wait, every))
	}
	for id := range due {
		if !alive[id] {
			delete(due, id)
		}
	}
	m.mu.Lock()
	for id, e := range m.entrusted {
		if e.forwarded && !alive[id] {
			delete(m.entrusted, id)
		}
	}
	m.mu.Unlock()
}

// followTorrent moves one torrent a step forward, and returns how long to leave it alone at least.
func (m *Manager) followTorrent(ctx context.Context, id int64) time.Duration {
	m.forwardMu.Lock()
	defer m.forwardMu.Unlock()
	f, err := m.st.GetFile(ctx, id) // it may have changed while waiting for the lock
	if err != nil {
		return 0
	}
	switch core.Status(f.Status) {
	case core.StatusQueued:
		err = m.forward(ctx, f)
	case core.StatusDownloading:
		err = m.readTorrent(ctx, f)
	}
	if err == nil || ctx.Err() != nil {
		return 0 // stopping: the parcel goes on from here at the next start
	}
	switch plugin.KindOf(err) {
	case plugin.ErrTemporary, plugin.ErrWait, plugin.ErrQuota:
		m.log.Info("forwarder not usable now", "file", core.ParcelNumber(id), "err", err)
		return max(forwardAgain, plugin.WaitOf(err))
	}
	m.handleFailure(ctx, &job{fileID: id}, core.StatusDownloading, err)
	return 0
}

// forward gives a queued torrent to its forwarder, or goes on with the one it already has.
func (m *Manager) forward(ctx context.Context, f db.File) error {
	if err := m.transition(ctx, f.ID, core.StatusResolving, msg("taken", "Picked up"), update{}); err != nil {
		return err
	}
	title, err := m.handTorrent(ctx, f)
	bg := context.WithoutCancel(ctx) // the parcel leaves this step even when Fret stops
	var dup *twiceError
	switch {
	case err == nil:
		zero := int64(0)
		return m.transition(bg, f.ID, core.StatusDownloading, msg("forwarded", "Handed to "+title, "name", title), update{Attempts: &zero})
	case ctx.Err() != nil:
		return m.transition(bg, f.ID, core.StatusQueued, msg("requeued_restart", "Back at the dock after Fret stopped"), update{})
	case errors.As(err, &dup):
		n := core.ParcelNumber(dup.of)
		ev := msg("duplicate_link", "Already at the dock as "+n, "number", n)
		return m.transition(bg, f.ID, core.StatusDuplicate, ev, update{Error: ev.Text})
	}
	m.handleFailure(ctx, &job{fileID: f.ID}, core.StatusResolving, err)
	return nil
}

// twiceError reports a torrent that another parcel already follows.
type twiceError struct{ of int64 }

func (*twiceError) Error() string { return "torrent already at the dock" }

func (m *Manager) handTorrent(ctx context.Context, f db.File) (title string, err error) {
	fw := m.opts.Forwarders
	name, title := fw.Forwarder(ctx, f.AccountID)
	if name == "" || name != f.Hoster { // an id may be given again to another account
		id := fw.Default(ctx)
		if id == 0 {
			return "", plugin.Errorf(plugin.ErrPermanent, "the forwarder of this torrent was removed or turned off")
		}
		name, title = fw.Forwarder(ctx, id)
		if err := m.resetTorrent(ctx, f, id, name); err != nil {
			return "", err
		}
		if f, err = m.st.GetFile(ctx, f.ID); err != nil {
			return "", err
		}
	}
	if f.RemoteID != "" {
		if f.Choose == chooseWaiting { // released: the choice is made
			err = m.st.SetFileChoose(ctx, db.SetFileChooseParams{Choose: chooseDone, ID: f.ID})
		}
		return title, err
	}
	src, err := m.torrentSource(ctx, f)
	if err != nil {
		return "", err
	}
	remote, err := fw.Add(ctx, f.AccountID, src)
	if err != nil {
		return "", err
	}
	bg := context.WithoutCancel(ctx) // the forwarder has it now
	other, err := m.st.FindForwardedFile(bg, db.FindForwardedFileParams{AccountID: f.AccountID, RemoteID: remote, ID: f.ID})
	if err == nil {
		return "", &twiceError{of: other}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	return title, m.st.SetFileAccount(bg, db.SetFileAccountParams{AccountID: f.AccountID, RemoteID: remote, Hoster: f.Hoster, ID: f.ID})
}

// resetTorrent makes a parcel ready to be given from the start to an account.
func (m *Manager) resetTorrent(ctx context.Context, f db.File, account int64, name string) error {
	return m.st.Tx(ctx, func(q *db.Queries) error {
		if err := q.SetFileAccount(ctx, db.SetFileAccountParams{AccountID: account, Hoster: name, ID: f.ID}); err != nil {
			return err
		}
		if f.Choose == chooseNone {
			return nil
		}
		if err := q.DeleteForwarderFiles(ctx, f.ID); err != nil {
			return err
		}
		return q.SetFileChoose(ctx, db.SetFileChooseParams{Choose: chooseAsked, ID: f.ID})
	})
}

// torrentSource rebuilds what to give to the forwarder.
func (m *Manager) torrentSource(ctx context.Context, f db.File) (plugin.TorrentSource, error) {
	payload, err := m.st.GetClientPayload(ctx, f.ID)
	if errors.Is(err, sql.ErrNoRows) {
		t, err := clients.ParseMagnet(f.Url)
		if err != nil {
			return plugin.TorrentSource{}, plugin.Errorf(plugin.ErrPermanent, "invalid magnet link")
		}
		return plugin.TorrentSource{Magnet: f.Url, Hash: t.V1}, nil
	}
	if err != nil {
		return plugin.TorrentSource{}, err
	}
	t, err := clients.ParseTorrent(payload.Data)
	if err != nil {
		return plugin.TorrentSource{}, plugin.Errorf(plugin.ErrPermanent, "not a valid .torrent")
	}
	return plugin.TorrentSource{Name: payload.Name, Data: payload.Data, Hash: t.V1}, nil
}

// readTorrent copies what the forwarder says of a torrent, and splits the parcel once it is ready.
func (m *Manager) readTorrent(ctx context.Context, f db.File) error {
	t, err := m.opts.Forwarders.Torrent(ctx, f.AccountID, f.RemoteID)
	if err != nil {
		return err
	}
	d := clients.Download{Name: t.Name, Size: t.Size, Received: t.Received, Speed: t.Speed, Complete: t.State == plugin.TorrentReady}
	if t.State == plugin.TorrentMetadata {
		d.State = clients.StateMetadata
	}
	if err := m.nameEntrusted(ctx, f, d); err != nil {
		return err
	}
	if f, err = m.st.GetFile(ctx, f.ID); err != nil {
		return err
	}
	m.trackEntrusted(ctx, f, d)
	switch t.State {
	case plugin.TorrentFailed:
		return plugin.Errorf(plugin.ErrOffline, "%s", t.Error)
	case plugin.TorrentChoosing:
		if len(t.Files) == 0 {
			return nil
		}
		if f.Choose == chooseAsked && len(t.Files) > 1 {
			return m.askFiles(ctx, f, t.Files)
		}
		wanted, err := m.wantedFiles(ctx, f)
		if err != nil {
			return err
		}
		refs := make([]string, 0, len(wanted))
		for _, w := range wanted {
			refs = append(refs, w.Ref)
		}
		return m.opts.Forwarders.Select(ctx, f.AccountID, f.RemoteID, refs)
	case plugin.TorrentReady:
		if f.Choose == chooseAsked && len(t.Files) > 1 { // a forwarder that takes torrents whole
			return m.askFiles(ctx, f, t.Files)
		}
		return m.receiveTorrent(ctx, f, t)
	}
	return nil
}

// askFiles holds a parcel until its files are chosen.
func (m *Manager) askFiles(ctx context.Context, f db.File, files []plugin.TorrentFile) error {
	err := m.st.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteForwarderFiles(ctx, f.ID); err != nil {
			return err
		}
		for i, t := range files {
			if err := q.AddForwarderFile(ctx, db.AddForwarderFileParams{FileID: f.ID, Idx: int64(i), Ref: t.Ref, Path: t.Path, Size: t.Size}); err != nil {
				return err
			}
		}
		return q.SetFileChoose(ctx, db.SetFileChooseParams{Choose: chooseWaiting, ID: f.ID})
	})
	if err != nil {
		return err
	}
	return m.transition(ctx, f.ID, core.StatusPaused, msg("choose_files", "Held: choose its files"), update{})
}

// wantedFiles returns the chosen files, none when there was no choice.
func (m *Manager) wantedFiles(ctx context.Context, f db.File) ([]db.ForwarderFile, error) {
	if f.Choose != chooseDone {
		return nil, nil
	}
	rows, err := m.st.ListForwarderFiles(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	var out []db.ForwarderFile
	for _, r := range rows {
		if r.Wanted == 1 {
			out = append(out, r)
		}
	}
	return out, nil
}

// receiveTorrent makes a parcel of each file of a ready torrent.
func (m *Manager) receiveTorrent(ctx context.Context, f db.File, t plugin.Torrent) error {
	wanted, err := m.wantedFiles(ctx, f)
	if err != nil {
		return err
	}
	files := t.Files
	if len(wanted) > 0 {
		keep := map[string]bool{}
		for _, w := range wanted {
			keep[w.Ref] = true
		}
		files = nil
		for _, file := range t.Files {
			if file.Ref == "" || keep[file.Ref] { // without a name for its link, nothing says it was left out
				files = append(files, file)
			}
		}
	}
	name := t.Name
	if name == "" {
		name = f.Name
	}
	l := plugin.TorrentListing(name, files)
	folder := &Folder{Name: l.Name, Files: make([]FolderFile, 0, len(l.Files))}
	for _, e := range l.Files {
		folder.Files = append(folder.Files, FolderFile{URL: e.URL, Name: e.Name, Size: e.Size, Dir: e.Dir})
	}
	pkg, err := m.st.GetPackage(ctx, f.PackageID)
	if err != nil {
		return err
	}
	m.unfold(ctx, &job{fileID: f.ID}, f, pkg, folder, core.StatusDownloading)
	m.Wake()
	return nil
}

// pauseForwarded holds a torrent here: the forwarder goes on with it, its files do not leave.
func (m *Manager) pauseForwarded(ctx context.Context, id int64) error {
	m.forwardMu.Lock()
	defer m.forwardMu.Unlock()
	f, err := m.getFile(ctx, id)
	if err != nil {
		return err
	}
	if core.Status(f.Status) == core.StatusPaused {
		return nil
	}
	return m.transition(ctx, id, core.StatusPaused, msg("paused", "Held at the dock"), update{})
}

// forwardAgainFrom prepares a torrent sent back to be given to its forwarder from the start.
func (m *Manager) forwardAgainFrom(ctx context.Context, f db.File) error {
	m.forwardMu.Lock()
	defer m.forwardMu.Unlock()
	if core.Status(f.Status) == core.StatusOffline {
		m.leaveForwarder(ctx, f) // or the forwarder would answer with the same failure
	}
	return m.resetTorrent(ctx, f, f.AccountID, f.Hoster)
}

// leaveForwarder deletes a torrent at its forwarder, where the number of torrents is limited. A forwarder that
// does not answer does not keep a parcel from being deleted.
func (m *Manager) leaveForwarder(ctx context.Context, f db.File) {
	if f.AccountID == 0 || f.RemoteID == "" || m.opts.Forwarders == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, forwardRemove)
	defer cancel()
	if err := m.opts.Forwarders.Remove(ctx, f.AccountID, f.RemoteID); err != nil && plugin.KindOf(err) != plugin.ErrOffline {
		m.log.Warn("torrent left at its forwarder", "file", core.ParcelNumber(f.ID), "err", err)
	}
}

// Contents lists the files of a torrent held until they are chosen, none otherwise.
func (m *Manager) Contents(ctx context.Context, id int64) ([]clients.File, error) {
	if _, err := m.getFile(ctx, id); err != nil {
		return nil, err
	}
	rows, err := m.st.ListForwarderFiles(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]clients.File, 0, len(rows))
	for _, r := range rows {
		p := clients.FileNormal
		if r.Wanted == 0 {
			p = clients.FileSkip
		}
		out = append(out, clients.File{Index: int(r.Idx), Path: r.Path, Size: r.Size, Priority: p})
	}
	return out, nil
}

// ChooseContents says which files of a torrent held at its forwarder are wanted, one at least. A forwarder
// knows no turn: any priority but skip means wanted.
func (m *Manager) ChooseContents(ctx context.Context, id int64, choices []clients.FileChoice) error {
	m.forwardMu.Lock()
	defer m.forwardMu.Unlock()
	f, err := m.getFile(ctx, id)
	if err != nil {
		return err
	}
	if f.AccountID == 0 || f.Choose != chooseWaiting || core.Status(f.Status) != core.StatusPaused {
		return ErrInvalidAction
	}
	return m.st.Tx(ctx, func(q *db.Queries) error {
		rows, err := q.ListForwarderFiles(ctx, id)
		if err != nil {
			return err
		}
		for _, c := range choices {
			if c.Index < 0 || c.Index >= len(rows) {
				return &InputError{"this torrent has no such file"}
			}
			switch c.Priority {
			case clients.FileSkip, clients.FileNormal, clients.FileHigh, clients.FileMax:
			default:
				return &InputError{"a file priority is skip, normal, high or max"}
			}
			rows[c.Index].Wanted = boolInt(c.Priority != clients.FileSkip)
			if err := q.SetForwarderFileWanted(ctx, db.SetForwarderFileWantedParams{Wanted: rows[c.Index].Wanted, FileID: id, Idx: int64(c.Index)}); err != nil {
				return err
			}
		}
		for _, r := range rows {
			if r.Wanted == 1 {
				return nil
			}
		}
		return &InputError{"keep at least one file"}
	})
}
