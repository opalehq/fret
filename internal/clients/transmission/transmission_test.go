package transmission

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/clients"
)

const (
	hash   = "0123456789abcdef0123456789abcdef01234567"
	magnet = "magnet:?xt=urn:btih:" + hash
)

type fields = map[string]any

// fake answers as Transmission does.
type fake struct {
	*httptest.Server
	t        *testing.T
	session  string
	status   int // to answer whatever is asked, 0 for the normal answer
	version  string
	rpc      int
	torrents []fields
	calls    []string
	args     map[string]fields // last ones of each method
	refuse   string
}

func newFake(t *testing.T, torrents ...fields) *fake {
	f := &fake{t: t, session: "one", version: "4.0.6 (38c164933e)", rpc: 17, torrents: torrents, args: map[string]fields{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/transmission/rpc" {
		http.NotFound(w, r)
		return
	}
	if u, p, _ := r.BasicAuth(); u != "admin" || p != "right" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	if r.Header.Get(sessionHeader) != f.session {
		w.Header().Set(sessionHeader, f.session)
		w.WriteHeader(http.StatusConflict)
		return
	}
	var in struct {
		Method    string
		Arguments fields
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		f.t.Error(err)
	}
	f.calls, f.args[in.Method] = append(f.calls, in.Method), in.Arguments
	out, result := fields{}, "success"
	switch in.Method {
	case "session-get":
		out = fields{"version": f.version, "rpc-version": f.rpc}
	case "torrent-get":
		list := []fields{}
		ids, some := in.Arguments["ids"].([]any)
		for _, t := range f.torrents {
			if !some || slices.Contains(ids, t["hashString"]) {
				list = append(list, t)
			}
		}
		out["torrents"] = list
	case "torrent-add":
		key := "torrent-added"
		for _, t := range f.torrents {
			if t["hashString"] == hash {
				key = "torrent-duplicate"
			}
		}
		out[key] = fields{"hashString": hash, "id": 1, "name": "x"}
		if f.refuse != "" {
			out, result = fields{}, f.refuse
		}
	}
	_ = json.NewEncoder(w).Encode(fields{"result": result, "arguments": out})
}

func (f *fake) open() *client {
	return New("Fret").Open(clients.Conn{URL: f.URL, Login: "admin", Secret: "right"}).(*client)
}

func TestEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"http://nas:9091":                       "http://nas:9091/transmission/rpc",
		"http://nas:9091/transmission":          "http://nas:9091/transmission/rpc",
		"http://nas:9091/transmission/web":      "http://nas:9091/transmission/rpc",
		"http://nas:9091/transmission/web/":     "http://nas:9091/transmission/rpc",
		"https://home.example/tr/rpc":           "https://home.example/tr/rpc",
		"https://home.example/apps/bittorrent/": "https://home.example/apps/bittorrent/rpc",
	} {
		if got := endpoint(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestVersionAndRefusals(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)
	c := f.open()
	if v, err := c.Version(ctx); err != nil || v != "4.0.6" {
		t.Fatal(v, err)
	}
	f.session = "two" // renewed by Transmission
	if _, err := c.Version(ctx); err != nil {
		t.Fatal(err)
	}
	for version, rpc := range map[string]int{"3.00 (bb6b5a062e)": 16, "4.0.0 (280ace12f8)": 17} {
		f.version, f.rpc = version, rpc
		if _, err := c.Version(ctx); !errors.Is(err, clients.ErrUnsupported) {
			t.Errorf("%s: %v", version, err)
		}
	}
	for status, want := range map[int]error{
		403: clients.ErrAuth, 421: clients.ErrAuth, 404: clients.ErrUnsupported, 302: clients.ErrUnsupported, 502: clients.ErrUnreachable,
		409: clients.ErrUnsupported,
	} {
		f.status = status
		if _, err := c.Version(ctx); !errors.Is(err, want) {
			t.Errorf("HTTP %d: %v", status, err)
		}
	}
	c.conn.Secret = "wrong"
	if _, err := c.Version(ctx); !errors.Is(err, clients.ErrAuth) {
		t.Error(err)
	}
	f.Close()
	if _, err := c.List(ctx); !errors.Is(err, clients.ErrUnreachable) || strings.Contains(err.Error(), "http://") {
		t.Error(err)
	}
}

func TestStates(t *testing.T) {
	for _, tc := range []struct {
		name     string
		t        torrent
		state    clients.State
		complete bool
	}{
		{"magnet", torrent{Status: statusDownload}, clients.StateMetadata, false},
		{"magnet stopped", torrent{Status: statusStopped}, clients.StatePaused, false},
		{"waiting", torrent{Status: statusDownloadWait, Metadata: 1, Size: 9, Left: 9}, clients.StateQueued, false},
		{"downloading", torrent{Status: statusDownload, Metadata: 1, Size: 9, Left: 3}, clients.StateDownloading, false},
		{"last check", torrent{Status: statusDownload, Metadata: 1, Size: 9}, clients.StateDownloading, false},
		{"checking", torrent{Status: statusCheck, Metadata: 1, Size: 9}, clients.StateProcessing, false},
		{"stopped", torrent{Status: statusStopped, Metadata: 1, Size: 9, Left: 3}, clients.StatePaused, false},
		{"sharing", torrent{Status: statusSeed, Metadata: 1, Size: 9}, clients.StateSeeding, true},
		{"done", torrent{Status: statusStopped, Metadata: 1, Size: 9}, clients.StateDone, true},
		{"disk full", torrent{Status: statusStopped, Metadata: 1, Size: 9, Left: 3, Error: errorLocal, Reason: "No space left"}, clients.StateError, false},
		{"tracker down", torrent{Status: statusSeed, Metadata: 1, Size: 9, Error: 2, Reason: "timeout"}, clients.StateSeeding, true},
	} {
		if d := tc.t.download(); d.State != tc.state || d.Complete != tc.complete {
			t.Errorf("%s: %s, complete %v", tc.name, d.State, d.Complete)
		}
	}
	d := (&torrent{Hash: hash, Name: hash, Ratio: -1, Dir: "/dl"}).download()
	if d.Name != "" || d.Size != -1 || d.Received != 0 || d.Ratio != 0 {
		t.Errorf("magnet without a name: %+v", d)
	}
	if d := (&torrent{Name: "a", Dir: `C:\dl`}).download(); d.Path != `C:\dl\a` {
		t.Error(d.Path)
	}
}

func TestAdd(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)
	c := f.open()
	file := []byte("d4:infod6:lengthi1e4:name1:a12:piece lengthi1e6:pieces20:aaaaaaaaaaaaaaaaaaaaee")
	for _, tc := range []struct {
		it     clients.Item
		paused bool
	}{
		{clients.Item{Link: magnet}, false},
		{clients.Item{Link: magnet, Hold: true}, false}, // stopped, it would never find its files
		{clients.Item{File: file}, false},
		{clients.Item{File: file, Hold: true}, true},
	} {
		id, err := c.Add(ctx, tc.it)
		if err != nil || id != hash || f.args["torrent-add"]["paused"] != tc.paused {
			t.Errorf("%+v: %s, %v, %v", tc.it, id, err, f.args["torrent-add"])
		}
	}
	f.torrents = []fields{{"hashString": hash}}
	if id, err := c.Add(ctx, clients.Item{Link: magnet}); err != nil || id != hash {
		t.Errorf("already there: %s, %v", id, err)
	}
	f.refuse = "invalid or corrupt torrent file"
	if _, err := c.Add(ctx, clients.Item{Link: magnet}); !errors.Is(err, clients.ErrRejected) || !strings.Contains(err.Error(), f.refuse) {
		t.Error(err)
	}
	v2 := "magnet:?xt=urn:btmh:1220" + strings.Repeat("ab", 32)
	for _, link := range []string{v2, "magnet:?dn=x"} {
		if _, err := c.Add(ctx, clients.Item{Link: link}); !errors.Is(err, clients.ErrRejected) {
			t.Errorf("%s: %v", link, err)
		}
	}
}

