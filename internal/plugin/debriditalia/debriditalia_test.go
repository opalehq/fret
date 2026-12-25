package debriditalia

import (
	"context"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

var acc = plugin.Account{Login: "me", APIKey: "p&w"}

func ask(t *testing.T, status int, body string) (*plugintest.Server, *Debrid) {
	s := plugintest.New(t)
	s.Reply("GET /api.php", plugintest.Reply{Status: status, Body: body})
	d := New(plugin.NewWeb("test"))
	d.Base = s.URL + "/api.php"
	return s, d
}

func TestUnrestrict(t *testing.T) {
	s, d := ask(t, 200, "https://srv.example/dl/film.mkv\n")
	got, err := d.Unrestrict(context.Background(), "https://1fichier.com/?a", "secret", acc)
	if err != nil || got.URL != "https://srv.example/dl/film.mkv" || got.Via != "DebridItalia" {
		t.Errorf("Unrestrict = %+v, %v", got, err)
	}
	if q := s.Last("/api.php").URL.Query(); q.Get("p") != "p&w" || q.Get("link") != "https://1fichier.com/?a" || q.Get("pass") != "secret" {
		t.Errorf("query = %v", q)
	}
	for body, kind := range map[string]plugin.ErrorKind{
		"ERROR: login_error":                  plugin.ErrAuth,
		"ERROR: not_supported":                plugin.ErrUnsupported,
		"ERROR: bandwidth_limit":              plugin.ErrQuota,
		"ERROR: not_available":                plugin.ErrTemporary,
		"https://srv.example/dl?u=me&p=p%26w": plugin.ErrUnsupported,
		"<html>":                              plugin.ErrTemporary,
	} {
		_, d := ask(t, 200, body)
		if _, err := d.Unrestrict(context.Background(), "https://1fichier.com/?a", "", acc); plugin.KindOf(err) != kind {
			t.Errorf("%s: %v", body, err)
		}
	}
}

func TestAccountAndHosts(t *testing.T) {
	_, d := ask(t, 200, `<?xml version="1.0"?><account><status>valid</status><expiration>4102444800</expiration></account>`)
	if st, err := d.AccountInfo(context.Background(), acc); err != nil || !st.Premium || st.ExpiresAt.Year() != 2100 {
		t.Errorf("AccountInfo = %+v, %v", st, err)
	}
	_, d = ask(t, 401, `<?xml version="1.0" encoding="UTF-8"?><account><status>invalid</status></account>`)
	if _, err := d.AccountInfo(context.Background(), acc); plugin.KindOf(err) != plugin.ErrAuth {
		t.Errorf("refused account: %v", err)
	}
	_, d = ask(t, 200, `"1fichier.com","4shared.com"`)
	if hosts, err := d.Hosts(context.Background(), acc); err != nil || len(hosts) != 2 {
		t.Errorf("Hosts = %v, %v", hosts, err)
	}
}
