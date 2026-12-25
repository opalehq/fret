package queue

import (
	"context"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/clients/clientstest"
	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/transfer/testserver"
)

// fakeForwarders is one forwarder, on account 1.
type fakeForwarders struct {
	mu       sync.Mutex
	off      bool
	err      error // every request
	adds     []plugin.TorrentSource
	torrents map[string]plugin.Torrent
	selected map[string][]string
	removed  []string
}

func newForwarders() *fakeForwarders {
	return &fakeForwarders{torrents: map[string]plugin.Torrent{}, selected: map[string][]string{}}
}

func (f *fakeForwarders) lock() func() { f.mu.Lock(); return f.mu.Unlock }

func (f *fakeForwarders) Default(context.Context) int64 {
	defer f.lock()()
	if f.off {
		return 0
	}
	return 1
}

func (f *fakeForwarders) Forwarder(_ context.Context, id int64) (string, string) {
	defer f.lock()()
	if f.off || id != 1 {
		return "", ""
	}
	return "debrid", "Debrid"
}

func (f *fakeForwarders) Add(_ context.Context, _ int64, src plugin.TorrentSource) (string, error) {
	defer f.lock()()
	if f.err != nil {
		return "", f.err
	}
	f.adds = append(f.adds, src)
	if _, ok := f.torrents[src.Hash]; !ok {
		f.torrents[src.Hash] = plugin.Torrent{State: plugin.TorrentMetadata, Size: -1}
	}
	return src.Hash, nil
}

func (f *fakeForwarders) Torrent(_ context.Context, _ int64, remote string) (plugin.Torrent, error) {
	defer f.lock()()
	if f.err != nil {
		return plugin.Torrent{}, f.err
	}
	t, ok := f.torrents[remote]
	if !ok {
		return t, plugin.Errorf(plugin.ErrOffline, "gone")
	}
	return t, nil
}

func (f *fakeForwarders) Select(_ context.Context, _ int64, remote string, refs []string) error {
	defer f.lock()()
	f.selected[remote] = refs
	t := f.torrents[remote]
	t.State = plugin.TorrentWorking
	f.torrents[remote] = t
	return nil
}

func (f *fakeForwarders) Remove(_ context.Context, _ int64, remote string) error {
	defer f.lock()()
	f.removed = append(f.removed, remote)
	delete(f.torrents, remote)
	return f.err
}

func (f *fakeForwarders) put(remote string, t plugin.Torrent) {
	defer f.lock()()
	f.torrents[remote] = t
}

func (f *fakeForwarders) fail(err error) { defer f.lock()(); f.err = err }

const magnetHash = "0123456789abcdef0123456789abcdef01234567"

func forwarding(f *fakeForwarders) func(*Options) {
	return func(o *Options) {
		o.Forwarders = f
		o.ClientInterval = 2 * time.Millisecond
		o.ForwardInterval = 5 * time.Millisecond
	}
}

func (h *harness) view(id int64) FileView {
	h.t.Helper()
	d, err := h.m.Detail(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return d.File
}

func (h *harness) send(in NewPackage) PackageView {
	h.t.Helper()
	p, err := h.m.AddPackage(context.Background(), in)
	if err != nil {
		h.t.Fatal(err)
	}
	return p
}

// split waits for the files of a torrent to take its place.
func (h *harness) split(pkgID, parcel int64) PackageView {
	h.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		p, err := h.m.packageWithFiles(context.Background(), pkgID)
		if err == nil && !slices.ContainsFunc(p.Files, func(f FileView) bool { return f.ID == parcel }) {
			return p
		}
	}
	h.t.Fatalf("the torrent is still a parcel: %+v", h.view(parcel))
	return PackageView{}
}

