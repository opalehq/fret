package filedon

import (
	"context"
	"html"
	"net/http"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func page(flash string) string {
	return `<meta name="csrf-token" content="tok"><div id="app" data-page="` + html.EscapeString(
		`{"props":{"files":{"name":"a & b.mkv","size":12},"sharing_meta":{"allow_download":true},"flash":{`+flash+`}}}`) + `"></div>`
}

func TestResolve(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	posted := false
	s.Handle("GET /view/1WSBo2Su2i", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "1", Path: "/"})
		flash := ""
		if posted {
			flash = `"download_url":"https://store.example/a?x=1&y=2"`
		}
		_, _ = w.Write([]byte(page(flash)))
	})
	s.Handle("POST /download/1WSBo2Su2i", func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("session"); err != nil || r.Header.Get("X-CSRF-TOKEN") != "tok" {
			w.WriteHeader(419)
			return
		}
		posted = true
		http.Redirect(w, r, "/view/1WSBo2Su2i", http.StatusFound)
	})
	s.Reply("GET /view/SAMPLE123", plugintest.Reply{Status: 404})
	ctx := context.Background()
	if info, err := h.Check(ctx, "https://filedon.co/embed/1WSBo2Su2i"); err != nil || info.Name != "a & b.mkv" || info.Size != 12 {
		t.Errorf("Check = %+v, %v", info, err)
	}
	d, err := h.Resolve(ctx, "https://filedon.co/view/1WSBo2Su2i", "", nil)
	if err != nil || d.URL != "https://store.example/a?x=1&y=2" || d.Filename != "a & b.mkv" {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, "https://filedon.co/view/SAMPLE123"); err != nil || info.Online != plugin.Offline {
		t.Errorf("missing = %+v, %v", info, err)
	}
}
