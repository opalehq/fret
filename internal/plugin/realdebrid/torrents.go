package realdebrid

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

var _ plugin.Torrents = (*Debrid)(nil)

// errActive: Real-Debrid already works on this torrent.
var errActive = errors.New("torrent already active")

// tooMany is the wait before trying again when Real-Debrid already works on as many torrents as it allows.
const tooMany = 10 * time.Minute

// Domain is the one of the links Real-Debrid gives for the files of a torrent.
func (d *Debrid) Domain() string { return "real-debrid.com" }

type torrent struct {
	ID       string  `json:"id"`
	Filename string  `json:"filename"`
	Hash     string  `json:"hash"`
	Bytes    int64   `json:"bytes"`
	Original int64   `json:"original_bytes"`
	Progress float64 `json:"progress"`
	Status   string  `json:"status"`
	Speed    int64   `json:"speed"`
	Files    []struct {
		ID       int64  `json:"id"`
		Path     string `json:"path"`
		Bytes    int64  `json:"bytes"`
		Selected int    `json:"selected"`
	} `json:"files"`
	Links []string `json:"links"`
}

// AddTorrent hands a torrent over. Real-Debrid makes a new one each time: a torrent still without its choice
// of files is one whose id never reached Fret, so it is used again.
func (d *Debrid) AddTorrent(ctx context.Context, src plugin.TorrentSource, acc plugin.Account) (string, error) {
	id, err := d.find(ctx, src.Hash, acc, func(t torrent) bool {
		return t.Status == "magnet_conversion" || t.Status == "waiting_files_selection"
	})
	if err != nil || id != "" {
		return id, err
	}
	var out struct {
		ID string `json:"id"`
	}
	if src.Magnet != "" {
		err = d.call(ctx, "POST", "/torrents/addMagnet", url.Values{"magnet": {src.Magnet}}, acc.APIKey, &out)
	} else {
		err = d.request(ctx, plugin.Request{
			Method: "PUT", URL: d.Base + "/torrents/addTorrent", Body: src.Data, ContentType: "application/x-bittorrent", Bearer: acc.APIKey,
		}, &out)
	}
	if errors.Is(err, errActive) {
		if id, ferr := d.find(ctx, src.Hash, acc, func(torrent) bool { return true }); ferr != nil || id != "" {
			return id, ferr
		}
	}
	if err == nil && out.ID == "" {
		err = plugin.Errorf(plugin.ErrTemporary, "Real-Debrid did not return the torrent")
	}
	return out.ID, err
}

// find returns the id of the latest torrent with this hash that fits, "" if there is none.
func (d *Debrid) find(ctx context.Context, hash string, acc plugin.Account, fits func(torrent) bool) (string, error) {
	if hash == "" {
		return "", nil
	}
	var list []torrent
	if err := d.call(ctx, "GET", "/torrents?limit=100", nil, acc.APIKey, &list); err != nil {
		return "", err
	}
	for _, t := range list {
		if strings.EqualFold(t.Hash, hash) && fits(t) {
			return t.ID, nil
		}
	}
	return "", nil
}

// Torrent reads a torrent, with the links to its files once it is ready.
func (d *Debrid) Torrent(ctx context.Context, id string, acc plugin.Account) (plugin.Torrent, error) {
	var r torrent
	if err := d.call(ctx, "GET", "/torrents/info/"+url.PathEscape(id), nil, acc.APIKey, &r); err != nil {
		return plugin.Torrent{}, err
	}
	t := plugin.Torrent{Name: r.Filename, Size: r.Bytes, Speed: r.Speed}
	if t.Size <= 0 {
		t.Size = r.Original
	}
	if t.Size <= 0 {
		t.Size = -1
	} else {
		t.Received = int64(float64(t.Size) * min(max(r.Progress, 0), 100) / 100)
	}
	// Real-Debrid leaves the folder of the torrent out of the paths.
	root := ""
	if len(r.Files) > 1 && r.Filename != "" {
		root = strings.ReplaceAll(r.Filename, "/", "_") + "/"
	}
	var selected []plugin.TorrentFile
	for _, f := range r.Files {
		file := plugin.TorrentFile{Ref: strconv.FormatInt(f.ID, 10), Path: root + strings.TrimPrefix(f.Path, "/"), Size: f.Bytes}
		t.Files = append(t.Files, file)
		if f.Selected == 1 {
			selected = append(selected, file)
		}
	}
	switch r.Status {
	case "magnet_conversion":
		t.State = plugin.TorrentMetadata
	case "waiting_files_selection":
		t.State, t.Received = plugin.TorrentChoosing, 0
	case "queued":
		t.State = plugin.TorrentWaiting
	case "downloading":
		t.State = plugin.TorrentWorking
	case "compressing", "uploading":
		t.State = plugin.TorrentProcessing
	case "downloaded":
		t.State = plugin.TorrentReady
		// One link per chosen file, in their order. Otherwise several files share an archive, and the name
		// comes with the unlocked link.
		if len(r.Links) != len(selected) {
			selected = make([]plugin.TorrentFile, len(r.Links))
			for i := range selected {
				selected[i].Size = -1
			}
		}
		for i, l := range r.Links {
			selected[i].URL = l
		}
		t.Files = selected
	case "magnet_error", "error", "virus", "dead":
		t.State, t.Error = plugin.TorrentFailed, "Real-Debrid: "+strings.ReplaceAll(r.Status, "_", " ")
	default:
		return plugin.Torrent{}, plugin.Errorf(plugin.ErrTemporary, "unexpected answer from Real-Debrid")
	}
	return t, nil
}

// SelectFiles chooses the files of a torrent, which starts it.
func (d *Debrid) SelectFiles(ctx context.Context, id string, refs []string, acc plugin.Account) error {
	files := "all"
	if len(refs) > 0 {
		files = strings.Join(refs, ",")
	}
	return d.call(ctx, "POST", "/torrents/selectFiles/"+url.PathEscape(id), url.Values{"files": {files}}, acc.APIKey, nil)
}

// RemoveTorrent deletes a torrent.
func (d *Debrid) RemoveTorrent(ctx context.Context, id string, acc plugin.Account) error {
	return d.call(ctx, "DELETE", "/torrents/delete/"+url.PathEscape(id), nil, acc.APIKey, nil)
}
