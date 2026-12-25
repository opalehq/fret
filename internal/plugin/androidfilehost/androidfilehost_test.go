package androidfilehost

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

const page = `<title>Dolby Atmos Amaze.zip |  by djsubterrain for OnePlus 7 Pro</title>
<span class="file-attr-value">439<br></span><span class="file-attr-value">73.3MB<br></span>`

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string]bool{
		"https://androidfilehost.com/?fid=6006931924117910379":     true,
		"https://www.androidfilehost.com/?fid=6006931924117910379": true,
		"https://androidfilehost.com/?w=developers&did=551":        false,
		"https://example.com/?fid=6006931924117910379":             false,
	} {
		if u, _ := url.Parse(link); h.Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestFile(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	s.Reply("GET /?fid=60069319", plugintest.Reply{Body: page})
	s.Reply("GET /?fid=99999999", plugintest.Reply{Body: page})
	s.Reply("GET /?fid=11111111", plugintest.Reply{Body: "<title>AndroidFileHost.com |  Download GApps, Roms and more.</title>"})
	s.Handle("POST /libs/otf/mirrors.otf.php", func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("fid") != "60069319" || r.PostFormValue("action") != "getdownloadmirrors" {
			_, _ = w.Write([]byte(`{"STATUS":"1","MIRRORS":[]}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"STATUS":"1","MIRRORS":[{"url":"%s/dead"},{"url":"%[1]s/dl/a.zip"}]}`, s.URL)
	})
	s.Reply("GET /dead", plugintest.Reply{Status: 503})
	s.Reply("GET /dl/a.zip", plugintest.Reply{Body: "PK", Header: map[string]string{"Content-Type": "application/zip"}})

	ctx, link := context.Background(), "https://androidfilehost.com/?fid="
	if info, err := h.Check(ctx, link+"60069319"); err != nil || info.Name != "Dolby Atmos Amaze.zip" || info.Size != plugin.ParseSize("73.3", "MB") {
		t.Errorf("Check = %+v, %v", info, err)
	}
	if info, err := h.Check(ctx, link+"11111111"); err != nil || info.Online != plugin.Offline {
		t.Errorf("unknown = %+v, %v", info, err)
	}
	d, err := h.Resolve(ctx, link+"60069319", "", nil)
	if err != nil || d.URL != s.URL+"/dl/a.zip" || d.Filename != "Dolby Atmos Amaze.zip" || d.Size != 2 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if _, err := h.Resolve(ctx, link+"99999999", "", nil); plugin.KindOf(err) != plugin.ErrOffline {
		t.Errorf("no mirror: %v", err)
	}
}
