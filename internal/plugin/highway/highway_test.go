package highway

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

var acc = plugin.Account{Login: "me", APIKey: "pw"}

// fake opens a session with a cookie; the other calls answer only with that cookie.
func fake(t *testing.T, load string) (*Debrid, *int) {
	t.Helper()
	s := plugintest.New(t)
	d := New(plugin.NewWeb("test"))
	d.Base = s.URL
	logins := 0
	s.Handle("POST /apiV2.php", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("pass") != "pw" {
			_, _ = w.Write([]byte(`{"code":1,"error":"Username oder Passwort ung\u00fcltig","loggedin":false}`))
			return
		}
		logins++
		http.SetCookie(w, &http.Cookie{Name: "s", Value: "1", Path: "/"})
		_, _ = w.Write([]byte(`{"code":0,"loggedin":true}`))
	})
	signed := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if _, err := r.Cookie("s"); err != nil {
				_, _ = w.Write([]byte(`{"code":2,"error":"Login-Fehler. Bitte einloggen."}`))
				return
			}
			_, _ = w.Write([]byte(strings.ReplaceAll(body, "BASE", s.URL)))
		}
	}
	s.Handle("GET /load.php", signed(load))
	s.Handle("GET /cache", signed(`{"code":0,"cacheStatus":"d","retry_in_seconds":20,"percentage_Complete":40}`))
	s.Handle("GET /ready", signed(`{"code":0,"cacheStatus":"s","download":"https://dl.example/ready"}`))
	s.Handle("GET /apiV2.php", signed(`{"code":0,"premium":true,"user":{"premium_bis":4102444800,"type":"Premium"},
"hoster":[{"name":"1fichier.com","active":1},{"name":"down.example","active":0},{"name":"usenet","active":1}]}`))
	return d, &logins
}

func TestUnrestrict(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		load, url string
		kind      plugin.ErrorKind
	}{
		{load: `{"code":0,"download":"https://dl.example/a","cache":null}`, url: "https://dl.example/a"},
		{load: `{"code":0,"download":"https://dl.example/a","cache":"BASE/ready"}`, url: "https://dl.example/ready"},
		{load: `{"code":0,"download":"https://dl.example/a","cache":"BASE/cache"}`, kind: plugin.ErrWait},
		{load: `{"code":0,"download":"https://dl.example/a?user=me&pass=pw"}`, kind: plugin.ErrUnsupported},
		{load: `{"code":9,"error":"offline"}`, kind: plugin.ErrOffline},
		{load: `{"code":13,"error":"password"}`, kind: plugin.ErrPassword},
		{load: `{"code":4,"error":"later","retry_in_seconds":60}`, kind: plugin.ErrTemporary},
	} {
		d, _ := fake(t, c.load)
		got, err := d.Unrestrict(ctx, "https://1fichier.com/?a", "", acc)
		if got.URL != c.url || (c.url == "" && plugin.KindOf(err) != c.kind) || (c.url != "" && err != nil) {
			t.Errorf("%s: %+v, %v", c.load, got, err)
		}
	}
	d, logins := fake(t, `{"code":0,"download":"https://dl.example/a"}`)
	d.sessions["me\npw"] = &http.Client{} // a session the service has forgotten
	if _, err := d.Unrestrict(ctx, "https://1fichier.com/?a", "", acc); err != nil || *logins != 1 {
		t.Errorf("forgotten session: %v (%d sign-ins)", err, *logins)
	}
}

func TestAccountAndHosts(t *testing.T) {
	d, _ := fake(t, "{}")
	st, err := d.AccountInfo(context.Background(), acc)
	if err != nil || !st.Premium || st.ExpiresAt.Year() != 2100 {
		t.Errorf("AccountInfo = %+v, %v", st, err)
	}
	if hosts, err := d.Hosts(context.Background(), acc); err != nil || len(hosts) != 1 {
		t.Errorf("Hosts = %v, %v", hosts, err)
	}
	if _, err := d.AccountInfo(context.Background(), plugin.Account{Login: "me", APIKey: "bad"}); plugin.KindOf(err) != plugin.ErrAuth {
		t.Errorf("refused account: %v", err)
	}
}
