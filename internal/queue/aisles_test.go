package queue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/store/db"
)

func (h *harness) setAisles(aisles ...Aisle) {
	h.t.Helper()
	if _, err := h.m.UpdateAisles(context.Background(), AisleSettings{Aisles: aisles}); err != nil {
		h.t.Fatal(err)
	}
}

func TestChooseAisle(t *testing.T) {
	s, err := AisleSettings{Aisles: []Aisle{
		{Name: "Series", Dir: "series", Words: []string{"S01"}},
		{Name: "Films", Dir: "films", Extensions: []string{".MKV", "*.mp4", "mkv"}},
		{Name: "Archives", Dir: "archives", Extensions: []string{"7z", "rar", "zip", "tar.gz"}},
		{Name: "Cloud", Dir: "cloud", Carriers: []string{"MEGA", "www.example.com"}},
		{Name: "Nothing", Dir: "nothing"}, // without a rule: chosen by hand only
	}}.clean()
	if err != nil {
		t.Fatal(err)
	}
	if e := s.Aisles[1].Extensions; len(e) != 2 || e[0] != "mkv" || e[1] != "mp4" {
		t.Errorf("extensions = %v", e)
	}
	for _, c := range []struct{ file, hoster, shipment, want string }{
		{"Show.s01e02.mkv", "mega", "", "Series"}, // the first aisle wins
		{"film.MKV", "mega", "", "Films"},
		{"film.mkv", "", "Show S01", "Series"},
		{"film.7z.001", "", "", "Archives"},
		{"film.r00", "", "", "Archives"},
		{"film.part2.rar", "", "", "Archives"},
		{"film.z01", "", "", "Archives"},
		{"backup.tar.gz", "", "", "Archives"},
		{"notes.txt", "mega", "", "Cloud"},
		{"notes.txt", "example.com", "", "Cloud"},
		{"mkv", "", "", ""},
		{"notes.txt", "", "", ""},
		{"", "", "", ""},
	} {
		got := ""
		if a := s.choose(c.shipment, []db.File{{Name: c.file, Hoster: c.hoster}}); a != nil {
			got = a.Name
		}
		if got != c.want {
			t.Errorf("%+v: aisle %q", c, got)
		}
	}

	// The order of the aisles wins over the order of the parcels.
	files := []db.File{{Name: "film.nfo"}, {Name: "film.7z"}, {Name: "film.mkv"}}
	if a := s.choose("", files); a == nil || a.Name != "Films" {
		t.Errorf("several parcels: %+v", a)
	}

	for name, bad := range map[string][]Aisle{
		"no name":         {{Dir: "a"}},
		"no folder":       {{Name: "A"}},
		"root":            {{Name: "A", Dir: "."}},
		"outside":         {{Name: "A", Dir: "../a"}},
		"same name twice": {{Name: "Films", Dir: "a"}, {Name: " films ", Dir: "b"}},
	} {
		var se *SettingsError
		if _, err := (AisleSettings{Aisles: bad}).clean(); !errors.As(err, &se) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestShipmentsGoToTheirAisle(t *testing.T) {
	ctx := context.Background()
	o := newOrigin(t, 2000)
	h := newHarness(t, nil, "")

	// Without any aisle, as before: the root, and nothing left to decide.
	if p := h.add("", o.url("before.mkv")); p.AutoAisle {
		t.Error("a shipment waits for an aisle although there is none")
	}

	h.setAisles(Aisle{Name: "Films", Dir: "video/films", Extensions: []string{"mkv"}})

	add := func(in NewPackage) PackageView {
		t.Helper()
		p, err := h.m.AddPackage(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range p.Files {
			h.waitStatus(f.ID, core.StatusFinished)
		}
		return p
	}
	exists := func(path string) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(h.root, filepath.FromSlash(path))); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}

	auto := add(NewPackage{Links: []string{o.url("a.mkv")}})
	if !auto.AutoAisle {
		t.Error("the shipment should wait for its aisle")
	}
	exists("video/films/a.mkv")
	d, err := h.m.Detail(ctx, auto.Files[0].ID)
	if err != nil || d.Package.AutoAisle || d.Package.Dir != "video/films" {
		t.Errorf("after departure: %+v, %v", d.Package, err)
	}
	told := false
	for _, e := range d.History {
		told = told || e.Code == "aisle" && e.Args["name"] == "Films"
	}
	if !told {
		t.Error("the history does not say where the shipment was sorted")
	}

	add(NewPackage{Links: []string{o.url("notes.txt")}})
	exists("notes.txt")
	add(NewPackage{Links: []string{o.url("b.mkv")}, Dir: "other"})
	exists("other/b.mkv")
	add(NewPackage{Links: []string{o.url("c.mkv")}, Dir: "."}) // the root, chosen by hand
	exists("c.mkv")
	add(NewPackage{Links: []string{o.url("notes2.txt")}, Aisle: "films"})
	exists("video/films/notes2.txt")

	// Several doors at once: the whole shipment goes to a single folder.
	add(NewPackage{Links: []string{o.url("m1.txt"), o.url("m2.txt"), o.url("m3.mkv"), o.url("m4.txt")}})
	for _, n := range []string{"m1.txt", "m2.txt", "m3.mkv", "m4.txt"} {
		exists("video/films/" + n)
	}

	var in *InputError
	for _, bad := range []NewPackage{
		{Links: []string{o.url("x")}, Aisle: "Unknown"},
		{Links: []string{o.url("x")}, Aisle: "Films", Dir: "other"},
	} {
		if _, err := h.m.AddPackage(ctx, bad); !errors.As(err, &in) {
			t.Errorf("%+v accepted: %v", bad, err)
		}
	}

	// The aisles survive a restart, and changing them moves nothing.
	h.setAisles(Aisle{Name: "Films", Dir: "elsewhere", Extensions: []string{"mkv"}})
	exists("video/films/a.mkv")
	h.stop()
	h2 := newHarness(t, h.st, h.root)
	if a := h2.m.Aisles().Aisles; len(a) != 1 || a[0].Dir != "elsewhere" {
		t.Errorf("aisles after a restart = %+v", a)
	}
}
