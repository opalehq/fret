package queue

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/disk"
	"github.com/opalehq/fret/internal/store/db"
)

// The warehouse: a shipment whose parcels are all delivered (or already in the warehouse) leaves the
// dock and is stored, automatically after Settings.StoreAfter hours or on request. The dock then only
// shows work in progress; the warehouse keeps the register of deliveries.

// storeDue stores the shipments delivered for longer than the storing delay.
func (m *Manager) storeDue(ctx context.Context) {
	hours := m.Settings().StoreAfter
	if hours <= 0 {
		return
	}
	rows, err := m.st.ListStorable(ctx)
	if err != nil {
		m.log.Error("warehouse: listing delivered shipments", "err", err)
		return
	}
	limit := m.now().Add(-time.Duration(hours) * time.Hour).Unix()
	for _, r := range rows {
		if r.LastChange <= limit {
			m.store(ctx, r.ID)
		}
	}
}

// StorePackage stores a delivered shipment now.
func (m *Manager) StorePackage(ctx context.Context, id int64) error {
	p, err := m.st.GetPackage(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if p.StoredAt > 0 {
		return nil // already stored
	}
	rows, err := m.st.ListStorable(ctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.ID == id {
			m.store(ctx, id)
			return nil
		}
	}
	return ErrNotStorable
}

// StoreDelivered stores every delivered shipment now and returns how many left the dock.
func (m *Manager) StoreDelivered(ctx context.Context) (int, error) {
	rows, err := m.st.ListStorable(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rows {
		if m.store(ctx, r.ID) {
			n++
		}
	}
	return n, nil
}

func (m *Manager) store(ctx context.Context, id int64) bool {
	m.statusMu.Lock()
	n, err := m.st.StorePackage(ctx, db.StorePackageParams{StoredAt: m.now().Unix(), ID: id})
	m.statusMu.Unlock()
	if err != nil {
		m.log.Error("warehouse: storing a shipment", "package", id, "err", err)
		return false
	}
	if n == 0 {
		return false
	}
	m.log.Info("shipment stored in the warehouse", "package", id)
	m.bus.Publish(EventPackageStored, map[string]int64{"id": id})
	return true
}

// forgetDue cleans the register up: it forgets the shipments stored for longer than
// Settings.ForgetAfter days. Their files stay in the warehouse and their deliveries in the statistics.
// A shipment is kept while a parcel is not delivered (sent again, damaged), its unpacking failed, or
// it is being unpacked or deleted, a request still waiting for the unpacker included.
func (m *Manager) forgetDue(ctx context.Context) {
	days := m.Settings().ForgetAfter
	if days <= 0 {
		return
	}
	limit := m.now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	m.statusMu.Lock()
	m.mu.Lock()        // no package becomes busy during the deletion
	keep := []int64{0} // never empty: NOT IN () would match nothing
	for id := range m.busy {
		keep = append(keep, id)
	}
	n, err := m.st.ForgetStoredPackages(ctx, db.ForgetStoredPackagesParams{Until: limit, Keep: keep})
	m.mu.Unlock()
	m.statusMu.Unlock()
	if err != nil {
		m.log.Error("warehouse: cleaning the register up", "err", err)
		return
	}
	if n > 0 {
		m.log.Info("old shipments removed from the register", "count", n, "older_than_days", days)
		m.bus.Publish(EventCleaned, map[string]int64{"count": n})
	}
}

// hold keeps a package in the register until release, called once per hold.
func (m *Manager) hold(id int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.busy[id]++
}

func (m *Manager) release(id int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy[id]--; m.busy[id] <= 0 {
		delete(m.busy, id)
	}
}

// WarehouseQuery filters the register of stored shipments.
type WarehouseQuery struct {
	Text   string    // searched in names and links; a parcel number ("FR-0042") also matches
	Hoster string    // carrier name, "" for any
	Since  time.Time // stored since, zero for any time
	Offset int
	Limit  int
}

// WarehousePage is a page of the register.
type WarehousePage struct {
	Total    int64         `json:"total"`
	Packages []PackageView `json:"packages"`
}

// MaxWarehousePage bounds a page of the register.
const MaxWarehousePage = 100

// Warehouse returns the stored shipments matching q, most recent first, with their parcels.
func (m *Manager) Warehouse(ctx context.Context, q WarehouseQuery) (WarehousePage, error) {
	text := strings.TrimSpace(q.Text)
	if len([]rune(text)) > 200 {
		return WarehousePage{}, &InputError{"the search is limited to 200 characters"}
	}
	var fileID int64
	if id, err := core.ParseParcelNumber(text); err == nil {
		fileID = id
	}
	var since int64
	if !q.Since.IsZero() {
		since = q.Since.Unix()
	}
	limit := q.Limit
	if limit <= 0 || limit > MaxWarehousePage {
		limit = 25
	}
	offset := max(q.Offset, 0)
	needle := strings.ToLower(text)

	total, err := m.st.CountStoredPackages(ctx, db.CountStoredPackagesParams{
		Since: since, Needle: needle, FileID: fileID, Hoster: q.Hoster,
	})
	if err != nil {
		return WarehousePage{}, err
	}
	pkgs, err := m.st.ListStoredPackages(ctx, db.ListStoredPackagesParams{
		Since: since, Needle: needle, FileID: fileID, Hoster: q.Hoster,
		Lim: int64(limit), Off: int64(offset),
	})
	if err != nil {
		return WarehousePage{}, err
	}
	out := WarehousePage{Total: total, Packages: make([]PackageView, 0, len(pkgs))}
	for _, p := range pkgs {
		files, err := m.st.ListPackageFiles(ctx, p.ID)
		if err != nil {
			return WarehousePage{}, err
		}
		v := packageView(p)
		for _, f := range files {
			v.Files = append(v.Files, fileView(f))
		}
		out.Packages = append(out.Packages, v)
	}
	return out, nil
}

// Stock is the state of the warehouse: disk space, what is stored, what arrived this week.
type Stock struct {
	Root   string      `json:"root"`
	Disk   *DiskSpace  `json:"disk"` // null when the system cannot tell
	Stored StockCount  `json:"stored"`
	Week   StockCount  `json:"week"` // delivered over the last 7 days
	Dirs   []DirWeight `json:"dirs"` // heaviest warehouse folders
}

// DiskSpace is the room on the warehouse disk, in bytes.
type DiskSpace struct {
	Free  uint64 `json:"free"`
	Total uint64 `json:"total"`
}

// StockCount counts shipments, parcels and bytes.
type StockCount struct {
	Shipments int64 `json:"shipments,omitempty"`
	Parcels   int64 `json:"parcels"`
	Bytes     int64 `json:"bytes"`
}

// DirWeight is the weight of the delivered parcels of a warehouse folder.
type DirWeight struct {
	Dir       string `json:"dir"` // "" = warehouse root
	Shipments int64  `json:"shipments"`
	Bytes     int64  `json:"bytes"`
}

// Stock returns the state of the warehouse.
func (m *Manager) Stock(ctx context.Context, root string) (Stock, error) {
	out := Stock{Root: root, Dirs: []DirWeight{}}
	if s, err := disk.Of(m.root); err == nil {
		out.Disk = &DiskSpace{Free: s.Free, Total: s.Total}
	} else if !errors.Is(err, disk.ErrUnsupported) {
		m.log.Warn("warehouse: reading the disk space", "err", err)
	}
	t, err := m.st.StoredTotals(ctx)
	if err != nil {
		return Stock{}, err
	}
	out.Stored = StockCount{Shipments: t.Shipments, Parcels: t.Parcels, Bytes: t.Bytes}
	w, err := m.st.DeliveredSince(ctx, m.now().Add(-7*24*time.Hour).Unix())
	if err != nil {
		return Stock{}, err
	}
	out.Week = StockCount{Parcels: w.Parcels, Bytes: w.Bytes}
	dirs, err := m.st.WeightByFolder(ctx, 8)
	if err != nil {
		return Stock{}, err
	}
	for _, d := range dirs {
		out.Dirs = append(out.Dirs, DirWeight{Dir: d.DestDir, Shipments: d.Shipments, Bytes: d.Bytes})
	}
	return out, nil
}

// DeletePackageFiles deletes a shipment and what it put in the warehouse: its delivered parcels and
// what their unpacking placed. Parcels "already in the warehouse" point at another shipment's file
// and are left alone; folders emptied by the deletion are removed, the shipment folder included,
// never the warehouse root. fate says what becomes of the downloads in their client: a torrent goes on
// without the links of the warehouse, but files it shares with it only go with FateFiles.
func (m *Manager) DeletePackageFiles(ctx context.Context, id int64, fate Fate) error {
	m.hold(id)
	defer m.release(id)
	p, err := m.st.GetPackage(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	files, err := m.st.ListPackageFiles(ctx, id)
	if err != nil {
		return err
	}
	for _, f := range files {
		switch core.Status(f.Status) {
		case core.StatusFinished, core.StatusQueued, core.StatusPaused, core.StatusOffline, core.StatusDuplicate, core.StatusCorrupted, core.StatusRetrying, core.StatusWaiting:
		default:
			return ErrInvalidAction // a parcel is moving: hold or wait for it first
		}
	}
	items, err := m.st.ListUnpackedItems(ctx, id)
	if err != nil {
		return err
	}

	if fate != FateFiles && slices.ContainsFunc(files, m.shared) {
		return ErrShared
	}
	m.clientMu.Lock()
	for _, f := range files {
		// First: when the client does not answer, nothing is deleted.
		if err = m.takeBack(ctx, f, fate); err != nil {
			break
		}
	}
	m.clientMu.Unlock()
	if err != nil {
		return err
	}

	var removed []string
	for _, f := range files {
		if core.Status(f.Status) != core.StatusFinished && core.Status(f.Status) != core.StatusCorrupted {
			continue
		}
		final, err := m.finalPath(ctx, f)
		if err != nil {
			continue
		}
		remove := os.Remove
		if f.ClientID > 0 {
			remove = os.RemoveAll // a download may be a folder
		}
		if err := remove(final); err == nil {
			removed = append(removed, final)
		} else if !errors.Is(err, os.ErrNotExist) {
			m.log.Warn("warehouse: deleting a parcel", "file", core.ParcelNumber(f.ID), "err", err)
		}
	}
	pkgDir := filepath.Join(m.root, filepath.FromSlash(p.DestDir))
	for _, it := range items {
		path := filepath.Join(m.root, filepath.FromSlash(it))
		if path == m.root || path == pkgDir || !within(m.root, path) {
			continue
		}
		if err := os.RemoveAll(path); err == nil {
			removed = append(removed, path)
		} else {
			m.log.Warn("warehouse: deleting unpacked files", "path", it, "err", err)
		}
	}
	m.pruneEmptyDirs(removed)
	return m.DeletePackage(ctx, id, FateKeep) // already dealt with
}

// pruneEmptyDirs removes the folders left empty above the removed paths, up to the warehouse root.
func (m *Manager) pruneEmptyDirs(removed []string) {
	for _, path := range removed {
		for dir := filepath.Dir(path); dir != m.root && within(m.root, dir); dir = filepath.Dir(dir) {
			if os.Remove(dir) != nil { // fails when not empty: stop climbing
				break
			}
		}
	}
}
