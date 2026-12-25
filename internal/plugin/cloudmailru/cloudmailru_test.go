package cloudmailru

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		"https://cloud.mail.ru/public/25gt/Kw8j8Dip5":            {true, true},
		"https://cloud.mail.ru/public/25gt/Kw8j8Dip5/a%20b.zip":  {true, true},
		"https://cloud.mail.ru/public/25gt/Kw8j8Dip5/a.zip#file": {true, false},
		"https://cloud.mail.ru/public/25gt":                      {false, false},
		"https://mail.ru/public/25gt/Kw8j8Dip5":                  {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: match %v folder %v, want %v", link, h.Match(u), h.IsFolder(u), want)
		}
	}
}

func TestListThenResolve(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	serve := func(bodies map[string]string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			body, ok := bodies[r.URL.Query().Get("weblink")]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
			}
			_, _ = w.Write([]byte(`{"body":` + body + `}`))
		}
	}
	s.Handle("GET /folder", serve(map[string]string{
		"aaaa/dir":       `{"name":"Dir","list":[{"type":"folder","name":"sub","weblink":"aaaa/dir/sub"},{"type":"file","name":"50% #1.zip","size":7,"weblink":"aaaa/dir/50% #1.zip"}]}`,
		"aaaa/dir/sub":   `{"name":"sub","list":[]}`,
		"bbbb/single123": `{"name":"/","list":[{"type":"file","name":"one.rar","size":9,"weblink":"bbbb/single123"}]}`,
	}))
	s.Handle("GET /file", serve(map[string]string{
		"aaaa/dir/50% #1.zip": `{"type":"file","name":"50% #1.zip","size":7}`,
		"bbbb/single123":      `{"type":"file","name":"one.rar","size":9}`,
	}))
	s.Reply("GET /dispatcher", plugintest.Reply{Body: `{"body":{"weblink_get":[{"count":"5","url":"https://node.example/weblink/view"}]}}`})
	ctx := context.Background()

	l, err := h.List(ctx, "https://cloud.mail.ru/public/aaaa/dir", "", nil)
	if err != nil || l.Name != "Dir" || len(l.Files) != 2 || !l.Files[0].Folder {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if sub, err := h.List(ctx, l.Files[0].URL, "", nil); err != nil || sub.Name != "sub" {
		t.Errorf("subfolder = %+v, %v", sub, err)
	}
	if d, err := h.Resolve(ctx, l.Files[1].URL, "", nil); err != nil || d.URL != "https://node.example/weblink/view/aaaa/dir/50%25%20%231.zip" || d.Filename != "50% #1.zip" || d.Size != 7 {
		t.Errorf("file %s = %+v, %v", l.Files[1].URL, d, err)
	}

	l, err = h.List(ctx, "https://cloud.mail.ru/public/bbbb/single123", "", nil)
	if err != nil || l.Name != "one" || len(l.Files) != 1 {
		t.Fatalf("single file = %+v, %v", l, err)
	}
	if u, _ := url.Parse(l.Files[0].URL); h.IsFolder(u) {
		t.Errorf("%s would open for ever", u)
	}
	if info, err := h.Check(ctx, l.Files[0].URL); err != nil || info.Name != "one.rar" || info.Size != 9 {
		t.Errorf("Check = %+v, %v", info, err)
	}
	if info, err := h.Check(ctx, "https://cloud.mail.ru/public/cccc/none#file"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}
