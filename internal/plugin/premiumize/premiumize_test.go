package premiumize

import (
	"context"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

var acc = plugin.Account{APIKey: "key"}

func fake(t *testing.T) (*Debrid, *plugintest.Server) {
	t.Helper()
	s := plugintest.New(t)
	d := New(plugin.NewWeb("test"))
	d.Base = s.URL
	return d, s
}

func TestUnrestrict(t *testing.T) {
	d, s := fake(t)
	s.Reply("POST /transfer/directdl", plugintest.Reply{Body: `{"status":"success","content":[{"path":"Folder/video1.mkv","size":123456789,"link":"https://cdn.example/v"}]}`})
	got, err := d.Unrestrict(context.Background(), "https://1fichier.com/?abc", "", acc)
	if err != nil || got.URL != "https://cdn.example/v" || got.Filename != "video1.mkv" || got.Size != 123456789 || got.Via != "Premiumize.me" {
		t.Fatalf("Unrestrict = %+v, %v", got, err)
	}
	r := s.Last("/transfer/directdl")
	if r.Header.Get("Authorization") != "Bearer key" || r.PostForm.Get("src") != "https://1fichier.com/?abc" {
		t.Errorf("request = %v %v", r.Header, r.PostForm)
	}
	for body, want := range map[string]plugin.ErrorKind{
		`{"status":"success","content":[{"path":"a","link":"https://x.example/a"},{"path":"b","link":"https://x.example/b"}]}`: plugin.ErrUnsupported,
		`{"status":"success","content":[]}`: plugin.ErrTemporary,
		`not json`:                          plugin.ErrTemporary,
	} {
		s.Reply("POST /transfer/directdl", plugintest.Reply{Body: body})
		if _, err := d.Unrestrict(context.Background(), "https://h.example/a", "", acc); err == nil || plugin.KindOf(err) != want {
			t.Errorf("%s: %v, want kind %d", body, err, want)
		}
	}
}

func TestErrors(t *testing.T) {
	d, s := fake(t)
	for code, want := range map[string]plugin.ErrorKind{
		"authentication_failed": plugin.ErrAuth, "permission_denied": plugin.ErrAuth,
		"service_unsupported": plugin.ErrUnsupported, "invalid_request": plugin.ErrUnsupported,
		"not_found":             plugin.ErrOffline,
		"service_limit_reached": plugin.ErrQuota, "account_limit_reached": plugin.ErrQuota,
		"rate_limit_reached": plugin.ErrTemporary, "link_generation_failed": plugin.ErrTemporary, "transient_error": plugin.ErrTemporary,
		"service_down": plugin.ErrTemporary, "semi_permanent_error": plugin.ErrTemporary, "permanent_error": plugin.ErrTemporary, "unknown_error": plugin.ErrTemporary,
	} {
		s.Reply("POST /transfer/directdl", plugintest.Reply{Body: `{"status":"error","message":"no","code":"` + code + `"}`})
		if _, err := d.Unrestrict(context.Background(), "https://h.example/a", "", acc); err == nil || plugin.KindOf(err) != want {
			t.Errorf("%s: %v, want kind %d", code, err, want)
		}
	}
}

func TestAccountAndHosts(t *testing.T) {
	d, s := fake(t)
	ctx := context.Background()
	s.Reply("GET /account/info", plugintest.Reply{Body: `{"status":"success","customer_id":"1234567","premium_until":4102444800,"limit_used":0.42,"booster_points":0}`})
	st, err := d.AccountInfo(ctx, acc)
	if err != nil || !st.Premium || st.Username != "1234567" || st.ExpiresAt.Year() != 2100 || st.Detail != "Fair use: 42%" {
		t.Errorf("premium = %+v, %v", st, err)
	}
	for _, until := range []string{"null", "false"} {
		s.Reply("GET /account/info", plugintest.Reply{Body: `{"status":"success","customer_id":1234567,"premium_until":` + until + `,"limit_used":0}`})
		if st, err := d.AccountInfo(ctx, acc); err != nil || st.Premium || st.Username != "1234567" {
			t.Errorf("free (%s) = %+v, %v", until, st, err)
		}
	}
	s.Reply("GET /services/list", plugintest.Reply{Body: `{"status":"success","cache":["rapidgator.net"],"directdl":["1fichier.com","mega.nz"],"queue":["rapidgator.net"],"aliases":{"1fichier.com":["tenvoi.com"],"rapidgator.net":["rg.to"]}}`})
	if hosts, err := d.Hosts(ctx, acc); err != nil || len(hosts) != 3 {
		t.Errorf("Hosts = %v, %v", hosts, err)
	}
}
