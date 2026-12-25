package nextcloud

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		"https://magentacloud.de/s/WmtW4nQLXT6FMA5":                                       {true, true},
		"https://owncloud.gwdg.de/index.php/s/03NvEuIye08kkkL":                            {true, true},
		"https://nx112.your-storageshare.de/s/xL6SXgED7LcGTK4/download":                   {true, true},
		"https://fz-juelich.sciebo.de/index.php/s/3ldKV8hYgDQbKWx#/a%20b/":                {true, true},
		"https://fz-juelich.sciebo.de/index.php/s/3ldKV8hYgDQbKWx#/a/b.csv":               {true, false},
		"https://fz-juelich.sciebo.de/index.php/s/3ldKV8hYgDQbKWx#file":                   {true, false},
		"https://magentacloud.de/login":                                                   {false, false},
		"https://cloud.example.com/s/WmtW4nQLXT6FMA5":                                     {false, false},
		"https://cloud.example.com/index.php/s/WmtW4nQLXT6FMA5":                           {true, true},
		"https://cloud.example.com/index.php/s/short":                                     {false, false},
		"https://nextcloud.example.com/s/WmtW4nQLXT6FMA5":                                 {true, true},
		"http://192.168.1.2:8080/owncloud/index.php/s/WmtW4nQLXT6FMA5":                    {true, true},
		"https://magentacloud.de/s/WmtW4nQLXT6FMA5/download?path=%2Fa&files=b%20c.zip":    {true, false},
		"https://magentacloud.de/s/WmtW4nQLXT6FMA5/download?path=%2F&files=%5B%22a%22%5D": {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: match %v folder %v, want %v", link, h.Match(u), h.IsFolder(u), want)
		}
	}
}

func TestShares(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	const (
		dir  = `<d:response><d:href>/public.php/webdav%</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop></d:propstat></d:response>`
		file = `<d:response><d:href>/public.php/webdav%</d:href><d:propstat><d:prop><d:getcontentlength>5</d:getcontentlength><d:resourcetype/></d:prop></d:propstat></d:response>`
	)
	at := func(tpl, p string) string {
		for i := range tpl {
			if tpl[i] == '%' {
				return tpl[:i] + p + tpl[i+1:]
			}
		}
		return tpl
	}
	shares := map[string]string{ // ID:password and path, to the answer
		"folder12:/":        at(dir, "/") + at(file, "/a%20b.txt") + at(dir, "/sub%20x/"),
		"folder12:/sub x/":  at(dir, "/sub%20x/") + at(file, "/sub%20x/c.bin"),
		"folder12:/a b.txt": at(file, "/a%20b.txt"),
		"single12:pw/":      at(file, "/"),
	}
	dav := func(w http.ResponseWriter, r *http.Request) {
		id, password, _ := r.BasicAuth()
		body, ok := shares[id+":"+password+r.URL.Path[len("/public.php/webdav"):]]
		switch {
		case !ok || r.Header.Get("X-Requested-With") == "":
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodGet:
			w.Header().Set("Content-Disposition", `attachment; filename="one.pdf"`)
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte("12345"))
		default:
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">` + body + `</d:multistatus>`))
		}
	}
	s.Handle("PROPFIND /public.php/webdav/", dav)
	s.Handle("PROPFIND /public.php/webdav/a b.txt", dav)
	s.Handle("PROPFIND /public.php/webdav/sub x/", dav)
	s.Handle("GET /public.php/webdav/", dav)
	s.Reply("GET /index.php/s/folder12", plugintest.Reply{Body: `<meta property="og:title" content="My &amp; share" />`})
	s.Reply("GET /index.php/s/single12", plugintest.Reply{Body: `password?`})
	ctx := context.Background()

	l, err := h.List(ctx, "https://magentacloud.de/s/folder12", "", nil)
	if err != nil || l.Name != "My & share" || len(l.Files) != 2 || l.Files[0].Name != "a b.txt" || l.Files[0].Size != 5 || !l.Files[1].Folder {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if sub, err := h.List(ctx, l.Files[1].URL, "", nil); err != nil || sub.Name != "sub x" || len(sub.Files) != 1 || sub.Files[0].Name != "c.bin" {
		t.Errorf("subfolder %s = %+v, %v", l.Files[1].URL, sub, err)
	}
	if d, err := h.Resolve(ctx, l.Files[0].URL, "", nil); err != nil || d.URL != s.URL+"/public.php/webdav/a%20b.txt" || d.Filename != "a b.txt" || d.Size != 5 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}

	const single = "https://magentacloud.de/s/single12"
	if _, err := h.List(ctx, single, "", nil); plugin.KindOf(err) != plugin.ErrPassword {
		t.Errorf("no password: %v", err)
	}
	l, err = h.List(ctx, single, "pw", nil)
	if err != nil || l.Name != "one" || len(l.Files) != 1 || l.Files[0].Name != "one.pdf" {
		t.Fatalf("single = %+v, %v", l, err)
	}
	if d, err := h.Resolve(ctx, l.Files[0].URL, "pw", nil); err != nil || d.Filename != "one.pdf" || d.Size != 5 {
		t.Errorf("single file = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, "https://magentacloud.de/s/gonegone#file"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}

// Any server may run the software, in a folder and without a certificate.
func TestAddress(t *testing.T) {
	h := New(nil)
	for link, want := range map[string]string{
		"http://192.168.1.2:8080/owncloud/index.php/s/WmtW4nQLXT6FMA5#/a.bin":         "http://192.168.1.2:8080/owncloud/public.php/webdav/a.bin",
		"https://cloud.example.com/index.php/s/WmtW4nQLXT6FMA5":                       "https://cloud.example.com/public.php/webdav/",
		"http://magentacloud.de/s/WmtW4nQLXT6FMA5/download?path=%2Fa&files=b%20c.zip": "https://magentacloud.de/public.php/webdav/a/b%20c.zip",
	} {
		target, err := open(link)
		if err != nil || h.address(target) != want {
			t.Errorf("%s: %s, %v", link, h.address(target), err)
		}
	}
}
