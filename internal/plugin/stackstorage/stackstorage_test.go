package stackstorage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		"https://bartcox.stackstorage.com/s/GmO0bKJb4JV5Qvd":             {true, true},
		"https://bartcox.stackstorage.com/s/GmO0bKJb4JV5Qvd#folder=18":   {true, true},
		"https://bartcox.stackstorage.com/s/GmO0bKJb4JV5Qvd#file=173868": {true, false},
		"https://www.stackstorage.com/nl":                                {false, false},
		"https://bartcox.stackstorage.com.example.com/s/GmO0bKJb4JV5Qvd": {false, false},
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
	const api = "/api/v2/share/"
	opens := func(id, password string) {
		s.Handle("POST "+api+id, func(w http.ResponseWriter, r *http.Request) {
			var in struct{ Password string }
			if _ = json.NewDecoder(r.Body).Decode(&in); in.Password != password {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("X-Sharetoken", "tok")
			w.WriteHeader(http.StatusCreated)
		})
	}
	get := func(route, body string) {
		s.Handle("GET "+api+route, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Sharetoken") != "tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(body))
		})
	}
	opens("dirdirdir", "")
	opens("oneoneone", "pw")
	get("dirdirdir", `{"id":1,"name":"models","dir":true}`)
	get("dirdirdir/nodes?limit=100&offset=0&parentID=1", `{"nodes":[{"id":2,"name":"sub","dir":true,"size":9}],"total":2}`)
	get("dirdirdir/nodes?limit=100&offset=1&parentID=1", `{"nodes":[{"id":3,"name":"a b.bin","size":5}],"total":2}`)
	get("dirdirdir/nodes/2", `{"id":2,"name":"sub","dir":true}`)
	get("dirdirdir/nodes?limit=100&offset=0&parentID=2", `{"nodes":[],"total":0}`)
	get("dirdirdir/nodes/3", `{"id":3,"name":"a b.bin","size":5}`)
	get("oneoneone", `{"id":7,"name":"one.pdf","size":6}`)
	ctx := context.Background()

	l, err := h.List(ctx, "https://x.stackstorage.com/s/dirdirdir", "", nil)
	if err != nil || l.Name != "models" || len(l.Files) != 2 || !l.Files[0].Folder {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if sub, err := h.List(ctx, l.Files[0].URL, "", nil); err != nil || sub.Name != "sub" || len(sub.Files) != 0 {
		t.Errorf("subfolder = %+v, %v", sub, err)
	}
	d, err := h.Resolve(ctx, l.Files[1].URL, "", nil)
	if err != nil || d.URL != s.URL+api+"dirdirdir/files/3/download/a%20b.bin" || d.Header.Get("X-Sharetoken") != "tok" || d.Size != 5 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	const locked = "https://x.stackstorage.com/s/oneoneone"
	if _, err := h.List(ctx, locked, "", nil); plugin.KindOf(err) != plugin.ErrPassword {
		t.Errorf("no password: %v", err)
	}
	if l, err := h.List(ctx, locked, "pw", nil); err != nil || l.Name != "one" || len(l.Files) != 1 || l.Files[0].Name != "one.pdf" {
		t.Errorf("password = %+v, %v", l, err)
	}
	if info, err := h.Check(ctx, "https://x.stackstorage.com/s/gonegonegone#file=3"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}
