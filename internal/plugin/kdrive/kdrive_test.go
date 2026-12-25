package kdrive

import (
	"context"
	"net/url"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

const (
	open   = "975517/0b7e3395-374a-4552-86d0-8aa4527392b3"
	locked = "1926560/0ab82c03-b7ea-4c44-8a17-9ea6bc0136b2"
	host   = "https://kdrive.infomaniak.com/app/share/"
)

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		host + open:                                      {true, true},
		host + open + "/files/12":                        {true, true},
		host + open + "#folder=2":                        {true, true},
		host + open + "#file=3":                          {true, false},
		host + "975517/short":                            {false, false},
		"https://kdrive.infomaniak.com/app/drive/975517": {false, false},
		"https://infomaniak.com/app/share/" + open:       {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func api(version, share, rest string) string {
	drive, id := share[:len(share)-37], share[len(share)-36:]
	return "/" + version + "/app/" + drive + "/share/" + id + rest
}

func TestShare(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	reply := func(route, body string) { s.Reply(route, plugintest.Reply{Status: 200, Body: body}) }
	const can = `"capabilities":{"can_download":true}`
	reply("GET "+api("2", open, "/init"), `{"data":{"file_id":1,`+can+`}}`)
	reply("GET "+api("3", open, "/files/1"), `{"data":{"id":1,"name":"models","type":"dir"}}`)
	reply("GET "+api("3", open, "/files/1/files?limit=200"), `{"data":[{"id":2,"name":"sub","type":"dir"}],"cursor":"next","has_more":true}`)
	reply("GET "+api("3", open, "/files/1/files?cursor=next&limit=200"), `{"data":[{"id":3,"name":"a b.bin","type":"file","size":5}],"cursor":null,"has_more":false}`)
	reply("GET "+api("3", open, "/files/3"), `{"data":{"id":3,"name":"a b.bin","type":"file","size":5}}`)
	ctx := context.Background()

	l, err := h.List(ctx, host+open, "", nil)
	if err != nil || l.Name != "models" || len(l.Files) != 2 || !l.Files[0].Folder || l.Files[0].URL != host+open+"#folder=2" {
		t.Fatalf("List = %+v, %v", l, err)
	}
	d, err := h.Resolve(ctx, l.Files[1].URL, "", nil)
	if err != nil || d.URL != s.URL+api("2", open, "/files/3/download") || d.Filename != "a b.bin" || d.Size != 5 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if _, err := h.Resolve(ctx, host+open, "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("a folder is not a file: %v", err)
	}
}

func TestPassword(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	refused := plugintest.Reply{Status: 401, Body: `{"error":{"code":"password_not_valid"}}`}
	s.Reply("GET "+api("2", locked, "/init"), refused)
	s.Reply("POST "+api("2", locked, "/auth"), refused)
	ctx := context.Background()
	for _, password := range []string{"", "bad"} {
		if _, err := h.List(ctx, host+locked, password, nil); plugin.KindOf(err) != plugin.ErrPassword {
			t.Errorf("password %q: %v", password, err)
		}
	}
	s.Reply("POST "+api("2", locked, "/auth"), plugintest.Reply{Status: 200, Body: `{"data":{"token":"tok"}}`})
	s.Reply("GET "+api("2", locked, "/init?sharelink_token=tok"), plugintest.Reply{Status: 200, Body: `{"data":{"file_id":7,"capabilities":{"can_download":true}}}`})
	s.Reply("GET "+api("3", locked, "/files/7?sharelink_token=tok"), plugintest.Reply{Status: 200, Body: `{"data":{"id":7,"name":"one.pdf","type":"file","size":6}}`})
	l, err := h.List(ctx, host+locked, "pw", nil)
	if err != nil || l.Name != "one" || len(l.Files) != 1 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	d, err := h.Resolve(ctx, l.Files[0].URL, "pw", nil)
	if err != nil || d.URL != s.URL+api("2", locked, "/files/7/download?sharelink_token=tok") {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if info, err := h.Check(ctx, host+locked+"#file=7"); err != nil || info.Online != plugin.Online {
		t.Errorf("Check = %+v, %v", info, err)
	}
}

func TestRefusals(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	ctx := context.Background()
	s.Reply("GET "+api("2", open, "/init"), plugintest.Reply{Status: 404, Body: `{"error":{"code":"link_is_not_valid"}}`})
	if info, err := h.Check(ctx, host+open+"#file=3"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
	s.Reply("GET "+api("2", open, "/init"), plugintest.Reply{Status: 200, Body: `{"data":{"file_id":1,"capabilities":{"can_download":false}}}`})
	if _, err := h.Resolve(ctx, host+open+"#file=3", "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("no download: %v", err)
	}
}
