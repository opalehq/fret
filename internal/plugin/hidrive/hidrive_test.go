package hidrive

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestMatch(t *testing.T) {
	for link, want := range map[string]string{
		"https://my.hidrive.com/lnk/IUyEan7ye":           "my.hidrive.com",
		"https://hidrive.ionos.com/lnk/DS8RmJ8r1":        "hidrive.ionos.com",
		"https://www.hidrive.strato.com/wget/DS8RmJ8r1":  "hidrive.strato.com",
		"https://my.hidrive.com/share/abcdefgh":          "my.hidrive.com",
		"https://my.hidrive.com.example.com/lnk/abcdefg": "",
	} {
		u, _ := url.Parse(link)
		if host, _ := parse(u); host != want {
			t.Errorf("%s = %q, want %q", link, host, want)
		}
	}
}

func TestResolveAndCheck(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	s.Reply("GET /api/sharelink/info?id=alive1", plugintest.Reply{Body: `{"id":"alive1","has_password":false}`})
	s.Reply("GET /api/sharelink/info?id=locked", plugintest.Reply{Body: `{"id":"locked","has_password":true}`})
	s.Handle("GET /api/sharelink/download", func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("id") == "locked" && q.Get("password") != "a&b" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="x.log"`)
		_, _ = w.Write([]byte("log"))
	})
	ctx := context.Background()
	const site = "https://my.hidrive.com/lnk/"
	if d, err := h.Resolve(ctx, site+"alive1", "", nil); err != nil || d.URL != s.URL+"/api/sharelink/download?id=alive1" || d.Filename != "x.log" || d.Size != 3 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if d, err := h.Resolve(ctx, site+"locked", "a&b", nil); err != nil || d.Filename != "x.log" {
		t.Errorf("with its password = %+v, %v", d, err)
	}
	for _, pw := range []string{"", "no"} {
		if _, err := h.Resolve(ctx, site+"locked", pw, nil); plugin.KindOf(err) != plugin.ErrPassword {
			t.Errorf("password %q: %v", pw, err)
		}
	}
	if info, err := h.Check(ctx, site+"locked"); err != nil || info.Online != plugin.Online {
		t.Errorf("protected = %+v, %v", info, err)
	}
	if info, err := h.Check(ctx, site+"gone12"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}

func TestFolder(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	s.Handle("POST /api/share/token", func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("id") == "2-hpbu3.3u" && r.PostFormValue("password") == "pw" {
			_, _ = w.Write([]byte(`{"access_token":"tok","root_name":"My%20dir"}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
	})
	s.Handle("GET /api/dir", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Authorization") != "Bearer tok":
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Query().Get("path") == "/a b":
			_, _ = w.Write([]byte(`{"members":[]}`))
		default:
			_, _ = w.Write([]byte(`{"members":[{"id":"b1.2","name":"x%20y.pdf","type":"file","size":3},{"id":"b1.3","name":"a%20b","type":"dir"}]}`))
		}
	})
	s.Reply("GET /api/file?attachment=true&pid=b1.2", plugintest.Reply{Body: "PDF", Header: map[string]string{
		"Content-Type": "application/pdf", "Content-Disposition": `attachment; filename="x y.pdf"`,
	}})
	ctx := context.Background()
	const link = "https://my.hidrive.com/share/2-hpbu3.3u"
	if _, err := h.List(ctx, link, "", nil); plugin.KindOf(err) != plugin.ErrPassword {
		t.Errorf("no password: %v", err)
	}
	l, err := h.List(ctx, link, "pw", nil)
	if err != nil || l.Name != "My dir" || len(l.Files) != 2 || l.Files[0].Name != "x y.pdf" || !l.Files[1].Folder {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if sub, err := h.List(ctx, l.Files[1].URL, "pw", nil); err != nil || sub.Name != "a b" || len(sub.Files) != 0 {
		t.Errorf("subfolder %s = %+v, %v", l.Files[1].URL, sub, err)
	}
	if u, _ := url.Parse(l.Files[0].URL); h.IsFolder(u) {
		t.Errorf("%s must be a file", u)
	}
	d, err := h.Resolve(ctx, l.Files[0].URL, "pw", nil)
	if err != nil || d.Filename != "x y.pdf" || d.Size != 3 || d.Header.Get("Authorization") != "Bearer tok" {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
}
