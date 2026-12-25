package rootz

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string]bool{
		"https://rootz.so/d/1pGKXY":     true,
		"https://www.rootz.so/d/298Gi8": true,
		"https://rootz.so/pricing":      false,
		"https://notrootz.so/d/1pGKXY":  false,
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
	ctx := context.Background()
	guard := func(route string, next http.HandlerFunc) {
		s.Handle(route, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Page-Token") != "tok.1" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			next(w, r)
		})
	}
	describe := func(id, more string) string {
		s.Reply("GET /d/"+id, plugintest.Reply{Body: `<script>self.push([1,"{\"pageToken\":\"tok.1\"}"])</script>`})
		guard("GET /api/files/download-by-short/"+id, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"fileId":"f-1","fileName":"a.rar","size":5,` + more + `}}`))
		})
		return "https://rootz.so/d/" + id
	}
	guard("GET /api/files/proxy-download/f-1", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/r2/a.rar?sig=1", http.StatusFound)
	})
	s.Reply("GET /r2/a.rar?sig=1", plugintest.Reply{Body: "hello", Header: map[string]string{"Content-Type": "application/x-compressed"}})

	d, err := h.Resolve(ctx, describe("aaaaaa", `"status":"active","downloadAllowed":true`), "", nil)
	if err != nil || d.URL != s.URL+"/r2/a.rar?sig=1" || d.Filename != "a.rar" || d.Size != 5 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, describe("bbbbbb", `"status":"deleted"`)); err != nil || info.Online != plugin.Offline {
		t.Errorf("deleted = %+v, %v", info, err)
	}
	if _, err := h.Resolve(ctx, describe("cccccc", `"status":"active","downloadAllowed":true,"cooldownRemaining":90`), "", nil); plugin.WaitOf(err) != 90*time.Second {
		t.Errorf("cooldown: %v", err)
	}
	if _, err := h.Resolve(ctx, describe("dddddd", `"status":"active","passwordProtected":true`), "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("password: %v", err)
	}
	if info, err := h.Check(ctx, "https://rootz.so/d/eeeeee"); err != nil || info.Online != plugin.Offline {
		t.Errorf("missing = %+v, %v", info, err)
	}
}
