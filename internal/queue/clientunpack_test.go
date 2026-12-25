package queue

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/core"
)

// packed describes a download holding test archives, given as path in the download → fixture.
func packed(t *testing.T, dir string, files map[string]string) clients.Content {
	t.Helper()
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	c := onDisk(t, dir, names...)
	for i, n := range names {
		if files[n] == "" {
			continue
		}
		b, err := os.ReadFile(filepath.Join("../unpack/testdata", files[n]))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(n)), b, 0o600); err != nil {
			t.Fatal(err)
		}
		c.Files[i].Size = int64(len(b))
	}
	return c
}

func (c *clientHarness) discardBoxes() {
	c.t.Helper()
	if _, err := c.m.UpdateUnpackSettings(context.Background(), UnpackSettings{Auto: true, DeleteArchives: true}); err != nil {
		c.t.Fatal(err)
	}
}

func (c *clientHarness) waitFile(id int64, what string, ok func(FileView) bool) FileView {
	c.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if f := c.file(id); f.Status == core.StatusFinished && ok(f) {
			return f
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.t.Fatalf("%s: %+v", what, c.file(id))
	return FileView{}
}

var volumes = map[string]string{"show/cd/v.7z.001": "volumes.7z.001", "show/cd/v.7z.002": "volumes.7z.002", "show/a.mkv": ""}

func TestArchivesOfATorrentUnpackedWhileSharing(t *testing.T) {
	c := newClientHarness(t)
	dl := t.TempDir()
	id := c.deliver(packed(t, dl, volumes), core.StatusFinished).ID
	f := c.waitFile(id, "never unpacked", func(f FileView) bool { return f.Unpacked })
	if f.Archives != 1 || !exists(c.root, "show/cd/b.txt") || !exists(c.root, "show/cd/v.7z.001") || exists(dl, "show/cd/b.txt") {
		t.Fatalf("wrong place: %+v", f)
	}
	if d, ok := c.fake.Get(f.RemoteID); !ok || d.State != clients.StateSeeding {
		t.Fatal("no longer shared")
	}
	c.restart()
	time.Sleep(100 * time.Millisecond)
	if exists(c.root, "show/cd/b (2).txt") {
		t.Fatal("unpacked twice")
	}
	if err := c.m.DeletePackageFiles(context.Background(), f.PackageID, FateDefault); err != nil {
		t.Fatal(err)
	}
	if exists(c.root, "show") || !exists(dl, "show/cd/v.7z.001") {
		t.Fatal("wrong files deleted")
	}
}

func TestDiscardedBoxesStayInTheClient(t *testing.T) {
	c := newClientHarness(t)
	c.discardBoxes()
	dl := t.TempDir()
	id := c.deliver(packed(t, dl, volumes), core.StatusFinished).ID
	c.waitFile(id, "box still there", func(FileView) bool { return !exists(c.root, "show/cd/v.7z.002") })
	if !exists(c.root, "show/cd/b.txt") || !exists(dl, "show/cd/v.7z.001") || !exists(dl, "show/cd/v.7z.002") {
		t.Fatal("the files of the client were touched")
	}
}

func TestSharedBoxesAreNeverDiscarded(t *testing.T) {
	c := newClientHarness(t)
	c.discardBoxes()
	id := c.deliver(packed(t, c.root, volumes), core.StatusFinished).ID
	c.waitFile(id, "never unpacked", func(f FileView) bool { return f.Unpacked && f.Placed == placedHere })
	time.Sleep(50 * time.Millisecond)
	if !exists(c.root, "show/cd/b.txt") || !exists(c.root, "show/cd/v.7z.001") {
		t.Fatal("the only copy was deleted")
	}
}

// One archive fails: the parcel says which, and a new attempt leaves the other alone.
func TestOneArchiveOfATorrentFails(t *testing.T) {
	c := newClientHarness(t)
	id := c.deliver(packed(t, t.TempDir(), map[string]string{
		"show/a/v.7z.001": "volumes.7z.001", "show/a/v.7z.002": "volumes.7z.002", "show/b/secret.7z": "protected.7z",
	}), core.StatusFinished).ID
	f := c.waitFile(id, "no reason", func(f FileView) bool { return f.UnpackError != "" })
	if f.Unpacked || !strings.HasPrefix(f.UnpackError, "secret.7z: missing or wrong password") || !exists(c.root, "show/a/b.txt") {
		t.Fatalf("%+v", f)
	}
	pw := "secret"
	if err := c.m.UnpackPackage(context.Background(), f.PackageID, &pw); err != nil {
		t.Fatal(err)
	}
	c.waitFile(id, "still packed", func(f FileView) bool { return f.Unpacked && f.UnpackError == "" })
	if !exists(c.root, "show/b/folder/a.txt") || exists(c.root, "show/a/b (2).txt") {
		t.Fatal("wrong content after the second attempt")
	}
}

func TestDamagedArchiveIsNoDamagedParcel(t *testing.T) {
	c := newClientHarness(t)
	id := c.deliver(packed(t, t.TempDir(), map[string]string{"film.zip": ""}), core.StatusFinished).ID
	c.waitFile(id, "no reason", func(f FileView) bool { return f.UnpackError != "" })
}

func TestSingleArchiveAndIncompleteOne(t *testing.T) {
	c := newClientHarness(t)
	f := c.deliver(packed(t, t.TempDir(), map[string]string{"files.7z": "protected.7z"}), core.StatusFinished)
	pw := "secret"
	c.waitFile(f.ID, "no reason", func(f FileView) bool { return f.UnpackError != "" })
	if err := c.m.UnpackPackage(context.Background(), f.PackageID, &pw); err != nil {
		t.Fatal(err)
	}
	c.waitFile(f.ID, "still packed", func(f FileView) bool { return f.Unpacked })
	if err := c.m.DeletePackageFiles(context.Background(), f.PackageID, FateDefault); err != nil {
		t.Fatal(err)
	}
	if exists(c.root, "folder") || exists(c.root, "b.txt") || exists(c.root, "files.7z") {
		t.Fatal("something was left in the warehouse")
	}

	content := packed(t, t.TempDir(), volumes)
	content.Files[2].Wanted = false // the second volume
	name, items, _, err := layOut(content, "")
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	if got := archivesIn(content, name, items); len(got) != 0 {
		t.Fatalf("an archive without all its volumes: %+v", got)
	}
}

// Fret is killed while unpacking a parcel already stored.
func TestRestartWhileUnpackingATorrent(t *testing.T) {
	c := newClientHarness(t)
	id := c.deliver(packed(t, t.TempDir(), volumes), core.StatusFinished).ID
	c.waitFile(id, "never unpacked", func(f FileView) bool { return f.Unpacked })
	c.halt()
	if err := os.Remove(filepath.Join(c.root, "show/cd/b.txt")); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`UPDATE files SET status = 'extracting', unpacked = 0`, `UPDATE client_archives SET unpacked = 0`} {
		if _, err := c.st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	c.start(t, c.st, c.root)
	c.waitFile(id, "not unpacked after the restart", func(f FileView) bool { return f.Unpacked })
	if !exists(c.root, "show/cd/b.txt") {
		t.Fatal("content missing")
	}
}
