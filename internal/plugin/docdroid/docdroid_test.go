package docdroid

import (
	"context"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string]bool{
		"https://www.docdroid.net/YS1DSF5/sec-v-consensys-pdf": true,
		"https://docdro.id/YS1DSF5":                            true,
		"https://www.docdroid.com/apidocs":                     false,
		"https://www.docdroid.com/api/docs":                    false,
	} {
		if u, _ := url.Parse(link); h.Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestResolve(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	s.Reply("GET /api/document/YS1DSF5", plugintest.Reply{Body: `{"data":{"filename":"a b.docx","allow_download":true}}`})
	s.Reply("GET /api/document/veyoGHL", plugintest.Reply{Body: `{"data":{"filename":"c.pdf","allow_download":false}}`})
	s.Reply("GET /api/document/ZZZZZZZ", plugintest.Reply{Status: 404})
	s.Reply("GET /YS1DSF5/document", plugintest.Reply{Body: `<a href="https://www.docdroid.com/file/download/YS1DSF5/a.pdf?e=1&amp;s=x">
<a href="https://www.docdroid.com/file/download/YS1DSF5/a.docx?e=1&amp;s=y">`})
	ctx := context.Background()
	d, err := h.Resolve(ctx, "https://docdro.id/YS1DSF5", "", nil)
	if err != nil || d.URL != "https://www.docdroid.com/file/download/YS1DSF5/a.docx?e=1&s=y" || d.Filename != "a b.docx" {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if _, err := h.Resolve(ctx, "https://docdro.id/veyoGHL", "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("view only document: %v", err)
	}
	if info, err := h.Check(ctx, "https://docdro.id/ZZZZZZZ"); err != nil || info.Online != plugin.Offline {
		t.Errorf("missing = %+v, %v", info, err)
	}
}
