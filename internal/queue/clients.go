package queue

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/store/db"
)

// Parcels entrusted to a torrent or usenet client. They take no dock door and ignore the gauge and the
// dock hours: the client carries them with its own settings, and goes on while Fret is stopped. Fret
// hands them over, then follows what the client says. A client that is away changes nothing: its
// parcels wait where they are.

// Clients is what the dock needs from the clients (see clients.Service).
type Clients interface {
	Ready(id int64) bool
	Lookup(id int64, remoteID string) (clients.Download, clients.Presence)
	Add(ctx context.Context, id int64, it clients.Item) (string, error)
	Pause(ctx context.Context, id int64, remoteID string) error
	Resume(ctx context.Context, id int64, remoteID string) error
	Remove(ctx context.Context, id int64, remoteID string, deleteFiles bool) error
}

// Fate is what becomes of a download in its client when its parcel is deleted.
type Fate string

const (
	FateDefault Fate = ""       // removed, or kept once delivered
	FateKeep    Fate = "keep"   // the client goes on with it
	FateRemove  Fate = "remove" // removed from the client, its files stay on the disk
	FateFiles   Fate = "files"  // removed from the client with its files
)

// Valid reports whether f is a known fate.
func (f Fate) Valid() bool {
	return slices.Contains([]Fate{FateDefault, FateKeep, FateRemove, FateFiles}, f)
}

// ErrTaken reports a download that already belongs to a shipment.
var ErrTaken = errors.New("this download already belongs to a shipment")

// client identifies the client a file is entrusted to; the zero value means a dock door.
type client struct {
	id     int64
	driver string
}

// entrusted is the live side of a parcel carried by a client.
type entrusted struct {
	received, size, speed int64
	changed               bool  // since the last progress event
	saved                 int64 // bytes in the database
	savedAt               time.Time
}

// Entrusted describes a download to give to a client: a link, or the content of a .torrent or .nzb.
type Entrusted struct {
	Client   int64
	Link     string
	FileName string
	File     []byte
}

// Entrust creates a shipment of one parcel carried by a client. It is handed over as soon as the
// client answers.
func (m *Manager) Entrust(ctx context.Context, in NewPackage, e Entrusted) (PackageView, error) {
	link := e.Link
	if len(e.File) > 0 {
		sum := sha256.Sum256(e.File)
		link = "sha256:" + hex.EncodeToString(sum[:]) // recognises the same file sent twice
	}
	if link == "" {
		return PackageView{}, &InputError{"no link and no file to give to the client"}
	}
	ev := msg("registered", "Registered at the dock")
	if in.Hold {
		ev = msg("collected", "Collected: awaiting confirmation")
	}
	return m.createEntrusted(ctx, in, e, newFile{link: link, name: in.Name, size: -1, hold: in.Hold, ev: ev})
}

// TakeCharge makes a shipment of a download added to the client without Fret.
func (m *Manager) TakeCharge(ctx context.Context, clientID int64, remoteID string, in NewPackage) (PackageView, error) {
	if m.opts.Clients == nil {
		return PackageView{}, ErrNotFound
	}
	m.clientMu.Lock() // two requests for the same download
	defer m.clientMu.Unlock()
	d, presence := m.opts.Clients.Lookup(clientID, remoteID)
	if presence != clients.Present {
		return PackageView{}, ErrNotFound
	}
	owners, err := m.ClientFiles(ctx, clientID)
	if err != nil {
		return PackageView{}, err
	}
	if _, ok := owners[remoteID]; ok {
		return PackageView{}, ErrTaken
	}
	if in.Name == "" {
		in.Name = truncateRunes(d.Name, 120)
	}
	link := d.Link
	if link == "" {
		link = "client:" + strconv.FormatInt(clientID, 10) + "/" + remoteID
	}
	return m.createEntrusted(ctx, in, Entrusted{Client: clientID, Link: d.Link}, newFile{
		link: link, name: d.Name, size: d.Size, remote: remoteID,
		status: core.StatusDownloading, // followed as it is: one held in the client stays held
		ev:     msg("taken_over", "Taken over from the client"),
	})
}

