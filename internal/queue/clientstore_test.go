package queue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/core"
)

// onDisk writes files in dir and describes them as a client does.
func onDisk(t *testing.T, dir string, names ...string) clients.Content {
	t.Helper()
	c := clients.Content{Dir: dir}
	for _, n := range names {
		p := filepath.Join(dir, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(n), 0o600); err != nil {
			t.Fatal(err)
		}
		c.Files = append(c.Files, clients.File{Path: n, Size: int64(len(n)), Progress: 1, Wanted: true})
	}
	return c
}

// deliver entrusts a magnet, then completes it with this content.
func (c *clientHarness) deliver(content clients.Content, want core.Status) FileView {
	c.t.Helper()
	f := c.entrust(magnet)
	c.waitStatus(f.ID, core.StatusDownloading)
	c.fake.Deliver(c.file(f.ID).RemoteID, content)
	c.waitStatus(f.ID, want)
	return c.file(f.ID)
}

func exists(parts ...string) bool {
	_, err := os.Lstat(filepath.Join(parts...))
	return err == nil
}

func TestTorrentStoredWhileSharing(t *testing.T) {
	c := newClientHarness(t)
	dl := t.TempDir()
	content := onDisk(t, dl, "show/a.mkv", "show/sub/a.srt", "show/skipped.nfo")
	content.Files[2].Wanted = false
	f := c.deliver(content, core.StatusFinished)
	if f.Name != "show" || f.Placed != placedLink || f.Size != 24 || f.Received != 24 {
		t.Fatalf("%+v", f)
	}
	for _, n := range []string{"show/a.mkv", "show/sub/a.srt"} {
		if !sameFile(filepath.Join(dl, n), filepath.Join(c.root, n)) {
			t.Errorf("%s is not a link", n)
		}
	}
	if exists(c.root, "show/skipped.nfo") || exists(c.root, "show"+workSuffix) {
		t.Error("something else was stored")
	}
	if d, ok := c.fake.Get(f.RemoteID); !ok || d.State != clients.StateSeeding {
		t.Fatalf("no longer shared: %+v", d)
	}
	s, err := c.m.Statistics(context.Background(), "30d")
	if err != nil || len(s.Carriers) != 1 || s.Carriers[0].Bytes != 24 {
		t.Errorf("statistics: %+v, %v", s, err)
	}

	// Deleting the warehouse files leaves those of the client, which goes on.
	if err := c.m.DeletePackageFiles(context.Background(), f.PackageID, FateDefault); err != nil {
		t.Fatal(err)
	}
	if exists(c.root, "show") || !exists(dl, "show/a.mkv") {
		t.Error("wrong files deleted")
	}
	if _, ok := c.fake.Get(f.RemoteID); !ok {
		t.Error("removed from the client")
	}
}

// Without a folder of its own, a torrent lies among those of the others.
func TestTorrentWithoutFolder(t *testing.T) {
	c := newClientHarness(t)
	dl := t.TempDir()
	onDisk(t, dl, "other.iso")
	f := c.deliver(onDisk(t, dl, "a.mkv", "b.mkv"), core.StatusFinished)
	if f.Name != "debian" || !exists(c.root, "debian/a.mkv") || !exists(c.root, "debian/b.mkv") || exists(c.root, "debian/other.iso") {
		t.Fatalf("%+v", f)
	}
}

func TestSingleFileSortedIntoAnAisle(t *testing.T) {
	c := newClientHarness(t)
	if _, err := c.m.UpdateAisles(context.Background(), AisleSettings{Aisles: []Aisle{{Name: "Films", Dir: "films", Extensions: []string{"mkv"}}}}); err != nil {
		t.Fatal(err)
	}
	c.deliver(onDisk(t, t.TempDir(), "folder/film.mkv"), core.StatusFinished)
	if !exists(c.root, "films/film.mkv") {
		t.Fatal("not in its aisle")
	}
	p, err := c.m.AddPackage(context.Background(), NewPackage{Files: []NewFile{{Name: "x.torrent", Data: []byte(dotTorrent)}}})
	if err != nil {
		t.Fatal(err)
	}
	c.waitStatus(p.Files[0].ID, core.StatusDownloading)
	c.fake.Deliver(c.file(p.Files[0].ID).RemoteID, onDisk(t, t.TempDir(), "serie/e1.mkv", "serie/e2.mkv"))
	c.waitStatus(p.Files[0].ID, core.StatusFinished)
	if !exists(c.root, "films/serie/e1.mkv") {
		t.Fatal("the files of the folder did not choose the aisle")
	}
}

func TestCopyToAnotherDisk(t *testing.T) {
	linkFile = func(string, string) error { return &os.LinkError{Op: "link", Err: syscall.EXDEV} }
	defer func() { linkFile = os.Link }()
	c := newClientHarness(t)
	defer c.halt()
	dl := t.TempDir()
	f := c.deliver(onDisk(t, dl, "show/a.mkv", "show/b.mkv"), core.StatusFinished)
	if f.Placed != placedCopy || sameFile(filepath.Join(dl, "show/a.mkv"), filepath.Join(c.root, "show/a.mkv")) {
		t.Fatalf("%+v", f)
	}
	assertFile(t, filepath.Join(c.root, "show/a.mkv"), []byte("show/a.mkv"))
}

