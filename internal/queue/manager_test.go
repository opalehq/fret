package queue

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/events"
	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/store"
	"github.com/opalehq/fret/internal/store/db"
	"github.com/opalehq/fret/internal/transfer"
)

// origin is a fake file server: /f/<name> serves random content of a fixed size.
type origin struct {
	srv      *httptest.Server
	data     []byte
	slow     atomic.Bool  // slows sending down heavily
	failures atomic.Int64 // number of upcoming requests to fail with 503
}

// testAgent is the User-Agent of the queue's client in tests. The origin answers only to it: other
// programs on the machine may probe local ports, and their requests would use up o.failures.
const testAgent = "fret-test"

func newOrigin(t *testing.T, size int) *origin {
	t.Helper()
	o := &origin{data: make([]byte, size)}
	_, _ = rand.Read(o.data)
	o.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.UserAgent() != testAgent:
			http.Error(w, "test origin", http.StatusForbidden)
			return
		case strings.HasPrefix(r.URL.Path, "/dead/"):
			http.NotFound(w, r)
			return
		case o.failures.Load() > 0:
			o.failures.Add(-1)
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		var body io.ReadSeeker = bytes.NewReader(o.data)
		if o.slow.Load() {
			body = &slowReader{r: bytes.NewReader(o.data)}
		}
		http.ServeContent(w, r, "", time.Time{}, body)
	}))
	t.Cleanup(o.srv.Close)
	return o
}

func (o *origin) url(name string) string { return o.srv.URL + "/f/" + name }

// slowReader delivers 4 kB every 20 ms (~200 kB/s).
type slowReader struct{ r *bytes.Reader }

func (s *slowReader) Read(p []byte) (int, error) {
	time.Sleep(20 * time.Millisecond)
	return s.r.Read(p[:min(len(p), 4096)])
}
func (s *slowReader) Seek(off int64, whence int) (int64, error) { return s.r.Seek(off, whence) }

type harness struct {
	t      *testing.T
	st     *store.Store
	bus    *events.Bus
	m      *Manager
	root   string
	cancel context.CancelFunc
	done   chan error
}

func newHarness(t *testing.T, st *store.Store, root string) *harness {
	return newHarnessWith(t, st, root, nil)
}

