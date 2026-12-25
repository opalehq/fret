package queue

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/events"
	"github.com/opalehq/fret/internal/store"
	"github.com/opalehq/fret/internal/store/db"
	"github.com/opalehq/fret/internal/transfer"
)

// statsManager is a dock that does not run, at a fixed time.
func statsManager(t *testing.T, now time.Time) (*Manager, *store.Store) {
	t.Helper()
	st, err := store.OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m, err := New(context.Background(), Options{
		Store: st, Bus: events.New(), Client: transfer.NewClient(testAgent), DownloadDir: t.TempDir(),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return m, st
}

func TestStatisticsBuckets(t *testing.T) {
	ctx := context.Background()
	// Two hours ahead of UTC: a delivery at 23:30 UTC belongs to the next day, and month, here.
	zone := time.FixedZone("test", 2*3600)
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, zone)
	m, st := statsManager(t, now)

	if s, err := m.Statistics(ctx, StatsAll); err != nil || s.Parcels != 0 || s.First != nil || s.Buckets == nil || len(s.Buckets) != 0 {
		t.Fatalf("without a delivery: %+v, %v", s, err)
	}
	if _, err := m.Statistics(ctx, "2w"); err == nil {
		t.Error("unknown period accepted")
	}

	deliver := func(at time.Time, hoster, debrid string, size int64) {
		t.Helper()
		if err := st.AddDelivery(ctx, db.AddDeliveryParams{DeliveredAt: at.Unix(), Hoster: hoster, Debrid: debrid, Bytes: size}); err != nil {
			t.Fatal(err)
		}
	}
	deliver(now, "mega", "", 100)
	deliver(time.Date(2026, 11, 30, 23, 30, 0, 0, time.UTC), "1fichier", "AllDebrid", 50) // December 1st here
	deliver(time.Date(2026, 11, 23, 0, 0, 0, 0, zone), "mega", "", 10)                    // first of the 30 days
	deliver(time.Date(2026, 11, 22, 23, 59, 0, 0, zone), "mega", "", 7)                   // just before them
	deliver(time.Date(2025, 12, 31, 12, 0, 0, 0, zone), "mega", "", 3)                    // before the 12 months

	s, err := m.Statistics(ctx, StatsMonth)
	if err != nil {
		t.Fatal(err)
	}
	if s.Unit != "day" || len(s.Buckets) != 30 || s.Parcels != 3 || s.Bytes != 160 {
		t.Fatalf("30 days: %s, %d buckets, %d parcels, %d bytes", s.Unit, len(s.Buckets), s.Parcels, s.Bytes)
	}
	if b := s.Buckets[0]; b.Start != "2026-11-23" || b.Parcels != 1 {
		t.Errorf("first day = %+v", b)
	}
	if b := s.Buckets[8]; b.Start != "2026-12-01" || b.Parcels != 1 || b.Bytes != 50 {
		t.Errorf("December 1st = %+v", b)
	}
	if b := s.Buckets[29]; b.Start != "2026-12-22" || b.Bytes != 100 {
		t.Errorf("today = %+v", b)
	}
	if len(s.Carriers) != 2 || s.Carriers[0] != (DeliveryCount{"mega", 2, 110}) {
		t.Errorf("carriers = %+v", s.Carriers)
	}
	if len(s.Forwarders) != 2 || s.Forwarders[1] != (DeliveryCount{"AllDebrid", 1, 50}) {
		t.Errorf("forwarders = %+v", s.Forwarders)
	}

	s, err = m.Statistics(ctx, StatsYear)
	if err != nil || s.Unit != "month" || len(s.Buckets) != 12 || s.Buckets[0].Start != "2026-01-01" || s.Parcels != 4 {
		t.Errorf("1 year = %+v, %v", s, err)
	}
	s, err = m.Statistics(ctx, StatsAll)
	if err != nil || s.Unit != "month" || len(s.Buckets) != 13 || s.First == nil || s.Buckets[0].Parcels != 1 || s.Parcels != 5 {
		t.Errorf("all = %+v, %v", s, err)
	}

	deliver(time.Date(2022, 6, 1, 0, 0, 0, 0, zone), "mega", "", 1)
	s, err = m.Statistics(ctx, StatsAll)
	if err != nil || s.Unit != "year" || len(s.Buckets) != 5 || s.Buckets[0].Start != "2022-01-01" || s.Buckets[4].Parcels != 4 {
		t.Errorf("all, by year = %+v, %v", s, err)
	}
}

// Santiago skips midnight on 2026-09-06: that day still has its own column.
func TestStatisticsWithoutMidnight(t *testing.T) {
	ctx := context.Background()
	zone, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skip("no time zone data")
	}
	for _, now := range []time.Time{
		time.Date(2026, 9, 20, 12, 0, 0, 0, zone),
		time.Date(2026, 10, 5, 12, 0, 0, 0, zone), // the 30 days start on the day without midnight
	} {
		m, st := statsManager(t, now)
		for _, at := range []time.Time{
			time.Date(2026, 9, 5, 22, 30, 0, 0, zone),
			time.Date(2026, 9, 6, 1, 30, 0, 0, zone),
		} {
			if err := st.AddDelivery(ctx, db.AddDeliveryParams{DeliveredAt: at.Unix(), Hoster: "mega", Bytes: 1}); err != nil {
				t.Fatal(err)
			}
		}
		s, err := m.Statistics(ctx, StatsMonth)
		if err != nil || len(s.Buckets) != 30 {
			t.Fatalf("%d buckets, %v", len(s.Buckets), err)
		}
		seen := map[string]int64{}
		var sum int64
		for _, b := range s.Buckets {
			if _, twice := seen[b.Start]; twice {
				t.Errorf("%s appears twice", b.Start)
			}
			seen[b.Start] = b.Parcels
			sum += b.Parcels
		}
		if seen["2026-09-06"] != 1 || sum != s.Parcels {
			t.Errorf("September 6th: %d parcels, columns %d, total %d", seen["2026-09-06"], sum, s.Parcels)
		}
	}
}

