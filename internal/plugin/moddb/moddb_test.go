package moddb

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestCarrier(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	for link, want := range map[string]bool{
		"https://www.moddb.com/downloads/start/277404":                  true,
		"https://www.moddb.com/addons/start/12":                         true,
		"https://www.moddb.com/mods/stalker-anomaly/downloads/full-153": true,
		"https://www.indiedb.com/games/abc/downloads/demo":              true,
		"https://www.moddb.com/mods/stalker-anomaly":                    false,
		"https://www.moddb.com/mods/stalker-anomaly/downloads":          false,
		"https://example.com/downloads/start/277404":                    false,
	} {
		if u, _ := url.Parse(link); h.Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
	s.Reply("GET /mods/x/downloads/full", plugintest.Reply{Body: `<a href="/downloads/start/277404" id="downloadmirrorstoggle">Download Now</a>`})
	s.Reply("GET /mods/x/downloads/none", plugintest.Reply{Body: `soon`})
	s.Reply("GET /downloads/start/277404", plugintest.Reply{Body: `<a href="/downloads/mirror/277404/134/f4f614">download a.7z</a>`})
	s.Handle("GET /downloads/mirror/277404/134/f4f614", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/dl/2024/a.7z?st=x&e=1", http.StatusFound)
	})
	s.Reply("GET /dl/2024/a.7z?st=x&e=1", plugintest.Reply{Body: "7z", Header: map[string]string{"Content-Type": "application/x-7z-compressed"}})
	ctx := context.Background()
	d, err := h.Resolve(ctx, "https://www.moddb.com/mods/x/downloads/full", "", nil)
	if err != nil || d.URL != s.URL+"/downloads/mirror/277404/134/f4f614" || d.Filename != "a.7z" || d.Size != 2 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if _, err := h.Resolve(ctx, "https://www.moddb.com/mods/x/downloads/none", "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("no file: %v", err)
	}
	if info, err := h.Check(ctx, "https://www.moddb.com/downloads/start/1"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}
