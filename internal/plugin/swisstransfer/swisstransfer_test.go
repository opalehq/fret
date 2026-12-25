package swisstransfer

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

const (
	alive  = "00000000-0000-0000-0000-000000000001"
	locked = "00000000-0000-0000-0000-000000000002"
	old    = "00000000-0000-0000-0000-000000000003"
	worn   = "00000000-0000-0000-0000-000000000004"
	fileID = "00000000-0000-0000-0000-0000000000f1"
	site   = "https://www.swisstransfer.com/d/"
)

func fake(t *testing.T) *Hoster {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base, h.Scheme = s.URL, "http://"
	data := func(credit string) string {
		return `{"result":"success","data":{"downloadCounterCredit":` + credit + `,"downloadHost":"dl.example","container":{"UUID":"box","files":[` +
			`{"UUID":"` + fileID + `","fileName":"a.zip","fileSizeInBytes":7,"deletedDate":null},{"UUID":"gone","fileName":"b.zip","deletedDate":"2026-12-01"}]}}}`
	}
	s.Reply("GET /api/links/"+alive, plugintest.Reply{Body: data("242")})
	s.Reply("GET /api/links/"+worn, plugintest.Reply{Body: data("0")})
	s.Reply("GET /api/links/"+old, plugintest.Reply{Body: `{"result":"success","data":{"type":"expired","message":"Transfer is expired"}}`})
	s.Handle("GET /api/links/"+locked, func(w http.ResponseWriter, r *http.Request) {
		body := data("3")
		switch r.Header.Get("Authorization") {
		case "":
			body = `{"data":{"type":"need_password"}}`
		case base64.StdEncoding.EncodeToString([]byte("secret")):
		default:
			body = `{"data":{"type":"wrong_password"}}`
		}
		_, _ = w.Write([]byte(body))
	})
	s.Reply("POST /api/generateDownloadToken", plugintest.Reply{Body: `"12ab-34"`})
	return h
}

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string][2]bool{
		site + alive:                                  {true, true},
		site + alive + "#" + fileID:                   {true, false},
		"https://www.swisstransfer.com/dl/" + alive:   {true, true},
		"https://www.swisstransfer.com/fr/d/" + alive: {true, true},
		"https://www.swisstransfer.com/fr-ch":         {false, false},
		"https://example.com/d/" + alive:              {false, false},
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want[0] || h.IsFolder(u) != want[1] {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestListThenResolve(t *testing.T) {
	h := fake(t)
	ctx := context.Background()
	l, err := h.List(ctx, site+alive, "", nil)
	if err != nil || len(l.Files) != 1 || l.Files[0].Name != "a.zip" {
		t.Fatalf("List = %+v, %v", l, err)
	}
	d, err := h.Resolve(ctx, l.Files[0].URL, "", nil)
	if err != nil || d.URL != "http://dl.example/api/download/"+alive+"/"+fileID || d.Size != 7 || !d.NoRanges {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if _, err := h.List(ctx, site+old, "", nil); plugin.KindOf(err) != plugin.ErrOffline {
		t.Errorf("expired: %v", err)
	}
	if info, err := h.Check(ctx, site+old+"#"+fileID); err != nil || info.Online != plugin.Offline {
		t.Errorf("expired = %+v, %v", info, err)
	}
	if _, err := h.Resolve(ctx, site+worn+"#"+fileID, "", nil); plugin.KindOf(err) != plugin.ErrPermanent {
		t.Errorf("limit reached: %v", err)
	}
}

func TestPassword(t *testing.T) {
	h := fake(t)
	ctx := context.Background()
	for _, pw := range []string{"", "no"} {
		if _, err := h.List(ctx, site+locked, pw, nil); plugin.KindOf(err) != plugin.ErrPassword {
			t.Errorf("password %q: %v", pw, err)
		}
	}
	d, err := h.Resolve(ctx, site+locked+"#"+fileID, "secret", nil)
	if err != nil || !strings.HasSuffix(d.URL, "?token=12ab-34") {
		t.Errorf("with the password = %+v, %v", d, err)
	}
}