func TestActions(t *testing.T) {
	ctx := context.Background()
	f := newFake(t, fields{
		"hashString": hash, "downloadDir": "/dl", "trackerList": "https://a.example/x\nhttps://b.example/x\n\nudp://c.example:1/x",
		"files":     []fields{{"name": "d/a", "length": 10, "bytesCompleted": 5}, {"name": "d/b", "length": 0}, {"name": "d/c", "length": 1}},
		"fileStats": []fields{{"wanted": true, "priority": 1}, {"wanted": true, "priority": -1}, {"wanted": false, "priority": 0}},
		"trackerStats": []fields{
			{"announce": "a", "announceState": 1, "hasAnnounced": true, "lastAnnounceSucceeded": true, "seederCount": 3, "leecherCount": -1},
			{"announce": "b", "announceState": 1, "hasAnnounced": true, "lastAnnounceResult": "timeout"},
			{"announce": "c", "announceState": 3}, {"announce": "d", "announceState": 0}, {"announce": "e", "announceState": 1},
			{"announce": "f", "announceState": 0, "isBackup": true},
		},
		"peers": []fields{{"address": "::1", "port": 5, "rateToPeer": 1}, {"address": "10.0.0.1", "port": 6, "rateToClient": 9, "progress": 0.5}},
	})
	c := f.open()

	content, err := c.Content(ctx, hash)
	if err != nil || content.Dir != "/dl" || len(content.Files) != 3 {
		t.Fatalf("%+v, %v", content, err)
	}
	for i, want := range []clients.File{
		{Path: "d/a", Size: 10, Progress: 0.5, Priority: clients.FileHigh, Wanted: true},
		{Index: 1, Path: "d/b", Progress: 1, Priority: clients.FileNormal, Wanted: true},
		{Index: 2, Path: "d/c", Size: 1, Priority: clients.FileSkip},
	} {
		if content.Files[i] != want {
			t.Errorf("%+v, want %+v", content.Files[i], want)
		}
	}

	for p, key := range map[clients.FilePriority]string{
		clients.FileSkip: "files-unwanted", clients.FileNormal: "priority-normal", clients.FileHigh: "priority-high", clients.FileMax: "priority-high",
	} {
		if err := c.SetFiles(ctx, hash, []int{0, 2}, p); err != nil {
			t.Fatal(err)
		}
		a := f.args["torrent-set"]
		if _, wanted := a["files-wanted"]; a[key] == nil || wanted == (p == clients.FileSkip) {
			t.Errorf("%s: %v", p, a)
		}
	}
	f.calls = nil
	if err := c.SetFiles(ctx, hash, nil, clients.FileSkip); err != nil || len(f.calls) != 0 {
		t.Error("an empty list means every file to Transmission", f.calls, err)
	}

	trackers, err := c.Trackers(ctx, hash)
	if err != nil || len(trackers) != 6 {
		t.Fatal(trackers, err)
	}
	for i, want := range []clients.TrackerState{
		clients.TrackerWorking, clients.TrackerFailing, clients.TrackerUpdating, clients.TrackerOff, clients.TrackerWaiting, clients.TrackerWaiting,
	} {
		if trackers[i].State != want {
			t.Errorf("%+v, want %s", trackers[i], want)
		}
	}
	for _, tc := range []struct {
		do   func() error
		want string
	}{
		{func() error {
			return c.AddTrackers(ctx, hash, []string{"https://b.example/x", "https://d.example/x"})
		}, "https://a.example/x\nhttps://b.example/x\n\nudp://c.example:1/x\n\nhttps://d.example/x"},
		{func() error { return c.EditTracker(ctx, hash, "https://b.example/x", "https://e.example/x") }, "https://a.example/x\nhttps://e.example/x\n\nudp://c.example:1/x"},
		{func() error { return c.RemoveTracker(ctx, hash, "udp://c.example:1/x") }, "https://a.example/x\nhttps://b.example/x"},
	} {
		if err := tc.do(); err != nil || f.args["torrent-set"]["trackerList"] != tc.want {
			t.Errorf("%v: %v, want %q", err, f.args["torrent-set"], tc.want)
		}
	}

	peers, err := c.Peers(ctx, hash)
	if err != nil || len(peers) != 2 || peers[0].Address != "10.0.0.1:6" || peers[1].Address != "[::1]:5" {
		t.Errorf("%+v, %v", peers, err)
	}

	if err := c.Remove(ctx, hash, true); err != nil || f.args["torrent-remove"]["delete-local-data"] != true {
		t.Error(f.args["torrent-remove"], err)
	}
	f.calls = nil
	other := strings.Repeat("f", 40)
	_, resumed := c.Resume(ctx, other)
	for _, err := range []error{c.Pause(ctx, other), resumed, c.Remove(ctx, other, true), c.Reannounce(ctx, other)} {
		if !errors.Is(err, clients.ErrNoDownload) {
			t.Error(err)
		}
	}
	if slices.ContainsFunc(f.calls, func(m string) bool { return m != "torrent-get" }) {
		t.Error("something was asked about a torrent Transmission does not have:", f.calls)
	}
}

func TestPeersAreOnlyShown(t *testing.T) {
	if _, ok := any(newFake(t).open()).(clients.PeerEditor); ok {
		t.Error("Transmission has no way to add or ban a peer")
	}
}
