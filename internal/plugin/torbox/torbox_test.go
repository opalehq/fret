package torbox

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

const (
	link    = "https://1fichier.com/?abc"
	created = `{"success":true,"error":null,"detail":"started","data":{"hash":"h","webdownload_id":7,"auth_id":"a"}}`
	ready   = `{"success":true,"error":null,"data":{"id":7,"download_state":"cached","download_present":true,"download_finished":true,"files":[{"id":3,"short_name":"film.mkv","name":"x/film.mkv","size":2048}]}}`
	loading = `{"success":true,"error":null,"data":{"id":7,"download_state":"downloading","download_present":false,"download_finished":false,"files":[]}}`
	gone    = `{"success":true,"error":"ITEM_NOT_FOUND","detail":"No web downloads found for this user.","data":null}`
)

var acc = plugin.Account{APIKey: "key"}

func fake(t *testing.T) (*Debrid, *plugintest.Server) {
	t.Helper()
	s := plugintest.New(t)
	d := New(plugin.NewWeb("test"))
	d.Base, d.Poll, d.Max = s.URL, time.Millisecond, 0
	s.Reply("POST /webdl/createwebdownload", plugintest.Reply{Body: created})
	s.Reply("GET /webdl/requestdl", plugintest.Reply{Body: `{"success":true,"error":null,"data":"https://store.example/dld/x"}`})
	return d, s
}

func count(s *plugintest.Server, path string) (n int) {
	for _, r := range s.Requests {
		if r.URL.Path == path {
			n++
		}
	}
	return n
}

func TestUnrestrictCached(t *testing.T) {
	d, s := fake(t)
	s.Reply("GET /webdl/myitem", plugintest.Reply{Body: ready})
	got, err := d.Unrestrict(context.Background(), link, "secret", acc)
	if err != nil || got.URL != "https://store.example/dld/x" || got.Filename != "film.mkv" || got.Size != 2048 || got.Via != "TorBox" {
		t.Fatalf("Unrestrict = %+v, %v", got, err)
	}
	if f := s.Last("/webdl/createwebdownload").PostForm; f.Get("link") != link || f.Get("password") != "secret" {
		t.Errorf("creation = %v", f)
	}
	if q := s.Last("/webdl/requestdl").URL.Query(); q.Get("web_id") != "7" || q.Get("file_id") != "3" || q.Get("token") != "key" {
		t.Errorf("request = %v", q)
	}
}

// A file TorBox is still fetching makes the parcel wait; coming back does not add it again.
func TestUnrestrictWaitsWithoutAddingTwice(t *testing.T) {
	d, s := fake(t)
	s.Reply("GET /webdl/myitem", plugintest.Reply{Body: loading})
	for range 2 {
		if _, err := d.Unrestrict(context.Background(), link, "", acc); plugin.KindOf(err) != plugin.ErrWait || plugin.WaitOf(err) == 0 {
			t.Fatalf("being fetched: %v", err)
		}
	}
	s.Reply("GET /webdl/myitem", plugintest.Reply{Body: ready})
	if _, err := d.Unrestrict(context.Background(), link, "", acc); err != nil {
		t.Fatal(err)
	}
	if n := count(s, "/webdl/createwebdownload"); n != 1 {
		t.Errorf("added %d times", n)
	}
}

func TestUnrestrictPollsUntilReady(t *testing.T) {
	d, s := fake(t)
	d.Max = 5 * time.Second
	looks := 0
	s.Handle("GET /webdl/myitem", func(w http.ResponseWriter, _ *http.Request) {
		looks++
		body := loading
		if looks == 3 {
			body = ready
		}
		_, _ = w.Write([]byte(body))
	})
	if _, err := d.Unrestrict(context.Background(), link, "", acc); err != nil || looks != 3 {
		t.Errorf("after %d looks: %v", looks, err)
	}
}

func TestUnrestrictAddsAgainWhenDeleted(t *testing.T) {
	d, s := fake(t)
	d.remember("key\n"+link, 5)
	s.Reply("GET /webdl/myitem?bypass_cache=true&id=5", plugintest.Reply{Status: 404, Body: gone})
	s.Reply("GET /webdl/myitem?bypass_cache=true&id=7", plugintest.Reply{Body: ready})
	if _, err := d.Unrestrict(context.Background(), link, "", acc); err != nil || count(s, "/webdl/createwebdownload") != 1 {
		t.Errorf("deleted download: %v", err)
	}
}

