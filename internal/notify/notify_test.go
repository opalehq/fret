package notify

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/secret"
	"github.com/opalehq/fret/internal/store"
	"github.com/opalehq/fret/internal/store/db"
)

// receiver records what a service gets, and answers status.
type receiver struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	bodies []string
	auth   []string
}

func newReceiver(t *testing.T) *receiver {
	r := &receiver{status: 200}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.bodies = append(r.bodies, string(b))
		r.auth = append(r.auth, req.Header.Get("Authorization"))
		w.WriteHeader(r.status)
	}))
	t.Cleanup(r.Close)
	return r
}

func newService(t *testing.T, st *store.Store) *Service {
	t.Helper()
	box, err := secret.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(context.Background(), st, box, slog.New(slog.NewTextHandler(io.Discard, nil)), "test")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func input(server, topic, hook string, token *string) Input {
	in := Input{Lang: "fr"}
	in.Ntfy.Server, in.Ntfy.Topic, in.Ntfy.Token = server, topic, token
	in.Webhook.URL, in.Webhook.Token = hook, token
	return in
}

func TestWording(t *testing.T) {
	for lang, w := range texts {
		for _, s := range []string{w.shipment, w.delivered, w.failed, w.notUnpacked, w.duplicates, w.test} {
			if s == "" {
				t.Errorf("%s: missing text", lang)
			}
		}
	}
	for _, c := range []struct {
		lang           string
		r              Report
		title, message string
	}{
		{"fr", Report{Name: "Docs", Parcels: 1, Delivered: 1}, "Docs", "1 livré"},
		{"fr", Report{Parcels: 50, Delivered: 48, Failed: 2}, "Envoi de 50 colis", "48 livrés, 2 en échec"},
		{"en", Report{Parcels: 3, Delivered: 2, NotUnpacked: 1, Duplicates: 1}, "Shipment of 3 parcels", "2 delivered, 1 not unpacked, 1 already in the warehouse"},
		{"ru", Report{Parcels: 21, Failed: 21}, "Отправление из 21 посылки", "с ошибкой: 21"},
		{"pl", Report{Parcels: 5, Delivered: 5}, "Przesyłka z 5 paczkami", "doręczone: 5"},
	} {
		if title, message := wording(c.lang, c.r); title != c.title || message != c.message {
			t.Errorf("%s: %q, %q", c.lang, title, message)
		}
	}
}

func TestSendAndRetry(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	r := newReceiver(t)
	s := newService(t, st)
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	enqueue := func() {
		t.Helper()
		err := st.Tx(ctx, func(q *db.Queries) error {
			return s.Enqueue(ctx, q, Report{ID: 7, Name: "Docs", Parcels: 2, Delivered: 1, Failed: 1, Problems: []Problem{{"FR-0009", "a.zip", "offline"}}})
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	waiting := func() int {
		t.Helper()
		l, err := st.ListDueNotifications(ctx, now.Add(100*time.Hour).Unix())
		if err != nil {
			t.Fatal(err)
		}
		return len(l)
	}

	enqueue() // nothing set up: nothing waits
	if n := waiting(); n != 0 {
		t.Fatalf("%d messages without any service", n)
	}

	tok := "tk_1"
	if _, err := s.Update(ctx, input(r.URL, "docs", r.URL+"/hook", &tok)); err != nil {
		t.Fatal(err)
	}
	r.status = 503
	enqueue()
	s.sendDue(ctx)
	if len(r.bodies) != 2 || waiting() != 2 {
		t.Fatalf("%d requests, %d waiting", len(r.bodies), waiting())
	}
	s.sendDue(ctx) // too early
	if len(r.bodies) != 2 {
		t.Fatal("sent again at once")
	}

	// After a restart, the service is back: the same messages arrive, once.
	first := r.bodies[1]
	s = newService(t, st)
	now = now.Add(retryBase)
	s.now = func() time.Time { return now }
	r.status = 200
	s.sendDue(ctx)
	s.sendDue(ctx)
	if len(r.bodies) != 4 || waiting() != 0 {
		t.Fatalf("%d requests, %d waiting", len(r.bodies), waiting())
	}
	if r.auth[2] != "Bearer tk_1" || r.auth[3] != "Bearer tk_1" {
		t.Errorf("tokens = %v", r.auth)
	}
	var n ntfyBody
	if err := json.Unmarshal([]byte(r.bodies[2]), &n); err != nil || n != (ntfyBody{"docs", "Docs", "1 livré, 1 en échec"}) {
		t.Errorf("ntfy = %s", r.bodies[2])
	}
	if r.bodies[3] != first {
		t.Errorf("another webhook body when sent again: %s, then %s", first, r.bodies[3])
	}
	var h hookBody
	if err := json.Unmarshal([]byte(first), &h); err != nil || h.Event != "shipment.failed" || len(h.ID) != 32 || h.Shipment.ID != 7 || h.Shipment.Problems[0].Reason != "offline" {
		t.Errorf("webhook = %s", first)
	}

	// Given up after a day.
	r.status = 500
	enqueue()
	now = now.Add(giveUpAfter)
	s.sendDue(ctx)
	s.sendDue(ctx)
	if n := waiting(); n != 0 {
		t.Errorf("%d messages still waiting after a day", n)
	}
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	s := newService(t, st)
	tok := "tk_secret"
	if _, err := s.Update(ctx, input("https://ntfy.example/", "docs", "https://hook.example/a?key=1", &tok)); err != nil {
		t.Fatal(err)
	}
	raw, err := st.GetSetting(ctx, settingsKey)
	if err != nil || strings.Contains(raw, "tk_secret") || strings.Contains(raw, "example") {
		t.Errorf("stored in clear: %s, %v", raw, err)
	}

	// No token given: kept for the same server, dropped for another one.
	got, err := newService(t, st).Update(ctx, input("https://ntfy.example", "other", "https://elsewhere.example/a", nil))
	if err != nil || !got.Ntfy.HasToken || got.Webhook.HasToken {
		t.Errorf("tokens = %+v, %v", got, err)
	}

	bad := "a b"
	for name, in := range map[string]Input{
		"topic":    input("", "a/b", "", nil),
		"server":   input("ntfy.sh", "a", "", nil),
		"webhook":  input("", "", "file:///etc", nil),
		"token":    input("", "a", "", &bad),
		"language": {Lang: "xx"},
	} {
		if _, err := s.Update(ctx, in); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestRedirectIsAnError(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.Header().Set("Location", "http://%zz/s3cret")
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()
	s := newService(t, st)
	if _, err := s.Update(ctx, input("", "", srv.URL, nil)); err != nil {
		t.Fatal(err)
	}
	if err := s.Test(ctx, Webhook); err == nil || err.Error() != "HTTP 302" || asked != 1 {
		t.Errorf("error = %v after %d requests", err, asked)
	}
}

// The settings can be saved while a shipment is being reported, in its transaction.
func TestUpdateDuringEnqueue(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	s := newService(t, st)
	saved := make(chan error, 1)
	err = st.Tx(ctx, func(q *db.Queries) error {
		go func() {
			_, err := s.Update(ctx, input("", "docs", "", nil))
			saved <- err
		}()
		time.Sleep(100 * time.Millisecond) // Update now waits for the database
		start := time.Now()
		defer func() {
			if d := time.Since(start); d > time.Second {
				t.Errorf("blocked for %s", d)
			}
		}()
		return s.Enqueue(ctx, q, Report{Delivered: 1})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-saved; err != nil {
		t.Errorf("saving: %v", err)
	}
}

// An error must not quote the address of a webhook, which can hold a secret.
func TestErrorsHideTheAddress(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	r := newReceiver(t)
	r.Close()
	s := newService(t, st)
	if _, err := s.Update(ctx, input("", "", r.URL+"/s3cret", nil)); err != nil {
		t.Fatal(err)
	}
	if err := s.Test(ctx, Webhook); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error = %v", err)
	}
}
