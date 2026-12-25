package filester

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func setup(t *testing.T) (*plugintest.Server, *Hoster) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	return s, h
}

func TestFile(t *testing.T) {
	s, h := setup(t)
	s.Reply("GET /d/PeONA4b", plugintest.Reply{Body: `<span class="x">Size</span>
 <span class="y">12.54 MB</span><script>window.fileName = "Kex\u0026Setup.exe";</script>`})
	s.Reply("POST /v2/api/public/download", plugintest.Reply{Body: `{"file":"88-a.exe","name":"Kex&Setup.exe","server":"https://fsc1.cdn.cr","success":true,"token":"t"}`})
	s.Reply("GET /d/MISSING1", plugintest.Reply{Status: 404})
	ctx := context.Background()
	if info, err := h.Check(ctx, "https://filester.me/d/PeONA4b"); err != nil || info.Name != "Kex&Setup.exe" || info.Size != plugin.ParseSize("12.54", "MB") {
		t.Errorf("Check = %+v, %v", info, err)
	}
	if info, err := h.Check(ctx, "https://filester.me/d/MISSING1"); err != nil || info.Online != plugin.Offline {
		t.Errorf("missing = %+v, %v", info, err)
	}
	d, err := h.Resolve(ctx, "https://filester.me/d/PeONA4b", "", nil)
	if err != nil || d.URL != "https://fsc1.cdn.cr/v2/88-a.exe?download=true&n=Kex%26Setup.exe&token=t" {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
}

const (
	item = `<div class="file-item" data-type="images"
 data-name="NAME"
 data-size="12"
 data-date="2026-05-30T00:00:00Z"
 onclick="window.location.href='/d/ID'"><button onclick="downloadFile('ID')">`
	form = `<input type="hidden" id="nonce" name="nonce" value="n1">`
)

func row(name, id string) string { return strings.NewReplacer("NAME", name, "ID", id).Replace(item) }

func TestFolder(t *testing.T) {
	s, h := setup(t)
	s.Handle("GET /f/1158e261df7b77ce", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("folder_access_token"); err != nil || c.Value != "ok" {
			_, _ = w.Write([]byte(form))
			return
		}
		_, _ = w.Write([]byte(row("b.jpg", "BBB")))
	})
	s.Handle("POST /f/1158e261df7b77ce", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := base64.StdEncoding.DecodeString(r.FormValue("password"))
		if p := strings.Split(string(raw), "|"); len(p) != 3 || p[0] != "secret" || p[2] != "n1" {
			_, _ = w.Write([]byte(form))
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "folder_access_token", Value: "ok", Path: "/"})
		_, _ = w.Write([]byte(`<meta property="og:title" content="ireland"><span class="page-info tnum">1 / 2</span>` +
			`<a href="/f/aaaaaaaaaaaaaaaa">sub</a>` + row("a &amp; a.jpg", "AAA")))
	})
	ctx, link := context.Background(), "https://filester.me/f/1158e261df7b77ce"
	for _, password := range []string{"", "bad"} {
		if _, err := h.List(ctx, link, password, nil); plugin.KindOf(err) != plugin.ErrPassword {
			t.Errorf("password %q: %v", password, err)
		}
	}
	l, err := h.List(ctx, link, "secret", nil)
	if err != nil || l.Name != "ireland" || len(l.Files) != 3 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if f := l.Files[0]; f.URL != "https://filester.me/d/AAA" || f.Name != "a & a.jpg" || f.Size != 12 {
		t.Errorf("first file = %+v", f)
	}
	if !l.Files[1].Folder || l.Files[2].URL != "https://filester.me/d/BBB" {
		t.Errorf("rest = %+v", l.Files[1:])
	}
}
