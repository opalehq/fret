package gigafile

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

const id = "b1710644720f7ba1dc53925b3882422e"

func TestMatch(t *testing.T) {
	for link, want := range map[string]bool{
		"https://127.gigafile.nu/0503-" + id:             true,
		"https://gigafile.nu/0503-" + id:                 false,
		"https://127.gigafile.nu/privacy.php":            false,
		"https://127.gigafile.nu.example.com/0503-" + id: false,
	} {
		if u, _ := url.Parse(link); New(nil).Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestResolveAndCheck(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	single := func(file, key string) plugintest.Reply {
		return plugintest.Reply{Header: map[string]string{"Set-Cookie": "gfsid=abc; path=/"}, Body: `var file = "` + file + `"; var size = 4;
			<span id="dl" class="x" onclick="download('` + file + `', ` + key + `, false);"> a &amp; b.zip </span>`}
	}
	s.Reply("GET /0101-"+id, single("0101-x", "false"))
	s.Reply("GET /0202-"+id, single("0202-x", "true"))
	s.Reply("GET /0303-"+id, plugintest.Reply{Body: `var file = "0303-x"; <span class="matomete_zip_filename">all.zip</span><button onclick="download_zip('0303-x', false)">`})
	s.Reply("GET /0404-"+id, plugintest.Reply{Status: http.StatusFound, Header: map[string]string{"Location": "{{base}}/"}})
	s.Reply("GET /", plugintest.Reply{Body: "home"})
	s.Handle("GET /download.php", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("gfsid"); err != nil || c.Value != "abc" || r.FormValue("file") == "0202-x" && r.FormValue("dlkey") != "1234" {
			w.Header().Set("Content-Type", "text/html")
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="a & b.zip"`)
		_, _ = w.Write([]byte("PK.."))
	})
	s.Reply("GET /dl_zip.php?file=0303-x", plugintest.Reply{Body: "PK", Header: map[string]string{"Content-Type": "application/zip"}})

	ctx := context.Background()
	const site = "https://12.gigafile.nu/"
	d, err := h.Resolve(ctx, site+"0101-"+id, "", nil)
	if err != nil || d.URL != s.URL+"/download.php?file=0101-x" || d.Filename != "a & b.zip" || d.Size != 4 || d.Header.Get("Cookie") != "gfsid=abc" {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if _, err := h.Resolve(ctx, site+"0202-"+id, "1234", nil); err != nil {
		t.Errorf("with its key: %v", err)
	}
	for _, key := range []string{"", "9999"} {
		if _, err := h.Resolve(ctx, site+"0202-"+id, key, nil); plugin.KindOf(err) != plugin.ErrPassword {
			t.Errorf("key %q: %v", key, err)
		}
	}
	if d, err := h.Resolve(ctx, site+"0303-"+id, "", nil); err != nil || d.URL != s.URL+"/dl_zip.php?file=0303-x" || d.Filename != "all.zip" {
		t.Errorf("several files = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, site+"0101-"+id); err != nil || info.Name != "a & b.zip" || info.Size != 4 {
		t.Errorf("Check = %+v, %v", info, err)
	}
	if info, err := h.Check(ctx, site+"0404-"+id); err != nil || info.Online != plugin.Offline {
		t.Errorf("expired = %+v, %v", info, err)
	}
}
