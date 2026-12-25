package opendrive

import (
	"context"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func TestMatch(t *testing.T) {
	for link, want := range map[string]string{
		"https://od.lk/f/N18yMDk4NTk5NTFf":            "N18yMDk4NTk5NTFf",
		"https://od.lk/d/N18yMDk4NTk5NTFf/song.mp3":   "N18yMDk4NTk5NTFf",
		"https://od.lk/s/N18yMDk4NTk5NTFf/song.mp3":   "N18yMDk4NTk5NTFf",
		"https://www.opendrive.com/files?N18yMDk4NTk": "N18yMDk4NTk",
		"https://od.lk/s/N18yMDk4NTk5NTFf":            "", // a folder
		"https://od.lk/fl/N18yMDk4NTk5NTFf":           "",
		"https://good.lk/f/N18yMDk4NTk5NTFf":          "",
	} {
		if u, _ := url.Parse(link); fileID(u) != want {
			t.Errorf("%s = %q, want %q", link, fileID(u), want)
		}
	}
}

func TestResolveAndCheck(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	s.Reply("GET /file/info.json/ALIVE_1234", plugintest.Reply{Body: `{"FileId":"ALIVE_1234","Name":"a b.mp3","Size":"2507047","BWExceeded":0}`})
	s.Reply("GET /file/info.json/WORN_12345", plugintest.Reply{Body: `{"FileId":"WORN_12345","Name":"a.mp3","Size":"1","BWExceeded":1}`})
	s.Reply("GET /file/info.json/GONE_12345", plugintest.Reply{Status: 400, Body: `{"error":{"code":400,"message":"Invalid File ID"}}`})
	ctx := context.Background()
	d, err := h.Resolve(ctx, "https://od.lk/f/ALIVE_1234", "", nil)
	if err != nil || d.URL != s.URL+"/v1/download/file.json/ALIVE_1234?inline=0" || d.Filename != "a b.mp3" || d.Size != 2507047 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if _, err := h.Resolve(ctx, "https://od.lk/f/WORN_12345", "", nil); plugin.KindOf(err) != plugin.ErrWait {
		t.Errorf("traffic used up: %v", err)
	}
	if info, err := h.Check(ctx, "https://od.lk/f/GONE_12345"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}
