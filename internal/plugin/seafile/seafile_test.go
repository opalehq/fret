package seafile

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
		"https://cloud.tsinghua.edu.cn/d/16a914d6db2a4b8f80f5/":                {true, true},
		"https://cloud.tsinghua.edu.cn/d/16a914d6db2a4b8f80f5/?p=/a":           {true, true},
		"https://cloud.tsinghua.edu.cn/d/16a914d6db2a4b8f80f5/files/?p=/a.zip": {true, false},
		"https://cloud.tsinghua.edu.cn/f/16a914d6db2a4b8f80f5/?dl=1":           {true, false},
		"https://cloud.tsinghua.edu.cn/accounts/login/":                        {false, false},
		"https://seafile.example.com/d/16a914d6db2a4b8f80f5/":                  {true, true},
		"http://seafile.example.com:8000/seafile/f/7e1a032002/":                {true, false},
		"https://cloud.example.com/d/16a914d6db2a4b8f80f5/":                    {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestLinks(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	const (
		cloud = "https://cloud.tsinghua.edu.cn"
		api   = "/api/v2.1/share-links/aaaaaaaaaa/dirents/"
	)
	bin := func(name string) plugintest.Reply {
		return plugintest.Reply{Body: "12345", Header: map[string]string{
			"Content-Type": "application/octet-stream", "Content-Disposition": `attachment; filename="` + name + `"`,
		}}
	}
	s.Reply("GET "+api+"?path=%2F", plugintest.Reply{Body: `{"dirent_list":[{"is_dir":true,"folder_name":"sub","folder_path":"/sub/"},{"is_dir":false,"file_name":"a b.pth","file_path":"/a b.pth","size":5}]}`})
	s.Reply("GET "+api+"?path=%2Fsub%2F", plugintest.Reply{Body: `{"dirent_list":[]}`})
	s.Reply("GET /d/aaaaaaaaaa/", plugintest.Reply{Body: `dirName: 'evibev', `})
	s.Reply("GET /d/aaaaaaaaaa/files/?p=%2Fa+b.pth&dl=1", bin("a b.pth"))
	s.Reply("GET /f/bbbbbbbbbb/", bin("one.zip"))
	s.Reply("GET /f/cccccccccc/", plugintest.Reply{Body: "<p>Link does not exist</p>", Header: map[string]string{"Content-Type": "text/html"}})
	s.Reply("GET /f/dddddddddd/", plugintest.Reply{Body: `<input type="password" name="password">`, Header: map[string]string{"Content-Type": "text/html"}})
	s.Reply("GET /api/v2.1/share-links/dddddddddd/dirents/", plugintest.Reply{Status: http.StatusForbidden, Body: `{}`})
	ctx := context.Background()

	l, err := h.List(ctx, cloud+"/d/aaaaaaaaaa/", "", nil)
	if err != nil || l.Name != "evibev" || len(l.Files) != 2 || !l.Files[0].Folder || l.Files[1].Size != 5 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if sub, err := h.List(ctx, l.Files[0].URL, "", nil); err != nil || sub.Name != "sub" {
		t.Errorf("subfolder %s = %+v, %v", l.Files[0].URL, sub, err)
	}
	if d, err := h.Resolve(ctx, l.Files[1].URL, "", nil); err != nil || d.URL != s.URL+"/d/aaaaaaaaaa/files/?p=%2Fa+b.pth&dl=1" || d.Filename != "a b.pth" || d.Size != 5 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if d, err := h.Resolve(ctx, cloud+"/f/bbbbbbbbbb/", "", nil); err != nil || d.Filename != "one.zip" {
		t.Errorf("single file = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, cloud+"/f/cccccccccc/"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
	if _, err := h.Resolve(ctx, cloud+"/f/dddddddddd/", "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("password: %v", err)
	}
	if _, err := h.List(ctx, cloud+"/d/dddddddddd/", "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("password: %v", err)
	}
	if _, err := h.List(ctx, cloud+"/d/eeeeeeeeee/", "", nil); plugin.KindOf(err) != plugin.ErrOffline {
		t.Errorf("dead folder: %v", err)
	}
}
