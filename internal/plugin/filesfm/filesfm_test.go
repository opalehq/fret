package filesfm

import (
	"context"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestMatch(t *testing.T) {
	for link, want := range map[string]bool{
		"https://files.fm/f/cmr9v7bbf7":            true,
		"https://de.files.fm/f/cmr9v7bbf7":         true,
		"https://failiem.lv/down.php?i=cmr9v7bbf7": true,
		"https://files.fm/u/cmr9v7bbf7":            true,
		"https://files.fm/down.php?i=../x":         false,
		"https://notfiles.fm/f/cmr9v7bbf7":         false,
	} {
		if u, _ := url.Parse(link); New(nil).Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestResolveAndCheck(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	s.Reply("GET /down.php?i=alive123", plugintest.Reply{Body: "hello", Header: map[string]string{
		"Content-Type": "text/plain", "Content-Disposition": `attachment; filename*=UTF-8''%C3%A9t%C3%A9.txt`,
	}})
	ctx := context.Background()
	d, err := h.Resolve(ctx, "https://files.fm/f/alive123", "", nil)
	if err != nil || d.URL != s.URL+"/down.php?i=alive123" || d.Filename != "été.txt" || d.Size != 5 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, "https://files.fm/f/gone1234"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
	s.Reply("GET /down.php?i=page1234", plugintest.Reply{Body: "<html>", Header: map[string]string{"Content-Type": "text/html"}})
	if _, err := h.Resolve(ctx, "https://files.fm/f/page1234", "", nil); plugin.KindOf(err) != plugin.ErrTemporary {
		t.Errorf("page instead of a file: %v", err)
	}
}

func TestList(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	const q = "?view=gallery&items_only=true&index=0&count=10000"
	s.Reply("GET /u/folder12"+q, plugintest.Reply{Body: `<title>My &amp; folder | Files.fm.</title><script>var objFilesData = {"1":{"hash":"bbbbbb1","display_name":"b &amp; c.zip","size":"2097152"},"0":{"hash":"aaaaaa1","display_name":"a.zip","size":"5"}};</script>`})
	s.Reply("GET /u/gone1234"+q, plugintest.Reply{Body: `<title>Files.fm</title>`})
	ctx := context.Background()
	l, err := h.List(ctx, "https://files.fm/u/folder12", "", nil)
	if err != nil || l.Name != "My & folder" || len(l.Files) != 2 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if f := l.Files[1]; f.Name != "b & c.zip" || f.Size != 2097152 || f.URL != "https://files.fm/f/bbbbbb1" {
		t.Errorf("file = %+v", f)
	}
	if _, err := h.List(ctx, "https://files.fm/u/gone1234", "", nil); plugin.KindOf(err) != plugin.ErrOffline {
		t.Errorf("dead folder: %v", err)
	}
}
