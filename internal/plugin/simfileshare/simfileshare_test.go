package simfileshare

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
	s.Reply("GET /download/42/", plugintest.Reply{Body: "PK", Header: map[string]string{
		"Content-Type": "application/x-zip-compressed", "Content-Disposition": `attachment; filename="mod.zip"`,
	}})
	for link, want := range map[string]bool{
		"https://simfileshare.net/download/42/":    true,
		"https://www.simfileshare.net/download/42": true,
		"https://simfileshare.net/folder/42/":      true,
		"https://example.com/download/42/":         false,
	} {
		if u, _ := url.Parse(link); h.Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
	ctx := context.Background()
	if d, err := h.Resolve(ctx, "https://www.simfileshare.net/download/42", "", nil); err != nil || d.URL != s.URL+"/download/42/" || d.Filename != "mod.zip" || d.Size != 2 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, "https://simfileshare.net/download/43/"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}

func TestList(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	s.Reply("GET /folder/7/", plugintest.Reply{Body: `<a href="/folder/1/">Parent</a><h4>Folder: Mods</h4><table>
<tr><td colspan="5" style="x"> <a href="/folder/8/">Add Ons</a></td></tr></tbody>
<tr><td> <a href="/download/2094858/">a.zip</a> </td> <td>1.5 MB</td> <td>1045058</td> <td>Oct. 10, 2020</td></tr></table>`})
	l, err := h.List(context.Background(), "https://simfileshare.net/folder/7/", "", nil)
	if err != nil || l.Name != "Mods" || len(l.Files) != 2 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if f := l.Files[0]; !f.Folder || f.Name != "Add Ons" || f.URL != "https://simfileshare.net/folder/8/" {
		t.Errorf("subfolder = %+v", f)
	}
	if f := l.Files[1]; f.Folder || f.Size != plugin.ParseSize("1.5", "MB") || f.URL != "https://simfileshare.net/download/2094858/" {
		t.Errorf("file = %+v", f)
	}
}
