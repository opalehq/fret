package get24

import (
	"context"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

var acc = plugin.Account{APIKey: "key"}

func setup(t *testing.T) (*plugintest.Server, *Debrid) {
	s := plugintest.New(t)
	d := New(plugin.NewWeb("test"))
	d.Base = s.URL
	return s, d
}

func TestUnrestrict(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		kind   plugin.ErrorKind
	}{
		{200, `{"requests":[{"state":"waiting","request_id":1,"waiting_for":"queue_slot"}]}`, plugin.ErrWait},
		{200, `{"requests":[{"state":"failed","request_id":null,"error":{"reason":"file_removed","category":"source_unusable","title":"Gone."}}]}`, plugin.ErrOffline},
		{200, `{"requests":[{"state":"failed","error":{"reason":"host_not_supported","category":"source_unusable"}}]}`, plugin.ErrUnsupported},
		{200, `{"requests":[{"state":"failed","error":{"reason":"transfer_limit","category":"limit_reached","retry_at":"2020-01-01T00:00:00Z"}}]}`, plugin.ErrQuota},
		{200, `{"requests":[{"state":"failed","error":{"reason":"new_reason","category":"try_later"}}]}`, plugin.ErrTemporary},
		{401, `{"reason":"invalid_credentials","category":"not_allowed","title":"Wrong."}`, plugin.ErrAuth},
	} {
		s, d := setup(t)
		s.Reply("POST /requests", plugintest.Reply{Status: c.status, Body: c.body})
		if _, err := d.Unrestrict(context.Background(), "https://1fichier.com/?a", "", acc); plugin.KindOf(err) != c.kind {
			t.Errorf("%s: %v", c.body, err)
		}
	}
	s, d := setup(t)
	s.Reply("POST /requests", plugintest.Reply{Body: `{"requests":[{"state":"ready","url":"https://d1.example/Film.mkv","filename":"Film.mkv","filesize":12,"size_approx":false,"max_connections":8}]}`})
	got, err := d.Unrestrict(context.Background(), "https://1fichier.com/?a", "", acc)
	if err != nil || got.URL != "https://d1.example/Film.mkv" || got.Size != 12 || got.MaxSegments != 8 || got.Via != "GeT24" {
		t.Errorf("Unrestrict = %+v, %v", got, err)
	}
	if a := s.Last("/requests").Header.Get("Authorization"); a != "Bearer key" {
		t.Errorf("Authorization = %q", a)
	}
}

func TestAccountAndHosts(t *testing.T) {
	s, d := setup(t)
	s.Reply("GET /account", plugintest.Reply{Body: `{"plan":"pro","expires_at":"2027-01-31T12:00:00Z"}`})
	s.Reply("GET /hosts", plugintest.Reply{Body: `{"hosts":[{"domain":"1fichier.com","min_plan":"lite"},{"domain":"emload.com"}]}`})
	st, err := d.AccountInfo(context.Background(), acc)
	if err != nil || !st.Premium || st.Detail != "pro" || st.ExpiresAt.Year() != 2027 {
		t.Errorf("AccountInfo = %+v, %v", st, err)
	}
	if hosts, err := d.Hosts(context.Background(), acc); err != nil || len(hosts) != 2 || hosts[1] != "emload.com" {
		t.Errorf("Hosts = %v, %v", hosts, err)
	}
}
