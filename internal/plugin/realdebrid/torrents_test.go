package realdebrid

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func service(t *testing.T) (*Debrid, *plugintest.Server) {
	t.Helper()
	srv := plugintest.New(t)
	d := New(plugin.NewWeb("test"))
	d.Base = srv.URL
	return d, srv
}

func TestAddTorrent(t *testing.T) {
	d, srv := service(t)
	add := func(src plugin.TorrentSource) (string, error) { return d.AddTorrent(context.Background(), src, acc) }
	srv.Reply("GET /torrents", plugintest.Reply{Status: http.StatusNoContent})
	srv.Reply("POST /torrents/addMagnet", plugintest.Reply{Status: http.StatusCreated, Body: `{"id":"NEW","uri":"u"}`})
	if id, err := add(plugin.TorrentSource{Magnet: "magnet:?x", Hash: "ab"}); err != nil || id != "NEW" {
		t.Fatalf("magnet: %q, %v", id, err)
	}
	srv.Handle("PUT /torrents/addTorrent", func(w http.ResponseWriter, r *http.Request) {
		if b, _ := io.ReadAll(r.Body); string(b) != "content" {
			t.Errorf("body %q", b)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"FILE","uri":"u"}`))
	})
	if id, err := add(plugin.TorrentSource{Name: "a.torrent", Data: []byte("content"), Hash: "ab"}); err != nil || id != "FILE" {
		t.Fatalf(".torrent: %q, %v", id, err)
	}

	// An answer lost on the way left a torrent without its choice of files. One already chosen is not Fret's.
	srv.Reply("GET /torrents", plugintest.Reply{Body: `[{"id":"MINE","hash":"AB","status":"downloaded"},{"id":"LOST","hash":"AB","status":"waiting_files_selection"}]`})
	if id, err := add(plugin.TorrentSource{Magnet: "magnet:?x", Hash: "ab"}); err != nil || id != "LOST" {
		t.Fatalf("again: %q, %v", id, err)
	}
	srv.Reply("GET /torrents", plugintest.Reply{Body: `[{"id":"MINE","hash":"AB","status":"downloading"}]`})
	srv.Reply("POST /torrents/addMagnet", plugintest.Reply{Status: http.StatusForbidden, Body: `{"error":"torrent_already_active","error_code":33}`})
	if id, err := add(plugin.TorrentSource{Magnet: "magnet:?x", Hash: "ab"}); err != nil || id != "MINE" {
		t.Fatalf("active: %q, %v", id, err)
	}
	srv.Reply("GET /torrents", plugintest.Reply{Body: `[]`})
	srv.Reply("POST /torrents/addMagnet", plugintest.Reply{Status: http.StatusForbidden, Body: `{"error":"too_many_active_downloads","error_code":21}`})
	if _, err := add(plugin.TorrentSource{Magnet: "magnet:?x", Hash: "ab"}); plugin.KindOf(err) != plugin.ErrWait {
		t.Errorf("too many: %v", err)
	}
}

func TestTorrent(t *testing.T) {
	d, srv := service(t)
	read := func(body string) plugin.Torrent {
		t.Helper()
		srv.Reply("GET /torrents/info/T", plugintest.Reply{Body: body})
		got, err := d.Torrent(context.Background(), "T", acc)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	const files = `"files":[{"id":1,"path":"/a.mkv","bytes":200,"selected":1},{"id":2,"path":"/no.txt","bytes":1,"selected":0},{"id":3,"path":"/s/a.srt","bytes":100,"selected":1}]`
	if got := read(`{"filename":"Pack","bytes":0,"original_bytes":301,"status":"waiting_files_selection",` + files + `}`); got.State != plugin.TorrentChoosing || got.Size != 301 || len(got.Files) != 3 {
		t.Errorf("choosing: %+v", got)
	}
	if got := read(`{"filename":"Pack","bytes":300,"progress":50,"speed":9,"status":"downloading",` + files + `}`); got.State != plugin.TorrentWorking || got.Received != 150 || got.Speed != 9 {
		t.Errorf("downloading: %+v", got)
	}
	got := read(`{"filename":"Pack","bytes":300,"progress":100,"status":"downloaded",` + files + `,"links":["https://real-debrid.com/d/A","https://real-debrid.com/d/B"]}`)
	if got.State != plugin.TorrentReady || len(got.Files) != 2 || got.Files[1] != (plugin.TorrentFile{Ref: "3", Path: "Pack/s/a.srt", Size: 100, URL: "https://real-debrid.com/d/B"}) {
		t.Errorf("ready: %+v", got)
	}
	got = read(`{"filename":"Pack","bytes":300,"status":"downloaded",` + files + `,"links":["https://real-debrid.com/d/RAR"]}`)
	if len(got.Files) != 1 || got.Files[0] != (plugin.TorrentFile{Size: -1, URL: "https://real-debrid.com/d/RAR"}) {
		t.Errorf("one archive: %+v", got.Files)
	}
	if got := read(`{"status":"magnet_error"}`); got.State != plugin.TorrentFailed || got.Error != "Real-Debrid: magnet error" {
		t.Errorf("failed: %+v", got)
	}
	srv.Reply("GET /torrents/info/T", plugintest.Reply{Status: http.StatusNotFound, Body: `{"error":"unknown_ressource","error_code":7}`})
	if _, err := d.Torrent(context.Background(), "T", acc); plugin.KindOf(err) != plugin.ErrOffline {
		t.Errorf("gone: %v", err)
	}
	srv.Reply("POST /torrents/selectFiles/T", plugintest.Reply{Status: http.StatusNoContent})
	if err := d.SelectFiles(context.Background(), "T", []string{"1", "3"}, acc); err != nil || srv.Last("/torrents/selectFiles/T").PostForm.Get("files") != "1,3" {
		t.Errorf("select: %v", err)
	}
}
