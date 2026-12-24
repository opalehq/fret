package queue

import (
	"context"
	"crypto/rand"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/transfer"
	"github.com/opalehq/fret/internal/transfer/testserver"
)

func quickEngine(o *Options) {
	o.Client.RetryBase = 5 * time.Millisecond
	o.Client.WidenAfter = 20 * time.Millisecond
}

// The next parcels of a service start below the limit it has shown.
func TestLimitLearnedForNextParcels(t *testing.T) {
	data := make([]byte, 1<<20)
	_, _ = rand.Read(data)
	srv := testserver.New(t, data, testserver.Config{Rates: []int64{4 << 20}, MaxConns: 2, RefuseStatus: http.StatusForbidden})
	h := newHarnessWith(t, nil, "", nil, quickEngine)
	first := h.add("one", srv.URL).Files[0].ID
	h.waitStatus(first, core.StatusFinished)
	assertFile(t, filepath.Join(h.root, "one", "file.bin"), data)
	refused := srv.Stats().Refused
	if refused == 0 || h.m.limits.get("127.0.0.1", time.Now()) != 2 {
		t.Fatalf("%d refusals, limits %+v", refused, h.m.limits.by)
	}

	second := h.add("two", srv.URL+"?again").Files[0].ID
	h.waitStatus(second, core.StatusFinished)
	assertFile(t, filepath.Join(h.root, "two", "file.bin"), data)
	f, _ := h.st.GetFile(context.Background(), first)
	if f.Attempts != 0 {
		t.Errorf("the refusals cost %d attempts", f.Attempts)
	}
	d, err := h.m.Detail(context.Background(), second)
	if err != nil || len(d.Segments) != 0 {
		t.Errorf("segments left after the delivery: %+v, %v", d.Segments, err)
	}
	if n := h.m.connections(transfer.Info{Size: int64(len(data)), AcceptRanges: true}, 0, "127.0.0.1"); n != 2 {
		t.Errorf("%d connections for the next parcel, want 2", n)
	}
}

func TestHostLimitsExpire(t *testing.T) {
	var l hostLimits
	now := time.Now()
	l.learn("a", 3, now)
	if l.get("a", now.Add(23*time.Hour)) != 3 || l.get("a", now.Add(25*time.Hour)) != 0 || l.get("b", now) != 0 {
		t.Errorf("limits: %+v", l.by)
	}
}

// Segments split during the transfer are saved with it: a pause then a restart lose nothing.
func TestSplitSegmentsSurviveRestart(t *testing.T) {
	data := make([]byte, 3<<20)
	_, _ = rand.Read(data)
	srv := testserver.New(t, data, testserver.Config{Rates: []int64{200_000, 4 << 20}})
	h := newHarnessWith(t, nil, "", nil, quickEngine)
	id := h.add("", srv.URL).Files[0].ID
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if d, err := h.m.Detail(context.Background(), id); err == nil && len(d.Segments) > 4 {
			break
		}
	}
	h.stop()
	saved, err := h.st.ListSegments(context.Background(), id)
	if err != nil || len(saved) <= 4 {
		t.Fatalf("%d segments saved, want more than 4 (%v)", len(saved), err)
	}
	var covered, received int64
	for _, s := range saved {
		covered += s.End - s.Start + 1
		received += s.Received
	}
	f, _ := h.st.GetFile(context.Background(), id)
	if covered != int64(len(data)) || received != f.Received {
		t.Fatalf("saved segments cover %d bytes, %d received, parcel %d", covered, received, f.Received)
	}

	srv.Set(func(c *testserver.Config) { c.Rates = nil })
	sent := srv.Stats().Sent
	h2 := newHarnessWith(t, h.st, h.root, nil, quickEngine)
	h2.waitStatus(id, core.StatusFinished)
	assertFile(t, filepath.Join(h.root, "file.bin"), data)
	if again := srv.Stats().Sent - sent; again > int64(len(data))-received+256<<10 {
		t.Errorf("%d bytes sent again for %d missing", again, int64(len(data))-received)
	}
}
