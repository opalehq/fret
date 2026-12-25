package top4top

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
		"https://top4top.io/downloadf-3270nxfjz1-zip.html":  true,
		"https://top4top.io/report-58816570.html":           false,
		"https://example.com/downloadf-3270nxfjz1-zip.html": false,
	} {
		if u, _ := url.Parse(link); h.Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
	page := func(title string) plugintest.Reply {
		return plugintest.Reply{Body: `<title>` + title + ` | تحميل</title><td class="td">حجم الملف</td> <td class="tddata">444.77 KB</td>
			<input name="link" type="hidden" value="https://k.top4top.io/f_a-_l/1798334379/3270nxfjz1.zip">`}
	}
	s.Reply("GET /downloadf-3270nxfjz1-zip.html", page("aa"))
	s.Reply("GET /downloadf-3270nxfjz2-zip.html", page("bb.zip"))
	s.Reply("GET /downloadf-3270nxfjz3-zip.html", plugintest.Reply{Body: "لم نتمكن من إيجاد الملف"})
	ctx := context.Background()
	if d, err := h.Resolve(ctx, "https://top4top.io/downloadf-3270nxfjz1-zip.html", "", nil); err != nil || d.URL != "https://k.top4top.io/f_a-_l/1798334379/3270nxfjz1.zip" || d.Filename != "aa.zip" {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, "https://top4top.io/downloadf-3270nxfjz2-zip.html"); err != nil || info.Name != "bb.zip" || info.Size != plugin.ParseSize("444.77", "KB") {
		t.Errorf("Check = %+v, %v", info, err)
	}
	if info, err := h.Check(ctx, "https://top4top.io/downloadf-3270nxfjz3-zip.html"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}