func (m *Manager) createEntrusted(ctx context.Context, in NewPackage, e Entrusted, nf newFile) (PackageView, error) {
	dest, err := m.destination(&in)
	if err != nil {
		return PackageView{}, err
	}
	now := m.now().Unix()
	var pkgID int64
	err = m.st.Tx(ctx, func(q *db.Queries) error {
		// Read in the transaction: a client is only deleted while no parcel needs it.
		c, err := q.GetClient(ctx, e.Client)
		if errors.Is(err, sql.ErrNoRows) {
			return &InputError{"unknown client"}
		}
		if err != nil {
			return err
		}
		p, err := q.CreatePackage(ctx, db.CreatePackageParams{
			Name: in.Name, DestDir: dest.dir, AutoAisle: boolInt(dest.auto), Priority: string(in.Priority),
			Password: in.Password, Held: boolInt(in.Hold), Source: in.Source, CreatedAt: now,
		})
		if err != nil {
			return err
		}
		pkgID = p.ID
		nf.pkgID, nf.now, nf.client = p.ID, now, client{id: c.ID, driver: c.Driver}
		f, err := m.createFile(ctx, q, nf)
		if err != nil || len(e.File) == 0 {
			return err
		}
		return q.AddClientPayload(ctx, db.AddClientPayloadParams{FileID: f.ID, Name: e.FileName, Data: e.File})
	})
	if err != nil {
		return PackageView{}, err
	}
	v, err := m.packageWithFiles(ctx, pkgID)
	if err != nil {
		return PackageView{}, err
	}
	m.bus.Publish(EventPackageUpdated, v)
	return v, nil
}

// ClientFiles returns the parcels made of the downloads of a client, by their id there. A parcel sent
// back does not own its download any more.
func (m *Manager) ClientFiles(ctx context.Context, clientID int64) (map[string]int64, error) {
	rows, err := m.st.ListClientFiles(ctx, clientID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		switch core.Status(r.Status) {
		case core.StatusOffline, core.StatusCorrupted, core.StatusDuplicate:
		default:
			out[r.RemoteID] = r.ID
		}
	}
	return out, nil
}