// A magnet waits at its forwarder without a door, even while the dock is closed and through a restart, then
// its files reach the warehouse in their folder.
func TestTorrentThroughForwarder(t *testing.T) {
	data := make([]byte, 100<<10)
	_, _ = rand.Read(data)
	srv := testserver.New(t, data, testserver.Config{})
	fw := newForwarders()
	h := newHarnessWith(t, nil, "", nil, forwarding(fw))
	s := h.m.Settings()
	s.Open = false
	if _, err := h.m.UpdateSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	p := h.send(NewPackage{Links: []string{magnet}})
	id := p.Files[0].ID
	if v := p.Files[0]; v.ForwarderID != 1 || v.Hoster != "debrid" {
		t.Fatalf("not given to the forwarder: %+v", v)
	}
	h.waitStatus(id, core.StatusDownloading)
	fw.put(magnetHash, plugin.Torrent{State: plugin.TorrentWorking, Name: "Pack", Size: 1000, Received: 400, Speed: 7})
	h.waitReceived(id, 400)
	if v := h.view(id); v.Name != "Pack" || v.Speed != 7 || h.m.State().Active != 0 {
		t.Fatalf("while waiting: %+v", v)
	}
	h.stop()
	h = newHarnessWith(t, h.st, h.root, nil, forwarding(fw))
	if got := h.status(id); got != core.StatusDownloading {
		t.Fatalf("after a restart: %s", got)
	}
	fw.put(magnetHash, plugin.Torrent{State: plugin.TorrentReady, Name: "Pack", Size: 1000, Received: 1000, Files: []plugin.TorrentFile{
		{Ref: "1", Path: "a.bin", Size: int64(len(data)), URL: srv.URL + "?a"},
		{Ref: "2", Path: "sub/b.bin", Size: int64(len(data)), URL: srv.URL + "?b"},
	}})
	files := h.split(p.ID, id)
	if len(files.Files) != 2 || len(fw.adds) != 1 {
		t.Fatalf("%d parcels, %d hand-overs", len(files.Files), len(fw.adds))
	}
	s.Open = true
	if _, err := h.m.UpdateSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	for _, f := range files.Files {
		h.waitStatus(f.ID, core.StatusFinished)
	}
	assertFile(t, filepath.Join(h.root, "Pack", "sub", h.view(files.Files[1].ID).Name), data)
}

// The files are chosen before the departure when the forwarder asks, or once ready when it takes torrents whole.
func TestChooseAtForwarder(t *testing.T) {
	list := []plugin.TorrentFile{{Ref: "10", Path: "a", Size: 1, URL: "http://127.0.0.1:1/a"}, {Ref: "20", Path: "b", Size: 2, URL: "http://127.0.0.1:1/b"}}
	for _, state := range []plugin.TorrentState{plugin.TorrentChoosing, plugin.TorrentReady} {
		t.Run(string(state), func(t *testing.T) {
			ctx := context.Background()
			fw := newForwarders()
			fw.put(magnetHash, plugin.Torrent{State: state, Name: "Pack", Size: 3, Files: list})
			h := newHarnessWith(t, nil, "", nil, forwarding(fw))
			p := h.send(NewPackage{Links: []string{magnet}, Choose: true})
			id := p.Files[0].ID
			h.waitStatus(id, core.StatusPaused)
			files, err := h.m.Contents(ctx, id)
			if err != nil || len(files) != 2 || !h.view(id).Choosing {
				t.Fatalf("to choose: %+v, %v", files, err)
			}
			skip := func(i ...int) error {
				var c []clients.FileChoice
				for _, i := range i {
					c = append(c, clients.FileChoice{Index: i, Priority: clients.FileSkip})
				}
				return h.m.ChooseContents(ctx, id, c)
			}
			if skip(0, 1) == nil || skip(2) == nil {
				t.Fatal("nothing left, or an unknown file, accepted")
			}
			if err := skip(0); err != nil {
				t.Fatal(err)
			}
			h.stop()
			h = newHarnessWith(t, h.st, h.root, nil, forwarding(fw))
			if err := h.m.ResumeFile(ctx, id); err != nil {
				t.Fatal(err)
			}
			if state == plugin.TorrentChoosing {
				h.waitStatus(id, core.StatusDownloading)
				for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
					fw.mu.Lock()
					refs := fw.selected[magnetHash]
					fw.mu.Unlock()
					if slices.Equal(refs, []string{"20"}) {
						break
					}
				}
				fw.put(magnetHash, plugin.Torrent{State: plugin.TorrentReady, Name: "Pack", Files: list[1:]})
			}
			if got := h.split(p.ID, id); len(got.Files) != 1 || got.Files[0].Name != "b" {
				t.Fatalf("received: %+v", got.Files)
			}
		})
	}
}

