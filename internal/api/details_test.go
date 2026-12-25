package api

import (
	"testing"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/config"
)

func TestFilesOfADownload(t *testing.T) {
	e := newEnv(t, config.AuthNone)
	e.fake.Put(clients.Download{ID: "abc", Name: "debian", State: clients.StateDownloading, Size: 10})
	e.do("POST", "/api/v1/clients", `{"driver":"fake","url":"http://nas"}`, nil)
	const files = "/api/v1/clients/1/downloads/abc/files"

	var list struct{ Files []clients.File }
	if code := e.do("GET", files, "", &list); code != 200 || list.Files == nil {
		t.Fatalf("a magnet without files yet: %d %+v", code, list)
	}
	e.fake.SetContent("abc", clients.Content{Files: []clients.File{
		{Path: "a", Priority: clients.FileNormal}, {Index: 1, Path: "b", Priority: clients.FileNormal},
	}})
	if code := e.do("PATCH", files, `{"files":[{"index":1,"priority":"skip"}]}`, nil); code != 204 {
		t.Fatalf("%d", code)
	}
	// Then without any file left, or with an unknown priority.
	for _, body := range []string{`{"files":[{"index":0,"priority":"skip"}]}`, `{"files":[{"index":0,"priority":"5"}]}`} {
		if code := e.do("PATCH", files, body, nil); code != 400 {
			t.Errorf("%s: %d", body, code)
		}
	}
	if e.do("GET", files, "", &list); list.Files[1].Priority != clients.FileSkip || list.Files[0].Priority != clients.FileNormal {
		t.Fatalf("%+v", list)
	}
	if code := e.do("GET", "/api/v1/clients/1/downloads/nope/files", "", nil); code != 404 {
		t.Fatalf("unknown download: %d", code)
	}
	// The fake client knows nothing of trackers and peers.
	if code := e.do("GET", "/api/v1/clients/1/downloads/abc/peers", "", nil); code != 502 {
		t.Fatalf("%d", code)
	}
	for path, body := range map[string]string{
		"/downloads/abc/trackers":        `{"urls":["file:///etc/passwd"]}`,
		"/downloads/abc/trackers/remove": `{"url":""}`,
		"/downloads/abc/peers":           `{"peers":["example.org:80"]}`,
		"/peers/ban":                     `{"ip":"everyone"}`,
	} {
		if code := e.do("POST", "/api/v1/clients/1"+path, body, nil); code != 400 {
			t.Errorf("%s: %d", path, code)
		}
	}
}
