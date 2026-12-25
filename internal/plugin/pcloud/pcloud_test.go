package pcloud

import (
	"context"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		"https://u.pcloud.link/publink/show?code=XZ8tzp0Z":            {true, true},
		"https://e.pcloud.link/publink/show?code=XZ8tzp0Z&lang=en#12": {true, false},
		"https://u.pcloud.link/publink/show":                          {false, false},
		"https://www.pcloud.com/pricing":                              {false, false},
		"https://example.com/publink/show?code=XZ8tzp0Z":              {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestLinks(t *testing.T) {
	us, eu := plugintest.New(t), plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.US, h.EU = us.URL, eu.URL
	json := func(s string) plugintest.Reply { return plugintest.Reply{Body: s} }
	const folder = `{"result":0,"metadata":{"name":"Kube","isfolder":true,"contents":[{"name":"a.webm","isfolder":false,"fileid":42714680165,"size":5},{"name":"x/y","isfolder":true,"contents":[{"name":"b.txt","isfolder":false,"fileid":7,"size":6}]}]}}`
	us.Reply("GET /showpublink?code=folder", json(folder))
	us.Reply("GET /getpublinkdownload?code=folder&fileid=7", json(`{"result":0,"path":"/D4Z/b.txt","hosts":["p-lux3.pcloud.com","def2.pcloud.com"]}`))
	us.Reply("GET /getpublinkdownload?code=folder&fileid=42714680165", json(`{"result":2003,"error":"Access denied."}`))
	us.Reply("GET /showpublink?code=dead", json(`{"result":7001,"error":"Invalid link 'code'."}`))
	eu.Reply("GET /showpublink?code=lock", json(`{"result":2258,"error":"This link is password protected."}`))
	eu.Reply("GET /showpublink?code=lock&linkpassword=pw", json(`{"result":0,"metadata":{"name":"one.zip","isfolder":false,"fileid":9,"size":3}}`))
	ctx := context.Background()

	l, err := h.List(ctx, "https://u.pcloud.link/publink/show?code=folder", "", nil)
	if err != nil || l.Name != "Kube" || len(l.Files) != 2 || l.Files[1].Dir != "x_y" {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if d, err := h.Resolve(ctx, l.Files[1].URL, "", nil); err != nil || d.URL != "https://p-lux3.pcloud.com/D4Z/b.txt" || d.Filename != "b.txt" || d.Size != 6 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if _, err := h.Resolve(ctx, l.Files[0].URL, "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("downloads off: %v", err)
	}
	for _, dead := range []string{"dead#1", "folder#1"} {
		if info, err := h.Check(ctx, "https://u.pcloud.link/publink/show?code="+dead); err != nil || info.Online != plugin.Offline {
			t.Errorf("%s = %+v, %v", dead, info, err)
		}
	}

	const locked = "https://e.pcloud.link/publink/show?code=lock"
	if _, err := h.List(ctx, locked, "", nil); plugin.KindOf(err) != plugin.ErrPassword {
		t.Errorf("no password: %v", err)
	}
	if l, err := h.List(ctx, locked, "pw", nil); err != nil || l.Name != "one" || len(l.Files) != 1 || l.Files[0].URL != locked+"#9" {
		t.Errorf("password = %+v, %v", l, err)
	}
}
