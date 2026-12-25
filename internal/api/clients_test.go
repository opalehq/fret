package api

import (
	"errors"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/config"
	"github.com/opalehq/fret/internal/queue"
)

type downloadsAnswer struct {
	Client    clients.View `json:"client"`
	Downloads []struct {
		ID     string `json:"id"`
		FileID int64  `json:"fileId"`
	} `json:"downloads"`
}

func TestClientsLifeCycle(t *testing.T) {
	e := newEnv(t, config.AuthNone)
	e.fake.Put(clients.Download{ID: "abc", Name: "debian", State: clients.StateDownloading, Size: 10})

	var bad struct{ Error apiError }
	if code := e.do("POST", "/api/v1/clients", `{"driver":"nope","url":"http://nas"}`, &bad); code != 400 || bad.Error.Code != "unknown_driver" {
		t.Fatalf("%d %+v", code, bad)
	}
	var c clients.View
	if code := e.do("POST", "/api/v1/clients", `{"driver":"fake","url":"http://nas","secret":"hunter2"}`, &c); code != 201 || c.Status != clients.StatusOK {
		t.Fatalf("%d %+v", code, c)
	}

	var list downloadsAnswer
	if code := e.do("GET", "/api/v1/clients/1/downloads", "", &list); code != 200 || len(list.Downloads) != 1 || list.Downloads[0].FileID != 0 {
		t.Fatalf("%d %+v", code, list)
	}
	var p queue.PackageView
	if code := e.do("POST", "/api/v1/clients/1/downloads/abc/take", `{}`, &p); code != 201 || p.Name != "debian" {
		t.Fatalf("%d %+v", code, p)
	}
	if e.do("GET", "/api/v1/clients/1/downloads", "", &list); list.Downloads[0].FileID != p.Files[0].ID {
		t.Fatalf("the download does not point at its parcel: %+v", list)
	}
	for path, want := range map[string]string{
		"POST /api/v1/clients/1/downloads/abc/take": "already_taken",
		"DELETE /api/v1/clients/1/downloads/abc":    "download_is_parcel",
		"DELETE /api/v1/clients/1":                  "client_in_use",
	} {
		method, url, _ := strings.Cut(path, " ")
		if code := e.do(method, url, `{}`, &bad); code != 409 || bad.Error.Code != want {
			t.Errorf("%s: %d %s, want %s", path, code, bad.Error.Code, want)
		}
	}

	e.fake.Fail(errors.Join(clients.ErrUnreachable, errors.New("refused")))
	if code := e.do("DELETE", "/api/v1/files/1", "", &bad); code != 502 || bad.Error.Code != "client_unreachable" {
		t.Fatalf("%d %+v", code, bad)
	}
	e.fake.Fail(nil)
	if code := e.do("DELETE", "/api/v1/files/1?client=other", "", nil); code != 400 {
		t.Fatalf("unknown fate: %d", code)
	}
	if code := e.do("DELETE", "/api/v1/files/1?client=files", "", nil); code != 204 {
		t.Fatalf("%d", code)
	}
	if _, ok := e.fake.Get("abc"); ok || len(e.fake.Deleted()) != 1 {
		t.Fatal("the download or its files are still there")
	}
	if code := e.do("DELETE", "/api/v1/clients/1", "", nil); code != 204 {
		t.Fatalf("%d", code)
	}
}
