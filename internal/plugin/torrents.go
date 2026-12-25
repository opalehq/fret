package plugin

import (
	"context"
	"path"
	"strings"
)

// Torrents is a forwarder that also downloads torrents itself: once one is there, its files are links the
// forwarder unlocks like any other.
type Torrents interface {
	Debrid
	// Domain is the one of the links to the files, which only this forwarder unlocks.
	Domain() string
	// AddTorrent hands a torrent over and returns its id. Safe to repeat after an answer lost on the way.
	AddTorrent(ctx context.Context, src TorrentSource, acc Account) (string, error)
	// Torrent reads the state of a torrent; ErrOffline when the forwarder does not have it.
	Torrent(ctx context.Context, id string, acc Account) (Torrent, error)
	// SelectFiles starts a torrent in TorrentChoosing with these files, all of them when refs is empty.
	SelectFiles(ctx context.Context, id string, refs []string, acc Account) error
	RemoveTorrent(ctx context.Context, id string, acc Account) error
}

// TorrentSource is a magnet, or the content of a .torrent.
type TorrentSource struct {
	Magnet string
	Name   string // of the .torrent
	Data   []byte
	Hash   string // SHA-1 infohash, hexadecimal, "" when there is none
}

// TorrentState is what a torrent is doing at its forwarder.
type TorrentState string

const (
	TorrentMetadata   TorrentState = "metadata"   // looking for its list of files
	TorrentChoosing   TorrentState = "choosing"   // waits for SelectFiles
	TorrentWaiting    TorrentState = "waiting"    // for its turn
	TorrentWorking    TorrentState = "working"    // downloading
	TorrentProcessing TorrentState = "processing" // downloaded, being prepared
	TorrentReady      TorrentState = "ready"
	TorrentFailed     TorrentState = "failed"
)

// Torrent is a torrent as its forwarder reports it.
type Torrent struct {
	State    TorrentState
	Error    string // when failed
	Name     string // "" if unknown
	Size     int64  // -1 if unknown
	Received int64
	Speed    int64
	Files    []TorrentFile // known when choosing, with their links when ready
}

// TorrentFile is a file of a torrent.
type TorrentFile struct {
	Ref  string // for SelectFiles
	Path string // with slashes, "" when the forwarder does not say which file its link is
	Size int64  // -1 if unknown
	URL  string // once ready
}

// TorrentListing turns the files of a ready torrent into the content of a folder. Several files go into a
// folder, theirs when they share one, otherwise one named after the torrent.
func TorrentListing(name string, files []TorrentFile) Listing {
	root, nested := "", len(files) > 0
	for i, f := range files {
		first, _, ok := strings.Cut(f.Path, "/")
		if i == 0 {
			root = first
		}
		nested = nested && ok && first == root
	}
	if nested {
		name = root
	}
	l := Listing{Name: name}
	for _, f := range files {
		e := Entry{URL: f.URL, Size: f.Size}
		if f.Path != "" {
			e.Dir, e.Name = path.Split(f.Path)
			e.Dir = strings.Trim(e.Dir, "/")
		}
		if len(files) > 1 && !nested {
			e.Dir = strings.Trim(strings.NewReplacer("/", "_", `\`, "_").Replace(name)+"/"+e.Dir, "/")
		}
		l.Files = append(l.Files, e)
	}
	return l
}
