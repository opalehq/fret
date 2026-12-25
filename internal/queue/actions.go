package queue

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/store/db"
	"github.com/opalehq/fret/internal/transfer"
)

// MaxLinks is the maximum number of links in a package.
const MaxLinks = 1000

// InputError reports invalid input (link, folder, priority…).
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// NewPackage describes a new package (shipment).
type NewPackage struct {
	Name     string        `json:"name"`
	Links    []string      `json:"links"`           // an entry may hold several links separated by spaces or line breaks
	Dir      string        `json:"dir"`             // chosen folder ("." = warehouse root); empty: the aisles decide
	Aisle    string        `json:"aisle,omitempty"` // name of a chosen aisle, instead of dir; left out when empty, Fret 1.0 refuses it
	Priority core.Priority `json:"priority"`
	Password string        `json:"password"` // password of protected links and archives
	Hold     bool          `json:"-"`        // collection: files held until confirmation
	Source   string        `json:"-"`        // package origin ("collect"…)

	// Magnets among the links and the files are carried by a client: the one of these that does their kind,
	// otherwise the first one able to. All three are left out when empty, Fret 1.2 refuses them.
	Clients []int64   `json:"clients,omitempty"`
	Files   []NewFile `json:"files,omitempty"`
	// Forwarder is the account given the magnets and the .torrent instead of a client.
	Forwarder int64 `json:"forwarder,omitempty"`
	Choose    bool  `json:"choose,omitempty"` // the torrents wait in their client until their files are chosen
}

// NewFile is the content of a .torrent or a .nzb.
type NewFile struct {
	Name string `json:"name"`
	Data []byte `json:"data"` // base64 in JSON
}

// ParseLinks extracts the http(s) links of pasted text, without duplicates, in order.
// It also returns the number of ignored fragments (not http/https links).
// The #fragment is kept: some carriers put the decryption key there (MEGA).
func ParseLinks(inputs []string) (links []string, ignored int) {
	return parseLinks(inputs, false)
}

// parseLinks also keeps the magnets when asked.
func parseLinks(inputs []string, magnets bool) (links []string, ignored int) {
	seen := map[string]bool{}
	for _, in := range inputs {
		for _, tok := range strings.Fields(in) {
			var s string
			if u, err := url.Parse(tok); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
				s = u.String()
			} else if magnets && clients.IsMagnet(tok) {
				s = tok
			} else {
				ignored++
				continue
			}
			if !seen[s] {
				seen[s] = true
				links = append(links, s)
			}
		}
	}
	return links, ignored
}

// AddPackage creates a package and its files, then wakes the queue up.
// A link already queued or delivered becomes an "Already in the warehouse" file.
func (m *Manager) AddPackage(ctx context.Context, in NewPackage) (PackageView, error) {
	links, _ := parseLinks(in.Links, true)
	if len(links)+len(in.Files) > MaxLinks {
		return PackageView{}, &InputError{fmt.Sprintf("a package is limited to %d links", MaxLinks)}
	}
	files, err := m.newFiles(ctx, links, in)
	if err != nil {
		return PackageView{}, err
	}
	if len(files) == 0 {
		return PackageView{}, &InputError{"no http or https link in the package"}
	}
	if in.Name == "" && len(files) == 1 {
		in.Name = files[0].defaultPackageName()
	}
	return m.createPackage(ctx, in, files)
}

// carrier returns the client given what a package holds of a kind, 0 when there is none.
func (m *Manager) carrier(in NewPackage, kind clients.Kind) int64 {
	if m.opts.Clients == nil {
		return 0
	}
	for _, id := range in.Clients {
		if m.opts.Clients.KindOf(id) == kind {
			return id
		}
	}
	return m.opts.Clients.Default(kind)
}