func TestStatisticsOutliveTheShipment(t *testing.T) {
	ctx := context.Background()
	o := newOrigin(t, 5000)
	h := newHarness(t, nil, "")
	p := h.add("", o.url("a.bin"), o.srv.URL+"/dead/b.bin")
	h.waitStatus(p.Files[0].ID, core.StatusFinished)
	h.waitStatus(p.Files[1].ID, core.StatusOffline)
	dup := h.add("", o.url("a.bin"))
	h.waitStatus(dup.Files[0].ID, core.StatusDuplicate)
	if err := h.m.DeletePackage(ctx, p.ID, FateDefault); err != nil {
		t.Fatal(err)
	}
	s, err := h.m.Statistics(ctx, StatsMonth)
	if err != nil || s.Parcels != 1 || s.Bytes != 5000 {
		t.Errorf("only the delivered parcel counts, even once removed: %+v, %v", s, err)
	}
}

// An unpacked archive goes through "finished" twice: it is delivered once.
func TestStatisticsCountAnArchiveOnce(t *testing.T) {
	srv := fixtures(t)
	h := newHarness(t, nil, "")
	p := h.add("box", srv.URL+"/volumes.7z.001", srv.URL+"/volumes.7z.002")
	for _, f := range p.Files {
		h.waitUnpacked(f.ID)
	}
	s, err := h.m.Statistics(context.Background(), StatsMonth)
	if err != nil || s.Parcels != 2 {
		t.Errorf("parcels = %d, %v", s.Parcels, err)
	}
}

func TestRecoveredDeliveryIsLogged(t *testing.T) {
	ctx := context.Background()
	o := newOrigin(t, 2000)
	h := newHarness(t, nil, "")
	a := h.add("", o.url("a.bin"))
	b := h.add("", o.url("b.bin"))
	h.waitStatus(a.Files[0].ID, core.StatusFinished)
	h.waitStatus(b.Files[0].ID, core.StatusFinished)
	h.stop()

	// As if Fret had stopped while a was inspected (not logged yet) and b unpacked (logged).
	if _, err := h.st.DB.Exec(`DELETE FROM deliveries`); err != nil {
		t.Fatal(err)
	}
	for id, status := range map[int64]core.Status{a.Files[0].ID: core.StatusVerifying, b.Files[0].ID: core.StatusExtracting} {
		if _, err := h.st.DB.Exec(`UPDATE files SET status = ? WHERE id = ?`, string(status), id); err != nil {
			t.Fatal(err)
		}
	}
	h2 := newHarness(t, h.st, h.root)
	h2.waitStatus(a.Files[0].ID, core.StatusFinished)
	h2.waitStatus(b.Files[0].ID, core.StatusFinished)
	s, err := h2.m.Statistics(ctx, StatsMonth)
	if err != nil || s.Parcels != 1 {
		t.Errorf("parcels = %d, %v", s.Parcels, err)
	}
	var in *InputError
	if _, err := h2.m.Statistics(ctx, ""); !errors.As(err, &in) {
		t.Errorf("no period: %v", err)
	}
}
