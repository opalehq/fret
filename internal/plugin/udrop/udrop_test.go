package udrop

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
		"https://www.udrop.com/lRdY/puzzles.zip":  true,
		"https://udrop.com/file/5HFB/IMG_1.jpg":   true,
		"https://www.udrop.com/faq":               false,
		"https://www.udrop.com/ajax/upload":       false,
		"https://example.com/file/5HFB/IMG_1.jpg": false,
	} {
		if u, _ := url.Parse(link); h.Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
	s.Handle("GET /file/lRdY/a.zip", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/lRdY/a.zip?download_token=x", http.StatusFound)
	})
	s.Reply("GET /lRdY/a.zip", plugintest.Reply{Body: "PK", Header: map[string]string{"Content-Type": "application/zip"}})
	ctx := context.Background()
	d, err := h.Resolve(ctx, "https://www.udrop.com/lRdY/a.zip", "", nil)
	if err != nil || d.URL != s.URL+"/file/lRdY/a.zip" || d.Filename != "a.zip" || d.Size != 2 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, "https://www.udrop.com/gone/a.zip"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}
