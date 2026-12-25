package civitai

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
		"https://civitai.com/models/4384/dreamshaper?modelVersionId=128713": {true, true},
		"https://civitai.com/models/4384":                                   {true, true},
		"https://civitai.com/api/download/models/128713?fileId=93211":       {true, false},
		"https://civitai.com/images/1":                                      {false, false},
		"https://notcivitai.com/models/4384":                                {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestModel(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	ctx := context.Background()
	s.Reply("GET /api/v1/models/4384", plugintest.Reply{Body: `{"name":"DreamShaper","modelVersions":[
		{"id":2,"name":"8","files":[{"id":20,"name":"b.safetensors","sizeKB":2082642.474609375}]},
		{"id":1,"name":"7","files":[{"id":10,"name":"a.safetensors","sizeKB":1}]}]}`})
	l, err := h.List(ctx, "https://civitai.com/models/4384/dreamshaper", "", nil)
	if err != nil || l.Name != "DreamShaper 8" || len(l.Files) != 1 || l.Files[0].Size != 2132625894 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if l, err := h.List(ctx, "https://civitai.com/models/4384?modelVersionId=1", "", nil); err != nil || l.Files[0].URL != "https://civitai.com/api/download/models/1?fileId=10" {
		t.Errorf("version = %+v, %v", l, err)
	}
	if _, err := h.List(ctx, "https://civitai.com/models/4384?modelVersionId=9", "", nil); plugin.KindOf(err) != plugin.ErrOffline {
		t.Errorf("missing version: %v", err)
	}
}

func TestFile(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	ctx := context.Background()
	s.Reply("GET /api/download/models/2?fileId=20", plugintest.Reply{Status: 307, Header: map[string]string{"Location": "/store/b?sig=1"}})
	s.Reply("GET /store/b?sig=1", plugintest.Reply{Body: "hello", Header: map[string]string{"Content-Type": "application/octet-stream", "Content-Disposition": `attachment; filename="b.safetensors"`}})
	d, err := h.Resolve(ctx, "https://civitai.com/api/download/models/2?fileId=20&token=secret", "", nil)
	if err != nil || d.URL != s.URL+"/store/b?sig=1" || d.Filename != "b.safetensors" || d.Size != 5 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	s.Reply("GET /api/download/models/3", plugintest.Reply{Status: 401, Body: `{"error":"Unauthorized"}`})
	if _, err := h.Resolve(ctx, "https://civitai.com/api/download/models/3", "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("members only: %v", err)
	}
	if info, err := h.Check(ctx, "https://civitai.com/api/download/models/4"); err != nil || info.Online != plugin.Offline {
		t.Errorf("gone = %+v, %v", info, err)
	}
}