func TestFilesFretDoesNotSee(t *testing.T) {
	c := newClientHarness(t)
	dl := t.TempDir()
	content := onDisk(t, dl, "a.mkv")
	moved := filepath.Join(t.TempDir(), "a.mkv")
	if err := os.Rename(filepath.Join(dl, "a.mkv"), moved); err != nil {
		t.Fatal(err)
	}
	f := c.deliver(content, core.StatusPaused)
	time.Sleep(50 * time.Millisecond)
	if f = c.file(f.ID); f.Status != core.StatusPaused || f.Error == "" {
		t.Fatalf("%+v", f)
	}
	if err := os.Rename(moved, filepath.Join(dl, "a.mkv")); err != nil {
		t.Fatal(err)
	}
	if err := c.m.ResumeFile(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	c.waitStatus(f.ID, core.StatusFinished)
}

func TestSameNameAlreadyInTheWarehouse(t *testing.T) {
	c := newClientHarness(t)
	onDisk(t, c.root, "a.mkv")
	c.deliver(onDisk(t, t.TempDir(), "a.mkv"), core.StatusDuplicate)
}

func TestPathsStayInsideTheDownload(t *testing.T) {
	c := newClientHarness(t)
	dl := t.TempDir()
	onDisk(t, dl, "secret")
	sub := filepath.Join(dl, "sub")
	c.deliver(clients.Content{Dir: sub, Files: []clients.File{{Path: "../secret", Wanted: true}}}, core.StatusPaused)
	if exists(c.root, "secret") {
		t.Fatal("a file outside the download was stored")
	}
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dl, "secret"), filepath.Join(sub, "link")); err != nil {
		t.Skip(err)
	}
	_, items, _, err := layOut(clients.Content{Dir: sub, Files: []clients.File{{Path: "link", Wanted: true}}}, "")
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	f := c.file(1)
	c.fake.Deliver(f.RemoteID, clients.Content{Dir: sub, Files: []clients.File{{Path: "link", Wanted: true}}})
	if err := c.m.ResumeFile(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if c.status(f.ID) == core.StatusFinished || exists(c.root, "link") {
		t.Fatal("a symbolic link was followed")
	}
}

func TestClientDownloadsIntoTheWarehouse(t *testing.T) {
	c := newClientHarness(t)
	ctx := context.Background()
	f := c.deliver(onDisk(t, c.root, "show/a.mkv", "show/b.mkv"), core.StatusFinished)
	if f.Placed != placedHere {
		t.Fatalf("%+v", f)
	}
	if err := c.m.DeletePackageFiles(ctx, f.PackageID, FateDefault); !errors.Is(err, ErrShared) {
		t.Fatalf("the files of a torrent still shared were deleted: %v", err)
	}
	c.fake.Fail(clients.ErrUnreachable)
	if err := c.m.DeletePackageFiles(ctx, f.PackageID, FateFiles); !errors.Is(err, clients.ErrUnreachable) || !exists(c.root, "show/a.mkv") {
		t.Fatalf("client off: %v", err)
	}
	c.fake.Fail(nil)
	if err := c.m.DeletePackageFiles(ctx, f.PackageID, FateFiles); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.fake.Get(f.RemoteID); ok || exists(c.root, "show") {
		t.Fatal("still there")
	}
}

// Fret stops while storing, before or after the files showed in the warehouse.
func TestRestartWhileStoring(t *testing.T) {
	for _, linked := range []bool{false, true} {
		c := newClientHarness(t)
		f := c.entrust(magnet)
		c.waitStatus(f.ID, core.StatusDownloading)
		c.halt()
		dl := t.TempDir()
		content := onDisk(t, dl, "show/a.mkv")
		content.Files = append(content.Files, onDisk(t, dl, "show/b.mkv").Files...)
		c.fake.Deliver(c.file(f.ID).RemoteID, content)
		name, placed := "", ""
		if linked {
			name, placed = "show", placedLink
			if err := os.CopyFS(filepath.Join(c.root, "show"), os.DirFS(filepath.Join(dl, "show"))); err != nil {
				t.Fatal(err)
			}
		} else if err := os.MkdirAll(filepath.Join(c.root, "show"+workSuffix, "old"), 0o750); err != nil {
			t.Fatal(err)
		}
		if _, err := c.st.DB.Exec(`UPDATE files SET status = 'verifying', name = ?, placed = ? WHERE id = ?`, name, placed, f.ID); err != nil {
			t.Fatal(err)
		}
		c.start(t, c.st, c.root)
		c.waitStatus(f.ID, core.StatusFinished)
		if !exists(c.root, "show/a.mkv") || exists(c.root, "show/old") || exists(c.root, "show"+workSuffix) {
			t.Fatalf("linked %v: wrong content", linked)
		}
	}
}

// A small torrent may be complete the first time its name is known.
func TestNamedAndCompleteAtOnce(t *testing.T) {
	c := newClientHarness(t)
	f := c.entrust("magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567")
	c.waitStatus(f.ID, core.StatusDownloading)
	remote := c.file(f.ID).RemoteID
	c.fake.Hide(true)
	c.fake.Put(clients.Download{ID: remote, Name: "pictures", Size: 10})
	c.fake.Deliver(remote, onDisk(t, t.TempDir(), "1.jpg", "2.jpg"))
	c.fake.Hide(false)
	c.waitStatus(f.ID, core.StatusFinished)
	if !exists(c.root, "pictures/1.jpg") {
		t.Fatalf("stored as %q", c.file(f.ID).Name)
	}
}