// runClients hands parcels over and follows them until ctx is cancelled.
func (m *Manager) runClients(ctx context.Context) {
	if m.opts.Clients == nil {
		return
	}
	t := time.NewTicker(m.opts.ClientInterval)
	defer t.Stop()
	for {
		m.followClients(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Manager) followClients(ctx context.Context) {
	files, err := m.st.ListEntrustedFiles(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.log.Error("reading the parcels entrusted to clients", "err", err)
		}
		return
	}
	alive := map[int64]bool{}
	for _, f := range files {
		alive[f.ID] = true
		if ctx.Err() != nil {
			return
		}
		m.followFile(ctx, f.ID)
	}
	m.mu.Lock()
	for id := range m.entrusted {
		if !alive[id] {
			delete(m.entrusted, id)
		}
	}
	m.mu.Unlock()
}

// followFile moves one parcel a step forward.
func (m *Manager) followFile(ctx context.Context, id int64) {
	m.clientMu.Lock()
	defer m.clientMu.Unlock()
	f, err := m.st.GetFile(ctx, id) // it may have changed while waiting for the lock
	if err != nil {
		return
	}
	switch s := core.Status(f.Status); {
	case s == core.StatusQueued:
		if m.opts.Clients.Ready(f.ClientID) {
			err = m.handOver(ctx, f)
		}
	case f.RemoteID == "": // held before its hand-over
	case s == core.StatusDownloading, s == core.StatusPaused:
		d, presence := m.opts.Clients.Lookup(f.ClientID, f.RemoteID)
		switch presence {
		case clients.Present:
			err = m.followDownload(ctx, f, d)
		case clients.Gone:
			err = m.transition(ctx, id, core.StatusOffline, msg("client_removed", "Removed from the client"), update{Error: "removed from the client"})
		}
	}
	if err != nil && ctx.Err() == nil {
		m.log.Error("following a parcel entrusted to a client", "file", id, "err", err)
	}
}

// handOver gives a queued parcel to its client, or resumes it there when the client already has it.
func (m *Manager) handOver(ctx context.Context, f db.File) error {
	if err := m.transition(ctx, f.ID, core.StatusResolving, msg("taken", "Picked up"), update{}); err != nil {
		return err
	}
	remote, err := f.RemoteID, error(nil)
	if remote != "" {
		if err = m.opts.Clients.Resume(ctx, f.ClientID, remote); errors.Is(err, clients.ErrNoDownload) {
			remote = "" // removed there meanwhile: give it again
		}
	}
	if remote == "" {
		var it clients.Item
		if it, err = m.itemOf(ctx, f); err == nil {
			remote, err = m.opts.Clients.Add(ctx, f.ClientID, it)
		}
		if err == nil {
			// Saved even if Fret is stopping: the client has it now.
			err = m.st.SetFileClient(context.WithoutCancel(ctx), db.SetFileClientParams{ClientID: f.ClientID, RemoteID: remote, ID: f.ID})
		}
	}
	stopping := ctx.Err() != nil
	ctx = context.WithoutCancel(ctx) // the parcel leaves this step even then
	zero, attempts := int64(0), f.Attempts+1
	away := errors.Is(err, clients.ErrUnreachable) || errors.Is(err, clients.ErrAuth)
	switch {
	case err == nil:
		return m.transition(ctx, f.ID, core.StatusDownloading, msg("entrusted", "Entrusted to the client"), update{Attempts: &zero})
	case stopping:
		return m.transition(ctx, f.ID, core.StatusQueued, msg("requeued_restart", "Back at the dock after Fret stopped"), update{})
	case errors.Is(err, errNoItem):
		return m.transition(ctx, f.ID, core.StatusOffline, msg("client_removed", "Removed from the client"), update{Error: err.Error()})
	case !away || attempts >= m.opts.MaxAttempts: // refused, or a client that answers everything but this
		return m.transition(ctx, f.ID, core.StatusPaused, msg("client_rejected", "Refused by the client: "+err.Error(), "reason", err.Error()), update{Error: err.Error()})
	}
	// The parcel waits for its client to answer again. If it was given after all, giving it again is safe.
	return m.transition(ctx, f.ID, core.StatusQueued, msg("client_away", "The client does not answer, back at the dock"), update{Attempts: &attempts})
}

var errNoItem = errors.New("removed from the client, and Fret has no link to add it again")

// itemOf rebuilds what to give to the client.
func (m *Manager) itemOf(ctx context.Context, f db.File) (clients.Item, error) {
	p, err := m.st.GetPackage(ctx, f.PackageID)
	if err != nil {
		return clients.Item{}, err
	}
	it := clients.Item{Key: core.ParcelNumber(f.ID), Name: p.Name, Password: p.Password}
	switch payload, err := m.st.GetClientPayload(ctx, f.ID); {
	case err == nil:
		it.FileName, it.File = payload.Name, payload.Data
	case !errors.Is(err, sql.ErrNoRows):
		return clients.Item{}, err
	case !handable(f.Url):
		return clients.Item{}, errNoItem
	default:
		it.Link = f.Url
	}
	return it, nil
}

// handable reports whether a stored link means something to a client: "client:" and "sha256:" only
// name a download inside Fret.
func handable(link string) bool {
	return !hasScheme(link, "client") && !hasScheme(link, "sha256")
}

func hasScheme(link, scheme string) bool {
	return len(link) > len(scheme) && link[:len(scheme)] == scheme && link[len(scheme)] == ':'
}

// followDownload copies what the client says of a parcel.
func (m *Manager) followDownload(ctx context.Context, f db.File, d clients.Download) error {
	if err := m.nameEntrusted(ctx, f, d); err != nil {
		return err
	}
	m.trackEntrusted(ctx, f, d)
	paused := core.Status(f.Status) == core.StatusPaused
	switch {
	case d.State == clients.StateError:
		reason := d.Error
		if reason == "" {
			reason = "error in the client"
		}
		if paused && f.Error == reason {
			return nil
		}
		if paused { // held already, by the user or for another reason
			if err := m.st.SetFileStatus(ctx, db.SetFileStatusParams{
				Status: f.Status, Error: reason, Attempts: f.Attempts, UpdatedAt: m.now().Unix(), ID: f.ID,
			}); err != nil {
				return err
			}
			m.publishFile(ctx, f.ID)
			return nil
		}
		return m.transition(ctx, f.ID, core.StatusPaused, msg("client_error", "Stopped by the client: "+reason, "reason", reason), update{Error: reason})
	case d.State == clients.StatePaused && !paused && !d.Complete:
		return m.transition(ctx, f.ID, core.StatusPaused, msg("client_paused", "Held in the client"), update{})
	case d.State != clients.StatePaused && paused:
		return m.transition(ctx, f.ID, core.StatusQueued, msg("client_resumed", "Released in the client"), update{})
	}
	return nil
}

// nameEntrusted saves the name and the size once the client knows them: a magnet has neither at first.
func (m *Manager) nameEntrusted(ctx context.Context, f db.File, d clients.Download) error {
	if d.State == clients.StateMetadata {
		return nil
	}
	name, size := SafeName(d.Name), d.Size
	if name == "" {
		name = f.Name
	}
	if size < 0 {
		size = f.Size
	}
	if name == f.Name && size == f.Size {
		return nil
	}
	if err := m.st.SetFileInfo(ctx, db.SetFileInfoParams{
		Name: name, Size: size, Hoster: f.Hoster, UpdatedAt: m.now().Unix(), ID: f.ID,
	}); err != nil {
		return err
	}
	p, err := m.st.GetPackage(ctx, f.PackageID)
	if err != nil {
		return err
	}
	if p.Name == "" && d.Name != "" {
		if err := m.st.UpdatePackage(ctx, db.UpdatePackageParams{Name: truncateRunes(d.Name, 120), Priority: p.Priority, ID: p.ID}); err != nil {
			return err
		}
		if v, err := m.packageWithFiles(ctx, p.ID); err == nil {
			m.bus.Publish(EventPackageUpdated, v)
		}
		return nil
	}
	m.publishFile(ctx, f.ID)
	return nil
}

// savedEvery bounds how often the progress of an entrusted parcel is written: it is only shown while
// the client is away, the client itself knows better.
const savedEvery = 10 * time.Second

func (m *Manager) trackEntrusted(ctx context.Context, f db.File, d clients.Download) {
	now := m.now()
	m.mu.Lock()
	e, ok := m.entrusted[f.ID]
	if !ok {
		e = &entrusted{saved: f.Received, received: f.Received, size: f.Size}
		m.entrusted[f.ID] = e
	}
	if e.received != d.Received || e.size != d.Size || e.speed != d.Speed {
		e.received, e.size, e.speed, e.changed = d.Received, d.Size, d.Speed, true
	}
	save := e.saved != d.Received && (now.Sub(e.savedAt) >= savedEvery || d.Complete)
	if save {
		e.saved, e.savedAt = d.Received, now
	}
	m.mu.Unlock()
	if save {
		if err := m.st.SetFileReceived(ctx, db.SetFileReceivedParams{Received: d.Received, UpdatedAt: now.Unix(), ID: f.ID}); err != nil && ctx.Err() == nil {
			m.log.Warn("saving the progress of an entrusted parcel", "file", f.ID, "err", err)
		}
	}
}

// entrustedProgress returns the parcels that moved since the last call. Called with m.mu held.
func (m *Manager) entrustedProgress() []Progress {
	var out []Progress
	for id, e := range m.entrusted {
		if e.changed {
			e.changed = false
			out = append(out, Progress{ID: id, Received: e.received, Size: e.size, Speed: e.speed})
		}
	}
	return out
}

// pauseEntrusted holds a parcel, in its client too when it has it.
func (m *Manager) pauseEntrusted(ctx context.Context, id int64) error {
	m.clientMu.Lock()
	defer m.clientMu.Unlock()
	f, err := m.getFile(ctx, id)
	if err != nil {
		return err
	}
	switch core.Status(f.Status) {
	case core.StatusPaused:
		return nil
	case core.StatusQueued:
	case core.StatusDownloading:
		if m.opts.Clients == nil {
			return clients.ErrNotFound
		}
		if err := m.opts.Clients.Pause(ctx, f.ClientID, f.RemoteID); err != nil {
			return err
		}
	default:
		return ErrInvalidAction
	}
	return m.transition(ctx, id, core.StatusPaused, msg("paused", "Held at the dock"), update{})
}

// handAgain prepares a parcel sent back to be given to its client again.
func (m *Manager) handAgain(ctx context.Context, f db.File) error {
	if _, err := m.st.GetClient(ctx, f.ClientID); errors.Is(err, sql.ErrNoRows) {
		return &InputError{"the client of this parcel was removed from Fret"}
	} else if err != nil {
		return err
	}
	owners, err := m.ClientFiles(ctx, f.ClientID)
	if err != nil {
		return err
	}
	if _, ok := owners[f.RemoteID]; ok {
		return ErrTaken // another shipment took it over meanwhile
	}
	if _, err := m.itemOf(ctx, f); errors.Is(err, errNoItem) && f.RemoteID == "" {
		return &InputError{errNoItem.Error()}
	}
	return nil
}

// takeBack decides what becomes of the download of a parcel about to be deleted. Called with clientMu
// held.
func (m *Manager) takeBack(ctx context.Context, f db.File, fate Fate) error {
	if f.ClientID == 0 || f.RemoteID == "" || m.opts.Clients == nil {
		return nil
	}
	if fate == FateDefault {
		fate = FateRemove
		if core.Status(f.Status).Terminal() {
			fate = FateKeep
		}
	}
	if fate == FateKeep {
		return nil
	}
	err := m.opts.Clients.Remove(ctx, f.ClientID, f.RemoteID, fate == FateFiles)
	if errors.Is(err, clients.ErrNotFound) {
		return nil // client removed from Fret
	}
	return err
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
