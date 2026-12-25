package debridlink

import (
	"context"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

var acc = plugin.Account{APIKey: "key"}

func fake(t *testing.T) (*Debrid, *plugintest.Server) {
	t.Helper()
	s := plugintest.New(t)
	d := New(plugin.NewWeb("test"))
	d.Base = s.URL
	d.now = func() time.Time { return time.Unix(1_800_000_000, 0) }
	return d, s
}

func TestUnrestrict(t *testing.T) {
	d, s := fake(t)
	s.Reply("POST /downloader/add", plugintest.Reply{Body: `{"success":true,"value":{"id":"ab","name":"film.mkv","url":"http://host.ext/file","downloadUrl":"https://dl6.debrid.link/dl/x","expired":false,"chunk":8,"host":"host","size":125002}}`})
	got, err := d.Unrestrict(context.Background(), "https://1fichier.com/?abc", "secret", acc)
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://dl6.debrid.link/dl/x" || got.Filename != "film.mkv" || got.Size != -1 || got.MaxSegments != 8 || got.Via != "Debrid-Link" {
		t.Errorf("Unrestrict = %+v", got)
	}
	r := s.Last("/downloader/add")
	if r.Header.Get("Authorization") != "Bearer key" || r.PostForm.Get("url") != "https://1fichier.com/?abc" || r.PostForm.Get("password") != "secret" {
		t.Errorf("request = %v %v", r.Header, r.PostForm)
	}
}

func TestUnrestrictNotReady(t *testing.T) {
	for body, want := range map[string]plugin.ErrorKind{
		`{"success":true,"value":{"name":"a","downloadUrl":"https://x.example/a","isProcessing":true}}`: plugin.ErrWait,
		`{"success":true,"value":[{"name":"a"},{"name":"b"}]}`:                                          plugin.ErrUnsupported,
		`{"success":true,"value":{"name":"a"}}`:                                                         plugin.ErrTemporary,
		`<html>maintenance</html>`:                                                                      plugin.ErrTemporary,
	} {
		d, s := fake(t)
		s.Reply("POST /downloader/add", plugintest.Reply{Body: body})
		if _, err := d.Unrestrict(context.Background(), "https://h.example/a", "", acc); err == nil || plugin.KindOf(err) != want {
			t.Errorf("%s: %v, want kind %d", body, err, want)
		}
	}
}

func TestErrors(t *testing.T) {
	for code, want := range map[string]plugin.ErrorKind{
		"badToken": plugin.ErrAuth, "unverifiedEmail": plugin.ErrAuth,
		"hostNotValid": plugin.ErrUnsupported, "badFileUrl": plugin.ErrUnsupported, "infringingFile": plugin.ErrUnsupported,
		"fileNotFound": plugin.ErrOffline, "badFilePassword": plugin.ErrPassword,
		"maxLink": plugin.ErrQuota, "maxLinkHost": plugin.ErrTemporary, "maxData": plugin.ErrQuota, "maxDataHost": plugin.ErrTemporary,
		"notFreeHost": plugin.ErrUnsupported, "freeServerOverload": plugin.ErrTemporary, "floodDetected": plugin.ErrQuota,
		"notDebrid": plugin.ErrTemporary, "fileNotAvailable": plugin.ErrTemporary, "maintenanceHost": plugin.ErrTemporary, "internalError": plugin.ErrTemporary,
	} {
		d, s := fake(t)
		s.Reply("POST /downloader/add", plugintest.Reply{Status: 400, Body: `{"success":false,"error":"` + code + `"}`})
		if _, err := d.Unrestrict(context.Background(), "https://h.example/a", "", acc); err == nil || plugin.KindOf(err) != want {
			t.Errorf("%s: %v, want kind %d", code, err, want)
		}
	}
}

func TestAccountAndHosts(t *testing.T) {
	d, s := fake(t)
	ctx := context.Background()
	s.Reply("GET /account/infos", plugintest.Reply{Body: `{"success":true,"value":{"username":"Amy","accountType":1,"premiumLeft":3628800,"pts":500}}`})
	st, err := d.AccountInfo(ctx, acc)
	if err != nil || !st.Premium || st.Username != "Amy" || st.ExpiresAt.Unix() != 1_800_000_000+3628800 || st.Detail != "500 points" {
		t.Errorf("premium = %+v, %v", st, err)
	}
	s.Reply("GET /account/infos", plugintest.Reply{Body: `{"success":true,"value":{"username":"Amy","accountType":0,"premiumLeft":0}}`})
	if st, err = d.AccountInfo(ctx, acc); err != nil || st.Premium || !st.ExpiresAt.IsZero() {
		t.Errorf("free = %+v, %v", st, err)
	}
	s.Reply("GET /account/infos", plugintest.Reply{Status: 401, Body: `{"success":false,"error":"badToken","error_description":"The authentication token is invalid or expired."}`})
	if _, err = d.AccountInfo(ctx, acc); plugin.KindOf(err) != plugin.ErrAuth {
		t.Errorf("bad token: %v", err)
	}
	s.Reply("GET /downloader/hosts", plugintest.Reply{Body: `{"success":true,"value":[{"status":1,"domains":["1fichier.com","tenvoi.com"]},{"status":0,"domains":["down.example"]}]}`})
	if hosts, err := d.Hosts(ctx, acc); err != nil || len(hosts) != 2 {
		t.Errorf("Hosts = %v, %v", hosts, err)
	}
}
