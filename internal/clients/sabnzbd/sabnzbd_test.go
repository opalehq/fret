package sabnzbd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/opalehq/fret/internal/clients"
)

type object = map[string]any

// fake answers as SABnzbd does.
type fake struct {
	*httptest.Server
	mu      sync.Mutex
	version string
	deny    string // answer of a 403
	queue   []object
	history []object
	stamp   int
	full    int // times the whole history was sent
	added   int
	lose    bool // the next addfile works but its answer is lost
	reject  bool
	files   []object
	catDir  string
	last    map[string]string
}

func newFake(t *testing.T) *fake {
	f := &fake{version: "5.2.0", stamp: 7}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fake) open(key string) clients.Client {
	return New("test").Open(clients.Conn{URL: f.URL + "/sabnzbd", Secret: key})
}

func only(list []object, id string) []object {
	out := []object{}
	for _, o := range list {
		if id == "" || o["nzo_id"] == id {
			out = append(out, o)
		}
	}
	return out
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	say := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if r.URL.Path != "/sabnzbd/api" || r.URL.RawQuery != "" || r.FormValue("output") != "json" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	mode, name, value := r.FormValue("mode"), r.FormValue("name"), r.FormValue("value")
	if mode == "version" {
		say(object{"version": f.version})
		return
	}
	if f.deny != "" || r.FormValue("apikey") != "key" {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(f.deny + "API Key Incorrect"))
		return
	}
	f.last = map[string]string{}
	for k := range r.Form {
		f.last[k] = r.Form.Get(k)
	}
	switch mode + " " + name {
	case "queue ":
		say(object{"queue": object{"kbpersec": "2.00", "slots": only(f.queue, r.FormValue("nzo_ids"))}})
	case "history ":
		if r.FormValue("last_history_update") == "7" && f.stamp == 7 {
			say(object{"history": false})
			return
		}
		f.full++
		say(object{"history": object{"slots": only(f.history, r.FormValue("nzo_ids")), "last_history_update": f.stamp}})
	case "addfile ":
		if f.reject {
			say(object{"status": false, "nzo_ids": []string{}})
			return
		}
		f.added++
		f.queue = append(f.queue, object{"nzo_id": "nzo1", "filename": r.FormValue("nzbname"), "status": "Downloading", "mb": "1.00", "mbleft": "0.50"})
		if f.lose {
			f.lose = false
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		say(object{"status": true, "nzo_ids": []string{"nzo1"}})
	case "queue rename":
		for _, o := range f.queue {
			if o["nzo_id"] == value {
				o["filename"] = r.FormValue("value2")
			}
		}
		say(object{"status": true})
	case "retry ":
		if len(f.history) == 0 || f.history[0]["path"] == "" {
			say(object{"status": false, "error": "item does not exist"})
			return
		}
		f.history = nil
		f.queue = []object{{"nzo_id": "nzo2", "filename": "fret-fr-0001 Dune", "status": "Queued", "mb": "1", "mbleft": "1"}}
		say(object{"status": true, "nzo_id": "nzo2"})
	case "get_files ":
		say(object{"files": f.files})
	case "get_config ":
		say(object{"config": object{"categories": []object{{"name": "*", "dir": f.catDir}, {"name": "tv", "dir": "tv"}}}})
	default:
		say(object{"status": true})
	}
}

