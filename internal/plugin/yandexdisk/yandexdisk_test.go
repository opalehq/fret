package yandexdisk

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

// fake serves the folder "stuff" (a file and a subfolder) and the file "one", by key and path.
func fake(t *testing.T) (*Hoster, *plugintest.Server) {
	t.Helper()
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL + "/r"
	answer := func(w http.ResponseWriter, r *http.Request, bodies map[string]string) {
		q := r.URL.Query()
		body, ok := bodies[q.Get("public_key")+" "+q.Get("path")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			body = `{"error":"DiskNotFoundError","description":"Resource not found.","message":"x"}`
		}
		_, _ = w.Write([]byte(body))
	}
	s.Handle("GET /r", func(w http.ResponseWriter, r *http.Request) {
		answer(w, r, map[string]string{
			site + "/d/stuff /":           `{"type":"dir","name":"Stuff","path":"/","_embedded":{"items":[{"type":"dir","name":"été 1","path":"/été 1"},{"type":"file","name":"50% #1.zip","path":"/50% #1.zip","size":7}]}}`,
			site + "/d/stuff /été 1":      `{"type":"dir","name":"été 1","path":"/été 1","_embedded":{"items":[]}}`,
			site + "/d/stuff /50% #1.zip": `{"type":"file","name":"50% #1.zip","path":"/50% #1.zip","size":7}`,
			site + "/d/one /":             `{"type":"file","name":"one.tar","path":"/","size":9}`,
			site + "/i/pic /":             `{"type":"file","name":"pic.jpg","path":"/","size":3}`,
			site + "/i/worn /":            `{"type":"file","name":"worn.jpg","path":"/","size":3}`,
		})
	})
	s.Handle("GET /r/download", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("public_key") == site+"/i/worn" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"DiskResourceDownloadLimitExceededError","description":"Limit"}`))
			return
		}
		answer(w, r, map[string]string{
			site + "/d/stuff /50% #1.zip": `{"href":"https://downloader.example/z"}`,
			site + "/d/one /":             `{"href":"https://downloader.example/one"}`,
			site + "/i/pic /":             `{"href":"https://downloader.example/pic"}`,
		})
	})
	return h, s
}

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		"https://disk.yandex.ru/d/AbC-1_x":         {true, true},
		"https://yadi.sk/d/AbC":                    {true, true},
		"https://disk.360.yandex.ru/d/AbC/a%20b":   {true, true},
		"https://disk.yandex.com/i/AbC":            {true, false},
		"https://disk.yandex.com/d/AbC#/a.zip":     {true, false},
		"https://disk.yandex.com/client/disk":      {false, false},
		"https://yandex.ru/d/AbC":                  {false, false},
		"https://disk.yandex.ru.example.com/d/AbC": {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: match %v folder %v, want %v", link, h.Match(u), h.IsFolder(u), want)
		}
	}
}

// Every entry of a folder is a link that opens or downloads in turn.
func TestListThenResolve(t *testing.T) {
	h, _ := fake(t)
	ctx := context.Background()
	l, err := h.List(ctx, "https://yadi.sk/d/stuff", "", nil)
	if err != nil || l.Name != "Stuff" || len(l.Files) != 2 || !l.Files[0].Folder || l.Files[1].Size != 7 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if sub, err := h.List(ctx, l.Files[0].URL, "", nil); err != nil || sub.Name != "été 1" {
		t.Errorf("subfolder %s = %+v, %v", l.Files[0].URL, sub, err)
	}
	if d, err := h.Resolve(ctx, l.Files[1].URL, "", nil); err != nil || d.URL != "https://downloader.example/z" || d.Filename != "50% #1.zip" || d.Size != 7 {
		t.Errorf("file %s = %+v, %v", l.Files[1].URL, d, err)
	}

	l, err = h.List(ctx, "https://disk.yandex.ru/d/one", "", nil)
	if err != nil || l.Name != "one" || len(l.Files) != 1 || l.Files[0].Name != "one.tar" {
		t.Fatalf("single file = %+v, %v", l, err)
	}
	if u, _ := url.Parse(l.Files[0].URL); h.IsFolder(u) {
		t.Errorf("%s would open for ever", u)
	}
	if d, err := h.Resolve(ctx, l.Files[0].URL, "", nil); err != nil || d.URL != "https://downloader.example/one" {
		t.Errorf("single file = %+v, %v", d, err)
	}
}

func TestResolveAndCheck(t *testing.T) {
	h, _ := fake(t)
	ctx := context.Background()
	if d, err := h.Resolve(ctx, "https://disk.yandex.ru/i/pic", "", nil); err != nil || d.URL != "https://downloader.example/pic" || d.Size != 3 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if _, err := h.Resolve(ctx, "https://disk.yandex.ru/i/worn", "", nil); plugin.KindOf(err) != plugin.ErrWait {
		t.Errorf("limit reached: %v", err)
	}
	if info, err := h.Check(ctx, "https://disk.yandex.ru/i/pic"); err != nil || info.Name != "pic.jpg" || info.Online != plugin.Online {
		t.Errorf("Check = %+v, %v", info, err)
	}
	if info, err := h.Check(ctx, "https://disk.yandex.ru/i/none"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}
