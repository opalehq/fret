package clients_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/clients/clientstest"
	"github.com/opalehq/fret/internal/events"
	"github.com/opalehq/fret/internal/secret"
	"github.com/opalehq/fret/internal/store"
)

type setup struct {
	t    *testing.T
	st   *store.Store
	fake *clientstest.Client
	s    *clients.Service
}

func start(t *testing.T) *setup {
	t.Helper()
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e := &setup{t: t, st: st, fake: clientstest.New()}
	e.s = e.service()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.s.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return e
}

func (e *setup) service() *clients.Service {
	box, _ := secret.New(make([]byte, 32))
	s, err := clients.New(context.Background(), clients.Options{
		Store: e.st, Box: box, Bus: events.New(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Drivers: []clients.Driver{e.fake},
		Tick:    2 * time.Millisecond, Busy: 5 * time.Millisecond, Retry: 5 * time.Millisecond, GoneAfter: 60 * time.Millisecond, Settle: time.Millisecond,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func ptr[T any](v T) *T { return &v }

func (e *setup) create() clients.View {
	e.t.Helper()
	v, err := e.s.Create(context.Background(), clients.Input{
		Driver: clientstest.Name, URL: ptr("http://nas:8080/"), Login: ptr("me"), Secret: ptr("hunter2"),
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (e *setup) wait(what string, ok func() bool) {
	e.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if ok() {
			return
		}
	}
	e.t.Fatalf("never happened: %s", what)
}

func TestCreateKeepsTheSecretEncrypted(t *testing.T) {
	e := start(t)
	v := e.create()
	if v.Status != clients.StatusOK || v.Version != "1.0" || v.URL != "http://nas:8080" || !v.HasSecret {
		t.Fatalf("unexpected view: %+v", v)
	}
	row, err := e.st.GetClient(context.Background(), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(row.Credentials), "hunter2") {
		t.Fatal("the password is stored in clear")
	}
	// After a restart, the client is opened with the same credentials.
	e.service()
	if c := e.fake.Conn(); c.Secret != "hunter2" || c.Login != "me" {
		t.Fatalf("credentials lost: %+v", c)
	}
}

func TestInvalidSettings(t *testing.T) {
	e := start(t)
	var input *clients.InputError
	for _, u := range []string{"", "nas:8080", "ftp://nas", "http://", "http://me:pw@nas", "http://nas/?a=1"} {
		_, err := e.s.Create(context.Background(), clients.Input{Driver: clientstest.Name, URL: &u})
		if !errors.As(err, &input) {
			t.Errorf("address %q: %v", u, err)
		}
	}
	if _, err := e.s.Create(context.Background(), clients.Input{Driver: "other", URL: ptr("http://nas")}); !errors.Is(err, clients.ErrUnknownDriver) {
		t.Errorf("unknown driver: %v", err)
	}
}

func TestNewAddressAsksForTheSecret(t *testing.T) {
	e := start(t)
	v := e.create()
	var input *clients.InputError
	if _, err := e.s.Update(context.Background(), v.ID, clients.Input{URL: ptr("http://elsewhere")}); !errors.As(err, &input) {
		t.Fatalf("the stored password may leave for another address: %v", err)
	}
	if _, err := e.s.Update(context.Background(), v.ID, clients.Input{Label: ptr("NAS")}); err != nil {
		t.Fatal(err)
	}
	if c := e.fake.Conn(); c.URL != "http://nas:8080" || c.Secret != "hunter2" {
		t.Fatalf("connection changed: %+v", c)
	}
}

func TestClientAwayThenBack(t *testing.T) {
	e := start(t)
	v := e.create()
	e.fake.Put(clients.Download{ID: "a", State: clients.StateDownloading})
	e.wait("the download is seen", func() bool { _, p := e.s.Lookup(v.ID, "a"); return p == clients.Present })

	e.fake.Fail(clients.ErrUnreachable)
	e.wait("the client is unreachable", func() bool { w, _ := e.s.Get(v.ID); return w.Status == clients.StatusUnreachable })
	time.Sleep(100 * time.Millisecond) // longer than GoneAfter
	if _, p := e.s.Lookup(v.ID, "a"); p != clients.Unknown {
		t.Fatalf("a client that is off says nothing about its downloads, got %v", p)
	}
	if e.s.Ready(v.ID) {
		t.Fatal("ready while unreachable")
	}

	// It comes back with a list that is still loading.
	e.fake.Hide(true)
	e.fake.Fail(nil)
	e.wait("the client is back", func() bool { return e.s.Ready(v.ID) })
	if _, p := e.s.Lookup(v.ID, "a"); p != clients.Unknown {
		t.Fatalf("a list still loading makes the download %v", p)
	}
	e.fake.Hide(false)
	e.wait("the download is seen again", func() bool { _, p := e.s.Lookup(v.ID, "a"); return p == clients.Present })

	e.fake.Drop("a")
	e.wait("the download is gone", func() bool { _, p := e.s.Lookup(v.ID, "a"); return p == clients.Gone })
}

func TestDisabledClientIsLeftAlone(t *testing.T) {
	e := start(t)
	v := e.create()
	v, err := e.s.Update(context.Background(), v.ID, clients.Input{Enabled: ptr(false)})
	if err != nil || v.Enabled || v.Status != clients.StatusUnknown {
		t.Fatalf("%+v, %v", v, err)
	}
	time.Sleep(30 * time.Millisecond)
	if v, _ = e.s.Get(v.ID); v.Status != clients.StatusUnknown {
		t.Fatalf("a disabled client was contacted: %s", v.Status)
	}
}

// localPath asks for the content of a download whose folder is dir for the client.
func (e *setup) localPath(id int64, dir string) (string, error) {
	e.fake.Deliver("x", clients.Content{Dir: dir})
	c, err := e.s.Content(context.Background(), id, "x")
	return c.Dir, err
}

func TestFoldersAreTranslated(t *testing.T) {
	e := start(t)
	v := e.create()
	_, err := e.s.Update(context.Background(), v.ID, clients.Input{Mappings: &[]clients.Mapping{
		{Client: "/downloads", Local: "/mnt/data"},
		{Client: "/downloads/films/", Local: "/mnt/films"},
		{Client: `D:\Torrents`, Local: "/mnt/win"},
		{Client: `\\nas\share`, Local: "/mnt/share"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"/downloads/a.mkv":          "/mnt/data/a.mkv",
		"/downloads":                "/mnt/data",
		"/downloads/films/b.mkv":    "/mnt/films/b.mkv",
		"/downloadsX/c.mkv":         "/downloadsX/c.mkv", // not under /downloads
		"/downloads/../etc/passwd":  "/etc/passwd",
		"/srv/d.mkv":                "/srv/d.mkv",
		`D:\Torrents\e\f.mkv`:       "/mnt/win/e/f.mkv",
		`d:\torrents\g.mkv`:         "/mnt/win/g.mkv",
		`\\nas\share\h.mkv`:         "/mnt/share/h.mkv",
		`/downloads/back\slash.mkv`: `/mnt/data/back\slash.mkv`,
	} {
		if got, err := e.localPath(v.ID, in); err != nil || got != filepath.FromSlash(want) {
			t.Errorf("%s: %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "relative/x", `E:\other\x`} {
		if got, err := e.localPath(v.ID, in); err == nil {
			t.Errorf("%q gave %q, want an error", in, got)
		}
	}
	var input *clients.InputError
	bad := []clients.Mapping{{Client: "downloads", Local: "/mnt"}}
	if _, err := e.s.Update(context.Background(), v.ID, clients.Input{Mappings: &bad}); !errors.As(err, &input) {
		t.Errorf("relative folder accepted: %v", err)
	}
}

func TestViewSaysWhatTheClientOffers(t *testing.T) {
	e := start(t)
	v := e.create()
	want := []clients.FilePriority{clients.FileNormal, clients.FileHigh, clients.FileMax}
	if !slices.Equal(v.Priorities, want) || v.EditPeers {
		t.Fatalf("priorities %v, edit peers %v", v.Priorities, v.EditPeers)
	}
}