func get[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func TestVersionAndKey(t *testing.T) {
	f, ctx := newFake(t), context.Background()
	if v, err := f.open("key").Version(ctx); err != nil || v != "5.2.0" {
		t.Errorf("%s %v", v, err)
	}
	if _, err := f.open("wrong").Version(ctx); !errors.Is(err, clients.ErrAuth) {
		t.Errorf("wrong key: %v", err)
	}
	f.deny = "Access denied - Hostname verification failed"
	if _, err := f.open("key").Version(ctx); !errors.Is(err, clients.ErrAuth) || !strings.Contains(err.Error(), "host_whitelist") {
		t.Errorf("host name: %v", err)
	}
	f.deny, f.version = "", "3.7.2"
	if _, err := f.open("key").Version(ctx); !errors.Is(err, clients.ErrUnsupported) {
		t.Errorf("old version: %v", err)
	}
	f.Close()
	if _, err := f.open("key").Version(ctx); !errors.Is(err, clients.ErrUnreachable) || strings.Contains(err.Error(), "http") {
		t.Errorf("off: %v", err)
	}
}

func TestList(t *testing.T) {
	f, ctx := newFake(t), context.Background()
	f.queue = []object{
		{"nzo_id": "p", "filename": "Paused", "status": "Paused", "mb": "2.00", "mbleft": "1.00"},
		{"nzo_id": "a", "filename": "fret-fr-0012 First", "status": "Downloading", "mb": "2.00", "mbleft": "1.00", "time_added": 1700000000},
		{"nzo_id": "b", "filename": "Second", "status": "Downloading", "mb": "0.00", "mbleft": "0.00"},
		{"nzo_id": "u", "filename": "Moving on", "status": "Downloading", "mb": "1.00", "mbleft": "0.00"},
	}
	f.history = []object{
		{"nzo_id": "u", "name": "Moving on", "status": "Extracting", "bytes": 5},
		{"nzo_id": "d", "name": "Done", "status": "Completed", "bytes": 5, "storage": "/dl/Done", "completed": 1700000000},
		{"nzo_id": "e", "name": "Bad", "status": "Failed", "fail_message": `Aborted, <a href="x">see</a>`, "storage": "/dl/_FAILED_Bad"},
	}
	c := f.open("key")
	want := map[string]clients.State{
		"p": clients.StatePaused, "a": clients.StateDownloading, "b": clients.StateQueued,
		"u": clients.StateProcessing, "d": clients.StateDone, "e": clients.StateError,
	}
	for range 2 {
		list := get[[]clients.Download](t)(c.List(ctx))
		if len(list) != len(want) {
			t.Fatalf("%d downloads", len(list))
		}
		for _, d := range list {
			if d.State != want[d.ID] || d.Complete != (d.ID == "d") {
				t.Errorf("%+v", d)
			}
			switch d.ID {
			case "a":
				if d.Name != "First" || d.Received != mebi || d.Speed != 2048 || d.AddedAt.IsZero() {
					t.Errorf("%+v", d)
				}
			case "e":
				if d.Error != "Aborted, see" || d.Path != "" {
					t.Errorf("%+v", d)
				}
			}
		}
	}
	if f.full != 2 {
		t.Errorf("a job being unpacked is only seen by reading again: %d readings", f.full)
	}
	f.history = f.history[1:]
	f.queue = nil
	for range 3 {
		get[[]clients.Download](t)(c.List(ctx))
	}
	if f.full != 3 {
		t.Errorf("a history that did not change was read again: %d readings", f.full)
	}
}

func TestAddIsSafeToRepeat(t *testing.T) {
	f, ctx := newFake(t), context.Background()
	c := f.open("key")
	it := clients.Item{Key: "FR-0001", Name: "Dune {{part}} 1/2", File: []byte("<nzb/>"), Password: "secret"}
	f.lose = true
	if _, err := c.Add(ctx, it); !errors.Is(err, clients.ErrUnreachable) {
		t.Fatal(err)
	}
	// Parcel 12 is not parcel 1.
	other := it
	other.Key = "FR-00"
	if id := get[string](t)(c.(*client).find(ctx, marked(other.Key))); id != "" {
		t.Error("another parcel recognised as this one")
	}
	if id := get[string](t)(c.Add(ctx, it)); id != "nzo1" || f.added != 1 {
		t.Errorf("%s, added %d times", id, f.added)
	}
	if f.queue[0]["filename"] != "Dune {part} 1 2" || f.last["value3"] != "secret" {
		t.Errorf("renamed %v, %v", f.queue[0], f.last)
	}
	f.reject = true
	if _, err := c.Add(ctx, it); !errors.Is(err, clients.ErrRejected) {
		t.Errorf("refused: %v", err)
	}
}

func TestActions(t *testing.T) {
	f, ctx := newFake(t), context.Background()
	c := f.open("key")
	f.queue = []object{{"nzo_id": "q", "filename": "x", "status": "Queued"}}
	f.history = []object{{"nzo_id": "h", "name": "fret-fr-0001 Dune", "status": "Failed", "path": "/x"}, {"nzo_id": "w", "name": "x", "status": "Repairing"}}
	if err := c.Pause(ctx, "q"); err != nil || f.last["name"] != "pause" {
		t.Error(err, f.last)
	}
	if err := c.Pause(ctx, "w"); !errors.Is(err, clients.ErrRejected) {
		t.Error("paused while unpacking:", err)
	}
	if err := c.Pause(ctx, "none"); !errors.Is(err, clients.ErrNoDownload) {
		t.Error(err)
	}
	if err := c.Remove(ctx, "h", false); err != nil || f.last["mode"] != "history" || f.last["del_files"] != "" {
		t.Error(err, f.last)
	}
	if err := c.Remove(ctx, "q", false); err != nil || f.last["mode"] != "queue" || f.last["del_files"] != "1" {
		t.Error(err, f.last)
	}
	if id := get[string](t)(c.Resume(ctx, "h")); id != "nzo2" || f.queue[0]["filename"] != "Dune" {
		t.Errorf("tried again as %s, %v", id, f.queue)
	}
	f.history = []object{{"nzo_id": "h", "name": "x", "status": "Failed", "path": ""}}
	if _, err := c.Resume(ctx, "h"); !errors.Is(err, clients.ErrNoDownload) {
		t.Error("nothing left to try again:", err)
	}
}

func TestContent(t *testing.T) {
	f, ctx := newFake(t), context.Background()
	c := f.open("key")
	for _, x := range []struct {
		storage, category, dir string
		own                    bool
	}{
		{"/dl/Dune", "*", "", true},
		{"/dl/Dune/film.mkv", "tv", "x*", true},
		{"/dl/Dune", "*", "Dune*", false}, // a category without a folder per job
		{"/dl/none/Dune", "movies", "all*", false},
		{"/dl/Season 1", "tv", "", false}, // sorted with others
	} {
		f.catDir = x.dir
		f.history = []object{{"nzo_id": "h", "name": "Dune", "status": "Completed", "storage": x.storage, "category": x.category}}
		got := get[clients.Content](t)(c.Content(ctx, "h"))
		if got.Dir != x.storage || !got.Whole || got.Own != x.own {
			t.Errorf("%+v: %+v", x, got)
		}
	}
	f.history[0]["status"] = "Moving"
	if _, err := c.Content(ctx, "h"); err == nil {
		t.Error("content of an unfinished job")
	}
}

func TestFiles(t *testing.T) {
	f, ctx := newFake(t), context.Background()
	c := f.open("key").(clients.FileChooser)
	f.queue = []object{{"nzo_id": "q"}}
	f.files = []object{
		{"nzf_id": "one", "filename": "a.rar", "bytes": "1048576.00", "mbleft": "0.50", "status": "active"},
		{"nzf_id": "two", "filename": "b.rar", "bytes": "10.00", "mbleft": "0.00", "status": "finished"},
		{"nzf_id": "par", "filename": "a.vol.par2", "bytes": "10.00", "mbleft": "0.00", "status": "queued"},
	}
	list := get[[]clients.File](t)(c.Files(ctx, "q"))
	if len(list) != 2 || list[0].Progress != 0.5 || list[1].Progress != 1 {
		t.Fatalf("%+v", list)
	}
	if err := c.SetFiles(ctx, "q", []int{list[0].Index}, clients.FileSkip); err != nil || f.last["name"] != "delete_nzf" || f.last["value2"] != "one" {
		t.Error(err, f.last)
	}
	if err := c.SetFiles(ctx, "q", []int{12}, clients.FileSkip); !errors.Is(err, clients.ErrNoDownload) {
		t.Error(err)
	}
}
