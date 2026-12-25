package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/queue"
)

func TestParcels(t *testing.T) {
	for n, want := range map[int]string{0: "0 parcels", 1: "1 parcel", 2: "2 parcels"} {
		if got := parcels(n); got != want {
			t.Errorf("parcels(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestLowerFirst(t *testing.T) {
	cases := map[string]string{
		"Already at the dock as FR-0007": "already at the dock as FR-0007",
		"Éclair":                         "éclair",
		"":                               "",
	}
	for in, want := range cases {
		if got := lowerFirst(in); got != want {
			t.Errorf("lowerFirst(%q) = %q, want %q", in, got, want)
		}
	}
}

// fakeAPI answers POST /api/v1/packages with pkg.
func fakeAPI(t *testing.T, pkg queue.PackageView) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/packages" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(pkg)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("FRET_URL", srv.URL)
	t.Setenv("FRET_TOKEN", "")
}

func TestAddWording(t *testing.T) {
	cases := []struct {
		name string
		pkg  queue.PackageView
		want []string
	}{
		{
			name: "one parcel",
			pkg: queue.PackageView{Files: []queue.FileView{
				{Number: "FR-0012", Name: "ubuntu.iso", Status: core.StatusQueued},
			}},
			want: []string{
				`Shipment "Shipment of 1 parcel": 1 parcel`,
				"  FR-0012  ubuntu.iso  (at the dock)",
			},
		},
		{
			name: "duplicate",
			pkg: queue.PackageView{Name: "Series", Files: []queue.FileView{
				{Number: "FR-0013", Name: "debian.iso", Status: core.StatusQueued},
				{Number: "FR-0014", Name: "ubuntu.iso", Status: core.StatusDuplicate, Error: "Already at the dock as FR-0012"},
			}},
			want: []string{
				`Shipment "Series": 2 parcels`,
				"  FR-0013  debian.iso  (at the dock)",
				"  FR-0014  ubuntu.iso  (already at the dock as FR-0012)",
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fakeAPI(t, c.pkg)
			var stdout, stderr bytes.Buffer
			if code := cmdAdd([]string{"https://example.com/a"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			if got, want := stdout.String(), strings.Join(c.want, "\n")+"\n"; got != want {
				t.Errorf("output:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// A server older than 1.1 refuses the fields it does not know: without -aisle, none is sent.
func TestAddWithoutAisle(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(queue.PackageView{})
	}))
	t.Cleanup(srv.Close)
	t.Setenv("FRET_URL", srv.URL)
	var out, errs bytes.Buffer
	if code := cmdAdd([]string{"https://example.com/a.mkv"}, strings.NewReader(""), &out, &errs); code != 0 {
		t.Fatalf("code %d: %s", code, errs.String())
	}
	if _, sent := got["aisle"]; sent || got["links"] == nil {
		t.Errorf("sent %+v", got)
	}
}

func TestAddAisle(t *testing.T) {
	var got queue.NewPackage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(queue.PackageView{})
	}))
	t.Cleanup(srv.Close)
	t.Setenv("FRET_URL", srv.URL)
	var out, errs bytes.Buffer
	if code := cmdAdd([]string{"-aisle", "Films", "https://example.com/a.mkv"}, strings.NewReader(""), &out, &errs); code != 0 {
		t.Fatalf("code %d: %s", code, errs.String())
	}
	if got.Aisle != "Films" || got.Dir != "" || len(got.Links) != 1 {
		t.Errorf("sent %+v", got)
	}
}

func TestAddFilesAndMagnets(t *testing.T) {
	var got queue.NewPackage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(queue.PackageView{Files: []queue.FileView{{Number: "FR-0001", Status: core.StatusQueued}}})
	}))
	defer srv.Close()
	t.Setenv("FRET_URL", srv.URL)
	dir := t.TempDir()
	torrent, nzb := filepath.Join(dir, "a b.TORRENT"), filepath.Join(dir, "c.nzb")
	for _, p := range []string{torrent, nzb} {
		if err := os.WriteFile(p, []byte("content"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	links := []string{"magnet:?xt=urn:btih:abc&dn=x.torrent", "https://example.com/x.torrent"}
	var stdout, stderr bytes.Buffer
	if code := cmdAdd(append([]string{torrent, nzb}, links...), nil, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !slices.Equal(got.Links, links) || len(got.Files) != 2 || got.Files[0].Name != "a b.TORRENT" || string(got.Files[1].Data) != "content" {
		t.Errorf("sent %+v", got)
	}
	if !strings.Contains(stdout.String(), "unnamed torrent") {
		t.Errorf("output: %s", stdout.String())
	}
	if code := cmdAdd([]string{filepath.Join(dir, "missing.nzb")}, nil, &stdout, &stderr); code != 1 {
		t.Errorf("missing file: exit %d", code)
	}
}
