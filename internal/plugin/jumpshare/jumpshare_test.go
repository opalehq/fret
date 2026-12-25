package jumpshare

import (
	"context"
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
		"https://jumpshare.com/v/6ltjIMerzEiNa6gPYNpu":     true,
		"https://jumpshare.com/share/6ltjIMerzEiNa6gPYNpu": true,
		"https://jumpshare.com/pricing":                    false,
		"https://example.com/v/6ltjIMerzEiNa6gPYNpu":       false,
	} {
		if u, _ := url.Parse(link); h.Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
	const li = `<li data-id="x" data-name="A" data-gridname="A &amp; B.pdf" data-size="11572245" >`
	s.Reply("GET /v/okokok", plugintest.Reply{Body: li + `<a class="download" data-link="https://cdn.jumpshare.com/download/rJ-W">`})
	s.Reply("GET /v/locked", plugintest.Reply{Body: li})
	ctx := context.Background()
	d, err := h.Resolve(ctx, "https://jumpshare.com/share/okokok", "", nil)
	if err != nil || d.URL != "https://cdn.jumpshare.com/download/rJ-W" || d.Filename != "A & B.pdf" || d.Size != 11572245 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if _, err := h.Resolve(ctx, "https://jumpshare.com/v/locked", "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("downloads off: %v", err)
	}
	if info, err := h.Check(ctx, "https://jumpshare.com/v/gonegone"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}
