package queue

import (
	"time"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/store/db"
)

// FileView is a file (parcel) as the API shows it.
type FileView struct {
	ID          int64       `json:"id"`
	Number      string      `json:"number"` // "FR-0042"
	PackageID   int64       `json:"packageId"`
	URL         string      `json:"url"`
	Name        string      `json:"name"`
	Subdir      string      `json:"subdir"` // place in a consignment's folder tree, "" at the shipment root
	Size        int64       `json:"size"`   // -1: unknown
	Received    int64       `json:"received"`
	Speed       int64       `json:"speed"` // bytes/s, in transit only
	Hoster      string      `json:"hoster"`
	Debrid      string      `json:"debrid"`      // forwarder used, "" otherwise
	ClientID    int64       `json:"clientId"`    // client carrying it, 0 for a dock door
	RemoteID    string      `json:"remoteId"`    // its id there, "" until the client has it
	ForwarderID int64       `json:"forwarderId"` // account of the forwarder downloading this torrent, 0 otherwise
	Choosing    bool        `json:"choosing"`    // held by its client until its files are chosen
	Placed      string      `json:"placed"`      // how its files got into the warehouse: link, copy, move, here
	Status      core.Status `json:"status"`
	Error       string      `json:"error"`
	Attempts    int64       `json:"attempts"`
	WaitUntil   *time.Time  `json:"waitUntil"`
	Archives    int64       `json:"archives"`    // archives inside the files of a client
	Unpacked    bool        `json:"unpacked"`    // archive unpacked
	UnpackError string      `json:"unpackError"` // reason the unpacking failed
	CreatedAt   time.Time   `json:"createdAt"`
	UpdatedAt   time.Time   `json:"updatedAt"`
}

// PackageView is a package (shipment) and its files.
type PackageView struct {
	ID        int64         `json:"id"`
	Name      string        `json:"name"`
	Dir       string        `json:"dir"`       // warehouse subfolder, "" = root
	AutoAisle bool          `json:"autoAisle"` // the rules choose the folder when the first parcel leaves
	Priority  core.Priority `json:"priority"`
	Position  int64         `json:"position"`
	Held      bool          `json:"held"`   // collected, awaiting confirmation
	Source    string        `json:"source"` // origin: "" (typed in), "collect"
	CreatedAt time.Time     `json:"createdAt"`
	StoredAt  *time.Time    `json:"storedAt"` // stored in the warehouse, null while on the dock
	Files     []FileView    `json:"files"`
}

// State is the global state of the queue.
type State struct {
	Settings  Settings  `json:"settings"`
	Effective Effective `json:"effective"` // settings in force, dock hours included
	Active    int       `json:"active"`    // busy doors
	Speed     int64     `json:"speed"`     // total speed, bytes/s
}

// Snapshot is the full state of the queue, base of "The dock" screen.
type Snapshot struct {
	State    State         `json:"state"`
	Packages []PackageView `json:"packages"`
}

// SegmentView is a segment of a file. A file gets more of them as it travels.
type SegmentView struct {
	Index    int64 `json:"index"`
	Start    int64 `json:"start"`
	End      int64 `json:"end"`
	Received int64 `json:"received"`
	Active   bool  `json:"active"` // a connection is fetching it now
}

// EventView is a step of the tracking history.
type EventView struct {
	Status  core.Status       `json:"status"`
	Code    string            `json:"code"`    // translation key, "" for older events
	Args    map[string]string `json:"args"`    // message parameters (times in RFC 3339)
	Message string            `json:"message"` // plain English text, fallback if the code is unknown
	At      time.Time         `json:"at"`
}

// FileDetail is a file's detail: package, segments, history.
type FileDetail struct {
	File     FileView      `json:"file"`
	Package  PackageView   `json:"package"`
	Segments []SegmentView `json:"segments"`
	History  []EventView   `json:"history"`
}

// Progress is the progress of a file in transit, published several times a second.
type Progress struct {
	ID       int64 `json:"id"`
	Received int64 `json:"received"`
	Size     int64 `json:"size"`
	Speed    int64 `json:"speed"`
}

// ProgressEvent groups the progress of every file in transit.
type ProgressEvent struct {
	Files []Progress `json:"files"`
	Speed int64      `json:"speed"`
}

func unix(t int64) time.Time { return time.Unix(t, 0).UTC() }

func fileView(f db.File) FileView {
	v := FileView{
		ID: f.ID, Number: core.ParcelNumber(f.ID), PackageID: f.PackageID, URL: f.Url, Name: f.Name, Subdir: f.Subdir,
		Size: f.Size, Received: f.Received, Hoster: f.Hoster, Debrid: f.Debrid,
		ClientID: f.ClientID, RemoteID: f.RemoteID, ForwarderID: f.AccountID, Choosing: f.Choose == chooseWaiting && core.Status(f.Status) == core.StatusPaused, Placed: f.Placed, Status: core.Status(f.Status), Error: f.Error,
		Attempts: f.Attempts, CreatedAt: unix(f.CreatedAt), UpdatedAt: unix(f.UpdatedAt),
		Archives: f.Archives, Unpacked: f.Unpacked == 1, UnpackError: f.UnpackError,
	}
	if f.WaitUntil > 0 && (v.Status == core.StatusRetrying || v.Status == core.StatusWaiting) {
		w := unix(f.WaitUntil)
		v.WaitUntil = &w
	}
	return v
}

func packageView(p db.Package) PackageView {
	v := PackageView{
		ID: p.ID, Name: p.Name, Dir: p.DestDir, AutoAisle: p.AutoAisle == 1 && p.StoredAt == 0, Priority: core.Priority(p.Priority),
		Position: p.Position, Held: p.Held == 1, Source: p.Source, CreatedAt: unix(p.CreatedAt), Files: []FileView{},
	}
	if p.StoredAt > 0 {
		t := unix(p.StoredAt)
		v.StoredAt = &t
	}
	return v
}
