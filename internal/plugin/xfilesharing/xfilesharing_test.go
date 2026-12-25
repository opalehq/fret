package xfilesharing

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func fake(t *testing.T) (*Hoster, *plugintest.Server, *[]time.Duration) {
	t.Helper()
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"), Site{"test", "Test", []string{"test.example", "alias.example"}})
	h.Base = s.URL
	var waits []time.Duration
	h.Wait = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	return h, s, &waits
}

const last = `<form method="POST"><input name="op" value="download2"><input name="id" value="x"><input name="method_premium" value="1">%</form>`

func TestSites(t *testing.T) {
	names := map[string]bool{}
	for _, h := range All(nil) {
		if names[h.Name()] {
			t.Errorf("%s is listed twice", h.Name())
		}
		names[h.Name()] = true
		u, _ := url.Parse("https://www." + h.Domains()[0] + "/0z1j46xh4597/A_b.apk.html")
		if !h.Match(u) {
			t.Errorf("%s does not match %s", h.Name(), u)
		}
	}
	h, _, _ := fake(t)
	for link, want := range map[string]bool{
		"https://test.example/0z1j46xh4597":        true,
		"https://alias.example/0z1j46xh4597.html":  true,
		"https://test.example/premium.html":        false,
		"https://test.example/0z1j46xh4597/a/b":    false,
		"https://other.example/0z1j46xh4597/a.zip": false,
	} {
		if u, _ := url.Parse(link); h.Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

// Two forms and a countdown, then a page with the link.
func TestResolveByPage(t *testing.T) {
	h, s, waits := fake(t)
	s.Reply("GET /aaaaaaaaaaaa", plugintest.Reply{Body: `<style>.cf-turnstile{}</style>
		<form><input name="op" value="login"></form>
		<form><input name="op" value="download1"><input name="fname" value="a b.zip"></form> (58.3 MB)`})
	s.Handle("POST /aaaaaaaaaaaa", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("lang"); err != nil || c.Value != "english" || r.PostForm.Has("method_premium") {
			t.Errorf("request = %v, %v", r.Cookies(), r.PostForm)
		}
		if r.PostForm.Get("op") == "download1" {
			_, _ = w.Write([]byte(`<span id="countdown">Wait <span class="seconds yellow"><b>6</b></span></span>` + last))
			return
		}
		_, _ = w.Write([]byte(`<a href="https://test.example/faq">x</a><a href="https://dl1.test.example/cgi-bin/dl.cgi/r3iqts6b4n3xx3tcjvy4am7h/a%20b.zip">Download</a>`))
	})
	ctx := context.Background()
	const link = "https://test.example/aaaaaaaaaaaa"
	d, err := h.Resolve(ctx, link, "", nil)
	if err != nil || d.Filename != "a b.zip" || d.URL != "https://dl1.test.example/cgi-bin/dl.cgi/r3iqts6b4n3xx3tcjvy4am7h/a%20b.zip" {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if len(*waits) != 1 || (*waits)[0] != 7*time.Second {
		t.Errorf("waits = %v", *waits)
	}
	if info, err := h.Check(ctx, link); err != nil || info.Name != "a b.zip" || info.Size != plugin.ParseSize("58.3", "MB") {
		t.Errorf("Check = %+v, %v", info, err)
	}
}

func TestResolveByRedirectionOrStorage(t *testing.T) {
	h, s, _ := fake(t)
	s.Reply("GET /aaaaaaaaaaaa", plugintest.Reply{Body: last})
	s.Reply("POST /aaaaaaaaaaaa", plugintest.Reply{Status: 302, Header: map[string]string{"Location": "https://fs.test.example/d/qsv7kjf5d2glhnftgxupjs6w/m.avi"}})
	s.Reply("GET /bbbbbbbbbbbb", plugintest.Reply{Body: last})
	s.Reply("POST /bbbbbbbbbbbb", plugintest.Reply{Body: `<a href="https://s3.example/up/bbbbbbbbbbbb?a=1&amp;X-Amz-Signature=0f">Download</a>`})
	s.Reply("GET /cccccccccccc", plugintest.Reply{Body: last})
	s.Reply("POST /cccccccccccc", plugintest.Reply{Status: 302, Header: map[string]string{"Location": "/cccccccccccc"}})
	ctx := context.Background()
	if d, err := h.Resolve(ctx, "https://test.example/aaaaaaaaaaaa", "", nil); err != nil || d.Filename != "m.avi" {
		t.Errorf("redirection = %+v, %v", d, err)
	}
	if d, err := h.Resolve(ctx, "https://test.example/bbbbbbbbbbbb", "", nil); err != nil || d.URL != "https://s3.example/up/bbbbbbbbbbbb?a=1&X-Amz-Signature=0f" || d.Filename != "" {
		t.Errorf("storage = %+v, %v", d, err)
	}
	if _, err := h.Resolve(ctx, "https://test.example/cccccccccccc", "", nil); plugin.KindOf(err) != plugin.ErrTemporary {
		t.Errorf("sent back to the page: %v", err)
	}
}

func TestRefusals(t *testing.T) {
	h, s, _ := fake(t)
	ctx := context.Background()
	for id, c := range map[string]struct {
		body string
		kind plugin.ErrorKind
		wait time.Duration
	}{
		"aaaaaaaaaaaa": {`<b>File Not Found</b>`, plugin.ErrOffline, 0},
		"bbbbbbbbbbbb": {`This file is available for <b>Premium Users</b> only`, plugin.ErrPremium, 0},
		"cccccccccccc": {`You have to wait 1 hour, 2 minutes, 3 seconds till next download`, plugin.ErrWait, time.Hour + 2*time.Minute + 3*time.Second},
		"dddddddddddd": {`You've reached your download limit`, plugin.ErrWait, time.Hour},
		"eeeeeeeeeeee": {last + `<form><input name="op" value="download2"><div class="g-recaptcha"></div></form>`, plugin.ErrTemporary, 0},
		"ffffffffffff": {`<form><input name="op" value="download2"><div class="g-recaptcha"></div></form>`, plugin.ErrPremium, 0},
		"gggggggggggg": {`<form><input name="op" value="download2"><input name="password"></form>`, plugin.ErrPassword, 0},
		"iiiiiiiiiiii": {`<form><input name="op" value="download_orig">You have to wait 23 hours, 57 minutes untill the next download</form>`, plugin.ErrWait, 23*time.Hour + 57*time.Minute},
		"hhhhhhhhhhhh": {`<span id="countdown">900</span>` + last, plugin.ErrWait, 901 * time.Second},
	} {
		s.Reply("GET /"+id, plugintest.Reply{Body: c.body})
		s.Reply("POST /"+id, plugintest.Reply{Body: c.body})
		_, err := h.Resolve(ctx, "https://test.example/"+id, "", nil)
		if plugin.KindOf(err) != c.kind || c.wait != 0 && plugin.WaitOf(err) != c.wait {
			t.Errorf("%s: %v (kind %v, wait %v)", id, err, plugin.KindOf(err), plugin.WaitOf(err))
		}
	}
	if info, err := h.Check(ctx, "https://test.example/aaaaaaaaaaaa"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}

func TestExactSize(t *testing.T) {
	h, s, _ := fake(t)
	s.Reply("GET /aaaaaaaaaaaa", plugintest.Reply{Body: `100 KB/s <textarea>[URL=https://x]Un.dying &amp; Tale.rar - 9095877701[/URL]</textarea>`})
	if info, err := h.Check(context.Background(), "https://test.example/aaaaaaaaaaaa"); err != nil || info.Name != "Un.dying & Tale.rar" || info.Size != 9095877701 {
		t.Errorf("Check = %+v, %v", info, err)
	}
}
