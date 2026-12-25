package archiveorg

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func fake(t *testing.T) (*Hoster, *plugintest.Server) {
	t.Helper()
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	return h, s
}

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		"https://archive.org/details/item":                  {true, true},
		"https://archive.org/details/item/page/n5/mode/2up": {true, true},
		"https://www.archive.org/download/item":             {true, true},
		"https://archive.org/download/item/cd1/":            {true, true},
		"https://archive.org/download/item/cd1/a%20b.iso":   {true, false},
		"https://archive.org/details/":                      {false, false},
		"https://archive.org/about/":                        {false, false},
		"https://web.archive.org/web/2020/http://x.example": {false, false},
		"https://example.com/details/item":                  {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: match %v folder %v, want %v", link, h.Match(u), h.IsFolder(u), want)
		}
	}
}

func TestResolve(t *testing.T) {
	h, s := fake(t)
	ctx := context.Background()
	s.Reply("HEAD /download/item/cd 1/a#b.iso", plugintest.Reply{Header: map[string]string{"Content-Length": "42"}})
	s.Reply("HEAD /download/item/lent.pdf", plugintest.Reply{Status: 401})
	s.Reply("HEAD /download/item/busy.pdf", plugintest.Reply{Status: 503})

	d, err := h.Resolve(ctx, "https://archive.org/download/item/cd%201/a%23b.iso", "", nil)
	if err != nil || d.URL != s.URL+"/download/item/cd%201/a%23b.iso" || d.Filename != "a#b.iso" || d.Size != 42 {
		t.Fatalf("Resolve = %+v, %v", d, err)
	}
	for file, want := range map[string]plugin.ErrorKind{"lent.pdf": plugin.ErrUnsupported, "busy.pdf": plugin.ErrTemporary, "none.pdf": plugin.ErrOffline} {
		if _, err := h.Resolve(ctx, "https://archive.org/download/item/"+file, "", nil); err == nil || plugin.KindOf(err) != want {
			t.Errorf("%s: %v, want kind %d", file, err, want)
		}
	}
	if info, err := h.Check(ctx, "https://archive.org/download/item/none.pdf"); err != nil || info.Online != plugin.Offline {
		t.Errorf("check = %+v, %v", info, err)
	}
}

const files = `{"result":[
	{"name":"__ia_thumb.jpg","source":"original","format":"Item Tile","size":"9"},
	{"name":"item_files.xml","source":"original","format":"Metadata"},
	{"name":"item_archive.torrent","source":"metadata","format":"Archive BitTorrent","size":"9"},
	{"name":"disc.iso","source":"original","format":"ISO Image","size":"1474560"},
	{"name":"cd1/live/01 intro.flac","source":"original","format":"Flac","size":"20"},
	{"name":"cd1/live/01 intro.mp3","source":"derivative","format":"VBR MP3","size":"5"},
	{"name":"lent.pdf","source":"original","format":"Text PDF","size":"7","private":"true"}]}`

func TestList(t *testing.T) {
	h, s := fake(t)
	ctx := context.Background()
	s.Reply("GET /metadata/item/files", plugintest.Reply{Body: files})
	s.Reply("GET /metadata/item/metadata/title", plugintest.Reply{Body: `{"result":"My item"}`})
	l, err := h.List(ctx, "https://archive.org/details/item", "", nil)
	if err != nil || l.Name != "My item" || len(l.Files) != 2 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if want := (plugin.Entry{URL: s.URL + "/download/item/cd1/live/01%20intro.flac", Name: "01 intro.flac", Size: 20, Dir: "cd1/live"}); l.Files[1] != want {
		t.Errorf("entry = %+v, want %+v", l.Files[1], want)
	}
	if l, err = h.List(ctx, "https://archive.org/download/item/cd1/", "", nil); err != nil || l.Name != "item" || len(l.Files) != 1 || l.Files[0].Dir != "live" {
		t.Errorf("subfolder = %+v, %v", l, err)
	}

	s.Reply("GET /metadata/none/files", plugintest.Reply{Body: `{"error":"Couldn't locate item 'none'"}`})
	if _, err := h.List(ctx, "https://archive.org/details/none", "", nil); plugin.KindOf(err) != plugin.ErrOffline {
		t.Errorf("unknown item: %v", err)
	}
	s.Reply("GET /metadata/lent/files", plugintest.Reply{Body: `{"result":[{"name":"a.pdf","source":"original","format":"Text PDF","private":"true"}]}`})
	if _, err := h.List(ctx, "https://archive.org/details/lent", "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("lent item: %v", err)
	}
}

func TestListPages(t *testing.T) {
	h, s := fake(t)
	full := strings.Repeat(`{"name":"a","source":"original","format":"x"},`, pageSize)
	s.Reply("GET /metadata/big/files?count=1000&start=0", plugintest.Reply{Body: `{"result":[` + strings.TrimSuffix(full, ",") + `]}`})
	s.Reply("GET /metadata/big/files?count=1000&start=1000", plugintest.Reply{Body: `{"result":[{"name":"b","source":"original","format":"x"}]}`})
	if l, err := h.List(context.Background(), "https://archive.org/details/big", "", nil); err != nil || len(l.Files) != pageSize+1 {
		t.Errorf("%d files, %v", len(l.Files), err)
	}
}
