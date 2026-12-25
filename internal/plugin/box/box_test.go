package box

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
		"https://app.box.com/s/8pm4dlm2r3":             {true, true},
		"https://acme.app.box.com/v/Report-2026":       {true, true},
		"https://app.box.com/s/8pm4dlm2r3/folder/12":   {true, true},
		"https://app.box.com/s/8pm4dlm2r3/file/12":     {true, false},
		"https://app.box.com/login":                    {false, false},
		"https://dropbox.com/s/8pm4dlm2r3":             {false, false},
		"https://app.box.com.example.com/s/8pm4dlm2r3": {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: match %v folder %v, want %v", link, h.Match(u), h.IsFolder(u), want)
		}
	}
}

func page(item, folder string) plugintest.Reply {
	return plugintest.Reply{Body: `<script>Box.postStreamData = {"/app-api/enduserapp/shared-item":` + item + `,"/app-api/enduserapp/shared-folder":` + folder + `};</script>`}
}

func TestListThenResolve(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	const dir = `{"sharedName":"dir12345","itemID":1,"itemType":"folder"}`
	s.Reply("GET /s/dir12345", page(dir, `{"currentFolderName":"Dir","pageCount":2,"items":[{"type":"folder","id":2283696320916,"name":"sub","itemSize":5}]}`))
	s.Reply("GET /s/dir12345?page=2", page(dir, `{"currentFolderName":"Dir","pageCount":2,"items":[{"type":"file","id":2283685739015,"name":"a.zip","itemSize":2}]}`))
	s.Reply("GET /s/dir12345/folder/2283696320916", page(dir, `{"currentFolderName":"sub","pageCount":1,"items":[]}`))
	s.Reply("GET /v/One", page(`{"sharedName":"one12345","itemID":77,"itemType":"file"}`, `null`))
	s.Reply("GET /s/lock1234", plugintest.Reply{Status: 403, Body: `{"status":403,"error":"passwordRequired"}`})
	file := plugintest.Reply{Body: "PK", Header: map[string]string{"Content-Disposition": `attachment;filename="a.zip";filename*=UTF-8''a.zip`}}
	s.Reply("GET /index.php?rm=box_download_shared_file&shared_name=dir12345&file_id=f_2283685739015", file)
	s.Reply("GET /index.php?rm=box_download_shared_file&shared_name=one12345&file_id=f_77", file)
	ctx := context.Background()

	l, err := h.List(ctx, "https://app.box.com/s/dir12345", "", nil)
	if err != nil || l.Name != "Dir" || len(l.Files) != 2 || !l.Files[0].Folder || l.Files[1].Size != 2 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	if sub, err := h.List(ctx, l.Files[0].URL, "", nil); err != nil || sub.Name != "sub" {
		t.Errorf("subfolder %s = %+v, %v", l.Files[0].URL, sub, err)
	}
	if d, err := h.Resolve(ctx, l.Files[1].URL, "", nil); err != nil || d.Filename != "a.zip" || d.Size != 2 {
		t.Errorf("file %s = %+v, %v", l.Files[1].URL, d, err)
	}

	l, err = h.List(ctx, "https://acme.app.box.com/v/One", "", nil)
	if err != nil || l.Name != "a" || len(l.Files) != 1 || l.Files[0].URL != "https://acme.app.box.com/v/One/file/77" {
		t.Fatalf("single file = %+v, %v", l, err)
	}
	if _, err := h.Resolve(ctx, l.Files[0].URL, "", nil); err != nil {
		t.Errorf("single file: %v", err)
	}
	if _, err := h.List(ctx, "https://app.box.com/s/lock1234", "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("password: %v", err)
	}
	if info, err := h.Check(ctx, "https://app.box.com/s/gone1234/file/9"); err != nil || info.Online != plugin.Offline {
		t.Errorf("dead = %+v, %v", info, err)
	}
}
