package queue

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/core"
)

func TestFolderIsSplitIntoParcels(t *testing.T) {
	o := newOrigin(t, 30_000)
	res := &fakeResolver{resolve: func(link string) (Resolution, error) {
		switch {
		case strings.HasSuffix(link, "/folder#key"):
			return Resolution{Folder: &Folder{Name: "Holiday photos", Files: []FolderFile{
				{URL: "https://hoster.example/file/a#key", Name: "a.jpg", Size: 30_000},
				{URL: "https://hoster.example/file/b#key", Name: "b.jpg", Size: 30_000},
			}}}, nil
		case strings.HasSuffix(link, "/empty"):
			return Resolution{Folder: &Folder{Name: "Nothing"}}, nil
		}
		u, _, _ := strings.Cut(link, "#")
		// As a carrier would, the resolution names the file.
		return Resolution{URL: o.url(filepath.Base(u)), Filename: filepath.Base(u) + ".jpg", Size: -1}, nil
	}}
	h := newHarnessWith(t, nil, "", res)
	p := h.add("", "https://hoster.example/folder#key")
	folderID := p.Files[0].ID

	ctx := context.Background()
	deadline := time.Now().Add(10 * time.Second)
	var files []string
	for time.Now().Before(deadline) {
		v, err := h.m.packageWithFiles(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		files = files[:0]
		done := 0
		for _, f := range v.Files {
			files = append(files, f.Name)
			if f.Status == core.StatusFinished {
				done++
			}
		}
		if done == 2 && len(v.Files) == 2 {
			if v.Name != "Holiday photos" {
				t.Errorf("shipment name = %q, want the folder name", v.Name)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if strings.Join(files, ",") != "a.jpg,b.jpg" {
		t.Fatalf("parcels after split = %v", files)
	}
	if _, err := h.st.GetFile(ctx, folderID); err == nil {
		t.Error("the folder link is still at the dock")
	}
	assertFile(t, filepath.Join(h.root, "a.jpg"), o.data)

	// The same folder again: its files are duplicates.
	again := h.add("", "https://hoster.example/folder#key")
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		v, _ := h.m.packageWithFiles(ctx, again.ID)
		if len(v.Files) == 2 && v.Files[0].Status == core.StatusDuplicate && v.Files[1].Status == core.StatusDuplicate {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if v, _ := h.m.packageWithFiles(ctx, again.ID); len(v.Files) != 2 || v.Files[0].Status != core.StatusDuplicate {
		t.Errorf("second split: %+v", v.Files)
	}

	empty := h.add("", "https://hoster.example/empty").Files[0].ID
	h.waitStatus(empty, core.StatusOffline)
}

// A consignment keeps its folder tree: files of the same name in different subfolders are all
// delivered, a subfolder entry opened in turn puts its files inside it.
func TestFolderKeepsItsTree(t *testing.T) {
	o := newOrigin(t, 20_000)
	res := &fakeResolver{resolve: func(link string) (Resolution, error) {
		switch {
		case strings.HasSuffix(link, "/tree"):
			return Resolution{Folder: &Folder{Name: "Tree", Files: []FolderFile{
				{URL: "https://hoster.example/file/1", Name: "same.txt", Size: 20_000},
				{URL: "https://hoster.example/file/2", Name: "same.txt", Size: 20_000, Dir: "x/y"},
				{URL: "https://hoster.example/sub", Name: "Sub/1", Size: -1, Folder: true},
				{URL: "https://hoster.example/file/5", Name: "evil.txt", Size: 20_000, Dir: "../.."},
			}}}, nil
		case strings.HasSuffix(link, "/sub"):
			return Resolution{Folder: &Folder{Name: "Sub/1", Files: []FolderFile{
				{URL: "https://hoster.example/file/3", Name: "same.txt", Size: 20_000},
				{URL: "https://hoster.example/file/4", Name: "same.txt", Size: 20_000, Dir: "deep"},
			}}}, nil
		}
		// As a carrier would, the resolution names the file.
		name := "same.txt"
		if strings.HasSuffix(link, "/5") {
			name = "evil.txt"
		}
		return Resolution{URL: o.url(filepath.Base(link)), Filename: name, Size: 20_000}, nil
	}}
	h := newHarnessWith(t, nil, "", res)
	p := h.add("", "https://hoster.example/tree")

	ctx := context.Background()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		v, err := h.m.packageWithFiles(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		done := 0
		for _, f := range v.Files {
			if f.Status == core.StatusFinished {
				done++
			}
		}
		if done == 5 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	v, _ := h.m.packageWithFiles(ctx, p.ID)
	got := map[string]core.Status{}
	for _, f := range v.Files {
		got[f.Subdir+"|"+f.Name] = f.Status
	}
	for _, want := range []string{"|same.txt", "x/y|same.txt", "Sub_1|same.txt", "Sub_1/deep|same.txt", "|evil.txt"} {
		if got[want] != core.StatusFinished {
			t.Errorf("%s: %q, all: %v", want, got[want], got)
		}
	}
	for _, path := range []string{"same.txt", "x/y/same.txt", "Sub_1/same.txt", "Sub_1/deep/same.txt", "evil.txt"} {
		assertFile(t, filepath.Join(h.root, filepath.FromSlash(path)), o.data)
	}
}

// Two folders that link to each other are each opened once.
func TestFolderCycle(t *testing.T) {
	o := newOrigin(t, 20_000)
	var opened atomic.Int32
	res := &fakeResolver{resolve: func(link string) (Resolution, error) {
		name := filepath.Base(link)
		other := map[string]string{"a": "b", "b": "a"}[name]
		if other == "" {
			return Resolution{URL: o.url(name), Filename: name, Size: 20_000}, nil
		}
		opened.Add(1)
		return Resolution{Folder: &Folder{Name: name, Files: []FolderFile{
			{URL: "https://hoster.example/" + name + ".bin", Name: name + ".bin", Size: 20_000},
			{URL: "https://hoster.example/" + other, Name: other, Size: -1, Folder: true},
		}}}, nil
	}}
	h := newHarnessWith(t, nil, "", res)
	p := h.add("", "https://hoster.example/a")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		v, _ := h.m.packageWithFiles(context.Background(), p.ID)
		if len(v.Files) == 2 && v.Files[0].Status == core.StatusFinished && v.Files[1].Status == core.StatusFinished {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if v, _ := h.m.packageWithFiles(context.Background(), p.ID); len(v.Files) != 2 || opened.Load() != 2 {
		t.Errorf("%d parcels, %d folders opened: %+v", len(v.Files), opened.Load(), v.Files)
	}
}

// The volumes of an archive in a consignment subfolder are unpacked there.
func TestFolderUnpacksInItsSubfolder(t *testing.T) {
	srv := fixtures(t)
	res := &fakeResolver{resolve: func(link string) (Resolution, error) {
		if strings.HasSuffix(link, "/tree") {
			return Resolution{Folder: &Folder{Name: "Tree", Files: []FolderFile{
				{URL: "https://hoster.example/v/volumes.7z.001", Name: "volumes.7z.001", Size: -1, Dir: "disc 1"},
				{URL: "https://hoster.example/v/volumes.7z.002", Name: "volumes.7z.002", Size: -1, Dir: "disc 1"},
			}}}, nil
		}
		name := filepath.Base(link)
		return Resolution{URL: srv.URL + "/" + name, Filename: name, Size: -1}, nil
	}}
	h := newHarnessWith(t, nil, "", res)
	p := h.add("", "https://hoster.example/tree")

	ctx := context.Background()
	var ids []int64
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && len(ids) < 2 {
		v, _ := h.m.packageWithFiles(ctx, p.ID)
		ids = ids[:0]
		for _, f := range v.Files {
			if f.Subdir == "disc 1" {
				ids = append(ids, f.ID)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, id := range ids {
		if fv := h.waitUnpacked(id); !fv.Unpacked {
			t.Fatalf("volume not unpacked: %+v", fv)
		}
	}
	b, err := os.ReadFile(filepath.Join(h.root, "disc 1", "b.txt"))
	if err != nil || string(b) != "content B\n" {
		t.Errorf("unpacked content = %q, %v", b, err)
	}
}
