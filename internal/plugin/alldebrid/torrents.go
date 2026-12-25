package alldebrid

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

var _ plugin.Torrents = (*Debrid)(nil)

// Domain is the one of the links AllDebrid gives for the files of a torrent.
func (d *Debrid) Domain() string { return "alldebrid.com" }

type apiFault struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type added struct {
	ID    int64     `json:"id"`
	Error *apiFault `json:"error"`
}

// AddTorrent hands a torrent over.
func (d *Debrid) AddTorrent(ctx context.Context, src plugin.TorrentSource, acc plugin.Account) (string, error) {
	var out struct {
		Magnets []added `json:"magnets"`
		Files   []added `json:"files"`
	}
	if src.Magnet != "" {
		if err := d.call(ctx, "POST", "/v4/magnet/upload", url.Values{"magnets[]": {src.Magnet}}, acc.APIKey, &out); err != nil {
			return "", err
		}
	} else {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		part, err := w.CreateFormFile("files[]", src.Name)
		if err != nil {
			return "", err
		}
		if _, err := part.Write(src.Data); err != nil {
			return "", err
		}
		if err := w.Close(); err != nil {
			return "", err
		}
		if err := d.request(ctx, plugin.Request{
			Method: "POST", URL: d.Base + "/v4/magnet/upload/file", Body: body.Bytes(), ContentType: w.FormDataContentType(), Bearer: acc.APIKey,
		}, &out); err != nil {
			return "", err
		}
	}
	list := append(out.Magnets, out.Files...)
	if len(list) == 0 {
		return "", plugin.Errorf(plugin.ErrTemporary, "unexpected answer from AllDebrid")
	}
	if e := list[0].Error; e != nil {
		return "", mapError(e.Code, e.Message)
	}
	if list[0].ID == 0 {
		return "", plugin.Errorf(plugin.ErrTemporary, "AllDebrid did not return the torrent")
	}
	return strconv.FormatInt(list[0].ID, 10), nil
}

type magnetStatus struct {
	ID            int64  `json:"id"`
	Filename      string `json:"filename"`
	Size          int64  `json:"size"`
	Status        string `json:"status"`
	StatusCode    int    `json:"statusCode"`
	Downloaded    int64  `json:"downloaded"`
	DownloadSpeed int64  `json:"downloadSpeed"`
}

// Torrent reads a torrent, with the links to its files once it is ready.
func (d *Debrid) Torrent(ctx context.Context, id string, acc plugin.Account) (plugin.Torrent, error) {
	var data struct {
		Magnets json.RawMessage `json:"magnets"`
	}
	if err := d.call(ctx, "POST", "/v4.1/magnet/status", url.Values{"id": {id}}, acc.APIKey, &data); err != nil {
		return plugin.Torrent{}, err
	}
	// A list per the docs, a single object in older answers.
	var list []magnetStatus
	if json.Unmarshal(data.Magnets, &list) != nil {
		var one magnetStatus
		if json.Unmarshal(data.Magnets, &one) != nil {
			return plugin.Torrent{}, plugin.Errorf(plugin.ErrTemporary, "unexpected answer from AllDebrid")
		}
		list = []magnetStatus{one}
	}
	var st *magnetStatus
	for i := range list {
		if strconv.FormatInt(list[i].ID, 10) == id {
			st = &list[i]
		}
	}
	if st == nil {
		return plugin.Torrent{}, plugin.Errorf(plugin.ErrOffline, "AllDebrid does not have this torrent any more")
	}
	t := plugin.Torrent{Name: st.Filename, Size: sizeOr(st.Size), Received: st.Downloaded, Speed: st.DownloadSpeed}
	if t.Name == "noname" {
		t.Name = ""
	}
	switch st.StatusCode {
	case 0:
		t.State = plugin.TorrentWaiting
	case 1:
		t.State = plugin.TorrentWorking
	case 2, 3:
		t.State = plugin.TorrentProcessing
	case 4:
		t.State = plugin.TorrentReady
		var err error
		t.Files, err = d.torrentFiles(ctx, id, acc)
		return t, err
	default:
		t.State, t.Error = plugin.TorrentFailed, "AllDebrid: "+st.Status
	}
	return t, nil
}

// node is a file, or a folder with its entries.
type node struct {
	Name    string `json:"n"`
	Size    int64  `json:"s"`
	Link    string `json:"l"`
	Entries []node `json:"e"`
}

func (d *Debrid) torrentFiles(ctx context.Context, id string, acc plugin.Account) ([]plugin.TorrentFile, error) {
	var data struct {
		Magnets []struct {
			Files []node    `json:"files"`
			Error *apiFault `json:"error"`
		} `json:"magnets"`
	}
	if err := d.call(ctx, "POST", "/v4/magnet/files", url.Values{"id[]": {id}}, acc.APIKey, &data); err != nil {
		return nil, err
	}
	if len(data.Magnets) == 0 {
		return nil, plugin.Errorf(plugin.ErrTemporary, "unexpected answer from AllDebrid")
	}
	if e := data.Magnets[0].Error; e != nil {
		return nil, mapError(e.Code, e.Message)
	}
	return flatten(nil, "", data.Magnets[0].Files, 0), nil
}

// maxDepth bounds nesting of the folders of a torrent.
const maxDepth = 100

func flatten(out []plugin.TorrentFile, dir string, nodes []node, depth int) []plugin.TorrentFile {
	for _, n := range nodes {
		p := dir + strings.ReplaceAll(n.Name, "/", "_")
		switch {
		case n.Link != "":
			out = append(out, plugin.TorrentFile{Ref: strconv.Itoa(len(out)), Path: p, Size: sizeOr(n.Size), URL: n.Link})
		case depth < maxDepth:
			out = flatten(out, p+"/", n.Entries, depth+1)
		}
	}
	return out
}

// SelectFiles has nothing to do: AllDebrid always takes a torrent whole.
func (d *Debrid) SelectFiles(context.Context, string, []string, plugin.Account) error { return nil }

// RemoveTorrent deletes a torrent.
func (d *Debrid) RemoveTorrent(ctx context.Context, id string, acc plugin.Account) error {
	return d.call(ctx, "POST", "/v4/magnet/delete", url.Values{"id": {id}}, acc.APIKey, nil)
}

// tooMany is the wait before trying again when AllDebrid already works on as many torrents as it allows.
const tooMany = 10 * time.Minute
