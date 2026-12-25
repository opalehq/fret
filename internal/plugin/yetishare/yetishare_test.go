package yetishare

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func site(name string) Site {
	return Sites[slices.IndexFunc(Sites, func(s Site) bool { return s.Name == name })]
}

func TestMatch(t *testing.T) {
	h := New(nil, site("cyberfile"))
	for link, want := range map[string]bool{
		"https://cyberfile.me/644d":              true,
		"https://cyberfile.su/644d/a_model.pth":  true,
		"https://cyberfile.me/account/":          false,
		"https://cyberfile.me/folder/abc/Models": false,
		"https://cyberfile.me/":                  false,
		"https://example.com/644d":               false,
	} {
		if u, _ := url.Parse(link); h.Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestFile(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"), site("cyberfile"))
	h.Base = s.URL
	s.Reply("GET /good", plugintest.Reply{Body: `<script>function showFileInformation(fileId){} showFileInformation(445605);</script>`})
	s.Reply("GET /shut", plugintest.Reply{Body: `<script>showFileInformation(2);</script>`})
	s.Reply("GET /dir1", plugintest.Reply{Body: `<h1>Folder</h1>`})
	s.Handle("GET /gone", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/error?e=File+has+been+removed+due+to+inactivity.", http.StatusFound)
	})
	s.Reply("GET /error", plugintest.Reply{Body: "error"})
	s.Reply("GET /error?e=File+has+been+removed+due+to+inactivity.", plugintest.Reply{Body: "error"})
	s.Handle("POST /account/ajax/file_details", func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("u") == "445605" {
			_, _ = fmt.Fprintf(w, `{"html":"<button onClick=\"openUrl('%s/file?download_token=x'); return false;\">"}`, s.URL)
			return
		}
		_, _ = w.Write([]byte(`{"html":"<p>Members only</p>"}`))
	})
	s.Reply("GET /file?download_token=x", plugintest.Reply{Body: "PK", Header: map[string]string{
		"Content-Type": "application/octet-stream", "Content-Disposition": `attachment; filename="a.pth"`,
	}})
	ctx := context.Background()
	d, err := h.Resolve(ctx, "https://cyberfile.me/good", "", nil)
	if err != nil || d.URL != s.URL+"/file?download_token=x" || d.Filename != "a.pth" || d.Size != 2 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	s.Reply("GET /robot", plugintest.Reply{Body: `<div class="g-recaptcha"></div>`})
	for _, id := range []string{"shut", "dir1", "robot"} {
		if _, err := h.Resolve(ctx, "https://cyberfile.me/"+id, "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
			t.Errorf("%s: %v", id, err)
		}
	}
	for _, id := range []string{"gone", "none"} {
		if info, err := h.Check(ctx, "https://cyberfile.me/"+id); err != nil || info.Online != plugin.Offline {
			t.Errorf("%s = %+v, %v", id, info, err)
		}
	}
}

// A site with a countdown: the link comes after the wait, a check does not wait.
func TestCountdown(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"), site("mediafilecc"))
	h.Base = s.URL
	var waited time.Duration
	h.Wait = func(_ context.Context, d time.Duration) error {
		waited += d
		return nil
	}
	const id = "175d4cad521516db"
	s.Handle("GET /"+id, func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "visit", Value: "1", Path: "/"})
		_, _ = fmt.Fprintf(w, "<strong>\n a &amp; b.mp4 (73.29 MB) </strong><script>var seconds = 60; html(\"<a href='%s/%s?pt=x%%3D'>\")</script>", s.URL, id)
	})
	s.Reply("GET /"+id+"?pt=x%3D", plugintest.Reply{Body: "<script>showFileInformation(607891, true);</script>"})
	s.Handle("POST /account/ajax/file_details", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("visit"); err != nil || c.Value != "1" || r.PostFormValue("p") != "true" || waited == 0 {
			_, _ = w.Write([]byte(`{"redirect":"/"}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"html":"<a onclick=\"openUrl('%s/file?download_token=x')\">"}`, s.URL)
	})
	s.Reply("GET /file?download_token=x", plugintest.Reply{Body: "MP4", Header: map[string]string{
		"Content-Type": "video/mp4", "Content-Disposition": `attachment; filename="a.mp4"`,
	}})
	ctx, link := context.Background(), "https://mediafile.cc/"+id
	info, err := h.Check(ctx, link)
	if err != nil || info.Name != "a & b.mp4" || info.Size != plugin.ParseSize("73.29", "MB") || waited != 0 {
		t.Errorf("Check = %+v, %v after %v", info, err, waited)
	}
	d, err := h.Resolve(ctx, link, "", nil)
	if err != nil || d.URL != s.URL+"/file?download_token=x" || d.Size != 3 || waited != 61*time.Second {
		t.Errorf("Resolve = %+v, %v after %v", d, err, waited)
	}

	// Some sites lead straight to the file.
	s.Reply("GET /short", plugintest.Reply{Body: `<script>var seconds = 3; let next = "` + s.URL + `/short?pt=y";</script>`})
	s.Handle("GET /short?pt=y", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/file?download_token=x", http.StatusFound)
	})
	d, err = h.Resolve(ctx, "https://mediafile.cc/short", "", nil)
	if err != nil || d.URL != s.URL+"/file?download_token=x" || d.Filename != "a.mp4" {
		t.Errorf("straight = %+v, %v", d, err)
	}
}

func TestNextPage(t *testing.T) {
	for page, want := range map[string]string{
		`.html("<a class='btn' href='https://mediafile.cc/1d?pt=a%3D'>")`: "https://mediafile.cc/1d?pt=a%3D",
		`let next = "https://bowfile.com/f3rB?pt=b%3D";`:                  "https://bowfile.com/f3rB?pt=b%3D",
	} {
		if m := nextRe.FindStringSubmatch(page); m == nil || m[1] != want {
			t.Errorf("%s: %v", page, m)
		}
	}
}
