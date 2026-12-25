package queue

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/clients/clientstest"
	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/events"
	"github.com/opalehq/fret/internal/secret"
	"github.com/opalehq/fret/internal/store"
	"github.com/opalehq/fret/internal/store/db"
)

const magnet = "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=debian"

const dotTorrent = "d4:infod6:lengthi1e4:name1:a12:piece lengthi1e6:pieces0:ee"

// clientHarness is a dock with one fake client. restart stops Fret and starts it again on the same
// data, while the client goes on.
type clientHarness struct {
	*harness
	fake *clientstest.Client
	s    *clients.Service
	id   int64
	halt func()
	fw   *fakeForwarders // none if nil
}

func newClientHarness(t *testing.T) *clientHarness {
	t.Helper()
	return newHarnessOf(t, clientstest.New())
}

func newHarnessOf(t *testing.T, fake *clientstest.Client) *clientHarness {
	t.Helper()
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	c := &clientHarness{fake: fake}
	c.start(t, st, "")
	url := "http://nas:8080"
	v, err := c.s.Create(context.Background(), clients.Input{Driver: clientstest.Name, URL: &url})
	if err != nil {
		t.Fatal(err)
	}
	c.id = v.ID
	return c
}

func (c *clientHarness) start(t *testing.T, st *store.Store, root string) {
	t.Helper()
	box, _ := secret.New(make([]byte, 32))
	s, err := clients.New(context.Background(), clients.Options{
		Store: st, Box: box, Bus: events.New(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Drivers: []clients.Driver{c.fake},
		Tick:    2 * time.Millisecond, Busy: 5 * time.Millisecond, Retry: 5 * time.Millisecond, GoneAfter: 50 * time.Millisecond, Settle: 80 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	c.s = s
	c.harness = newHarnessWith(t, st, root, nil, func(o *Options) {
		o.Clients = s
		o.ClientInterval = 5 * time.Millisecond
		if c.fw != nil {
			o.Forwarders = c.fw
		}
	})
	stopped := false
	c.halt = func() {
		if !stopped {
			stopped = true
			c.stop()
			cancel()
			<-done
		}
	}
	t.Cleanup(c.halt)
}

func (c *clientHarness) restart() {
	c.halt()
	c.start(c.t, c.st, c.root)
}

func (c *clientHarness) entrust(link string) FileView {
	c.t.Helper()
	p, err := c.m.AddPackage(context.Background(), NewPackage{Clients: []int64{c.id}, Links: []string{link}})
	if err != nil {
		c.t.Fatal(err)
	}
	return p.Files[0]
}

func (c *clientHarness) file(id int64) FileView {
	c.t.Helper()
	d, err := c.m.Detail(context.Background(), id)
	if err != nil {
		c.t.Fatal(err)
	}
	return d.File
}

func TestEntrustedParcelTakesNoDoor(t *testing.T) {
	c := newClientHarness(t)
	f := c.entrust(magnet)
	c.waitStatus(f.ID, core.StatusDownloading)
	if a := c.m.State().Active; a != 0 {
		t.Fatalf("%d busy doors, want none", a)
	}
	remote := c.file(f.ID).RemoteID
	c.fake.Put(clients.Download{ID: remote, Name: "debian", Size: 1000, Received: 400, Speed: 50, State: clients.StateDownloading})
	c.waitReceived(f.ID, 400)
	v := c.file(f.ID)
	if v.Name != "debian" || v.Size != 1000 || v.Speed != 50 || v.Hoster != clientstest.Name {
		t.Fatalf("the parcel does not follow its client: %+v", v)
	}
	if p, _ := c.m.packageWithFiles(context.Background(), f.PackageID); p.Name != "debian" {
		t.Fatalf("shipment named %q", p.Name)
	}
}

// The speed of the dock counts what the clients download, as long as they do.
func TestTotalSpeedCountsEntrustedParcels(t *testing.T) {
	c := newClientHarness(t)
	f := c.entrust(magnet)
	c.waitStatus(f.ID, core.StatusDownloading)
	d := clients.Download{ID: c.file(f.ID).RemoteID, Name: "debian", Size: 1000, Received: 400, Speed: 50, State: clients.StateDownloading}
	total := func(want int64) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); c.m.State().Speed != want; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("total speed %d, want %d", c.m.State().Speed, want)
			}
		}
	}
	c.fake.Put(d)
	total(50)
	c.fake.Fail(clients.ErrUnreachable)
	total(0)
	if v := c.file(f.ID); v.Status != core.StatusDownloading || v.Speed != 0 || v.Received != 400 {
		t.Fatalf("while the client is away: %+v", v)
	}
	c.fake.Fail(nil)
	total(50)
	if err := c.m.PauseFile(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	total(0)
}