func newHarnessWith(t *testing.T, st *store.Store, root string, res Resolver, edit ...func(*Options)) *harness {
	t.Helper()
	if st == nil {
		var err error
		st, err = store.Open(context.Background(), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
	}
	if root == "" {
		root = t.TempDir()
	}
	bus := events.New()
	c := transfer.NewClient(testAgent)
	c.StallTimeout = 5 * time.Second
	o := Options{
		Store: st, Bus: bus, Client: c, DownloadDir: root, Resolver: res,
		Log:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		MinSegmentSize: 64 << 10, RetryBase: 50 * time.Millisecond, MinWait: 100 * time.Millisecond,
		ProgressInterval: 50 * time.Millisecond, PersistInterval: 100 * time.Millisecond,
	}
	for _, f := range edit {
		f(&o)
	}
	m, err := New(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &harness{t: t, st: st, bus: bus, m: m, root: root, cancel: cancel, done: make(chan error, 1)}
	go func() { h.done <- m.Run(ctx) }()
	t.Cleanup(h.stop)
	return h
}

func (h *harness) stop() {
	if h.cancel == nil {
		return
	}
	h.cancel()
	if err := <-h.done; err != nil {
		h.t.Errorf("stopping the queue: %v", err)
	}
	h.cancel = nil
	h.bus.Close()
}

func (h *harness) add(dir string, links ...string) PackageView {
	h.t.Helper()
	p, err := h.m.AddPackage(context.Background(), NewPackage{Links: links, Dir: dir})
	if err != nil {
		h.t.Fatal(err)
	}
	return p
}

func (h *harness) status(id int64) core.Status {
	f, err := h.st.GetFile(context.Background(), id)
	if err != nil {
		return ""
	}
	return core.Status(f.Status)
}

func (h *harness) waitStatus(id int64, want core.Status) {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if h.status(id) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f, _ := h.st.GetFile(context.Background(), id)
	h.t.Fatalf("file %d: status %s (%s), want %s", id, f.Status, f.Error, want)
}

func (h *harness) waitReceived(id int64, atLeast int64) {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if d, err := h.m.Detail(context.Background(), id); err == nil && d.File.Received >= atLeast {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Fatalf("file %d: fewer than %d bytes received", id, atLeast)
}

func (h *harness) history(id int64) []string {
	d, err := h.m.Detail(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, e := range d.History {
		out = append(out, string(e.Status))
	}
	return out
}

func assertFile(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s: content differs (%d bytes instead of %d)", path, len(got), len(want))
	}
}

func TestDeliverPackage(t *testing.T) {
	o := newOrigin(t, 300_000)
	h := newHarness(t, nil, "")
	p := h.add("series/doc", o.url("a.mkv")+"\n"+o.url("b.mkv")+"  not-a-link")
	if len(p.Files) != 2 || p.Dir != "series/doc" || p.Name != "" {
		t.Fatalf("package created: %+v", p)
	}
	for _, f := range p.Files {
		h.waitStatus(f.ID, core.StatusFinished)
	}
	assertFile(t, filepath.Join(h.root, "series", "doc", "a.mkv"), o.data)
	assertFile(t, filepath.Join(h.root, "series", "doc", "b.mkv"), o.data)
	if _, err := os.Stat(filepath.Join(h.root, "series", "doc", "a.mkv.fret")); !os.IsNotExist(err) {
		t.Error("the in-transit file should be gone")
	}

	want := "queued resolving downloading verifying finished"
	if got := strings.Join(h.history(p.Files[0].ID), " "); got != want {
		t.Errorf("history = %s", got)
	}

	// The same link sent again: immediate duplicate.
	again := h.add("", o.url("a.mkv"))
	if again.Files[0].Status != core.StatusDuplicate {
		t.Errorf("link already delivered: status %s", again.Files[0].Status)
	}
}

func TestDuplicateOnDisk(t *testing.T) {
	o := newOrigin(t, 1000)
	h := newHarness(t, nil, "")
	if err := os.WriteFile(filepath.Join(h.root, "x.bin"), []byte("already here"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := h.add("", o.url("x.bin"))
	h.waitStatus(p.Files[0].ID, core.StatusDuplicate)
	b, _ := os.ReadFile(filepath.Join(h.root, "x.bin"))
	if string(b) != "already here" {
		t.Error("an existing warehouse file was overwritten")
	}
}

func TestOffline(t *testing.T) {
	o := newOrigin(t, 1000)
	h := newHarness(t, nil, "")
	p := h.add("", o.srv.URL+"/dead/file.zip")
	h.waitStatus(p.Files[0].ID, core.StatusOffline)
	d, _ := h.m.Detail(context.Background(), p.Files[0].ID)
	if !strings.Contains(d.File.Error, "404") {
		t.Errorf("error = %q", d.File.Error)
	}
}

func TestRetryThenDeliver(t *testing.T) {
	o := newOrigin(t, 50_000)
	o.failures.Store(2)
	h := newHarness(t, nil, "")
	p := h.add("", o.url("r.bin"))
	id := p.Files[0].ID
	h.waitStatus(id, core.StatusFinished)
	hist := strings.Join(h.history(id), " ")
	if strings.Count(hist, "retrying") != 2 {
		t.Errorf("two missed deliveries expected: %s", hist)
	}
	assertFile(t, filepath.Join(h.root, "r.bin"), o.data)
}

func TestPauseResume(t *testing.T) {
	o := newOrigin(t, 400_000)
	o.slow.Store(true)
	h := newHarness(t, nil, "")
	id := h.add("", o.url("p.bin")).Files[0].ID

	h.waitStatus(id, core.StatusDownloading)
	h.waitReceived(id, 50_000)
	if err := h.m.PauseFile(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(id, core.StatusPaused)
	paused, _ := h.m.Detail(context.Background(), id)
	if paused.File.Received == 0 || len(paused.Segments) == 0 {
		t.Fatalf("progress not saved: %+v", paused.File)
	}

	o.slow.Store(false)
	if err := h.m.ResumeFile(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(id, core.StatusFinished)
	assertFile(t, filepath.Join(h.root, "p.bin"), o.data)
}

func TestResumeChecksTheVersion(t *testing.T) {
	// A file replaced on the server by another of the same size starts over; an unchanged one resumes.
	for _, tc := range []struct {
		name    string
		replace bool
	}{{"replaced", true}, {"unchanged", false}} {
		t.Run(tc.name, func(t *testing.T) {
			v1, v2 := make([]byte, 400_000), make([]byte, 400_000)
			_, _ = rand.Read(v1)
			_, _ = rand.Read(v2)
			var current atomic.Pointer[[]byte]
			current.Store(&v1)
			var slow atomic.Bool
			slow.Store(true)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data := *current.Load()
				w.Header().Set("ETag", fmt.Sprintf(`"%x"`, data[:8]))
				var body io.ReadSeeker = bytes.NewReader(data)
				if slow.Load() {
					body = &slowReader{r: bytes.NewReader(data)}
				}
				http.ServeContent(w, r, "", time.Time{}, body)
			}))
			t.Cleanup(srv.Close)

			h := newHarness(t, nil, "")
			id := h.add("", srv.URL+"/f/v.bin").Files[0].ID
			h.waitReceived(id, 50_000)
			if err := h.m.PauseFile(context.Background(), id); err != nil {
				t.Fatal(err)
			}
			h.waitStatus(id, core.StatusPaused)

			want := v1
			if tc.replace {
				current.Store(&v2)
				want = v2
			}
			slow.Store(false)
			if err := h.m.ResumeFile(context.Background(), id); err != nil {
				t.Fatal(err)
			}
			h.waitStatus(id, core.StatusFinished)
			assertFile(t, filepath.Join(h.root, "v.bin"), want)

			d, err := h.m.Detail(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			restarted := false
			for _, e := range d.History {
				restarted = restarted || e.Code == "source_changed"
			}
			if restarted != tc.replace {
				t.Errorf("history says the file changed: %v, want %v", restarted, tc.replace)
			}
		})
	}
}

func TestRestartResumes(t *testing.T) {
	o := newOrigin(t, 400_000)
	o.slow.Store(true)
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	root := t.TempDir()

	h := newHarness(t, st, root)
	id := h.add("", o.url("long.bin")).Files[0].ID
	h.waitReceived(id, 60_000)
	h.stop() // Fret stops in the middle of a transfer

	if s := h.status(id); s != core.StatusQueued {
		t.Fatalf("after stopping: status %s, want queued", s)
	}
	f, _ := st.GetFile(context.Background(), id)
	if f.Received < 60_000 {
		t.Fatalf("progress lost when stopping: %d", f.Received)
	}

	o.slow.Store(false)
	h2 := newHarness(t, st, root)
	h2.waitStatus(id, core.StatusFinished)
	assertFile(t, filepath.Join(root, "long.bin"), o.data)
}

func TestSavedProgressIsInTheFile(t *testing.T) {
	// The progress saved while a transfer runs never counts bytes missing from the working file.
	o := newOrigin(t, 400_000)
	o.slow.Store(true)
	h := newHarness(t, nil, "")
	id := h.add("", o.url("s.bin")).Files[0].ID
	work := filepath.Join(h.root, "s.bin"+workSuffix)

	checked := 0
	for deadline := time.Now().Add(10 * time.Second); checked < 3 && time.Now().Before(deadline); {
		time.Sleep(120 * time.Millisecond)
		segs, err := h.st.ListSegments(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		saved := false
		file, _ := os.ReadFile(work)
		for _, s := range segs {
			if s.Received == 0 {
				continue
			}
			saved = true
			if int64(len(file)) < s.Start+s.Received || !bytes.Equal(file[s.Start:s.Start+s.Received], o.data[s.Start:s.Start+s.Received]) {
				t.Fatalf("segment %d: %d bytes saved but not all in the file", s.Idx, s.Received)
			}
		}
		if saved {
			checked++
		}
	}
	if checked < 3 {
		t.Fatalf("progress saved only %d times during the transfer", checked)
	}
}

func TestCrashRecovery(t *testing.T) {
	// A file left "downloading" (crash) goes back to the queue at startup.
	o := newOrigin(t, 10_000)
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	root := t.TempDir()
	h := newHarness(t, st, root)
	h.m.mu.Lock()
	h.m.settings.Open = false // nothing leaves
	h.m.mu.Unlock()
	id := h.add("", o.url("c.bin")).Files[0].ID
	h.stop()
	if _, err := st.DB.Exec(`UPDATE files SET status = 'downloading' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}

	h2 := newHarness(t, st, root)
	h2.waitStatus(id, core.StatusFinished)
}

func TestCloseAndOpenQueue(t *testing.T) {
	o := newOrigin(t, 400_000)
	o.slow.Store(true)
	h := newHarness(t, nil, "")
	id := h.add("", o.url("q.bin")).Files[0].ID
	h.waitReceived(id, 20_000)

	s := h.m.Settings()
	s.Open = false
	if _, err := h.m.UpdateSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(id, core.StatusQueued)
	time.Sleep(200 * time.Millisecond)
	if st := h.status(id); st != core.StatusQueued {
		t.Fatalf("dock closed but the file left again: %s", st)
	}

	o.slow.Store(false)
	s.Open = true
	if _, err := h.m.UpdateSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(id, core.StatusFinished)
	assertFile(t, filepath.Join(h.root, "q.bin"), o.data)
}

func TestDeleteDuringTransfer(t *testing.T) {
	o := newOrigin(t, 400_000)
	o.slow.Store(true)
	h := newHarness(t, nil, "")
	p := h.add("", o.url("d.bin"))
	id := p.Files[0].ID
	h.waitReceived(id, 10_000)

	if err := h.m.DeleteFile(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h.root, "d.bin.fret")); !os.IsNotExist(err) {
		t.Error("the in-transit file was not deleted")
	}
	if _, err := h.st.GetPackage(context.Background(), p.ID); err == nil {
		t.Error("the emptied package should have been deleted")
	}
}

func TestSlotsLimit(t *testing.T) {
	o := newOrigin(t, 200_000)
	o.slow.Store(true)
	h := newHarness(t, nil, "")
	s := h.m.Settings()
	s.Slots = 1
	if _, err := h.m.UpdateSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	sub := h.bus.Subscribe(1024)
	defer sub.Close()

	p := h.add("", o.url("1.bin"), o.url("2.bin"), o.url("3.bin"))
	time.Sleep(300 * time.Millisecond)
	if a := h.m.State().Active; a != 1 {
		t.Fatalf("busy doors = %d, want 1", a)
	}
	o.slow.Store(false)
	for _, f := range p.Files {
		h.waitStatus(f.ID, core.StatusFinished)
	}
	// Departure order respected: 1, 2, 3.
	var order []int64
	for {
		select {
		case ev := <-sub.C:
			if fv, ok := ev.Data.(FileView); ok && fv.Status == core.StatusResolving {
				order = append(order, fv.ID)
			}
			continue
		default:
		}
		break
	}
	if len(order) != 3 || order[0] != p.Files[0].ID || order[2] != p.Files[2].ID {
		t.Errorf("departure order = %v", order)
	}
}

func TestPriorityExpressFirst(t *testing.T) {
	o := newOrigin(t, 1000)
	h := newHarness(t, nil, "")
	s := h.m.Settings()
	s.Open = false
	_, _ = h.m.UpdateSettings(context.Background(), s)

	std := h.add("", o.url("std.bin"))
	exp, err := h.m.AddPackage(context.Background(), NewPackage{Links: []string{o.url("exp.bin")}, Priority: core.PriorityExpress})
	if err != nil {
		t.Fatal(err)
	}
	next, err := h.st.NextQueuedFiles(context.Background(), db.NextQueuedFilesParams{AllowNight: int64(1), MaxFiles: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(next) != 2 || next[0].ID != exp.Files[0].ID || next[1].ID != std.Files[0].ID {
		t.Errorf("express must leave first: %+v", next)
	}
}

func TestAddPackageValidation(t *testing.T) {
	h := newHarness(t, nil, "")
	cases := []NewPackage{
		{Links: []string{"nothing useful here", "ftp://example.com/a"}},
		{Links: []string{"https://example.com/a"}, Dir: "../outside"},
		{Links: []string{"https://example.com/a"}, Priority: "urgent"},
	}
	for _, c := range cases {
		if _, err := h.m.AddPackage(context.Background(), c); err == nil {
			t.Errorf("invalid package accepted: %+v", c)
		}
	}
}

func TestParseLinks(t *testing.T) {
	links, ignored := ParseLinks([]string{"https://a.fr/x https://a.fr/x\nhttp://b.fr/y#anchor  javascript:alert(1)  hello"})
	if len(links) != 2 || links[1] != "http://b.fr/y#anchor" || ignored != 2 {
		t.Errorf("ParseLinks = %v, %d ignored", links, ignored)
	}
}

// fakeResolver simulates plugins and accounts.
type fakeResolver struct {
	resolve func(link string) (Resolution, error)
	hoster  func(link string) string
	limit   map[string]int
}

func (f *fakeResolver) Resolve(_ context.Context, link, _ string) (Resolution, error) {
	return f.resolve(link)
}
func (f *fakeResolver) HosterOf(link string) string {
	if f.hoster != nil {
		return f.hoster(link)
	}
	return hostOf(link)
}
func (f *fakeResolver) SlotLimit(_ context.Context, h string) int { return f.limit[h] }

func TestCustomsThenDeliver(t *testing.T) {
	o := newOrigin(t, 20_000)
	var calls atomic.Int64
	res := &fakeResolver{resolve: func(link string) (Resolution, error) {
		if calls.Add(1) == 1 {
			return Resolution{}, plugin.WaitFor(time.Second, "imposed wait")
		}
		return Resolution{URL: o.url("real-name.bin"), Filename: "service name.bin", Size: -1, Via: "AllDebrid"}, nil
	}}
	h := newHarnessWith(t, nil, "", res)
	id := h.add("", "https://hoster.example/file").Files[0].ID

	h.waitStatus(id, core.StatusWaiting)
	d, _ := h.m.Detail(context.Background(), id)
	if d.File.WaitUntil == nil {
		t.Error("customs deadline missing")
	}
	h.waitStatus(id, core.StatusFinished)
	assertFile(t, filepath.Join(h.root, "service name.bin"), o.data)
	d, _ = h.m.Detail(context.Background(), id)
	if d.File.Debrid != "AllDebrid" || d.File.Attempts != 0 {
		t.Errorf("delivered file: %+v", d.File)
	}
	if hist := strings.Join(h.history(id), " "); !strings.Contains(hist, "waiting") {
		t.Errorf("history without customs: %s", hist)
	}
}

func TestHosterSlotLimit(t *testing.T) {
	o := newOrigin(t, 200_000)
	o.slow.Store(true)
	res := &fakeResolver{
		resolve: func(link string) (Resolution, error) {
			return Resolution{URL: o.url(filepath.Base(link)), Size: -1}, nil
		},
		hoster: func(link string) string {
			if strings.Contains(link, "free") {
				return "free"
			}
			return "other"
		},
		limit: map[string]int{"free": 1},
	}
	h := newHarnessWith(t, nil, "", res)
	h.add("", "https://free.example/a.bin", "https://free.example/b.bin", "https://other.example/c.bin")
	time.Sleep(400 * time.Millisecond)

	h.m.mu.Lock()
	per := map[string]int{}
	for _, j := range h.m.jobs {
		per[j.hoster]++
	}
	h.m.mu.Unlock()
	if per["free"] != 1 || per["other"] != 1 {
		t.Errorf("doors per carrier = %v, want free:1 other:1", per)
	}
}

func TestDirectHTMLPageRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html>hoster page</html>"))
	}))
	defer srv.Close()
	h := newHarness(t, nil, "")
	id := h.add("", srv.URL+"/file").Files[0].ID
	h.waitStatus(id, core.StatusPaused)
	d, _ := h.m.Detail(context.Background(), id)
	if !strings.Contains(d.File.Error, "web page") {
		t.Errorf("motif = %q", d.File.Error)
	}
}

func TestPluginOfflineAndPassword(t *testing.T) {
	res := &fakeResolver{resolve: func(link string) (Resolution, error) {
		if strings.Contains(link, "dead") {
			return Resolution{}, plugin.Errorf(plugin.ErrOffline, "file deleted")
		}
		return Resolution{}, plugin.Errorf(plugin.ErrPassword, "password required")
	}}
	h := newHarnessWith(t, nil, "", res)
	p := h.add("", "https://h.example/dead", "https://h.example/protected")
	h.waitStatus(p.Files[0].ID, core.StatusOffline)
	h.waitStatus(p.Files[1].ID, core.StatusPaused)
}

// fixtures serves the unpacking test archives.
func fixtures(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.FileServer(http.Dir("../unpack/testdata")))
	t.Cleanup(srv.Close)
	return srv
}

func (h *harness) waitUnpacked(id int64) FileView {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		d, err := h.m.Detail(context.Background(), id)
		if err == nil && d.File.Status == core.StatusFinished && (d.File.Unpacked || d.File.UnpackError != "") {
			return d.File
		}
		time.Sleep(20 * time.Millisecond)
	}
	d, _ := h.m.Detail(context.Background(), id)
	h.t.Fatalf("file %d never unpacked: %+v", id, d.File)
	return FileView{}
}

func TestUnpackVolumes(t *testing.T) {
	srv := fixtures(t)
	h := newHarness(t, nil, "")
	p := h.add("archives", srv.URL+"/volumes.7z.001", srv.URL+"/volumes.7z.002", srv.URL+"/README.md")
	for _, f := range p.Files[:2] {
		if fv := h.waitUnpacked(f.ID); !fv.Unpacked {
			t.Fatalf("volume not unpacked: %+v", fv)
		}
	}
	b, err := os.ReadFile(filepath.Join(h.root, "archives", "b.txt"))
	if err != nil || string(b) != "content B\n" {
		t.Errorf("unpacked content = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(h.root, "archives", "volumes.7z.001")); err != nil {
		t.Error("boxes must not be discarded by default")
	}
	if hist := strings.Join(h.history(p.Files[0].ID), " "); !strings.Contains(hist, "extracting finished") {
		t.Errorf("history = %s", hist)
	}
}

func TestUnpackPasswordThenRetry(t *testing.T) {
	srv := fixtures(t)
	h := newHarness(t, nil, "")
	if _, err := h.m.UpdateUnpackSettings(context.Background(), UnpackSettings{Auto: true, DeleteArchives: true, Passwords: []string{"other"}}); err != nil {
		t.Fatal(err)
	}
	p := h.add("", srv.URL+"/protected.7z")
	id := p.Files[0].ID
	fv := h.waitUnpacked(id)
	if fv.Unpacked || !strings.Contains(fv.UnpackError, "password") {
		t.Fatalf("without the right password: %+v", fv)
	}

	pw := "secret"
	if err := h.m.UnpackPackage(context.Background(), p.ID, &pw); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if d, _ := h.m.Detail(context.Background(), id); d.File.Unpacked {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if b, err := os.ReadFile(filepath.Join(h.root, "folder", "a.txt")); err != nil || string(b) != "content A\n" {
		t.Fatalf("retry with password: %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(h.root, "protected.7z")); !os.IsNotExist(err) {
		t.Error("\"Discard the boxes\": the archive should have been deleted")
	}
}

func TestHeldPackage(t *testing.T) {
	o := newOrigin(t, 5000)
	h := newHarness(t, nil, "")
	p, err := h.m.AddPackage(context.Background(), NewPackage{Links: []string{o.url("c.bin")}, Hold: true, Source: "collect"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Held || p.Files[0].Status != core.StatusPaused {
		t.Fatalf("collected package: %+v", p)
	}
	time.Sleep(200 * time.Millisecond)
	if h.status(p.Files[0].ID) != core.StatusPaused {
		t.Fatal("a collected package must not leave without confirmation")
	}
	if err := h.m.ConfirmPackage(context.Background(), p.ID); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(p.Files[0].ID, core.StatusFinished)
}

func TestScheduleClosesQueue(t *testing.T) {
	o := newOrigin(t, 5000)
	h := newHarness(t, nil, "")
	now := time.Now()
	allDay := Window{Days: []int{1, 2, 3, 4, 5, 6, 7}, Start: "00:00", End: "00:00", Action: ActionClose}
	s := h.m.Settings()
	s.Schedule = []Window{allDay}
	if _, err := h.m.UpdateSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if st := h.m.State(); st.Effective.Open || !st.Effective.Scheduled {
		t.Fatalf("state under dock hours = %+v (at %s)", st.Effective, now.Format("15:04"))
	}
	id := h.add("", o.url("h.bin")).Files[0].ID
	time.Sleep(300 * time.Millisecond)
	if h.status(id) != core.StatusQueued {
		t.Fatal("a file left during a closing window")
	}
	s.Schedule = nil
	if _, err := h.m.UpdateSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(id, core.StatusFinished)
}

func TestNightPackagesWaitForNightWindow(t *testing.T) {
	o := newOrigin(t, 5000)
	h := newHarness(t, nil, "")
	// Night slot that is never running (no minute): Overnight packages wait.
	other := isoDay(time.Now().AddDate(0, 0, 2))
	s := h.m.Settings()
	s.Schedule = []Window{{Days: []int{other}, Start: "03:00", End: "04:00", Action: ActionNight}}
	if _, err := h.m.UpdateSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	night, err := h.m.AddPackage(context.Background(), NewPackage{Links: []string{o.url("night.bin")}, Priority: core.PriorityNight})
	if err != nil {
		t.Fatal(err)
	}
	day := h.add("", o.url("day.bin"))
	h.waitStatus(day.Files[0].ID, core.StatusFinished)
	if h.status(night.Files[0].ID) != core.StatusQueued {
		t.Fatal("an Overnight package left outside the night slot")
	}
}

func TestWindowActive(t *testing.T) {
	loc := time.UTC
	mon := time.Date(2026, 11, 2, 0, 0, 0, 0, loc) // Monday
	at := func(day, h, m int) time.Time {
		return mon.AddDate(0, 0, day).Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
	}

	office := Window{Days: []int{1, 2, 3, 4, 5}, Start: "09:00", End: "18:00", Action: ActionLimit, SpeedLimit: 1 << 20}
	if !office.active(at(0, 9, 0)) || office.active(at(0, 18, 0)) || office.active(at(5, 12, 0)) {
		t.Error("office-hours window badly evaluated")
	}
	night := Window{Days: []int{5}, Start: "23:00", End: "07:00", Action: ActionNight} // Friday evening → Saturday morning
	if !night.active(at(4, 23, 30)) || !night.active(at(5, 6, 59)) || night.active(at(5, 7, 0)) || night.active(at(3, 23, 30)) {
		t.Error("window past midnight badly evaluated")
	}

	s := Settings{Open: true, SpeedLimit: 10 << 20, Schedule: []Window{office, night}}
	if e := s.Evaluate(at(0, 10, 0)); e.SpeedLimit != 1<<20 || e.Night || !e.Scheduled {
		t.Errorf("Monday 10:00 = %+v", e)
	}
	if e := s.Evaluate(at(5, 2, 0)); !e.Night || e.SpeedLimit != 10<<20 {
		t.Errorf("Saturday 02:00 = %+v", e)
	}
	if e := (Settings{Open: true}).Evaluate(at(0, 2, 0)); !e.Night {
		t.Error("without a night slot, Overnight packages may leave")
	}
	bad := Settings{Slots: 1, Segments: 1, Schedule: []Window{{Days: []int{8}, Start: "1:00", End: "2:00", Action: ActionClose}}}
	if bad.Validate() == nil {
		t.Error("invalid window accepted")
	}
}

func TestVersionChanged(t *testing.T) {
	const lm1, lm2 = "Mon, 21 Dec 2026 10:00:00 GMT", "Mon, 21 Dec 2026 11:00:00 GMT"
	cases := []struct {
		name               string
		savedETag, savedLM string
		info               transfer.Info
		want               bool
	}{
		{"same ETag", `"a"`, lm1, transfer.Info{ETag: `"a"`, LastModified: lm2}, false},
		{"other ETag", `"a"`, lm1, transfer.Info{ETag: `"b"`, LastModified: lm1}, true},
		{"no ETag, same date", "", lm1, transfer.Info{LastModified: lm1}, false},
		{"no ETag, other date", "", lm1, transfer.Info{LastModified: lm2}, true},
		{"ETag now missing, date compared", `"a"`, lm1, transfer.Info{LastModified: lm2}, true},
		{"nothing saved (parcel started before the update)", "", "", transfer.Info{ETag: `"a"`, LastModified: lm1}, false},
		{"server gives nothing", `"a"`, lm1, transfer.Info{}, false},
	}
	for _, c := range cases {
		f := db.File{Etag: c.savedETag, LastModified: c.savedLM}
		if got := versionChanged(f, c.info); got != c.want {
			t.Errorf("%s: versionChanged = %v, want %v", c.name, got, c.want)
		}
	}
}

// A server that refuses partial requests still delivers, as long as the carrier says so; without it,
// the page sent instead of the file never reaches the warehouse.
func TestNoRangesAndPageInsteadOfFile(t *testing.T) {
	data := bytes.Repeat([]byte("fret"), 5000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html>error</html>"))
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	res := &fakeResolver{resolve: func(link string) (Resolution, error) {
		name := link[strings.LastIndex(link, "/")+1:]
		if strings.HasPrefix(name, "unlocked") { // by a forwarder that does not announce the weight
			return Resolution{URL: srv.URL, Filename: name, Size: -1, Via: "Forwarder"}, nil
		}
		if strings.HasPrefix(name, "silent") { // by a carrier that does not announce the weight
			return Resolution{URL: srv.URL, Filename: name, Size: -1}, nil
		}
		return Resolution{URL: srv.URL, Filename: name, Size: int64(len(data)), NoRanges: strings.Contains(link, "whole")}, nil
	}}
	root := t.TempDir()
	h := newHarnessWith(t, nil, root, res)
	p := h.add("", "https://h.example/whole.iso", "https://h.example/page.iso", "https://h.example/unlocked.iso", "https://h.example/silent.iso")
	h.waitStatus(p.Files[0].ID, core.StatusFinished)
	h.waitStatus(p.Files[1].ID, core.StatusRetrying)
	h.waitStatus(p.Files[2].ID, core.StatusRetrying)
	h.waitStatus(p.Files[3].ID, core.StatusRetrying)
	for _, f := range p.Files[1:] {
		if d, _ := h.m.Detail(context.Background(), f.ID); !strings.Contains(d.File.Error, "web page instead") {
			t.Errorf("%s: reason = %q", f.Name, d.File.Error)
		}
	}
}
