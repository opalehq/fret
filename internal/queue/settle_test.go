package queue

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/notify"
	"github.com/opalehq/fret/internal/store/db"
)

type fakeNotifier struct {
	mu      sync.Mutex
	reports []notify.Report
}

func (n *fakeNotifier) Enqueue(_ context.Context, _ *db.Queries, r notify.Report) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.reports = append(n.reports, r)
	return nil
}
func (n *fakeNotifier) Wake() {}
func (n *fakeNotifier) all() []notify.Report {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]notify.Report(nil), n.reports...)
}

func TestOneMessagePerShipment(t *testing.T) {
	ctx := context.Background()
	o := newOrigin(t, 2000)
	n := &fakeNotifier{}
	h := newHarnessWith(t, nil, "", nil, func(o *Options) { o.Notifier = n })
	wait := func(count int) []notify.Report {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if len(n.all()) >= count {
				break
			}
		}
		h.m.notifySettled(ctx) // one more pass: nothing else may come
		all := n.all()
		if len(all) != count {
			t.Fatalf("%d messages, want %d: %+v", len(all), count, all)
		}
		return all
	}

	// Two dead links and a delivery: a single message.
	p := h.add("", o.url("a.bin"), o.srv.URL+"/dead/b.bin", o.srv.URL+"/dead/c.bin")
	r := wait(1)[0]
	if r.ID != p.ID || r.Parcels != 3 || r.Delivered != 1 || r.Failed != 2 || r.Bytes != 2000 || len(r.Problems) != 2 || r.Problems[0].Reason != "offline" {
		t.Errorf("report = %+v", r)
	}

	// A link already in the warehouse is no news.
	h.add("", o.url("a.bin"))
	wait(1)

	// Sent back to the dock: a new outcome, a new message.
	if err := h.m.ResumeFile(ctx, p.Files[1].ID); err != nil {
		t.Fatal(err)
	}
	wait(2)

	// Held by the user: not a failure, the message waits for the release.
	h.add("", o.url("d.bin"))
	held, err := h.m.AddPackage(ctx, NewPackage{Links: []string{o.url("e.bin"), o.url("f.bin")}, Hold: true})
	if err != nil {
		t.Fatal(err)
	}
	wait(3)
	if err := h.m.ConfirmPackage(ctx, held.ID); err != nil {
		t.Fatal(err)
	}
	if r := wait(4)[3]; r.ID != held.ID || r.Delivered != 2 || r.Failed != 0 {
		t.Errorf("released = %+v", r)
	}

	// While an unpacking waits for its turn, the shipment is not over.
	h.m.hold(p.ID)
	if err := h.st.SetPackageNotify(ctx, db.SetPackageNotifyParams{Notify: 1, ID: p.ID}); err != nil {
		t.Fatal(err)
	}
	wait(4)
	if err := h.st.SetFileUnpack(ctx, db.SetFileUnpackParams{UnpackError: "wrong password", ID: p.Files[0].ID}); err != nil {
		t.Fatal(err)
	}
	h.m.release(p.ID)
	if r := wait(5)[4]; r.Delivered != 1 || r.NotUnpacked != 1 || r.Problems[0].Reason != "unpack" {
		t.Errorf("not unpacked = %+v", r)
	}
	h.waitStatus(p.Files[0].ID, core.StatusFinished)
}

func TestPlaced(t *testing.T) {
	p := db.Package{DestDir: "series/show"}
	files := []db.File{
		{Name: "a.mkv", Status: "finished"},
		{Name: "b.mkv", Status: "offline"},
		{Name: "c.mkv", Subdir: "Season 1/x", Status: "finished"},
		{Name: "d.mkv", Subdir: "Season 1", Status: "finished"},
		{Name: "e.rar", Status: "finished", Unpacked: 1},
		{Name: "f.rar", Status: "finished", UnpackError: "missing password"},
	}
	got := placed(p, files, []string{"series/show/e", "series/show/Season 1/g"})
	if want := []string{"a.mkv", "Season 1", "f.rar", "e"}; !slices.Equal(got, want) {
		t.Errorf("placed = %v, want %v", got, want)
	}
	if got := placed(db.Package{}, nil, []string{"film"}); !slices.Equal(got, []string{"film"}) {
		t.Errorf("at the root: %v", got)
	}
}
