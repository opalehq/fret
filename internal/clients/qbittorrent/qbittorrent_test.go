package qbittorrent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/opalehq/fret/internal/clients"
)

const (
	hash     = "0123456789abcdef0123456789abcdef01234567"
	magnet   = "magnet:?xt=urn:btih:" + hash
	v2hash   = "ffff456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	password = "right"
	apiKey   = "qbt_key"
)

// fake answers as qBittorrent does. old gives the answers of 5.0, from before Web API 2.14.
type fake struct {
	*httptest.Server
	old bool

	mu       sync.Mutex
	version  string
	session  int // the cookie accepted now
	logins   int
	rid      int
	torrents map[string]map[string]any
	pending  map[string]any // next answer of sync/maindata
	added    int
	last     map[string]string // form of the last action
	reject   bool
	files    []map[string]any
	trackers []map[string]any
	peers    map[string]any
	form     url.Values // of the last change inside a torrent
	host     bool       // refuses the Host header
}

func newFake(t *testing.T, old bool) *fake {
	f := &fake{old: old, version: "2.16.2", session: 1, torrents: map[string]map[string]any{}}
	if old {
		f.version = "2.11.2"
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fake) open(login, secret string) clients.Client {
	return New("test").Open(clients.Conn{URL: f.URL + "/qb", Login: login, Secret: secret})
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/qb/api/v2/")
	if f.host {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if path == "auth/login" {
		f.logins++
		if r.FormValue("username") == "admin" && r.FormValue("password") == password {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: fmt.Sprint(f.session), Path: "/"})
			if f.old {
				_, _ = io.WriteString(w, "Ok.")
			} else {
				w.WriteHeader(http.StatusNoContent)
			}
		} else if f.old {
			_, _ = io.WriteString(w, "Fails.")
		} else {
			w.WriteHeader(http.StatusUnauthorized)
		}
		return
	}
	c, err := r.Cookie("SID")
	if (err != nil || c.Value != fmt.Sprint(f.session)) && r.Header.Get("Authorization") != "Bearer "+apiKey {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	switch path {
	case "app/webapiVersion":
		_, _ = io.WriteString(w, f.version)
	case "app/version":
		_, _ = io.WriteString(w, "v5.x")
	case "torrents/info":
		list := []map[string]any{}
		for h, t := range f.torrents {
			one := map[string]any{"hash": h}
			for k, v := range t {
				one[k] = v
			}
			list = append(list, one)
		}
		_ = json.NewEncoder(w).Encode(list)
	case "torrents/files":
		_ = json.NewEncoder(w).Encode(f.files)
	case "sync/maindata":
		if fmt.Sprint(f.rid) == r.FormValue("rid") && f.rid > 0 {
			f.rid++
			f.pending["rid"] = f.rid
			_ = json.NewEncoder(w).Encode(f.pending)
			return
		}
		f.rid++
		_ = json.NewEncoder(w).Encode(map[string]any{"rid": f.rid, "full_update": true, "torrents": f.torrents})
	case "torrents/add":
		f.last = map[string]string{"stopped": r.FormValue("stopped"), "stopCondition": r.FormValue("stopCondition"), "urls": r.FormValue("urls")}
		if f.reject {
			if !f.old {
				w.WriteHeader(http.StatusConflict)
				return
			}
			_, _ = io.WriteString(w, "Fails.")
			return
		}
		f.added++
		f.torrents[hash] = map[string]any{"infohash_v1": hash, "state": "metaDL", "name": hash}
	case "torrents/stop", "torrents/start", "torrents/delete":
		f.last = map[string]string{"action": path, "hashes": r.FormValue("hashes"), "deleteFiles": r.FormValue("deleteFiles")}
	case "torrents/trackers":
		_ = json.NewEncoder(w).Encode(f.trackers)
	case "sync/torrentPeers":
		_ = json.NewEncoder(w).Encode(map[string]any{"rid": 1, "full_update": r.FormValue("rid") == "0", "peers": f.peers})
	case "torrents/filePrio", "torrents/addTrackers", "torrents/editTracker", "torrents/removeTrackers", "torrents/reannounce", "torrents/addPeers", "transfer/banPeers":
		_ = r.ParseForm()
		f.form = r.PostForm
		if f.reject {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, "New tracker URL already exists")
			return
		}
		if path == "torrents/addPeers" {
			_, _ = io.WriteString(w, `{"`+hash+`":{"added":1,"failed":1}}`)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func both(t *testing.T, fn func(*testing.T, *fake)) {
	t.Run("5.0", func(t *testing.T) { fn(t, newFake(t, true)) })
	t.Run("latest", func(t *testing.T) { fn(t, newFake(t, false)) })
}

func TestSignIn(t *testing.T) {
	ctx := context.Background()
	both(t, func(t *testing.T, f *fake) {
		c := f.open("admin", password)
		if v, err := c.Version(ctx); err != nil || v != "5.x" {
			t.Fatalf("%q, %v", v, err)
		}
		// The session ends: signed in again, once.
		f.mu.Lock()
		f.session++
		f.mu.Unlock()
		if _, err := c.List(ctx); err != nil {
			t.Fatal(err)
		}
		if f.logins != 2 {
			t.Fatalf("%d sign-ins, want 2", f.logins)
		}
		if _, err := f.open("admin", "wrong").Version(ctx); !errors.Is(err, clients.ErrAuth) {
			t.Fatalf("wrong password: %v", err)
		}
		if f.logins != 3 {
			t.Fatal("a refused password was tried again")
		}
		if _, err := f.open("", apiKey).Version(ctx); err != nil {
			t.Fatalf("API key: %v", err)
		}
		if _, err := f.open("", "bad key").Version(ctx); !errors.Is(err, clients.ErrAuth) {
			t.Fatalf("wrong API key: %v", err)
		}
	})
}

func TestHostHeaderRefused(t *testing.T) {
	f := newFake(t, true)
	f.host = true
	_, err := f.open("admin", password).Version(context.Background())
	if !errors.Is(err, clients.ErrAuth) || !strings.Contains(err.Error(), "Host header") || f.logins != 0 {
		t.Fatalf("%v", err)
	}
}

func TestUnsupported(t *testing.T) {
	ctx := context.Background()
	f := newFake(t, true)
	for _, v := range []string{"2.9.3", "<html>", ""} {
		f.version = v
		if _, err := f.open("admin", password).Version(ctx); !errors.Is(err, clients.ErrUnsupported) {
			t.Errorf("%q: %v", v, err)
		}
	}
	elsewhere := httptest.NewServer(http.RedirectHandler(f.URL, http.StatusFound))
	defer elsewhere.Close()
	if _, err := New("test").Open(clients.Conn{URL: elsewhere.URL}).Version(ctx); !errors.Is(err, clients.ErrUnsupported) {
		t.Errorf("redirect: %v", err)
	}
	elsewhere.Close()
	if _, err := New("test").Open(clients.Conn{URL: elsewhere.URL}).Version(ctx); !errors.Is(err, clients.ErrUnreachable) {
		t.Errorf("server off: %v", err)
	}
}

func TestListFollowsTheChanges(t *testing.T) {
	ctx := context.Background()
	f := newFake(t, false)
	f.torrents[hash] = map[string]any{
		"infohash_v1": hash, "name": "debian", "state": "downloading", "size": 100, "completed": 10, "content_path": "/downloads/debian",
	}
	c := f.open("admin", password)
	one := func() clients.Download {
		t.Helper()
		l, err := c.List(ctx)
		if err != nil || len(l) != 1 {
			t.Fatalf("%+v, %v", l, err)
		}
		return l[0]
	}
	if d := one(); d.ID != hash || d.Received != 10 || d.State != clients.StateDownloading || d.Complete {
		t.Fatalf("%+v", d)
	}
	f.pending = map[string]any{"torrents": map[string]any{hash: map[string]any{"state": "stalledUP", "completed": 100}}}
	if d := one(); d.Received != 100 || !d.Complete || d.Name != "debian" || d.Path != "/downloads/debian" {
		t.Fatalf("the fields that did not change are lost: %+v", d)
	}
	f.pending = map[string]any{"torrents_removed": []string{hash}}
	if l, err := c.List(ctx); err != nil || len(l) != 0 {
		t.Fatalf("%+v, %v", l, err)
	}
}

func TestHybridTorrentKeepsItsID(t *testing.T) {
	ctx := context.Background()
	f := newFake(t, false)
	f.torrents[v2hash[:40]] = map[string]any{"infohash_v1": hash, "infohash_v2": v2hash, "state": "stoppedUP"}
	c := f.open("admin", password)
	for _, link := range []string{magnet, "magnet:?xt=urn:btmh:1220" + v2hash} {
		if id, err := c.Add(ctx, clients.Item{Link: link}); err != nil || id != hash || f.added != 0 {
			t.Fatalf("%s: %s, %v, %d added", link, id, err, f.added)
		}
	}
	if err := c.Pause(ctx, hash); err != nil || f.last["hashes"] != v2hash[:40] {
		t.Fatalf("%v, %v", f.last, err)
	}
}

func TestAddThenAct(t *testing.T) {
	ctx := context.Background()
	both(t, func(t *testing.T, f *fake) {
		c := f.open("admin", password)
		for range 2 { // safe to repeat
			if id, err := c.Add(ctx, clients.Item{Link: magnet}); err != nil || id != hash {
				t.Fatalf("%q, %v", id, err)
			}
		}
		if f.added != 1 || f.last["stopped"] != "false" || f.last["urls"] != magnet {
			t.Fatalf("%d added, %v", f.added, f.last)
		}
		l, err := c.List(ctx)
		if err != nil || l[0].Name != "" || l[0].Size != -1 || l[0].State != clients.StateMetadata {
			t.Fatalf("%+v, %v", l, err)
		}
		if _, err := c.Resume(ctx, hash); err != nil || f.last["action"] != "torrents/start" {
			t.Fatalf("%v, %v", f.last, err)
		}
		if err := c.Remove(ctx, hash, true); err != nil || f.last["deleteFiles"] != "true" {
			t.Fatalf("%v, %v", f.last, err)
		}
		if err := c.Remove(ctx, v2hash[:40], false); !errors.Is(err, clients.ErrNoDownload) {
			t.Fatalf("unknown torrent: %v", err)
		}
	})
}

func TestAddRefused(t *testing.T) {
	ctx := context.Background()
	both(t, func(t *testing.T, f *fake) {
		f.reject = true
		c := f.open("admin", password)
		for _, it := range []clients.Item{{Link: magnet}, {Link: "https://example.org/a.torrent"}, {File: []byte("<html>")}} {
			if _, err := c.Add(ctx, it); !errors.Is(err, clients.ErrRejected) {
				t.Errorf("%+v: %v", it, err)
			}
		}
	})
}

func TestContentFolder(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		path string
		dir  string
		in   []string
	}{
		{"/dl/a.mkv", "/dl/", []string{"a.mkv"}},
		{"/dl/show/a.mkv", "/dl/", []string{"show/a.mkv"}},
		{"/dl/show", "/dl/", []string{"show/a.mkv", "show/sub/a.srt"}},
		{"/dl", "/dl", []string{"a.mkv", "b.mkv"}}, // the folder of every download
		{`D:\dl\show`, `D:\dl\`, []string{"show/a.mkv", "show/b.mkv"}},
		{`D:\dl\show\a.mkv`, `D:\dl\`, []string{"show/a.mkv"}},
	} {
		f := newFake(t, false)
		f.torrents[hash] = map[string]any{"infohash_v1": hash, "content_path": tc.path}
		for i, n := range tc.in {
			f.files = append(f.files, map[string]any{"name": n, "size": 5, "priority": i, "progress": 1})
		}
		c, err := f.open("admin", password).Content(ctx, hash)
		if err != nil || c.Dir != tc.dir || len(c.Files) != len(tc.in) || c.Files[0].Wanted {
			t.Errorf("%s: %+v, %v", tc.path, c, err)
		}
	}
}