// newFiles prepares the files of a new package. Without a torrent client nor a forwarder, the magnets are left out as
// any other text, unless there is nothing else.
func (m *Manager) newFiles(ctx context.Context, links []string, in NewPackage) ([]newFile, error) {
	ev := msg("registered", "Registered at the dock")
	if in.Hold {
		ev = msg("collected", "Collected: awaiting confirmation")
	}
	for _, id := range in.Clients {
		if m.opts.Clients == nil || m.opts.Clients.KindOf(id) == "" {
			return nil, &InputError{"unknown client"}
		}
	}
	account, client, err := m.torrentCarrier(ctx, in)
	if err != nil {
		return nil, err
	}
	carried := account != 0 || client != 0
	var out []newFile
	magnets := 0
	for _, link := range links {
		nf := newFile{link: link, size: -1, hold: in.Hold, ev: ev}
		if clients.IsMagnet(link) {
			t, err := clients.ParseMagnet(link)
			if err != nil {
				return nil, &InputError{"invalid magnet link"}
			}
			if magnets++; !carried {
				continue
			}
			nf.account, nf.client, nf.name, nf.choose = account, client, t.Name, in.Choose
		}
		out = append(out, nf)
	}
	const needsTorrent = "a magnet link or a .torrent needs a torrent client or a forwarder: add one first"
	if !carried && magnets > 0 && len(out) == 0 && len(in.Files) == 0 {
		return nil, &InputError{needsTorrent}
	}
	for _, f := range in.Files {
		sum := sha256.Sum256(f.Data)
		nf := newFile{
			link: payloadScheme + ":" + hex.EncodeToString(sum[:]), // recognises the same file sent twice
			size: -1, hold: in.Hold, ev: ev, payload: &f,
		}
		if stem, ok := cutSuffixFold(f.Name, ".nzb"); ok {
			n, err := clients.ParseNZB(f.Data)
			if err != nil {
				return nil, &InputError{"not a valid .nzb: " + f.Name}
			}
			if nf.client = m.carrier(in, clients.KindUsenet); nf.client == 0 {
				return nil, &InputError{"a .nzb needs a usenet client: add one first"}
			}
			nf.name, nf.size = n.Name, n.Size
			if nf.name == "" {
				nf.name = stem
			}
		} else {
			t, err := clients.ParseTorrent(f.Data)
			if err != nil {
				return nil, &InputError{"not a valid .torrent: " + f.Name}
			}
			if !carried {
				return nil, &InputError{needsTorrent}
			}
			nf.account, nf.client, nf.name, nf.choose = account, client, t.Name, in.Choose
		}
		out = append(out, nf)
	}
	for i := range out {
		out[i].position = int64(i)
	}
	return out, nil
}

func cutSuffixFold(s, suffix string) (string, bool) {
	if n := len(s) - len(suffix); n >= 0 && strings.EqualFold(s[n:], suffix) {
		return s[:n], true
	}
	return s, false
}