// Trouble at the forwarder: an outage changes nothing, a dead torrent goes back to its sender and can be sent
// again, a full forwarder makes the parcel wait.
func TestForwarderTrouble(t *testing.T) {
	ctx := context.Background()
	fw := newForwarders()
	h := newHarnessWith(t, nil, "", nil, forwarding(fw))
	id := h.send(NewPackage{Links: []string{magnet}}).Files[0].ID
	h.waitStatus(id, core.StatusDownloading)
	fw.put(magnetHash, plugin.Torrent{State: plugin.TorrentFailed, Error: "no peer"})
	h.waitStatus(id, core.StatusOffline)
	if v := h.view(id); v.Error != "no peer" {
		t.Errorf("reason: %q", v.Error)
	}
	if err := h.m.ResumeFile(ctx, id); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(id, core.StatusDownloading)
	if len(fw.adds) != 2 || !slices.Equal(fw.removed, []string{magnetHash}) {
		t.Errorf("%d hand-overs, removed %v", len(fw.adds), fw.removed)
	}
	fw.fail(plugin.Errorf(plugin.ErrTemporary, "down"))
	time.Sleep(50 * time.Millisecond)
	if s := h.status(id); s != core.StatusDownloading {
		t.Errorf("during an outage: %s", s)
	}
	// Deleting the parcel deletes the torrent, even if the forwarder does not answer.
	if err := h.m.DeleteFile(ctx, id, FateDefault); err != nil || len(fw.removed) != 2 {
		t.Errorf("deletion: %v, removed %v", err, fw.removed)
	}

	fw.fail(plugin.WaitFor(200*time.Millisecond, "full"))
	id = h.send(NewPackage{Files: []NewFile{{Name: "a.torrent", Data: []byte(dotTorrent)}}}).Files[0].ID
	h.waitStatus(id, core.StatusWaiting)
	fw.fail(nil)
	h.waitStatus(id, core.StatusDownloading)
	if last := fw.adds[len(fw.adds)-1]; string(last.Data) != dotTorrent || last.Name != "a.torrent" {
		t.Errorf("handed over: %+v", last)
	}
}

// Held here, a ready torrent does not leave; without its account, it goes to nobody.
func TestHoldAtForwarder(t *testing.T) {
	ctx := context.Background()
	fw := newForwarders()
	h := newHarnessWith(t, nil, "", nil, forwarding(fw))
	p := h.send(NewPackage{Links: []string{magnet}})
	id := p.Files[0].ID
	h.waitStatus(id, core.StatusDownloading)
	if err := h.m.PauseFile(ctx, id); err != nil {
		t.Fatal(err)
	}
	fw.put(magnetHash, plugin.Torrent{State: plugin.TorrentReady, Name: "x", Files: []plugin.TorrentFile{{Path: "x", Size: 1, URL: "http://127.0.0.1:1/x"}}})
	time.Sleep(50 * time.Millisecond)
	if s := h.status(id); s != core.StatusPaused {
		t.Fatalf("held: %s", s)
	}
	fw.mu.Lock()
	fw.off = true
	fw.mu.Unlock()
	if err := h.m.ResumeFile(ctx, id); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); h.view(id).Error == "" && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if v := h.view(id); v.Status != core.StatusPaused || v.Error == "" {
		t.Fatalf("without its account: %+v", v)
	}
	fw.mu.Lock()
	fw.off = false
	fw.mu.Unlock()
	if err := h.m.ResumeFile(ctx, id); err != nil {
		t.Fatal(err)
	}
	h.split(p.ID, id)
}

func TestWhoCarriesTorrents(t *testing.T) {
	ctx := context.Background()
	c := newClientHarness(t)
	c.fw = newForwarders()
	c.restart()
	n := 0
	carrier := func(in NewPackage) string {
		n++
		in.Links = []string{fmt.Sprintf("magnet:?xt=urn:btih:%040d", n)}
		p, err := c.m.AddPackage(ctx, in)
		if err != nil {
			return err.Error()
		}
		return p.Files[0].Hoster
	}
	if got := carrier(NewPackage{}); got != "debrid" {
		t.Errorf("by default: %s", got)
	}
	if got := carrier(NewPackage{Clients: []int64{c.id}}); got != clientstest.Name {
		t.Errorf("client chosen: %s", got)
	}
	s := c.m.Settings()
	s.TorrentsBy = TorrentsByClient
	if _, err := c.m.UpdateSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	if got := carrier(NewPackage{}); got != clientstest.Name {
		t.Errorf("client by default: %s", got)
	}
	if got := carrier(NewPackage{Forwarder: 1}); got != "debrid" {
		t.Errorf("forwarder chosen: %s", got)
	}
	for _, in := range []NewPackage{{Forwarder: 9}, {Forwarder: 1, Clients: []int64{c.id}}} {
		if got := carrier(in); got == "debrid" || got == clientstest.Name {
			t.Errorf("%+v accepted", in)
		}
	}
}
