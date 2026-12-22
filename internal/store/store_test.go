package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/opalehq/fret/internal/store/db"
)

func TestOpenMigratesAndReopens(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, db.SetSettingParams{Key: "slots", Value: "4", UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// A second open does not replay migrations and finds the data again.
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	v, err := s.GetSetting(ctx, "slots")
	if err != nil || v != "4" {
		t.Fatalf("GetSetting = %q, %v", v, err)
	}

	var mode string
	if err := s.DB.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Errorf("journal_mode = %q, %v", mode, err)
	}
}

func TestForeignKeysCascade(t *testing.T) {
	ctx := context.Background()
	s, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO packages (id, name, dest_dir, created_at) VALUES (1, 'Shipment', '/downloads', 0)`)
	exec(`INSERT INTO files (id, package_id, url, created_at, updated_at) VALUES (42, 1, 'https://example.com/a', 0, 0)`)
	exec(`INSERT INTO segments (file_id, idx, start, end) VALUES (42, 0, 0, 99)`)
	exec(`DELETE FROM packages WHERE id = 1`)

	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM segments`).Scan(&n); err != nil || n != 0 {
		t.Errorf("deleting a package must delete its files and segments (%d left, %v)", n, err)
	}
}

func TestTxRollback(t *testing.T) {
	ctx := context.Background()
	s, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	boom := errors.New("boom")
	err = s.Tx(ctx, func(q *db.Queries) error {
		if err := q.SetSetting(ctx, db.SetSettingParams{Key: "k", Value: "v", UpdatedAt: 1}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Tx = %v", err)
	}
	if _, err := s.GetSetting(ctx, "k"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("the transaction should have been rolled back: %v", err)
	}
}

func TestFileValidators(t *testing.T) {
	ctx := context.Background()
	s, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, err := s.DB.ExecContext(ctx, `INSERT INTO packages (id, name, dest_dir, created_at) VALUES (1, 'Shipment', '/downloads', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO files (id, package_id, url, created_at, updated_at) VALUES (7, 1, 'https://example.com/a', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	// A file saved before its first probe has no known version.
	f, err := s.GetFile(ctx, 7)
	if err != nil || f.Etag != "" || f.LastModified != "" {
		t.Fatalf("new file: etag %q, last_modified %q, %v", f.Etag, f.LastModified, err)
	}
	if err := s.SetFileInfo(ctx, db.SetFileInfoParams{
		Name: "a.bin", Size: 10, Etag: `"v1"`, LastModified: "Mon, 21 Dec 2026 10:00:00 GMT", UpdatedAt: 1, ID: 7,
	}); err != nil {
		t.Fatal(err)
	}
	f, err = s.GetFile(ctx, 7)
	if err != nil || f.Etag != `"v1"` || f.LastModified != "Mon, 21 Dec 2026 10:00:00 GMT" {
		t.Fatalf("after probe: etag %q, last_modified %q, %v", f.Etag, f.LastModified, err)
	}
}

// The delivery log starts with the parcels delivered before it existed.
func TestDeliveriesBackfill(t *testing.T) {
	ctx := context.Background()
	s, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := s.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DROP TABLE deliveries`)
	exec(`INSERT INTO packages (id, name, dest_dir, created_at) VALUES (1, 'Shipment', '', 0)`)
	exec(`INSERT INTO files (id, package_id, url, hoster, debrid, size, status, created_at, updated_at) VALUES
		(1, 1, 'https://example.com/a', 'mega', '', 100, 'finished', 0, 0),
		(2, 1, 'https://example.com/b', '1fichier', 'AllDebrid', -1, 'finished', 0, 0),
		(3, 1, 'https://example.com/c', 'mega', '', 100, 'offline', 0, 0)`)
	exec(`INSERT INTO file_events (file_id, status, created_at) VALUES
		(1, 'queued', 5), (1, 'finished', 10), (1, 'extracting', 20), (1, 'finished', 30),
		(2, 'finished', 40), (3, 'offline', 50)`)
	body, err := migrations.ReadFile("migrations/0009_deliveries.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(body))

	rows, err := s.DeliveriesByHoster(ctx, 0)
	if err != nil || len(rows) != 2 || rows[0].Hoster != "mega" || rows[0].Bytes != 100 || rows[1].Bytes != 0 {
		t.Fatalf("backfill = %+v, %v", rows, err)
	}
	if first, err := s.FirstDelivery(ctx); err != nil || first != 10 {
		t.Errorf("first delivery = %d, %v", first, err)
	}
}
