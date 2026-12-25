package megadebrid

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"testing"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/plugintest"
)

var acc = plugin.Account{Login: "me", APIKey: "pw"}

// fake gives a new token at each sign-in, which cancels the previous one, as the service does.
func fake(t *testing.T, getLink string) (*Debrid, *plugintest.Server, *int) {
	t.Helper()
	s := plugintest.New(t)
	d := New(plugin.NewWeb("test"))
	d.Base = s.URL + "/api.php"
	logins := 0
	var mu sync.Mutex
	s.Handle("GET /api.php", func(w http.ResponseWriter, r *http.Request) {
		switch q := r.URL.Query(); {
		case q.Get("action") == "getHostersList":
			_, _ = w.Write([]byte(`{"response_code":"ok","hosters":[{"name":"1fichier","status":"up","domains":["1fichier.com","tenvoi.com"]},{"name":"x","status":"down","domains":["x.example"]},{"name":"y","status":"up","domains":null}]}`))
		case q.Get("password") != "pw":
			_, _ = w.Write([]byte(`{"response_code":"UNKNOWN_USER","response_text":"Unknown user"}`))
		default:
			mu.Lock()
			defer mu.Unlock()
			logins++
			_, _ = w.Write([]byte(`{"response_code":"ok","response_text":"User logged","token":"t` + strconv.Itoa(logins) + `","vip_end":"4102444800","email":"me@example.com"}`))
		}
	})
	s.Handle("POST /api.php", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Query().Get("token") != "t"+strconv.Itoa(logins) {
			_, _ = w.Write([]byte(`{"response_code":"TOKEN_ERROR","response_text":"Token error, please log-in"}`))
			return
		}
		_, _ = w.Write([]byte(getLink))
	})
	return d, s, &logins
}

func TestUnrestrict(t *testing.T) {
	d, s, logins := fake(t, `{"response_code":"ok","debridLink":"https:\/\/www1.mega-debrid.example\/download\/file\/x"}`)
	ctx := context.Background()
	for range 2 {
		got, err := d.Unrestrict(ctx, "https://1fichier.com/?abc", "", acc)
		if err != nil || got.URL != "https://www1.mega-debrid.example/download/file/x" || got.Via != "Mega-Debrid" || got.Size != -1 {
			t.Fatalf("Unrestrict = %+v, %v", got, err)
		}
	}
	if *logins != 1 || s.Last("/api.php").PostForm.Get("link") != "https://1fichier.com/?abc" {
		t.Errorf("signed in %d times, want once", *logins)
	}
	*logins = 5 // the token was cancelled by a sign-in elsewhere
	if _, err := d.Unrestrict(ctx, "https://1fichier.com/?abc", "", acc); err != nil || *logins != 6 {
		t.Errorf("cancelled token: %v (%d)", err, *logins)
	}
	if _, err := d.Unrestrict(ctx, "https://1fichier.com/?abc", "secret", acc); plugin.KindOf(err) != plugin.ErrUnsupported {
		t.Errorf("password: %v", err)
	}
}

// Parcels leaving together share one sign-in: two would cancel each other.
func TestUnrestrictTogether(t *testing.T) {
	d, _, logins := fake(t, `{"response_code":"ok","debridLink":"https://www1.example/x"}`)
	together := func() {
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if _, err := d.Unrestrict(context.Background(), "https://1fichier.com/?abc", "", acc); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
	}
	together()
	if *logins != 1 {
		t.Errorf("signed in %d times, want once", *logins)
	}
	*logins = 5 // cancelled elsewhere
	together()
	if *logins != 6 {
		t.Errorf("signed in %d times, want once more", *logins-5)
	}
}

// A token refused right after signing in is not a refused account.
func TestTokenNeverAccepted(t *testing.T) {
	d, s, _ := fake(t, "")
	s.Reply("POST /api.php", plugintest.Reply{Body: `{"response_code":"TOKEN_ERROR"}`})
	if _, err := d.Unrestrict(context.Background(), "https://h.example/a", "", acc); err == nil || plugin.KindOf(err) != plugin.ErrTemporary {
		t.Errorf("token refused: %v", err)
	}
}

func TestErrors(t *testing.T) {
	ctx := context.Background()
	for _, body := range []string{
		`{"response_code":"ok","debridLink":"cantDebridLink"}`,
		`{"response_code":"UNALLOWED_IP","response_text":"x"}`,
		`{"response_code":"SOMETHING","response_text":"Erreur : Lien incorrect"}`,
		`oops`,
	} {
		d, _, _ := fake(t, body)
		if _, err := d.Unrestrict(ctx, "https://h.example/a", "", acc); err == nil || plugin.KindOf(err) != plugin.ErrTemporary {
			t.Errorf("%s: %v", body, err)
		}
	}
	d, s, _ := fake(t, "")
	bad := plugin.Account{Login: "me", APIKey: "no"}
	if _, err := d.Unrestrict(ctx, "https://h.example/a", "", bad); plugin.KindOf(err) != plugin.ErrAuth {
		t.Errorf("refused login: %v", err)
	}
	s.Reply("GET /api.php", plugintest.Reply{Status: http.StatusMethodNotAllowed})
	if _, err := d.AccountInfo(ctx, acc); plugin.KindOf(err) != plugin.ErrTemporary || plugin.WaitOf(err) == 0 {
		t.Errorf("banned address: %v", err)
	}
}

func TestAccountAndHosts(t *testing.T) {
	d, s, _ := fake(t, "")
	ctx := context.Background()
	st, err := d.AccountInfo(ctx, acc)
	if err != nil || !st.Premium || st.ExpiresAt.Year() != 2100 {
		t.Errorf("premium = %+v, %v", st, err)
	}
	if hosts, err := d.Hosts(ctx, acc); err != nil || len(hosts) != 2 {
		t.Errorf("Hosts = %v, %v", hosts, err)
	}
	s.Reply("GET /api.php", plugintest.Reply{Body: `{"response_code":"ok","token":"t","vip_end":0}`})
	if st, err := d.AccountInfo(ctx, acc); err != nil || st.Premium {
		t.Errorf("free = %+v, %v", st, err)
	}
}
