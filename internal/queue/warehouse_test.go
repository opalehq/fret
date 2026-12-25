package queue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/opalehq/fret/internal/core"
)

// age moves the last change of a package's files back by the given number of seconds.
func (h *harness) age(pkgID, seconds int64) {
	h.t.Helper()
	if _, err := h.st.DB.Exec(`UPDATE files SET updated_at = updated_at - ? WHERE package_id = ?`, seconds, pkgID); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) setStoreAfter(hours int) {
	h.t.Helper()
	s := h.m.Settings()
	s.StoreAfter = hours
	if _, err := h.m.UpdateSettings(context.Background(), s); err != nil {
		h.t.Fatal(err)
	}
}

func onDock(t *testing.T, m *Manager, id int64) bool {
	t.Helper()
	snap, err := m.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range snap.Packages {
		if p.ID == id {
			return true
		}
	}
	return false
}

func TestStoreDeliveredShipments(t *testing.T) {
	ctx := context.Background()
	o := newOrigin(t, 50_000)
	h := newHarness(t, nil, "")
	h.setStoreAfter(1)

	done := h.add("films", o.url("a.mkv"))
	returned := h.add("", o.srv.URL+"/dead/b.mkv")
	h.waitStatus(done.Files[0].ID, core.StatusFinished)
	h.waitStatus(returned.Files[0].ID, core.StatusOffline)

	// Delivered less than an hour ago: it stays on the dock.
	h.m.storeDue(ctx)
	if !onDock(t, h.m, done.ID) {
		t.Fatal("stored before the delay")
	}
	// A shipment with a return to sender is never stored.
	if err := h.m.StorePackage(ctx, returned.ID); !errors.Is(err, ErrNotStorable) {
		t.Errorf("storing a shipment with a return: %v", err)
	}

	stored := h.bus.Subscribe(16)
	defer stored.Close()
	h.age(done.ID, 2*3600)
	h.age(returned.ID, 2*3600)
	h.m.storeDue(ctx)
	if onDock(t, h.m, done.ID) {
		t.Fatal("still on the dock after the delay")
	}
	if !onDock(t, h.m, returned.ID) {
		t.Error("the shipment with a return left the dock")
	}
	gotEvent := false
	for len(stored.C) > 0 {
		if ev := <-stored.C; ev.Type == EventPackageStored {
			gotEvent = true
		}
	}
	if !gotEvent {
		t.Error("no package.stored event")
	}

	// The register: search by name (any case), by parcel number, by carrier, and paging.
	for _, c := range []struct {
		q    WarehouseQuery
		want int64
	}{
		{WarehouseQuery{}, 1},
		{WarehouseQuery{Text: "A.MKV"}, 1},
		{WarehouseQuery{Text: core.ParcelNumber(done.Files[0].ID)}, 1},
		{WarehouseQuery{Text: "nothing like it"}, 0},
		{WarehouseQuery{Hoster: "other.example"}, 0},
	} {
		page, err := h.m.Warehouse(ctx, c.q)
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != c.want || int64(len(page.Packages)) != c.want {
			t.Errorf("%+v: total %d, %d shipments, want %d", c.q, page.Total, len(page.Packages), c.want)
		}
	}
	page, _ := h.m.Warehouse(ctx, WarehouseQuery{})
	if p := page.Packages[0]; p.StoredAt == nil || len(p.Files) != 1 || p.Files[0].Status != core.StatusFinished {
		t.Errorf("stored shipment = %+v", p)
	}
	if page, _ := h.m.Warehouse(ctx, WarehouseQuery{Offset: 1}); len(page.Packages) != 0 || page.Total != 1 {
		t.Errorf("second page = %+v", page)
	}

	stock, err := h.m.Stock(ctx, "/downloads")
	if err != nil {
		t.Fatal(err)
	}
	if stock.Stored.Shipments != 1 || stock.Stored.Parcels != 1 || stock.Stored.Bytes != 50_000 {
		t.Errorf("stored = %+v", stock.Stored)
	}
	if stock.Week.Parcels != 1 || stock.Week.Bytes != 50_000 {
		t.Errorf("this week = %+v", stock.Week)
	}
	if len(stock.Dirs) != 1 || stock.Dirs[0].Dir != "films" {
		t.Errorf("folders = %+v", stock.Dirs)
	}
}

func TestStoreNeverThenByHand(t *testing.T) {
	ctx := context.Background()
	o := newOrigin(t, 1000)
	h := newHarness(t, nil, "")
	h.setStoreAfter(0)

	p := h.add("", o.url("a.bin"))
	h.waitStatus(p.Files[0].ID, core.StatusFinished)
	h.age(p.ID, 365*24*3600)
	h.m.storeDue(ctx)
	if !onDock(t, h.m, p.ID) {
		t.Fatal("stored although the delay is 0 (never)")
	}
	n, err := h.m.StoreDelivered(ctx)
	if err != nil || n != 1 || onDock(t, h.m, p.ID) {
		t.Fatalf("store by hand: %d, %v", n, err)
	}
	// Storing again is harmless.
	if err := h.m.StorePackage(ctx, p.ID); err != nil {
		t.Errorf("storing a stored shipment: %v", err)
	}
	if err := h.m.StorePackage(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown shipment: %v", err)
	}
}

