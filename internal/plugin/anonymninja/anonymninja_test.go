package anonymninja

import (
	"context"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestResolve(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	s.Reply("GET /download/BEAts98IHKCp62z", plugintest.Reply{Body: `const DOWN_TXT = "Download File (3.70 MB)";
<p>The name of this file is a &amp; b.zip, which is a zip format</p>`})
	s.Reply("GET /download/Gone1234", plugintest.Reply{Status: 500})
	s.Reply("GET /download/Other123", plugintest.Reply{Body: "<html>maintenance</html>"})
	ctx, link := context.Background(), "https://anonym.ninja/download/BEAts98IHKCp62z"
	u, _ := url.Parse(link)
	if !h.Match(u) {
		t.Error("link not recognised")
	}
	d, err := h.Resolve(ctx, link, "", nil)
	if err != nil || d.URL != s.URL+"/download/file/request/BEAts98IHKCp62z" || d.Filename != "a & b.zip" || !d.NoRanges {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, link); err != nil || info.Size != plugin.ParseSize("3.70", "MB") {
		t.Errorf("Check = %+v, %v", info, err)
	}
	if info, err := h.Check(ctx, "https://anonym.ninja/download/Gone1234"); err != nil || info.Online != plugin.Offline {
		t.Errorf("missing = %+v, %v", info, err)
	}
	if _, err := h.Check(ctx, "https://anonym.ninja/download/Other123"); plugin.KindOf(err) != plugin.ErrTemporary {
		t.Errorf("unreadable page: %v", err)
	}
}