func TestEntrustedWaitsForItsClient(t *testing.T) {
	c := newClientHarness(t)
	c.fake.Fail(clients.ErrUnreachable)
	f := c.entrust(magnet)
	p, err := c.m.AddPackage(context.Background(), NewPackage{Clients: []int64{c.id}, Files: []NewFile{{Name: "a.torrent", Data: []byte(dotTorrent)}}})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	c.restart() // the content of the .torrent must survive too
	time.Sleep(50 * time.Millisecond)
	for _, id := range []int64{f.ID, p.Files[0].ID} {
		if s := c.status(id); s != core.StatusQueued {
			t.Fatalf("file %d is %s while the client is off", id, s)
		}
	}
	c.fake.Fail(nil)
	c.waitStatus(f.ID, core.StatusDownloading)
	c.waitStatus(p.Files[0].ID, core.StatusDownloading)
	if n := c.fake.Adds(); n != 2 {
		t.Fatalf("%d downloads added, want 2", n)
	}
}

func TestLostAnswerAddsNothingTwice(t *testing.T) {
	c := newClientHarness(t)
	c.fake.LoseNextAdd()
	f := c.entrust(magnet)
	c.waitStatus(f.ID, core.StatusDownloading)
	if n := c.fake.Adds(); n != 1 {
		t.Fatalf("%d downloads added, want 1", n)
	}
	if h := c.history(f.ID); !slices.Contains(h[1:], string(core.StatusQueued)) {
		t.Fatalf("the lost answer is not in the history: %v", h)
	}
}

func TestRestartAndClientOffLoseNothing(t *testing.T) {
	c := newClientHarness(t)
	f := c.entrust(magnet)
	c.waitStatus(f.ID, core.StatusDownloading)
	remote := c.file(f.ID).RemoteID
	steps := len(c.history(f.ID))

	c.fake.Fail(clients.ErrUnreachable)
	c.restart()
	time.Sleep(120 * time.Millisecond) // longer than GoneAfter
	if s := c.status(f.ID); s != core.StatusDownloading {
		t.Fatalf("status %s while the client is off", s)
	}
	c.fake.Hide(true) // back, but still loading its list
	c.fake.Fail(nil)
	time.Sleep(20 * time.Millisecond)
	c.fake.Hide(false)
	c.fake.Put(clients.Download{ID: remote, Name: "debian", Size: 1000, Received: 900, State: clients.StateDownloading})
	c.waitReceived(f.ID, 900)
	if c.status(f.ID) != core.StatusDownloading || c.fake.Adds() != 1 {
		t.Fatalf("status %s, %d added", c.status(f.ID), c.fake.Adds())
	}
	if n := len(c.history(f.ID)); n != steps {
		t.Fatalf("%d steps written for nothing", n-steps)
	}
}

