package icedrive

import (
	"context"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestCarrier(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base, h.API = s.URL, s.URL+"/api"
	for link, want := range map[string][2]bool{
		"https://icedrive.net/s/189zalSrib":           {true, true},
		"https://icedrive.net/s/189zalSrib#191403851": {true, false},
		"https://icedrive.net/dashboard/":             {false, false},
		"https://example.com/s/189zalSrib":            {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: want %v", link, want)
		}
	}
	s.Reply("GET /s/dir12345", plugintest.Reply{Body: `<p>Filename</p><p class="value"> My dir </p><script>download.init(['folder-25'], 'public')</script>`})
	s.Reply("GET /s/one12345", plugintest.Reply{Body: `<p>Filename</p><p class="value">a.log</p><a onclick="downloadPublicItems(['file-7'], '#btn-public-dl');">`})
	s.Reply("GET /s/home1234", plugintest.Reply{Body: `welcome`})
	s.Reply("GET /api/download-multi?items=folder-25&public=1", plugintest.Reply{Body: `{"error":false,"urls":[{"id":1,"filename":"a.pth","filesize":5,"path":"My dir","url":"https://ice.example/1"},{"id":2,"filename":"b.pth","filesize":6,"path":"My dir/x/y","url":"https://ice.example/2"}]}`})
	s.Reply("GET /api/download-multi?items=file-7&public=1", plugintest.Reply{Body: `{"error":false,"urls":[{"id":7,"filename":"a.log","filesize":9,"path":"","url":"https://ice.example/7"}]}`})
	ctx := context.Background()

	l, err := h.List(ctx, "https://icedrive.net/s/dir12345", "", nil)
	if err != nil || l.Name != "My dir" || len(l.Files) != 2 || l.Files[0].Dir != "" || l.Files[1].Dir != "x/y" {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if d, err := h.Resolve(ctx, l.Files[1].URL, "", nil); err != nil || d.URL != "https://ice.example/2" || d.Filename != "b.pth" || d.Size != 6 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if l, err := h.List(ctx, "https://icedrive.net/s/one12345", "", nil); err != nil || l.Name != "a" || len(l.Files) != 1 {
		t.Errorf("single file = %+v, %v", l, err)
	}
	for _, dead := range []string{"home1234#1", "gone1234#1", "dir12345#99"} {
		if info, err := h.Check(ctx, "https://icedrive.net/s/"+dead); err != nil || info.Online != plugin.Offline {
			t.Errorf("%s = %+v, %v", dead, info, err)
		}
	}
}