func TestUnrestrictFailedOrSeveralFiles(t *testing.T) {
	for body, want := range map[string]plugin.ErrorKind{
		`{"success":true,"data":{"id":7,"download_state":"failed (Mediafire Download)","files":[]}}`:                                              plugin.ErrTemporary,
		`{"success":true,"data":{"id":7,"download_state":"cached","download_present":true,"download_finished":true,"files":[{"id":0},{"id":1}]}}`: plugin.ErrUnsupported,
		`{"success":true,"data":{"id":7,"download_state":"cached","download_present":true,"download_finished":true,"files":[]}}`:                  plugin.ErrTemporary,
	} {
		d, s := fake(t)
		s.Reply("GET /webdl/myitem", plugintest.Reply{Body: body})
		if _, err := d.Unrestrict(context.Background(), link, "", acc); err == nil || plugin.KindOf(err) != want {
			t.Errorf("%s: %v, want kind %d", body, err, want)
		}
		if len(d.pending) != 0 {
			t.Errorf("%s: still remembered", body)
		}
	}
}

// A file TorBox never manages to fetch does not hold the parcel for ever.
func TestUnrestrictGivesUp(t *testing.T) {
	d, s := fake(t)
	d.pending["key\n"+link] = started{7, time.Now().Add(-giveUp - time.Minute)}
	s.Reply("GET /webdl/myitem", plugintest.Reply{Body: loading})
	if _, err := d.Unrestrict(context.Background(), link, "", acc); err == nil || plugin.KindOf(err) != plugin.ErrTemporary || len(d.pending) != 0 {
		t.Errorf("too long: %v", err)
	}
	s.Reply("GET /webdl/myitem", plugintest.Reply{Body: ready})
	s.Reply("GET /webdl/requestdl", plugintest.Reply{Body: `{"success":true,"data":"https://store.example/x?token=key"}`})
	if _, err := d.Unrestrict(context.Background(), link, "", acc); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("link holding the key: %v", err)
	}
}

func TestErrors(t *testing.T) {
	d, s := fake(t)
	for code, want := range map[string]plugin.ErrorKind{
		"NO_AUTH": plugin.ErrAuth, "BAD_TOKEN": plugin.ErrAuth,
		"UNSUPPORTED_SITE": plugin.ErrUnsupported, "INVALID_OPTION": plugin.ErrUnsupported, "ITEM_NOT_ALLOWED": plugin.ErrUnsupported, "TEMPORARILY_DISABLED": plugin.ErrUnsupported,
		"PLAN_RESTRICTED_FEATURE": plugin.ErrQuota, "DOWNLOAD_LIMIT_REACHED": plugin.ErrTemporary, "MONTHLY_LIMIT": plugin.ErrQuota, "COOLDOWN_LIMIT": plugin.ErrQuota,
		"ACTIVE_LIMIT": plugin.ErrWait, "DIFF_ISSUE": plugin.ErrWait, "RATE_LIMIT_EXCEEDED": plugin.ErrWait,
		"AUTH_ERROR": plugin.ErrTemporary, "AUTH_UNAVAILABLE": plugin.ErrTemporary, "DATABASE_ERROR": plugin.ErrTemporary, "UNKNOWN_ERROR": plugin.ErrTemporary,
	} {
		s.Reply("POST /webdl/createwebdownload", plugintest.Reply{Status: 400, Body: `{"success":false,"error":"` + code + `","detail":"no","data":null}`})
		if _, err := d.Unrestrict(context.Background(), link, "", acc); err == nil || plugin.KindOf(err) != want {
			t.Errorf("%s: %v, want kind %d", code, err, want)
		}
	}
}

func TestAccountAndHosts(t *testing.T) {
	d, s := fake(t)
	ctx := context.Background()
	s.Reply("GET /user/me", plugintest.Reply{Body: `{"success":true,"data":{"email":"user@example.com","plan":2,"premium_expires_at":"2032-01-01T00:00:00Z"}}`})
	st, err := d.AccountInfo(ctx, acc)
	if err != nil || !st.Premium || st.Username != "user@example.com" || st.ExpiresAt.Year() != 2032 || st.Detail != "Plan Pro" {
		t.Errorf("premium = %+v, %v", st, err)
	}
	s.Reply("GET /user/me", plugintest.Reply{Body: `{"success":true,"data":{"email":"user@example.com","plan":0,"premium_expires_at":null}}`})
	if st, err = d.AccountInfo(ctx, acc); err != nil || st.Premium {
		t.Errorf("free = %+v, %v", st, err)
	}
	s.Reply("GET /webdl/hosters", plugintest.Reply{Body: `{"success":true,"data":[{"domains":["rapidgator.net","rg.to"],"status":false},{"domains":["1fichier.com"],"status":true}]}`})
	if hosts, err := d.Hosts(ctx, acc); err != nil || len(hosts) != 1 || hosts[0] != "1fichier.com" {
		t.Errorf("Hosts = %v, %v", hosts, err)
	}
}