func TestRemovedInTheClientThenSentAgain(t *testing.T) {
	c := newClientHarness(t)
	f := c.entrust(magnet)
	c.waitStatus(f.ID, core.StatusDownloading)
	c.fake.Drop(c.file(f.ID).RemoteID)
	c.waitStatus(f.ID, core.StatusOffline)
	if err := c.m.ResumeFile(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	c.waitStatus(f.ID, core.StatusDownloading)
	if n := c.fake.Adds(); n != 2 {
		t.Fatalf("%d downloads added, want 2", n)
	}
}

func TestPauseAndResumeOnBothSides(t *testing.T) {
	c := newClientHarness(t)
	ctx := context.Background()
	f := c.entrust(magnet)
	c.waitStatus(f.ID, core.StatusDownloading)
	remote := c.file(f.ID).RemoteID
	inClient := func(want clients.State) {
		t.Helper()
		if d, _ := c.fake.Get(remote); d.State != want {
			t.Fatalf("%s in the client, want %s", d.State, want)
		}
	}

	if err := c.m.PauseFile(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	inClient(clients.StatePaused)
	time.Sleep(60 * time.Millisecond)
	if s := c.status(f.ID); s != core.StatusPaused {
		t.Fatalf("released by itself: %s", s)
	}
	if err := c.m.ResumeFile(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	c.waitStatus(f.ID, core.StatusDownloading)
	inClient(clients.StateDownloading)

	if err := c.fake.Pause(ctx, remote); err != nil {
		t.Fatal(err)
	}
	c.waitStatus(f.ID, core.StatusPaused)
	if _, err := c.fake.Resume(ctx, remote); err != nil {
		t.Fatal(err)
	}
	c.waitStatus(f.ID, core.StatusDownloading)

	// Holding needs the client: Fret does not pretend.
	c.fake.Fail(clients.ErrUnreachable)
	if err := c.m.PauseFile(ctx, f.ID); !errors.Is(err, clients.ErrUnreachable) {
		t.Fatalf("pause with the client off: %v", err)
	}
	if s := c.status(f.ID); s != core.StatusDownloading {
		t.Fatalf("status %s", s)
	}
}

func TestLateReadingsUndoNothing(t *testing.T) {
	c := newClientHarness(t)
	ctx := context.Background()
	f := c.entrust(magnet)
	c.waitStatus(f.ID, core.StatusDownloading)
	time.Sleep(100 * time.Millisecond)
	c.fake.Lag(50 * time.Millisecond)

	if err := c.m.PauseFile(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if d, _ := c.fake.Get(c.file(f.ID).RemoteID); c.status(f.ID) != core.StatusPaused || d.State != clients.StatePaused {
		t.Fatalf("the pause was undone: %s, %s in the client", c.status(f.ID), d.State)
	}
	if err := c.m.ResumeFile(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	c.waitStatus(f.ID, core.StatusDownloading)
	steps := len(c.history(f.ID))
	time.Sleep(200 * time.Millisecond)
	if n := len(c.history(f.ID)); n != steps {
		t.Fatalf("held and released again: %v", c.history(f.ID))
	}
}

func TestClientErrorHoldsTheParcel(t *testing.T) {
	c := newClientHarness(t)
	f := c.entrust(magnet)
	c.waitStatus(f.ID, core.StatusDownloading)
	remote := c.file(f.ID).RemoteID
	c.fake.Put(clients.Download{ID: remote, State: clients.StateError, Error: "disk full"})
	c.waitStatus(f.ID, core.StatusPaused)
	if e := c.file(f.ID).Error; e != "disk full" {
		t.Fatalf("reason %q", e)
	}
	c.fake.Put(clients.Download{ID: remote, State: clients.StateDownloading})
	c.waitStatus(f.ID, core.StatusDownloading)
}

func TestRefusedHandOverIsHeld(t *testing.T) {
	c := newClientHarness(t)
	c.fake.FailAdd(clients.ErrRejected)
	f := c.entrust(magnet)
	c.waitStatus(f.ID, core.StatusPaused)
	if c.file(f.ID).Error == "" {
		t.Fatal("no reason given")
	}

	// A client that answers everything but the hand-over is not asked for ever.
	c.fake.FailAdd(clients.ErrUnreachable)
	if err := c.m.ResumeFile(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	c.waitStatus(f.ID, core.StatusQueued)
	c.waitStatus(f.ID, core.StatusPaused)

	c.fake.FailAdd(nil)
	if err := c.m.ResumeFile(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	c.waitStatus(f.ID, core.StatusDownloading)
}

func TestDeletingAnEntrustedParcel(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		fate          Fate
		held, deleted bool
	}{{FateDefault, false, false}, {FateFiles, false, true}, {FateKeep, true, false}} {
		c := newClientHarness(t)
		f := c.entrust(magnet)
		c.waitStatus(f.ID, core.StatusDownloading)
		remote := c.file(f.ID).RemoteID

		// The client is off: only "keep" can be done, the parcel stays otherwise.
		if tc.fate != FateKeep {
			c.fake.Fail(clients.ErrUnreachable)
			if err := c.m.DeletePackage(ctx, f.PackageID, tc.fate); !errors.Is(err, clients.ErrUnreachable) {
				t.Fatalf("%q with the client off: %v", tc.fate, err)
			}
			if c.status(f.ID) != core.StatusDownloading {
				t.Fatalf("%q: parcel lost", tc.fate)
			}
			c.fake.Fail(nil)
		}
		if err := c.m.DeleteFile(ctx, f.ID, tc.fate); err != nil {
			t.Fatal(err)
		}
		if _, ok := c.fake.Get(remote); ok != tc.held {
			t.Errorf("%q: held by the client: %v", tc.fate, ok)
		}
		if got := slices.Contains(c.fake.Deleted(), remote); got != tc.deleted {
			t.Errorf("%q: files deleted: %v", tc.fate, got)
		}
	}
}

func TestTakeCharge(t *testing.T) {
	c := newClientHarness(t)
	ctx := context.Background()
	c.fake.Put(clients.Download{ID: "x", Name: "ubuntu", Size: 500, Received: 100, State: clients.StatePaused})
	var p PackageView
	var err error
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if p, err = c.m.TakeCharge(ctx, c.id, "x", NewPackage{}); !errors.Is(err, ErrNotFound) {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.TakeCharge(ctx, c.id, "x", NewPackage{}); !errors.Is(err, ErrTaken) {
		t.Fatalf("taken twice: %v", err)
	}
	f := p.Files[0]
	if p.Name != "ubuntu" || f.Size != 500 || f.RemoteID != "x" {
		t.Fatalf("unexpected shipment: %+v", p)
	}
	c.waitStatus(f.ID, core.StatusPaused) // held in the client: taking charge does not release it
	if d, _ := c.fake.Get("x"); d.State != clients.StatePaused {
		t.Fatalf("released in the client: %s", d.State)
	}

	// Without a link, a download removed from the client cannot come back.
	c.fake.Drop("x")
	c.waitStatus(f.ID, core.StatusOffline)
	if err := c.m.ResumeFile(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	c.waitStatus(f.ID, core.StatusOffline)
	if c.fake.Adds() != 0 {
		t.Fatal("something was added")
	}
}

func TestClientInUseIsKept(t *testing.T) {
	c := newClientHarness(t)
	ctx := context.Background()
	f := c.entrust(magnet)
	c.waitStatus(f.ID, core.StatusDownloading)
	if err := c.s.Delete(ctx, c.id); !errors.Is(err, clients.ErrInUse) {
		t.Fatalf("deleted while carrying a parcel: %v", err)
	}
	if err := c.m.DeleteFile(ctx, f.ID, FateDefault); err != nil {
		t.Fatal(err)
	}
	if err := c.s.Delete(ctx, c.id); err != nil {
		t.Fatal(err)
	}
	var input *InputError
	if _, err := c.m.AddPackage(ctx, NewPackage{Clients: []int64{c.id}, Links: []string{magnet}}); !errors.As(err, &input) {
		t.Fatalf("entrusted to a deleted client: %v", err)
	}
}

func TestOneShipmentThroughDoorsAndClient(t *testing.T) {
	c := newClientHarness(t)
	o := newOrigin(t, 1000)
	p, err := c.m.AddPackage(context.Background(), NewPackage{
		Links: []string{o.url("a.bin") + "\n" + magnet},
		Files: []NewFile{{Name: "x.torrent", Data: []byte(dotTorrent)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Files) != 3 || p.Files[0].ClientID != 0 || p.Files[1].ClientID != c.id || p.Files[2].ClientID != c.id {
		t.Fatalf("unexpected parcels: %+v", p.Files)
	}
	c.waitStatus(p.Files[0].ID, core.StatusFinished)
	c.waitStatus(p.Files[1].ID, core.StatusDownloading)
	c.waitStatus(p.Files[2].ID, core.StatusDownloading)
}

func TestInvalidTorrentsAreRefused(t *testing.T) {
	c := newClientHarness(t)
	var input *InputError
	for _, in := range []NewPackage{
		{Links: []string{"magnet:?xt=urn:btih:123"}},
		{Files: []NewFile{{Name: "page.torrent", Data: []byte("<html>")}}},
	} {
		if _, err := c.m.AddPackage(context.Background(), in); !errors.As(err, &input) {
			t.Errorf("%+v: %v", in, err)
		}
	}
}

func TestMagnetWithoutClient(t *testing.T) {
	h := newHarness(t, nil, "")
	o := newOrigin(t, 10)
	var input *InputError
	if _, err := h.m.AddPackage(context.Background(), NewPackage{Links: []string{magnet}}); !errors.As(err, &input) {
		t.Fatalf("magnet alone: %v", err)
	}
	p, err := h.m.AddPackage(context.Background(), NewPackage{Links: []string{magnet, o.url("a.bin")}})
	if err != nil || len(p.Files) != 1 {
		t.Fatalf("%+v, %v", p, err)
	}
}

func TestSameTorrentTwiceIsADuplicate(t *testing.T) {
	c := newClientHarness(t)
	f := c.entrust(magnet)
	c.waitStatus(f.ID, core.StatusDownloading)
	c.fake.SameAs(c.file(f.ID).RemoteID) // another link to the torrent the client has
	other := c.entrust(magnet + "&tr=udp%3A%2F%2Ftracker")
	c.waitStatus(other.ID, core.StatusDuplicate)
	if err := c.m.DeleteFile(context.Background(), other.ID, FateDefault); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.fake.Get(c.file(f.ID).RemoteID); !ok {
		t.Fatal("deleting the duplicate removed the torrent")
	}
}

// A parcel whose files are to be chosen waits in its client, then leaves when released.
func TestFilesChosenBeforeDeparture(t *testing.T) {
	for name, deaf := range map[string]bool{"held by the client": false, "held by Fret": true} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			c := newClientHarness(t)
			if deaf {
				c.fake.IgnoreHold()
			}
			p, err := c.m.AddPackage(ctx, NewPackage{Clients: []int64{c.id}, Links: []string{magnet}, Choose: true})
			if err != nil {
				t.Fatal(err)
			}
			id := p.Files[0].ID
			c.waitStatus(id, core.StatusPaused)
			f := c.file(id)
			if d, _ := c.fake.Get(f.RemoteID); !f.Choosing || d.State != clients.StatePaused {
				t.Fatalf("not held for a choice: %+v, %+v", f, d)
			}
			c.restart()
			c.fake.SetContent(f.RemoteID, clients.Content{Files: []clients.File{
				{Index: 0, Path: "a", Priority: clients.FileNormal, Wanted: true}, {Index: 1, Path: "b", Priority: clients.FileNormal, Wanted: true},
			}})
			skip := func(files ...int) error {
				var l []clients.FileChoice
				for _, i := range files {
					l = append(l, clients.FileChoice{Index: i, Priority: clients.FileSkip})
				}
				return c.s.ChooseFiles(ctx, c.id, f.RemoteID, l)
			}
			var input *clients.InputError
			if err := skip(0, 1); !errors.As(err, &input) {
				t.Fatalf("a download without any file: %v", err)
			}
			if err := skip(7); !errors.As(err, &input) {
				t.Fatalf("unknown file: %v", err)
			}
			if err := skip(1); err != nil {
				t.Fatal(err)
			}
			if err := c.m.ResumeFile(ctx, id); err != nil {
				t.Fatal(err)
			}
			c.waitStatus(id, core.StatusDownloading)
			time.Sleep(200 * time.Millisecond)
			if f := c.file(id); f.Status != core.StatusDownloading || f.Choosing {
				t.Fatalf("held again after the choice: %+v", f)
			}
			if err := c.m.CheckChoosable(ctx, c.id, f.RemoteID); err != nil {
				t.Fatal(err)
			}
			if err := c.st.SetFileStatus(ctx, db.SetFileStatusParams{Status: "finished", ID: id}); err != nil {
				t.Fatal(err)
			}
			if err := c.m.CheckChoosable(ctx, c.id, f.RemoteID); !errors.Is(err, ErrPlaced) {
				t.Fatalf("a stored parcel changes its files: %v", err)
			}
		})
	}
}
