package onedrive

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		"https://1drv.ms/f/c/262fa73419fbaa92/Es1dRoIbvBdM?e=ZnAlFQ":             {true, true},
		"https://1drv.ms/u/s!AbCdEfGhIjKl":                                       {true, false},
		"https://1drv.ms/f/c/262fa73419fbaa92/Es1dRoIbvBdM?e=Z#file=262FA!s72":   {true, false},
		"https://1drv.ms/f/c/262fa73419fbaa92/Es1dRoIbvBdM?e=Z#folder=262FA!s72": {true, true},
		"https://onedrive.live.com/?authkey=%21A&id=ABC%21123&cid=ABC":           {true, true},
		"https://onedrive.live.com/redir?resid=ABC%21123&authkey=%21A#file":      {true, false},
		"https://onedrive.live.com/about/":                                       {false, false},
		"https://1drv.ms/":                                                       {false, false},
		"https://example.com/f/c/262fa73419fbaa92/Es1dRoIbvBdM":                  {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: match %v folder %v, want %v", link, h.Match(u), h.IsFolder(u), want)
		}
	}
}

func TestListThenResolve(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base, h.TokenURL = s.URL, s.URL+"/token"
	tokens := 0
	s.Handle("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		tokens++
		_, _ = fmt.Fprintf(w, `{"token":"t%d"}`, tokens)
	})
	api := func(route, body string) {
		s.Handle("GET "+route, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Badger t2" { // the first token is refused
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(body))
		})
	}
	const dir, one = "https://1drv.ms/f/c/abc/Es1dRoIbvBdM?e=Z", "https://onedrive.live.com/redir?resid=ABC%21123"
	enc := func(l string) string {
		return "/_api/v2.0/shares/u!" + base64.RawURLEncoding.EncodeToString([]byte(l)) + "/driveItem"
	}
	const file = `{"id":"ABC!2","name":"a.zip","size":5,"@content.downloadUrl":"https://dl.example/a","parentReference":{"driveId":"ABC"}}`
	const items = "/personal/abc/_api/v2.0/drive/items/"
	api(enc(dir), `{"id":"ABC!1","name":"Dir","folder":{"childCount":2},"parentReference":{"driveId":"ABC"}}`)
	api(enc(dir)+"/children?%24top=200", `{"value":[{"id":"ABC!3","name":"sub","folder":{}}],"@odata.nextLink":"`+s.URL+`/next"}`)
	api("/next", `{"value":[`+file+`],"@odata.nextLink":"https://elsewhere.example/steal"}`)
	api(items+"ABC!2", file)
	api(items+"ABC!3", `{"id":"ABC!3","name":"sub","folder":{},"parentReference":{"driveId":"ABC"}}`)
	api(items+"ABC!3/children", `{"value":[]}`)
	api(enc(one), file)
	ctx := context.Background()

	l, err := h.List(ctx, dir, "", nil)
	if err != nil || l.Name != "Dir" || len(l.Files) != 2 || !l.Files[0].Folder || l.Files[1].Size != 5 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if tokens != 2 {
		t.Errorf("%d tokens asked for, want 2", tokens)
	}
	if sub, err := h.List(ctx, l.Files[0].URL, "", nil); err != nil || sub.Name != "sub" {
		t.Errorf("subfolder %s = %+v, %v", l.Files[0].URL, sub, err)
	}
	if d, err := h.Resolve(ctx, l.Files[1].URL, "", nil); err != nil || d.URL != "https://dl.example/a" || d.Filename != "a.zip" || d.Size != 5 {
		t.Errorf("file %s = %+v, %v", l.Files[1].URL, d, err)
	}

	l, err = h.List(ctx, one, "", nil)
	if err != nil || l.Name != "a" || len(l.Files) != 1 || l.Files[0].URL != one+"#file" {
		t.Fatalf("single file = %+v, %v", l, err)
	}
	if info, err := h.Check(ctx, l.Files[0].URL); err != nil || info.Name != "a.zip" {
		t.Errorf("Check = %+v, %v", info, err)
	}
	if info, err := h.Check(ctx, "https://1drv.ms/u/c/abc/GoneGoneGone"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}
