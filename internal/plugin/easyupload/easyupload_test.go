package easyupload

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

const page = `<meta name="csrf-token" content="tok"><p class="filebox-title mb-1"> a &amp; b.pdf </p>
<p><strong>File size : </strong> 24.92 MB
</p><script>const downloadWaitingTime = "5";</script>`

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string]bool{
		"https://easyupload.us/W9ENRtDPE9q7fUr/file":    true,
		"https://easyupload.us/W9ENRtDPE9q7fUr/preview": true,
		"https://easyupload.us/contact":                 false,
		"https://easyupload.io/W9ENRtDPE9q7fUr/file":    false,
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestResolve(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	var waited time.Duration
	h.Wait = func(_ context.Context, d time.Duration) error { waited = d; return nil }
	s.Handle("GET /W9ENRtDPE9q7fUr/file", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "1", Path: "/"})
		_, _ = w.Write([]byte(page))
	})
	s.Handle("POST /W9ENRtDPE9q7fUr/download/create", func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("session"); err != nil || r.Header.Get("X-CSRF-TOKEN") != "tok" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"type":"success","download_link":"https:\/\/easyupload.us\/download\/x\/a.pdf"}`))
	})
	ctx := context.Background()
	d, err := h.Resolve(ctx, "https://easyupload.us/W9ENRtDPE9q7fUr/preview", "", nil)
	if err != nil || d.URL != "https://easyupload.us/download/x/a.pdf" || d.Filename != "a & b.pdf" || waited != 6*time.Second {
		t.Errorf("Resolve = %+v, %v after %v", d, err, waited)
	}
	if info, err := h.Check(ctx, "https://easyupload.us/W9ENRtDPE9q7fUr/file"); err != nil || info.Size != plugin.ParseSize("24.92", "MB") {
		t.Errorf("Check = %+v, %v", info, err)
	}
	if info, err := h.Check(ctx, "https://easyupload.us/AAAAAAAAAAAA/file"); err != nil || info.Online != plugin.Offline {
		t.Errorf("missing = %+v, %v", info, err)
	}
}
