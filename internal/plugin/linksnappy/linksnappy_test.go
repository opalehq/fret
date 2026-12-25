package linksnappy

import (
	"context"
	"net/http"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

var acc = plugin.Account{Login: "me", APIKey: "pw"}

// fake opens a session with a cookie; linkgen answers only with that cookie.
func fake(t *testing.T, linkgen string) (*Debrid, *plugintest.Server, *int) {
	t.Helper()
	s := plugintest.New(t)
	d := New(plugin.NewWeb("test"))
	d.Base = s.URL
	logins := 0
	s.Handle("GET /AUTHENTICATE", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("password") != "pw" {
			_, _ = w.Write([]byte(`{"status": "ERROR", "error": "Incorrect Username or Password"}`))
			return
		}
		logins++
		http.SetCookie(w, &http.Cookie{Name: "Auth", Value: "session", Path: "/"})
		_, _ = w.Write([]byte(`{"status":"OK","error":false}`))
	})
	s.Handle("GET /linkgen", func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("Auth"); err != nil {
			_, _ = w.Write([]byte(`{"status": "ERROR", "error": "Not Logged in."}`))
			return
		}
		_, _ = w.Write([]byte(linkgen))
	})
	return d, s, &logins
}

func TestUnrestrict(t *testing.T) {
	d, s, logins := fake(t, `{"links":[{"status":"OK","error":false,"filename":"film.mkv","generated":"https://dl.example/film.mkv","hash":"h"}]}`)
	for range 2 {
		got, err := d.Unrestrict(context.Background(), "https://1fichier.com/?abc", "secret", acc)
		if err != nil || got.URL != "https://dl.example/film.mkv" || got.Filename != "film.mkv" || got.Via != "LinkSnappy" || got.Header != nil {
			t.Fatalf("Unrestrict = %+v, %v", got, err)
		}
	}
	if *logins != 1 {
		t.Errorf("signed in %d times, want once", *logins)
	}
	if q := s.Last("/linkgen").URL.Query().Get("genLinks"); q != `{"link":"https://1fichier.com/?abc","linkpass":"secret","type":""}` {
		t.Errorf("genLinks = %s", q)
	}

	// Session forgotten by the service: signs in again by itself.
	for k := range d.sessions {
		d.sessions[k] = &http.Client{Jar: nil}
	}
	if _, err := d.Unrestrict(context.Background(), "https://1fichier.com/?abc", "", acc); err != nil || *logins != 2 {
		t.Errorf("forgotten session: %v (%d sign-ins)", err, *logins)
	}
}

func TestUnrestrictBeingFetched(t *testing.T) {
	d, s, _ := fake(t, `{"links":[{"status":"OK","error":false,"filename":"a","generated":"{{base}}","hash":"h1","cacheDL":true}]}`)
	s.Handle("GET /linkgen", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"links":[{"status":"OK","filename":"a","generated":"` + s.URL + `/dl/a","hash":"h1","cacheDL":true}]}`))
	})
	s.Reply("GET /CACHEDLSTATUS", plugintest.Reply{Body: `{"status":"OK","error":false,"return":{"percent":40}}`})
	if _, err := d.Unrestrict(context.Background(), "https://h.example/a", "", acc); plugin.KindOf(err) != plugin.ErrWait {
		t.Errorf("being fetched: %v", err)
	}
	s.Reply("GET /CACHEDLSTATUS", plugintest.Reply{Body: `{"status":"OK","error":false,"return":{"percent":"40.5"}}`})
	if _, err := d.Unrestrict(context.Background(), "https://h.example/a", "", acc); plugin.KindOf(err) != plugin.ErrWait {
		t.Errorf("percentage as text: %v", err)
	}
	s.Reply("GET /CACHEDLSTATUS", plugintest.Reply{Body: `{"status":"OK","error":false,"return":{"percent":100}}`})
	got, err := d.Unrestrict(context.Background(), "https://h.example/a", "", acc)
	if err != nil || got.Header.Get("Cookie") != "Auth=session" || s.Last("/CACHEDLSTATUS").URL.Query().Get("id") != "h1" {
		t.Errorf("fetched = %+v, %v", got, err)
	}
}

func TestErrors(t *testing.T) {
	for msg, want := range map[string]plugin.ErrorKind{
		"File not found":                                                        plugin.ErrOffline,
		"File deleted on 2026-1-1":                                              plugin.ErrOffline,
		"This file requires password":                                           plugin.ErrPassword,
		"Invalid file URL format.":                                              plugin.ErrUnsupported,
		"You have reached max download limit of 5 GB":                           plugin.ErrQuota,
		"Account has exceeded the daily quota":                                  plugin.ErrQuota,
		"You have reached max download request":                                 plugin.ErrTemporary,
		"No server available for this filehost, Please retry after few minutes": plugin.ErrTemporary,
		"Your Account has Expired, Please <a href='/x'>renew</a>":               plugin.ErrAuth,
	} {
		d, _, _ := fake(t, `{"links":[{"status":"ERROR","error":"`+msg+`"}]}`)
		if _, err := d.Unrestrict(context.Background(), "https://h.example/a", "", acc); err == nil || plugin.KindOf(err) != want {
			t.Errorf("%s: %v, want kind %d", msg, err, want)
		}
	}
	d, _, _ := fake(t, "")
	if _, err := d.Unrestrict(context.Background(), "https://h.example/a", "", plugin.Account{Login: "me", APIKey: "no"}); plugin.KindOf(err) != plugin.ErrAuth {
		t.Errorf("refused login: %v", err)
	}
}

func TestAccountAndHosts(t *testing.T) {
	d, s, _ := fake(t, "")
	ctx := context.Background()
	for expire, want := range map[string]bool{`"4102444800"`: true, `4102444800`: true, `"lifetime"`: true, `"expired"`: false, `1000`: false} {
		s.Reply("GET /USERDETAILS", plugintest.Reply{Body: `{"status":"OK","error":false,"return":{"expire":` + expire + `}}`})
		if st, err := d.AccountInfo(ctx, acc); err != nil || st.Premium != want || st.Username != "me" {
			t.Errorf("expire %s = %+v, %v", expire, st, err)
		}
	}
	s.Reply("GET /FILEHOSTS", plugintest.Reply{Body: `{"status":"OK","error":false,"return":{"rapidgator.net":{"Status":"1","Quota":"unlimited","alias":["rg.to"]},"1fichier.com":{"Status":"1","Quota":5},"extmatrix.com":{"Status":"0"}}}`})
	if hosts, err := d.Hosts(ctx, acc); err != nil || len(hosts) != 3 {
		t.Errorf("Hosts = %v, %v", hosts, err)
	}
}
