package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/store"
	"github.com/opalehq/fret/internal/store/db"
)

func TestSOK(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	var names []string
	status, detail := 202, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Name string }
		_ = json.NewDecoder(r.Body).Decode(&b)
		if r.URL.Path != "/api/sort-now" || r.Header.Get("Authorization") != "Bearer key" || b.Name == "" {
			t.Errorf("request %s %+v", r.URL.Path, b)
		}
		names = append(names, b.Name)
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"detail": detail})
	}))
	defer srv.Close()

	s := newService(t, st)
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	in := Input{}
	key := "key"
	in.SOK.URL, in.SOK.Key = srv.URL+"/", &key
	if got, err := s.Update(ctx, in); err != nil || got.SOK != (SOKSettings{URL: srv.URL, HasKey: true}) {
		t.Fatalf("settings %+v, %v", got, err)
	}
	send := func(items ...string) (waiting int) {
		t.Helper()
		names = nil
		if err := st.Tx(ctx, func(q *db.Queries) error { return s.Enqueue(ctx, q, Report{Delivered: 1, Items: items}) }); err != nil {
			t.Fatal(err)
		}
		s.sendDue(ctx)
		l, err := st.ListDueNotifications(ctx, now.Add(100*time.Hour).Unix())
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range l {
			_ = st.DeleteNotification(ctx, n.ID)
		}
		return len(l)
	}

	if n := send(); n != 0 || len(names) != 0 {
		t.Errorf("nothing delivered: %v sent, %d waiting", names, n)
	}
	for _, c := range []struct {
		status  int
		detail  string
		waiting int
		sent    []string
		test    string
	}{
		{202, "", 0, []string{"a.mkv", "Season 1"}, ""},
		{404, "not_found", 0, []string{"a.mkv", "Season 1"}, ""},
		{404, "Not Found", 1, []string{"a.mkv"}, "HTTP 404"}, // another server, or an old S.O.K
		{401, "wrong_key", 1, []string{"a.mkv"}, "wrong_key"},
		{409, "auto_sort_off", 0, []string{"a.mkv"}, "auto_sort_off"},
		{503, "", 1, []string{"a.mkv"}, "HTTP 503"},
	} {
		status, detail = c.status, c.detail
		if n := send("a.mkv", "Season 1"); n != c.waiting || !slices.Equal(names, c.sent) {
			t.Errorf("%d %s: %v sent, %d waiting", c.status, c.detail, names, n)
		}
		got := ""
		if err := s.Test(ctx, SOK); err != nil {
			got = err.Error()
		}
		if got != c.test {
			t.Errorf("test, %d %s: %q, want %q", c.status, c.detail, got, c.test)
		}
	}
}