func TestDeletePackageFiles(t *testing.T) {
	ctx := context.Background()
	srv := fixtures(t)
	h := newHarness(t, nil, "")

	// A split 7z delivered into "box", then unpacked there.
	p := h.add("box", srv.URL+"/volumes.7z.001", srv.URL+"/volumes.7z.002")
	for _, f := range p.Files {
		if fv := h.waitUnpacked(f.ID); !fv.Unpacked {
			t.Fatalf("not unpacked: %+v", fv)
		}
	}
	// The same link in another shipment is "already in the warehouse": it points at p's file.
	dup := h.add("", srv.URL+"/volumes.7z.001")
	h.waitStatus(dup.Files[0].ID, core.StatusDuplicate)
	if err := h.m.DeletePackageFiles(ctx, dup.ID, FateDefault); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h.root, "box", "volumes.7z.001")); err != nil {
		t.Fatal("deleting a duplicate removed the other shipment's file")
	}

	if err := os.WriteFile(filepath.Join(h.root, "keep.txt"), []byte("not Fret's"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.m.DeletePackageFiles(ctx, p.ID, FateDefault); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h.root, "box")); !os.IsNotExist(err) {
		entries, _ := os.ReadDir(filepath.Join(h.root, "box"))
		t.Errorf("box should be gone (archives and unpacked files deleted), left: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(h.root, "keep.txt")); err != nil {
		t.Error("a file outside the shipment was deleted")
	}
	if _, err := h.st.GetPackage(ctx, p.ID); err == nil {
		t.Error("the shipment is still registered")
	}
}

func TestForgetOldShipments(t *testing.T) {
	ctx := context.Background()
	o := newOrigin(t, 3000)
	h := newHarness(t, nil, "")
	h.setStoreAfter(0)

	old := h.add("films", o.url("old.bin"))
	recent := h.add("", o.url("recent.bin"))
	moving := h.add("", o.url("moving.bin"))
	failed := h.add("", o.url("failed.bin"))
	waiting := h.add("", o.url("waiting.bin"))
	dock := h.add("", o.url("dock.bin"))
	all := []PackageView{old, recent, moving, failed, waiting, dock}
	for _, p := range all {
		h.waitStatus(p.Files[0].ID, core.StatusFinished)
	}
	for _, p := range all[:5] {
		if err := h.m.StorePackage(ctx, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := h.st.DB.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE packages SET stored_at = stored_at - 31 * 86400 WHERE id IN (?, ?, ?, ?)`, old.ID, moving.ID, failed.ID, waiting.ID)
	exec(`UPDATE packages SET created_at = created_at - 90 * 86400 WHERE id = ?`, dock.ID)
	exec(`UPDATE files SET status = 'extracting' WHERE id = ?`, moving.Files[0].ID)
	exec(`UPDATE files SET unpack_error = 'wrong password' WHERE id = ?`, failed.Files[0].ID)
	h.m.hold(waiting.ID) // as while a request waits for the unpacker

	known := func(p PackageView) bool {
		_, err := h.st.GetPackage(ctx, p.ID)
		return err == nil
	}
	// Never, the default: nothing leaves the register.
	h.m.forgetDue(ctx)
	if !known(old) {
		t.Fatal("forgotten although the delay is 0 (never)")
	}

	events := h.bus.Subscribe(64)
	defer events.Close()
	s := h.m.Settings()
	s.ForgetAfter = 30
	if _, err := h.m.UpdateSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	h.m.forgetDue(ctx)
	if known(old) {
		t.Error("still in the register after the delay")
	}
	for name, p := range map[string]PackageView{"recent": recent, "being unpacked": moving, "failed to unpack": failed, "waiting for the unpacker": waiting, "on the dock": dock} {
		if !known(p) {
			t.Errorf("%s shipment forgotten", name)
		}
	}
	assertFile(t, filepath.Join(h.root, "films", "old.bin"), o.data)
	if s, err := h.m.Statistics(ctx, StatsMonth); err != nil || s.Parcels != 6 {
		t.Errorf("the statistics changed: %+v, %v", s, err)
	}
	cleaned := 0
	for len(events.C) > 0 {
		if ev := <-events.C; ev.Type == EventCleaned {
			cleaned++
		}
	}
	if cleaned != 1 {
		t.Errorf("%d warehouse.cleaned events, want 1", cleaned)
	}

	// Once unpacked, it leaves like the others.
	h.m.release(waiting.ID)
	h.m.forgetDue(ctx)
	if known(waiting) {
		t.Error("still in the register once released")
	}

	s.ForgetAfter = -1
	var bad *SettingsError
	if _, err := h.m.UpdateSettings(ctx, s); !errors.As(err, &bad) {
		t.Errorf("negative delay: %v", err)
	}
}
