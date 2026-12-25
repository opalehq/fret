package queue

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/clients/clientstest"
	"github.com/opalehq/fret/internal/core"
)

const dotNZB = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.1//EN" "http://www.newzbin.com/DTD/nzb/nzb-1.1.dtd">
<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><head><meta type="name">Big Buck Bunny</meta></head>
<file subject="x"><segments><segment bytes="700" number="1">a@b</segment><segment bytes="300" number="2">c@d</segment></segments></file></nzb>`

func (c *clientHarness) sendNZB() FileView {
	c.t.Helper()
	p, err := c.m.AddPackage(context.Background(), NewPackage{Files: []NewFile{{Name: "x.NZB", Data: []byte(dotNZB)}}})
	if err != nil {
		c.t.Fatal(err)
	}
	c.waitStatus(p.Files[0].ID, core.StatusDownloading)
	return c.file(p.Files[0].ID)
}

func TestNZBMovesToTheWarehouse(t *testing.T) {
	for _, otherDisk := range []bool{false, true} {
		c := newHarnessOf(t, clientstest.NewUsenet())
		if otherDisk {
			renameWhole = func(string, string) error { return syscall.EXDEV }
			t.Cleanup(func() { renameWhole = os.Rename })
		}
		complete := t.TempDir()
		job := filepath.Join(complete, "Big Buck Bunny.1")
		onDisk(t, job, "inner/film.mkv", "inner/extras/one.txt")
		f := c.sendNZB()
		if f.Name != "Big Buck Bunny" || f.Size != 1000 {
			t.Fatalf("parcel %+v", f)
		}
		c.fake.Deliver(f.RemoteID, clients.Content{Dir: filepath.Join(job, "inner"), Whole: true, Name: "Big Buck Bunny", Own: true})
		c.waitStatus(f.ID, core.StatusFinished)
		if f = c.file(f.ID); f.Placed != placedMove {
			t.Errorf("placed %q", f.Placed)
		}
		if !exists(c.root, "Big Buck Bunny", "film.mkv") || !exists(c.root, "Big Buck Bunny", "extras", "one.txt") {
			t.Error("files missing from the warehouse")
		}
		if exists(job) || !exists(complete) {
			t.Error("the folder of the job stays, or more than it is gone")
		}
		// Nothing is shared any more: the files can go without touching the client.
		if err := c.m.DeletePackageFiles(context.Background(), f.PackageID, FateDefault); err != nil {
			t.Fatal(err)
		}
		if exists(c.root, "Big Buck Bunny") {
			t.Error("files still in the warehouse")
		}
	}
}

func TestNZBOfOneFile(t *testing.T) {
	c := newHarnessOf(t, clientstest.NewUsenet())
	dir := t.TempDir()
	onDisk(t, dir, "film.mkv", "of-another.mkv")
	f := c.sendNZB()
	c.fake.Deliver(f.RemoteID, clients.Content{Dir: filepath.Join(dir, "film.mkv"), Whole: true, Name: "Big Buck Bunny"})
	c.waitStatus(f.ID, core.StatusFinished)
	if !exists(c.root, "film.mkv") || !exists(dir, "of-another.mkv") {
		t.Error("the wrong files moved")
	}
}

// A folder shared with other downloads never moves, nor is deleted.
func TestSharedFolderStaysWhole(t *testing.T) {
	c := newHarnessOf(t, clientstest.NewUsenet())
	dir := t.TempDir()
	onDisk(t, dir, "film.mkv", "of-another.mkv")
	f := c.sendNZB()
	c.fake.Deliver(f.RemoteID, clients.Content{Dir: dir, Whole: true, Name: "Big Buck Bunny"})
	c.waitStatus(f.ID, core.StatusPaused)
	if c.file(f.ID).Error == "" {
		t.Error("held without a reason")
	}
	if err := c.m.DeletePackageFiles(context.Background(), f.PackageID, FateFiles); err == nil {
		t.Error("a shared folder was deleted")
	}
	if !exists(dir, "film.mkv") || !exists(dir, "of-another.mkv") {
		t.Error("files lost")
	}
}

func TestDeletingACompleteNZBWithItsFiles(t *testing.T) {
	c := newHarnessOf(t, clientstest.NewUsenet())
	job := filepath.Join(t.TempDir(), "Big Buck Bunny")
	onDisk(t, job, "film.mkv", "one.txt")
	onDisk(t, c.root, "Big Buck Bunny/already here")
	f := c.sendNZB()
	c.fake.Deliver(f.RemoteID, clients.Content{Dir: job, Whole: true, Name: "Big Buck Bunny", Own: true})
	c.waitStatus(f.ID, core.StatusDuplicate)
	if err := c.m.DeletePackageFiles(context.Background(), f.PackageID, FateFiles); err != nil {
		t.Fatal(err)
	}
	if exists(job) || !exists(c.root, "Big Buck Bunny", "already here") {
		t.Error("the wrong files were deleted")
	}
}

// SABnzbd gives a job another id when it tries it again.
func TestFailedNZBTriedAgain(t *testing.T) {
	for _, inClient := range []bool{false, true} {
		c := newHarnessOf(t, clientstest.NewUsenet())
		f := c.sendNZB()
		d, _ := c.fake.Get(f.RemoteID)
		d.State, d.Error = clients.StateError, "not enough blocks"
		c.fake.Put(d)
		c.waitStatus(f.ID, core.StatusPaused)
		var err error
		if inClient {
			err = c.m.ResumeDownload(context.Background(), c.id, f.RemoteID)
		} else {
			err = c.m.ResumeFile(context.Background(), f.ID)
		}
		if err != nil {
			t.Fatal(err)
		}
		c.waitStatus(f.ID, core.StatusDownloading)
		if now := c.file(f.ID).RemoteID; now == f.RemoteID || c.fake.Adds() != 1 {
			t.Errorf("follows %s, %d adds", now, c.fake.Adds())
		}
	}
}

func TestEachKindGoesToItsClient(t *testing.T) {
	c := newClientHarness(t) // torrents only
	_, err := c.m.AddPackage(context.Background(), NewPackage{Files: []NewFile{{Name: "x.nzb", Data: []byte(dotNZB)}}})
	if err == nil {
		t.Error("a .nzb was given to a torrent client")
	}
	for name, data := range map[string]string{"x.nzb": dotTorrent, "x.torrent": dotNZB} {
		if _, err := c.m.AddPackage(context.Background(), NewPackage{Files: []NewFile{{Name: name, Data: []byte(data)}}}); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := c.m.AddPackage(context.Background(), NewPackage{Links: []string{magnet}, Clients: []int64{99}}); err == nil {
		t.Error("unknown client accepted")
	}
}
