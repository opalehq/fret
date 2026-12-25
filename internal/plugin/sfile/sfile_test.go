package sfile

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestCarrier(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	for link, want := range map[string]bool{
		"https://sfile.mobi/1FjpfJwHxC07":  true,
		"https://sfile.co/agJlyQTbq0T":     true,
		"https://sfile.co/user.php?files=": false,
		"https://example.com/1FjpfJwHxC07": false,
	} {
		if u, _ := url.Parse(link); h.Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
	s.Reply("GET /1FjpfJwHxC07", plugintest.Reply{Header: map[string]string{"Set-Cookie": "PHPSESSID=abc"}, Body: `<a id="download" href="#" data-dw-url="https://sfile.co/download/1FjpfJwHxC07?fid=MUZq&amp;x=1">`})
	s.Handle("GET /download/1FjpfJwHxC07?fid=MUZq&x=1", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("PHPSESSID"); err != nil || c.Value != "abc" {
			_, _ = w.Write([]byte("Expired Download Link"))
			return
		}
		_, _ = w.Write([]byte(`<script>
downloadButton.href = "` + strings.ReplaceAll(s.URL, "/", `\/`) + `\/download\/1055324\/336900\/63fe\/a.hc?is=af&k=31";</script>`))
	})
	s.Handle("GET /download/1055324/336900/63fe/a.hc?is=af&k=31", func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("PHPSESSID"); err != nil {
			http.Redirect(w, r, "/1FjpfJwHxC07", http.StatusFound)
			return
		}
		http.Redirect(w, r, "/downloadfile/a.hc?k=31", http.StatusFound)
	})
	s.Reply("GET /downloadfile/a.hc?k=31", plugintest.Reply{Body: "HC", Header: map[string]string{
		"Content-Type": "application/octet-stream", "Content-Disposition": `attachment; filename="A.hc"`,
	}})
	ctx := context.Background()
	d, err := h.Resolve(ctx, "https://sfile.mobi/1FjpfJwHxC07", "", nil)
	if err != nil || d.URL != s.URL+"/downloadfile/a.hc?k=31" || d.Filename != "A.hc" || d.Size != 2 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, "https://sfile.co/gonegonegone"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}