// createPackage creates a package and its files, all at once.
func (m *Manager) createPackage(ctx context.Context, in NewPackage, files []newFile) (PackageView, error) {
	dest, err := m.destination(&in)
	if err != nil {
		return PackageView{}, err
	}
	now := m.now().Unix()
	var pkgID int64
	err = m.st.Tx(ctx, func(q *db.Queries) error {
		p, err := q.CreatePackage(ctx, db.CreatePackageParams{
			Name: in.Name, DestDir: dest.dir, AutoAisle: boolInt(dest.auto), Priority: string(in.Priority), Password: in.Password,
			Held: boolInt(in.Hold), Source: in.Source, CreatedAt: now,
		})
		if err != nil {
			return err
		}
		pkgID = p.ID
		for _, nf := range files {
			nf.pkgID, nf.now = p.ID, now
			if _, err := m.createFile(ctx, q, nf); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return PackageView{}, err
	}
	v, err := m.packageWithFiles(ctx, pkgID)
	if err != nil {
		return PackageView{}, err
	}
	m.bus.Publish(EventPackageUpdated, v)
	m.Wake()
	return v, nil
}

// destination is where a new package goes in the warehouse.
type destination struct {
	dir  string
	auto bool // the rules of the aisles choose later
}

// destination checks what every new package shares, its links aside, and cleans the name and the
// priority of in up.
func (m *Manager) destination(in *NewPackage) (destination, error) {
	dir, err := SafeSubdir(in.Dir)
	if err != nil {
		return destination{}, &InputError{"invalid warehouse folder: no \"..\" and no absolute path"}
	}
	aisles := m.Aisles()
	auto := in.Aisle == "" && strings.TrimSpace(in.Dir) == "" && len(aisles.Aisles) > 0
	if in.Aisle != "" {
		a := aisles.find(in.Aisle)
		switch {
		case a == nil:
			return destination{}, &InputError{"unknown aisle: " + in.Aisle}
		case strings.TrimSpace(in.Dir) != "":
			return destination{}, &InputError{"choose an aisle or a folder, not both"}
		}
		dir = a.Dir
	}
	if in.Priority == "" {
		in.Priority = core.PriorityStandard
	}
	if !in.Priority.Valid() {
		return destination{}, &InputError{"unknown priority"}
	}
	in.Name = strings.TrimSpace(in.Name)
	if len([]rune(in.Name)) > 120 {
		return destination{}, &InputError{"the package name is limited to 120 characters"}
	}
	if len(in.Password) > 200 {
		return destination{}, &InputError{"the password is limited to 200 characters"}
	}
	return destination{dir: dir, auto: auto}, nil
}

// newFile describes a file to create in a package.
type newFile struct {
	pkgID    int64
	link     string
	name     string // name known in advance, otherwise taken from the link
	subdir   string // place in a consignment's folder tree, "" at the shipment root
	size     int64  // -1 if unknown
	position int64
	hold     bool // collection: held until confirmation
	ev       Msg  // first history step
	now      int64

	// Entrusted to a client instead of a dock door.
	client  int64
	payload *NewFile    // content of the .torrent or .nzb, nil for a link
	account int64       // or to a forwarder, through this account
	choose  bool        // held until its files are chosen
	remote  string      // its id there, when the client already has it
	status  core.Status // to start from, queued if empty
}

// createFile creates a file in a transaction. A link already queued or delivered becomes
// an "Already at the dock" duplicate.
func (m *Manager) createFile(ctx context.Context, q *db.Queries, nf newFile) (db.File, error) {
	status, ev, errMsg := core.StatusQueued, nf.ev, ""
	if nf.status != "" {
		status = nf.status
	}
	if nf.hold {
		status = core.StatusPaused
	}
	if other, err := q.FindActiveFileByURL(ctx, nf.link); err == nil {
		n := core.ParcelNumber(other)
		status, ev = core.StatusDuplicate, msg("duplicate_link", "Already at the dock as "+n, "number", n)
		errMsg = ev.Text
	} else if !errors.Is(err, sql.ErrNoRows) {
		return db.File{}, err
	}
	name, hoster := SafeName(nf.name), ""
	if nf.client > 0 {
		// Read in the transaction: a client is only deleted while no parcel needs it.
		c, err := q.GetClient(ctx, nf.client)
		if errors.Is(err, sql.ErrNoRows) {
			return db.File{}, &InputError{"unknown client"}
		}
		if err != nil {
			return db.File{}, err
		}
		hoster = c.Driver
	} else if nf.account > 0 {
		if hoster, _ = m.opts.Forwarders.Forwarder(ctx, nf.account); hoster == "" {
			return db.File{}, &InputError{"unknown forwarder"}
		}
	} else {
		hoster = m.resolver.HosterOf(nf.link)
		if name == "" {
			name = SafeName(transfer.FilenameFromURL(nf.link))
		}
	}
	f, err := q.CreateFile(ctx, db.CreateFileParams{
		PackageID: nf.pkgID, Url: nf.link, Name: name, Subdir: nf.subdir,
		Status: string(status), Error: errMsg, Position: nf.position, CreatedAt: nf.now, UpdatedAt: nf.now,
	})
	if err != nil {
		return db.File{}, err
	}
	if err := q.SetFileInfo(ctx, db.SetFileInfoParams{
		Name: f.Name, Size: nf.size, Hoster: hoster, UpdatedAt: nf.now, ID: f.ID,
	}); err != nil {
		return db.File{}, err
	}
	if nf.client > 0 {
		if err := q.SetFileClient(ctx, db.SetFileClientParams{ClientID: nf.client, RemoteID: nf.remote, ID: f.ID}); err != nil {
			return db.File{}, err
		}
	}
	if nf.account > 0 {
		if err := q.SetFileAccount(ctx, db.SetFileAccountParams{AccountID: nf.account, Hoster: hoster, ID: f.ID}); err != nil {
			return db.File{}, err
		}
	}
	if nf.choose {
		if err := q.SetFileChoose(ctx, db.SetFileChooseParams{Choose: chooseAsked, ID: f.ID}); err != nil {
			return db.File{}, err
		}
	}
	if nf.payload != nil {
		if err := q.AddClientPayload(ctx, db.AddClientPayloadParams{FileID: f.ID, Name: nf.payload.Name, Data: nf.payload.Data}); err != nil {
			return db.File{}, err
		}
	}
	if err := q.AddFileEvent(ctx, db.AddFileEventParams{FileID: f.ID, Status: string(status), Message: ev.Text, Code: ev.Code, Args: ev.argsJSON(), CreatedAt: nf.now}); err != nil {
		return db.File{}, err
	}
	return f, nil
}

// defaultPackageName names a shipment sent without a name after its only file. A shipment of several
// links stays unnamed (""): each client words it in its own language ("Shipment of 3 parcels", "Envoi
// de 3 colis"). So does a magnet that does not say its name, until its client knows it.
func (nf newFile) defaultPackageName() string {
	if nf.client > 0 || nf.account > 0 {
		return truncateRunes(nf.name, 120)
	}
	if n := SafeName(transfer.FilenameFromURL(nf.link)); n != "" {
		return n
	}
	return hostOf(nf.link)
}

// Snapshot returns the full state of the queue.
func (m *Manager) Snapshot(ctx context.Context) (Snapshot, error) {
	pkgs, err := m.st.ListDockPackages(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	files, err := m.st.ListDockFiles(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	byPkg := make(map[int64][]FileView)
	for _, f := range files {
		byPkg[f.PackageID] = append(byPkg[f.PackageID], m.liveFileView(f))
	}
	out := Snapshot{State: m.State(), Packages: make([]PackageView, 0, len(pkgs))}
	for _, p := range pkgs {
		v := packageView(p)
		if fs := byPkg[p.ID]; fs != nil {
			v.Files = fs
		}
		out.Packages = append(out.Packages, v)
	}
	return out, nil
}

// State returns the global state of the queue.
func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return State{Settings: m.settings, Effective: m.effective, Active: len(m.jobs), Speed: m.speed}
}

func (m *Manager) packageWithFiles(ctx context.Context, id int64) (PackageView, error) {
	p, err := m.st.GetPackage(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return PackageView{}, ErrNotFound
	}
	if err != nil {
		return PackageView{}, err
	}
	files, err := m.st.ListPackageFiles(ctx, id)
	if err != nil {
		return PackageView{}, err
	}
	v := packageView(p)
	for _, f := range files {
		v.Files = append(v.Files, m.liveFileView(f))
	}
	return v, nil
}

// Detail returns the details of a file.
func (m *Manager) Detail(ctx context.Context, id int64) (FileDetail, error) {
	f, err := m.st.GetFile(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return FileDetail{}, ErrNotFound
	}
	if err != nil {
		return FileDetail{}, err
	}
	// The shipment with its parcels: the label shows the parcel's place in it ("2/3") and an
	// unnamed shipment is worded from its number of parcels.
	pkg, err := m.packageWithFiles(ctx, f.PackageID)
	if err != nil {
		return FileDetail{}, err
	}
	segs, err := m.st.ListSegments(ctx, id)
	if err != nil {
		return FileDetail{}, err
	}
	evs, err := m.st.ListFileEvents(ctx, id)
	if err != nil {
		return FileDetail{}, err
	}
	d := FileDetail{File: m.liveFileView(f), Package: pkg, Segments: []SegmentView{}, History: []EventView{}}

	// Segments in the order of the file: in memory while it is in transit, otherwise as saved.
	parts := make([]transfer.Segment, 0, len(segs))
	for _, s := range segs {
		parts = append(parts, transfer.NewSegment(s.Start, s.End, s.Received))
	}
	m.mu.Lock()
	if j, ok := m.jobs[id]; ok {
		if dl := j.dl.Load(); dl != nil {
			parts = dl.Snapshot()
		}
	}
	m.mu.Unlock()
	slices.SortFunc(parts, func(a, b transfer.Segment) int { return cmp.Compare(a.Start, b.Start) })
	for i, s := range parts {
		d.Segments = append(d.Segments, SegmentView{Index: int64(i), Start: s.Start, End: s.End, Received: s.Received, Active: s.Active})
	}
	for _, e := range evs {
		ev := EventView{Status: core.Status(e.Status), Code: e.Code, Message: e.Message, At: unix(e.CreatedAt), Args: map[string]string{}}
		if e.Args != "" {
			_ = json.Unmarshal([]byte(e.Args), &ev.Args)
		}
		d.History = append(d.History, ev)
	}
	return d, nil
}

// PauseFile puts a file aside ("Held at the dock"). In transit, its transfer stops and keeps its progress.
func (m *Manager) PauseFile(ctx context.Context, id int64) error {
	if m.cancelJob(id, errPaused) {
		return nil
	}
	f, err := m.getFile(ctx, id)
	if err != nil {
		return err
	}
	if f.ClientID > 0 {
		return m.pauseEntrusted(ctx, id)
	}
	if f.AccountID > 0 {
		return m.pauseForwarded(ctx, id)
	}
	switch core.Status(f.Status) {
	case core.StatusQueued, core.StatusRetrying, core.StatusWaiting:
		return m.transition(ctx, id, core.StatusPaused, msg("paused", "Held at the dock"), update{})
	case core.StatusPaused:
		return nil
	}
	return ErrInvalidAction
}

// ResumeFile sends a file back to the queue: resume after a pause, or resend after a return to sender,
// a damaged file or a duplicate.
func (m *Manager) ResumeFile(ctx context.Context, id int64) error {
	f, err := m.getFile(ctx, id)
	if err != nil {
		return err
	}
	var ev Msg
	switch core.Status(f.Status) {
	case core.StatusPaused:
		ev = msg("unblocked", "Released, back at the dock")
	case core.StatusRetrying, core.StatusWaiting:
		ev = msg("presentation_requested", "New attempt requested")
	case core.StatusOffline, core.StatusCorrupted, core.StatusDuplicate:
		ev = msg("resent", "Sent back to the dock")
		if f.ClientID > 0 {
			if err := m.handAgain(ctx, f); err != nil {
				return err
			}
		}
		if f.AccountID > 0 {
			if err := m.forwardAgainFrom(ctx, f); err != nil {
				return err
			}
		}
		if core.Status(f.Status) == core.StatusCorrupted {
			_ = m.st.DeleteSegments(ctx, id)
		}
	case core.StatusQueued:
		return nil
	default:
		return ErrInvalidAction
	}
	zero := int64(0)
	if err := m.transition(ctx, id, core.StatusQueued, ev, update{Attempts: &zero}); err != nil {
		return err
	}
	m.Wake()
	return nil
}

// DeleteFile removes a file from the queue and deletes its in-transit file.
// A delivered file stays in the warehouse. A package left without files is deleted. fate says what
// becomes of the download of a file entrusted to a client.
func (m *Manager) DeleteFile(ctx context.Context, id int64, fate Fate) error {
	f, err := m.getFile(ctx, id)
	if err != nil {
		return err
	}
	if f.ClientID > 0 {
		m.clientMu.Lock()
		defer m.clientMu.Unlock()
		if f, err = m.getFile(ctx, id); err != nil {
			return err
		}
		if err := m.takeBack(ctx, f, fate); err != nil {
			return err
		}
	}
	if f.AccountID > 0 {
		m.forwardMu.Lock()
		defer m.forwardMu.Unlock()
		if f, err = m.getFile(ctx, id); err != nil {
			return err
		}
		if fate != FateKeep {
			m.leaveForwarder(ctx, f)
		}
	}
	m.stopJob(id, errDeleted)
	m.stopStoring(id, errDeleted)
	if core.Status(f.Status) != core.StatusFinished {
		if final, err := m.finalPath(ctx, f); err == nil {
			_ = os.RemoveAll(final + workSuffix)
		}
	}
	m.statusMu.Lock()
	err = m.st.DeleteFile(ctx, id)
	m.statusMu.Unlock()
	if err != nil {
		return err
	}
	m.bus.Publish(EventFileRemoved, map[string]int64{"id": id, "packageId": f.PackageID})

	rest, err := m.st.ListPackageFiles(ctx, f.PackageID)
	if err == nil && len(rest) == 0 {
		return m.deletePackageRow(ctx, f.PackageID)
	}
	return nil
}

// ConfirmPackage sends a collected package off: its files join the queue.
func (m *Manager) ConfirmPackage(ctx context.Context, id int64) error {
	p, err := m.st.GetPackage(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if p.Held == 0 {
		return nil
	}
	if err := m.st.SetPackageHeld(ctx, db.SetPackageHeldParams{Held: 0, ID: id}); err != nil {
		return err
	}
	if err := m.ResumePackage(ctx, id); err != nil {
		return err
	}
	v, err := m.packageWithFiles(ctx, id)
	if err == nil {
		m.bus.Publish(EventPackageUpdated, v)
	}
	return nil
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// PausePackage holds every file of a package that can be held.
func (m *Manager) PausePackage(ctx context.Context, id int64) error {
	return m.eachFile(ctx, id, func(f db.File) error {
		if err := m.PauseFile(ctx, f.ID); err != nil && !errors.Is(err, ErrInvalidAction) {
			return err
		}
		return nil
	})
}

// ResumePackage sends the held files of a package back to the queue.
func (m *Manager) ResumePackage(ctx context.Context, id int64) error {
	return m.eachFile(ctx, id, func(f db.File) error {
		if core.Status(f.Status) != core.StatusPaused {
			return nil
		}
		return m.ResumeFile(ctx, f.ID)
	})
}

// DeletePackage deletes a package and all its files. fate says what becomes of the downloads
// entrusted to a client: when one cannot be removed there, the package stays.
func (m *Manager) DeletePackage(ctx context.Context, id int64, fate Fate) error {
	carried, forwarded := false, false
	if err := m.eachFile(ctx, id, func(f db.File) error {
		carried, forwarded = carried || f.ClientID > 0, forwarded || f.AccountID > 0
		return nil
	}); err != nil {
		return err
	}
	if carried {
		m.clientMu.Lock()
		defer m.clientMu.Unlock()
		if err := m.eachFile(ctx, id, func(f db.File) error { return m.takeBack(ctx, f, fate) }); err != nil {
			return err
		}
	}
	if forwarded {
		m.forwardMu.Lock()
		defer m.forwardMu.Unlock()
		if err := m.eachFile(ctx, id, func(f db.File) error {
			if fate != FateKeep {
				m.leaveForwarder(ctx, f)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	if err := m.eachFile(ctx, id, func(f db.File) error {
		m.stopJob(f.ID, errDeleted)
		m.stopStoring(f.ID, errDeleted)
		if core.Status(f.Status) != core.StatusFinished {
			if final, err := m.finalPath(ctx, f); err == nil {
				_ = os.RemoveAll(final + workSuffix)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return m.deletePackageRow(ctx, id)
}

func (m *Manager) deletePackageRow(ctx context.Context, id int64) error {
	m.statusMu.Lock()
	err := m.st.DeletePackage(ctx, id)
	m.statusMu.Unlock()
	if err != nil {
		return err
	}
	m.bus.Publish(EventPackageRemoved, map[string]int64{"id": id})
	return nil
}

// PackageUpdate changes a package; nil fields are left unchanged.
type PackageUpdate struct {
	Name     *string        `json:"name"`
	Priority *core.Priority `json:"priority"`
	Position *int           `json:"position"` // new place in the queue, from 0
}

// UpdatePackage renames, changes the priority of, or moves a package in the queue.
func (m *Manager) UpdatePackage(ctx context.Context, id int64, u PackageUpdate) (PackageView, error) {
	p, err := m.st.GetPackage(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return PackageView{}, ErrNotFound
	}
	if err != nil {
		return PackageView{}, err
	}
	if u.Name != nil {
		name := strings.TrimSpace(*u.Name)
		if name == "" || len([]rune(name)) > 120 {
			return PackageView{}, &InputError{"the package name must be 1 to 120 characters long"}
		}
		p.Name = name
	}
	if u.Priority != nil {
		if !u.Priority.Valid() {
			return PackageView{}, &InputError{"unknown priority"}
		}
		p.Priority = string(*u.Priority)
	}
	err = m.st.Tx(ctx, func(q *db.Queries) error {
		if err := q.UpdatePackage(ctx, db.UpdatePackageParams{Name: p.Name, Priority: p.Priority, ID: id}); err != nil {
			return err
		}
		if u.Position == nil {
			return nil
		}
		// Full renumbering: the package takes the requested place, the others shift.
		all, err := q.ListDockPackages(ctx)
		if err != nil {
			return err
		}
		order := make([]int64, 0, len(all))
		for _, o := range all {
			if o.ID != id {
				order = append(order, o.ID)
			}
		}
		pos := min(max(*u.Position, 0), len(order))
		order = append(order[:pos], append([]int64{id}, order[pos:]...)...)
		for i, pid := range order {
			if err := q.SetPackagePosition(ctx, db.SetPackagePositionParams{Position: int64(i + 1), ID: pid}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return PackageView{}, err
	}
	v, err := m.packageWithFiles(ctx, id)
	if err != nil {
		return PackageView{}, err
	}
	m.bus.Publish(EventPackageUpdated, v)
	if u.Position != nil {
		// The positions of the other packages changed: the UI reloads the queue.
		m.bus.Publish(EventReordered, struct{}{})
	}
	m.Wake()
	return v, nil
}

// UpdateSettings changes the queue settings and applies them at once.
// Closing the dock sends files in transit back to the queue (their progress is kept).
func (m *Manager) UpdateSettings(ctx context.Context, s Settings) (Settings, error) {
	if s.Schedule == nil {
		s.Schedule = []Window{}
	}
	if err := s.Validate(); err != nil {
		return Settings{}, err
	}
	if err := saveSettings(ctx, m.st.Queries, s, m.now().Unix()); err != nil {
		return Settings{}, err
	}
	m.mu.Lock()
	m.settings = s
	m.effective.SpeedLimit = -1 // forces the gauge to be applied again
	m.mu.Unlock()
	m.applySchedule()
	m.Wake()
	return s, nil
}

// Settings returns the current settings.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings
}

func (m *Manager) getFile(ctx context.Context, id int64) (db.File, error) {
	f, err := m.st.GetFile(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return db.File{}, ErrNotFound
	}
	return f, err
}

func (m *Manager) eachFile(ctx context.Context, pkgID int64, fn func(db.File) error) error {
	if _, err := m.st.GetPackage(ctx, pkgID); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	files, err := m.st.ListPackageFiles(ctx, pkgID)
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := fn(f); err != nil {
			return err
		}
	}
	return nil
}

// cancelJob stops a file's transfer if it is running; returns false otherwise.
func (m *Manager) cancelJob(id int64, cause error) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if ok {
		j.cancel(cause)
	}
	return ok
}

// stopJob stops a file's transfer and waits for its worker to end.
func (m *Manager) stopJob(id int64, cause error) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return
	}
	j.cancel(cause)
	<-j.done
}
