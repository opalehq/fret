package cloudup

import (
	"context"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

const page = `<script id="cldup-api-config">
window.cldup_api_config = {"url":"https:\/\/api.cloudup.com","preload":{"\/streams\/c1K2ZOGDzbI":{"id":"c1K2ZOGDzbI","title":"Sites","protected":false,"items":[
{"id":"iwT1kr2ozLG","type":"file","filename":"a.mov","size":12,"direct_url":"https:\/\/cldup.com\/D0QfKGZ7HE.mov"},
{"id":"iAAAAAAAAAA","type":"url","filename":null,"size":null,"direct_url":null}]}},"ws_url":""};
</script>`

func TestStream(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	s.Reply("GET /c1K2ZOGDzbI", plugintest.Reply{Body: page})
	s.Reply("GET /iwT1kr2ozLG", plugintest.Reply{Body: page})
	s.Reply("GET /iZZZZZZZZZZ", plugintest.Reply{Status: 404})
	ctx := context.Background()
	u, _ := url.Parse("https://cloudup.com/c1K2ZOGDzbI")
	if !h.Match(u) || !h.IsFolder(u) {
		t.Error("stream not recognised")
	}
	l, err := h.List(ctx, u.String(), "", nil)
	if err != nil || l.Name != "Sites" || len(l.Files) != 1 || l.Files[0].URL != "https://cloudup.com/iwT1kr2ozLG" {
		t.Fatalf("List = %+v, %v", l, err)
	}
	d, err := h.Resolve(ctx, l.Files[0].URL, "", nil)
	if err != nil || d.URL != "https://cldup.com/D0QfKGZ7HE.mov" || d.Filename != "a.mov" {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, "https://cloudup.com/iZZZZZZZZZZ"); err != nil || info.Online != plugin.Offline {
		t.Errorf("missing = %+v, %v", info, err)
	}
}
