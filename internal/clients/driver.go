// Package clients drives the torrent and usenet clients the user already runs: connection, live view
// of what they hold, hand-over of downloads. Fret never becomes a client itself.
package clients

import (
	"context"
	"errors"
	"time"
)

// Kind is what a client downloads.
type Kind string

const (
	KindTorrent Kind = "torrent"
	KindUsenet  Kind = "usenet"
)

// Errors a client answers with, wrapped with their details.
var (
	// ErrUnreachable: no usable answer (off, network, timeout, 5xx). Worth trying again.
	ErrUnreachable = errors.New("client unreachable")
	// ErrAuth: the client refuses the credentials.
	ErrAuth = errors.New("credentials refused by the client")
	// ErrUnsupported: the client is too old, or is not the expected program.
	ErrUnsupported = errors.New("client not supported")
	// ErrRejected: the client refuses this download. Trying again changes nothing.
	ErrRejected = errors.New("download refused by the client")
	// ErrNoDownload: the client does not have this download.
	ErrNoDownload = errors.New("download unknown to the client")
)

// Driver speaks to one kind of client program.
type Driver interface {
	Name() string  // stable identifier, e.g. "qbittorrent"
	Title() string // display name
	Kind() Kind
	Open(c Conn) Client
}

// Conn is how to reach a client. What Login and Secret mean is up to the driver.
type Conn struct {
	URL    string // without a trailing slash
	Login  string
	Secret string
}

// Client is an open connection to a client. Its methods may be called at the same time, and wrap the
// errors above.
type Client interface {
	// Version checks the address and the credentials, and returns the version of the client.
	Version(ctx context.Context) (string, error)
	// List returns everything the client holds, whoever added it.
	List(ctx context.Context) ([]Download, error)
	// Add hands a download over and returns its id. It must be safe to repeat: when the client
	// already holds this item, Add returns its id and adds nothing. Fret repeats it after a crash
	// or an answer lost on the way.
	Add(ctx context.Context, it Item) (string, error)
	// Content lists the files of a download whose metadata is known.
	Content(ctx context.Context, id string) (Content, error)
	Pause(ctx context.Context, id string) error
	// Resume returns the id of the download, which changes in a client that starts a failed one over.
	Resume(ctx context.Context, id string) (string, error)
	// Remove takes a download out of the client, and deletes its files only if asked.
	Remove(ctx context.Context, id string, deleteFiles bool) error
}

// Content is what a download is made of.
type Content struct {
	Dir   string // folder the paths start from
	Files []File

	// Whole: the client does not list the files and is done with them. Dir is their folder, or the only file.
	Whole bool
	Name  string // of the folder the client made for a whole download
	Own   bool   // the folder of a whole download holds nothing else
}

// File is a file of a download.
type File struct {
	Index    int          `json:"index"` // its place in the download
	Path     string       `json:"path"`  // with slashes, from the folder of the content
	Size     int64        `json:"size"`
	Progress float64      `json:"progress"` // from 0 to 1
	Priority FilePriority `json:"priority"`
	Wanted   bool         `json:"-"`
}

// Item is a download to hand over: a link, or the content of a .torrent or .nzb.
type Item struct {
	Key      string // unique to this parcel, the same every time Fret hands it over
	Name     string
	Link     string
	FileName string
	File     []byte
	Password string // of the archives
	Hold     bool   // stop once its files are known, before downloading any
}

// State is what a download is doing in its client.
type State string

const (
	StateMetadata    State = "metadata" // a magnet looking for its list of files
	StateQueued      State = "queued"   // waits for its turn in the client
	StateDownloading State = "downloading"
	StateProcessing  State = "processing" // check, repair, unpacking, move
	StatePaused      State = "paused"
	StateSeeding     State = "seeding"
	StateDone        State = "done"
	StateError       State = "error"
)

// Download is a download as its client reports it.
type Download struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	State    State     `json:"state"`
	Error    string    `json:"error"`
	Size     int64     `json:"size"` // -1 when unknown
	Received int64     `json:"received"`
	Uploaded int64     `json:"uploaded"`
	Speed    int64     `json:"speed"`   // bytes/s, incoming
	UpSpeed  int64     `json:"upSpeed"` // bytes/s, outgoing
	Ratio    float64   `json:"ratio"`
	Complete bool      `json:"complete"` // everything wanted is on the client's disk, at its final place
	Path     string    `json:"path"`     // of its content, as the client sees it
	AddedAt  time.Time `json:"addedAt"`
	Link     string    `json:"link"` // to hand it over again, "" when the client does not say
}
