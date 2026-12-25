package f2h

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

func fake(t *testing.T) (*Hoster, *plugintest.Server, *[]time.Duration) {
	s := plugintest.New(t)
	h := New(plugin.NewWeb("test"))
	h.Base = s.URL
	var waits []time.Duration
	h.Wait = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	return h, s, &waits
}

func TestMatch(t *testing.T) {
	h := New(nil)
	for link, want := range map[string]bool{
		"https://f2h.io/3759lhubuy7s":           true,
		"https://f2h.io/en/thanks/3759lhubuy7s": true,
		"https://f2h.io/en/agents":              false,
		"https://f2h.io/upload":                 false,
		"https://xf2h.io/3759lhubuy7s":          false,
	} {
		u, _ := url.Parse(link)
		if h.Match(u) != want {
			t.Errorf("%s: want %v", link, want)
		}
	}
}

func TestResolve(t *testing.T) {
	h, s, waits := fake(t)
	s.Reply("GET /files/aaaaaaaaaaaa", plugintest.Reply{Body: `{"name":"a.apk","sizeBytes":5,"isPasswordProtected":true,"encryptedName":null}`})
	s.Handle("POST /files/aaaaaaaaaaaa/download", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch {
		case in["password"] != "pw":
			w.WriteHeader(http.StatusForbidden)
		case in["waitToken"] == "":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"waitSeconds":10,"waitToken":"tok"}`))
		default:
			_, _ = w.Write([]byte(`{"url":"https://serv.example/ticket"}`))
		}
	})
	ctx := context.Background()
	const link = "https://f2h.io/aaaaaaaaaaaa"
	for _, password := range []string{"", "bad"} {
		if _, err := h.Resolve(ctx, link, password, nil); plugin.KindOf(err) != plugin.ErrPassword {
			t.Errorf("password %q: %v", password, err)
		}
	}
	d, err := h.Resolve(ctx, link, "pw", nil)
	if err != nil || d.URL != "https://serv.example/ticket" || d.Filename != "a.apk" || d.Size != 5 {
		t.Errorf("Resolve = %+v, %v", d, err)
	}
	if len(*waits) != 1 || (*waits)[0] != 11*time.Second {
		t.Errorf("waits = %v", *waits)
	}
}

func TestRefusals(t *testing.T) {
	h, s, _ := fake(t)
	ctx := context.Background()
	s.Reply("GET /files/bbbbbbbbbbbb", plugintest.Reply{Status: 410, Body: `{}`})
	if info, err := h.Check(ctx, "https://f2h.io/bbbbbbbbbbbb"); err != nil || info.Online != plugin.Offline {
		t.Errorf("expired = %+v, %v", info, err)
	}
	s.Reply("GET /files/cccccccccccc", plugintest.Reply{Body: `{"name":"x","encryptedName":{"iv":"1"}}`})
	if _, err := h.Resolve(ctx, "https://f2h.io/cccccccccccc", "", nil); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("encrypted: %v", err)
	}
	s.Reply("GET /files/dddddddddddd", plugintest.Reply{Body: `{"name":"x"}`})
	s.Reply("POST /files/dddddddddddd/download", plugintest.Reply{Status: 202, Body: `{"waitSeconds":3600,"waitToken":"t"}`})
	if _, err := h.Resolve(ctx, "https://f2h.io/dddddddddddd", "", nil); plugin.WaitOf(err) != 3601*time.Second {
		t.Errorf("long wait: %v", err)
	}
}
