package alldebrid

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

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
	acc := plugin.Account{APIKey: "key"}
	srv.Reply("POST /v4/magnet/upload", plugintest.Reply{Body: `{"status":"success","data":{"magnets":[{"magnet":"magnet:?x","hash":"h","name":"noname","size":0,"ready":false,"id":123456}]}}`})
	id, err := d.AddTorrent(context.Background(), plugin.TorrentSource{Magnet: "magnet:?x"}, acc)
	if err != nil || id != "123456" {
		t.Fatalf("magnet: %q, %v", id, err)
	}
	if got := srv.Last("/v4/magnet/upload"); got.PostForm.Get("magnets[]") != "magnet:?x" || got.Header.Get("Authorization") != "Bearer key" {
		t.Errorf("request: %v", got.PostForm)
	}

	srv.Handle("POST /v4/magnet/upload/file", func(w http.ResponseWriter, r *http.Request) {
		f, h, err := r.FormFile("files[]")
		if err != nil {
			t.Error(err)
			return
		}
		if b, _ := io.ReadAll(f); string(b) != "content" || h.Filename != "a.torrent" {
			t.Errorf("file %q: %q", h.Filename, b)
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"files":[{"file":"a.torrent","id":7}]}}`))
	})
	if id, err = d.AddTorrent(context.Background(), plugin.TorrentSource{Name: "a.torrent", Data: []byte("content")}, acc); err != nil || id != "7" {
		t.Fatalf(".torrent: %q, %v", id, err)
	}

	srv.Reply("POST /v4/magnet/upload", plugintest.Reply{Body: `{"status":"success","data":{"magnets":[{"magnet":"m","error":{"code":"MAGNET_TOO_MANY_ACTIVE","message":"Already have maximum allowed active magnets (30)."}}]}}`})
	if _, err = d.AddTorrent(context.Background(), plugin.TorrentSource{Magnet: "m"}, acc); plugin.KindOf(err) != plugin.ErrWait || plugin.WaitOf(err) < time.Minute {
		t.Errorf("too many: %v", err)
	}
}

func TestTorrent(t *testing.T) {
	d, srv := service(t)
	status := func(body string) {
		srv.Reply("POST /v4.1/magnet/status", plugintest.Reply{Body: `{"status":"success","data":{"magnets":` + body + `}}`})
	}
	read := func() plugin.Torrent {
		t.Helper()
		got, err := d.Torrent(context.Background(), "5", plugin.Account{})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	status(`[{"id":5,"filename":"Pack","size":300,"status":"Downloading","statusCode":1,"downloaded":100,"downloadSpeed":10}]`)
	if got := read(); got.State != plugin.TorrentWorking || got.Name != "Pack" || got.Size != 300 || got.Received != 100 || got.Speed != 10 {
		t.Errorf("downloading: %+v", got)
	}
	status(`{"id":5,"filename":"noname","status":"No peer","statusCode":15}`)
	if got := read(); got.State != plugin.TorrentFailed || got.Error != "AllDebrid: No peer" || got.Name != "" {
		t.Errorf("failed: %+v", got)
	}
	status(`[{"id":5,"filename":"Pack","size":300,"status":"Ready","statusCode":4}]`)
	srv.Reply("POST /v4/magnet/files", plugintest.Reply{Body: `{"status":"success","data":{"magnets":[{"id":"5","files":[
		{"n":"Pack","e":[{"n":"a.mkv","s":200,"l":"https://alldebrid.com/f/a"},{"n":"Subs","e":[{"n":"a.srt","s":100,"l":"https://alldebrid.com/f/b"}]}]}]}]}}`})
	got := read()
	if got.State != plugin.TorrentReady || len(got.Files) != 2 || got.Files[1] != (plugin.TorrentFile{Ref: "1", Path: "Pack/Subs/a.srt", Size: 100, URL: "https://alldebrid.com/f/b"}) {
		t.Errorf("ready: %+v", got)
	}
	status(`[]`)
	if _, err := d.Torrent(context.Background(), "5", plugin.Account{}); plugin.KindOf(err) != plugin.ErrOffline {
		t.Errorf("gone: %v", err)
	}
}
