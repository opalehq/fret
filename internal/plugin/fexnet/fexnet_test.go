package fexnet

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		"https://fex.net/s/5a8oskn":            {true, true},
		"https://fex.net/ru/s/5a8oskn#60410":   {true, true},
		"https://fex.net/s/5a8oskn#file=60416": {true, false},
		"https://fex.net/en/pricing":           {false, false},
		"https://example.com/s/5a8oskn":        {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestShare(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	s.Reply("GET /v1/anonymous/upload-token", plugintest.Reply{Body: `{"token":"anon"}`})
	s.Handle("POST /v2/file/share/locked/auth", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"token":"open"}`))
	})
	api := func(route, token, body string) {
		s.Handle("GET /v2/file/share/"+route, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte(body))
		})
	}
	const file = `{"id":7,"name":"a.mkv","size":5,"is_dir":false,"download_url":"https://fs1.example/7"}`
	api("abc", "anon", `{"file":{"id":0,"name":"Share","is_dir":true}}`)
	api("children/abc?page=1&per_page=50", "anon", `{"children":[{"id":3,"name":"sub","is_dir":true}],"pagination":{"pages":2}}`)
	api("children/abc?page=2&per_page=50", "anon", `{"children":[`+file+`],"pagination":{"pages":2}}`)
	api("abc/3", "anon", `{"file":{"id":3,"name":"sub","is_dir":true}}`)
	api("children/abc/3", "anon", `{"children":[],"pagination":{"pages":0}}`)
	api("abc/7", "anon", `{"file":`+file+`}`)
	api("locked/7", "open", `{"file":`+file+`}`)
	s.Reply("GET /v2/file/share/dead", plugintest.Reply{Status: http.StatusBadRequest, Body: `{"code":2414}`})
	s.Reply("GET /v2/file/share/dead/7", plugintest.Reply{Status: http.StatusBadRequest, Body: `{"code":2414}`})
	ctx := context.Background()

	l, err := h.List(ctx, "https://fex.net/s/abc", "", nil)
	if err != nil || l.Name != "Share" || len(l.Files) != 2 || !l.Files[0].Folder {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if sub, err := h.List(ctx, l.Files[0].URL, "", nil); err != nil || sub.Name != "sub" {
		t.Errorf("subfolder = %+v, %v", sub, err)
	}
	d, err := h.Resolve(ctx, l.Files[1].URL, "", nil)
	if err != nil || d.URL != "https://fs1.example/7" || d.Header.Get("Authorization") != "Bearer anon" || !d.NoRanges || d.Filename != "a.mkv" || d.Size != 5 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	const locked = "https://fex.net/s/locked#file=7"
	if _, err := h.Resolve(ctx, locked, "", nil); plugin.KindOf(err) != plugin.ErrPassword {
		t.Errorf("no password: %v", err)
	}
	if d, err := h.Resolve(ctx, locked, "pw", nil); err != nil || d.Header.Get("Authorization") != "Bearer open" {
		t.Errorf("password = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, "https://fex.net/s/dead#file=7"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}
