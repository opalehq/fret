package zoho

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

const (
	site = "https://workdrive.zohoexternal.com/external/"
	root = "iclxx3411aaf5fc26407b8e09fa176ac89235"
	sub  = "n8tw78f134753b3c34bda9fe0d84053496871"
	file = "53co03539cec65e5c4567ae062e116c782698"
)

var id = strings.Repeat("4b6aefb5", 8)

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		site + id:                                                    {true, true},
		site + id + "/download":                                      {true, true},
		site + id + "#folder=" + sub:                                 {true, true},
		site + id + "#file=" + file:                                  {true, false},
		"https://workdrive.zohopublic.in/external/" + id:             {true, true},
		"https://workdrive.zohoexternal.com/embed/" + root:           {false, false},
		"https://workdrive.zohoexternal.com.evil.com/external/" + id: {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestShare(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	s.Handle("GET /external/"+id, func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: root, Value: "open", Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: "6LXg-MvQ_user_uuid", Value: "1", Path: "/"})
	})
	api := func(route, body string) {
		s.Handle("GET /public/api/v1/files/"+route, func(w http.ResponseWriter, r *http.Request) {
			if _, err := r.Cookie(root); err != nil {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(body))
		})
	}
	const one = `{"id":"` + file + `","attributes":{"name":"a b.rar","is_folder":false,"storage_info":{"size_in_bytes":5},"download_url":"`
	api(root, `{"data":{"id":"`+root+`","attributes":{"name":"Lidar","is_folder":true}}}`)
	api(root+"/files?page%5Blimit%5D=50&page%5Boffset%5D=0", `{"data":[{"id":"`+sub+`","attributes":{"name":"sub","is_folder":true}},`+one+`"}}]}`)
	api(file, `{"data":`+one+s.URL+`/dl/1"}}}`)
	ctx := context.Background()

	l, err := h.List(ctx, site+id, "", nil)
	if err != nil || l.Name != "Lidar" || len(l.Files) != 2 || !l.Files[0].Folder || l.Files[1].Size != 5 {
		t.Fatalf("List = %+v, %v", l, err)
	}
	d, err := h.Resolve(ctx, l.Files[1].URL, "", nil)
	if err != nil || d.URL != s.URL+"/dl/1?x-cli-msg=%7B%22linkId%22%3A%226LXg-MvQ%22%7D" || d.Filename != "a b.rar" {
		t.Errorf("Resolve = %+v, %v", d, err)
	}

	api(file, `{"data":`+one+s.URL+`/dl/1","capabilities":{"can_download":false}}}}`)
	if _, err := h.Resolve(ctx, l.Files[1].URL, "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("view only: %v", err)
	}

	// A link to a single file opens as a folder that holds it.
	single := strings.Repeat("2dcbb79c", 8)
	s.Handle("GET /external/"+single, func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: root, Value: "open", Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: "zpcc", Value: "x", Path: "/"})
	})
	api(root, `{"data":`+one+`"}}}`)
	if l, err := h.List(ctx, site+single, "", nil); err != nil || l.Name != "a b" || len(l.Files) != 1 || l.Files[0].URL != site+single+"#file="+file {
		t.Errorf("single = %+v, %v", l, err)
	}
}

func TestRefusals(t *testing.T) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	ctx := context.Background()
	s.Reply("GET /external/"+id, plugintest.Reply{Status: 500})
	if info, err := h.Check(ctx, site+id+"#file="+file); err != nil || info.Online != plugin.Offline {
		t.Errorf("removed = %+v, %v", info, err)
	}
	s.Reply("GET /external/"+id, plugintest.Reply{Body: "<title>Zoho WorkDrive</title>"})
	if _, err := h.List(ctx, site+id, "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("protected: %v", err)
	}
}
