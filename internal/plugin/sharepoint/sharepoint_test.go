package sharepoint

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

const (
	site   = "https://acme-my.sharepoint.com"
	folder = "/:f:/g/personal/bob_acme/Eabc"
	file   = "/:u:/g/personal/bob_acme/Edef"
	locked = "/:u:/s/team/Eghi"
)

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		site + folder + "?e=x1":                                {true, true},
		site + folder + "#folder=/personal/bob_acme/D/sub":     {true, true},
		site + folder + "#file=/personal/bob_acme/D/a%20b.bin": {true, false},
		site + file: {true, false},
		site + "/personal/bob_acme/_layouts/15/onedrive.aspx": {false, false},
		"https://sharepoint.com" + file:                       {false, false},
		"https://acme.sharepoint.com.example.com" + file:      {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func fake(t *testing.T) (*Hoster, *plugintest.Server) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	return h, s
}

func enter(w http.ResponseWriter, r *http.Request, to string) {
	http.SetCookie(w, &http.Cookie{Name: "FedAuth", Value: "guest", Path: "/"})
	http.Redirect(w, r, to, http.StatusFound)
}

func TestFolder(t *testing.T) {
	h, s := fake(t)
	s.Handle("GET "+folder, func(w http.ResponseWriter, r *http.Request) {
		enter(w, r, "/personal/bob_acme/_layouts/15/onedrive.aspx?id=%2Fpersonal%2Fbob%5Facme%2FD&ga=1")
	})
	s.Reply("GET /personal/bob_acme/_layouts/15/onedrive.aspx?id=%2Fpersonal%2Fbob%5Facme%2FD&ga=1", plugintest.Reply{Body: "<title>OneDrive</title>"})
	// Paths hold parentheses and quotes: answer by content rather than by route.
	inner := s.Config.Handler
	s.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/_api/") {
			inner.ServeHTTP(w, r)
			return
		}
		if c, err := r.Cookie("FedAuth"); err != nil || c.Value != "guest" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/personal/bob_acme/_api/web/GetFolderByServerRelativePath(DecodedUrl='/personal/bob_acme/D')/Folders":
			_, _ = w.Write([]byte(`{"value":[{"Name":"l'été","ServerRelativeUrl":"/personal/bob_acme/D/l'été"}]}`))
		case "/personal/bob_acme/_api/web/GetFolderByServerRelativePath(DecodedUrl='/personal/bob_acme/D')/Files":
			_, _ = w.Write([]byte(`{"value":[{"Name":"a b.bin","ServerRelativeUrl":"/personal/bob_acme/D/a b.bin","Length":"5"}]}`))
		case "/personal/bob_acme/_api/web/GetFolderByServerRelativePath(DecodedUrl='/personal/bob_acme/D/l''été')/Folders",
			"/personal/bob_acme/_api/web/GetFolderByServerRelativePath(DecodedUrl='/personal/bob_acme/D/l''été')/Files":
			_, _ = w.Write([]byte(`{"value":[]}`))
		case "/personal/bob_acme/_api/web/GetFileByServerRelativePath(DecodedUrl='/personal/bob_acme/D/a b.bin')":
			_, _ = w.Write([]byte(`{"Name":"a b.bin","Length":"5"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()
	l, err := h.List(ctx, site+folder+"?e=x1", "", nil)
	if err != nil || l.Name != "D" || len(l.Files) != 2 || !l.Files[0].Folder || l.Files[1].Size != 5 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if sub, err := h.List(ctx, l.Files[0].URL, "", nil); err != nil || sub.Name != "l'été" || len(sub.Files) != 0 {
		t.Errorf("subfolder = %+v, %v", sub, err)
	}
	d, err := h.Resolve(ctx, l.Files[1].URL, "", nil)
	if err != nil || d.URL != s.URL+"/personal/bob_acme/_layouts/15/download.aspx?SourceUrl=%2Fpersonal%2Fbob_acme%2FD%2Fa+b.bin" ||
		d.Header.Get("Cookie") != "FedAuth=guest" || d.Filename != "a b.bin" || d.Size != 5 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, site+folder+"#file=/personal/bob_acme/D/gone"); err != nil || info.Online != plugin.Offline {
		t.Errorf("gone = %+v, %v", info, err)
	}
}

func TestFile(t *testing.T) {
	h, s := fake(t)
	served := plugintest.Reply{Body: "hello", Header: map[string]string{"Content-Type": "application/octet-stream", "Content-Disposition": `attachment; filename="a.7z"`}}
	s.Handle("GET "+file+"?download=1", func(w http.ResponseWriter, r *http.Request) {
		enter(w, r, "/personal/bob_acme/Documents/a.7z?ga=1")
	})
	s.Reply("GET /personal/bob_acme/Documents/a.7z?ga=1", served)
	ctx := context.Background()
	d, err := h.Resolve(ctx, site+file+"?e=eRUc50", "", nil)
	if err != nil || d.URL != s.URL+"/personal/bob_acme/Documents/a.7z?ga=1" || d.Filename != "a.7z" || d.Size != 5 || d.Header.Get("Cookie") != "FedAuth=guest" {
		t.Errorf("Resolve = %+v, %v", d, err)
	}

	const ask = `<form action="/sites/team/_layouts/15/guestaccess.aspx?share=E"><input type="hidden" name="__EVENTTARGET" value="">
		<input type="hidden" name="__VIEWSTATE" value="vs"><input name="txtPassword" type="password"><input type="button" name="btnSubmitPassword" value="Verify"></form>`
	s.Reply("GET "+locked+"?download=1", plugintest.Reply{Body: ask})
	s.Handle("POST /sites/team/_layouts/15/guestaccess.aspx?share=E", func(w http.ResponseWriter, r *http.Request) {
		f := r.PostForm
		if f.Get("txtPassword") != "pw" || f.Get("__VIEWSTATE") != "vs" || f.Get("__EVENTTARGET") != "btnSubmitPassword" || f.Has("btnSubmitPassword") {
			_, _ = w.Write([]byte(ask))
			return
		}
		enter(w, r, "/personal/bob_acme/Documents/a.7z?ga=1")
	})
	for _, password := range []string{"", "bad"} {
		if _, err := h.Resolve(ctx, site+locked, password, nil); plugin.KindOf(err) != plugin.ErrPassword {
			t.Errorf("password %q: %v", password, err)
		}
	}
	if d, err := h.Resolve(ctx, site+locked, "pw", nil); err != nil || d.Filename != "a.7z" {
		t.Errorf("password = %+v, %v", d, err)
	}
}

func TestRefusals(t *testing.T) {
	h, s := fake(t)
	ctx := context.Background()
	for _, c := range []struct {
		reply plugintest.Reply
		kind  plugin.ErrorKind
	}{
		{plugintest.Reply{Status: 404}, plugin.ErrOffline},
		{plugintest.Reply{Status: 403}, plugin.ErrUnsupported},
		{plugintest.Reply{Body: "Sorry, the link has expired."}, plugin.ErrOffline},
	} {
		s.Reply("GET "+file+"?download=1", c.reply)
		if _, err := h.Resolve(ctx, site+file, "", nil); plugin.KindOf(err) != c.kind {
			t.Errorf("%+v: %v", c.reply, err)
		}
	}
}
