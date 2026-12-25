package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/opalehq/fret/internal/accounts"
	"github.com/opalehq/fret/internal/auth"
	"github.com/opalehq/fret/internal/carriers"
	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/clients/clientstest"
	"github.com/opalehq/fret/internal/config"
	"github.com/opalehq/fret/internal/events"
	"github.com/opalehq/fret/internal/notify"
	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/queue"
	"github.com/opalehq/fret/internal/secret"
	"github.com/opalehq/fret/internal/store"
	"github.com/opalehq/fret/internal/transfer"
)

type env struct {
	t   *testing.T
	srv *httptest.Server
	c   *http.Client
	bus *events.Bus

	fake *clientstest.Client
}

func newEnv(t *testing.T, mode config.AuthMode) *env {
	t.Helper()
	st, err := store.OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	web := fstest.MapFS{
		"200.html":              {Data: []byte("<!doctype html><title>Fret</title>")},
		"_app/immutable/app.js": {Data: []byte("console.log('fret')")},
		"favicon.svg":           {Data: []byte("<svg/>")},
	}
	box, _ := secret.New(make([]byte, 32))
	fake := clientstest.New()
	remote, err := clients.New(context.Background(), clients.Options{
		Store: st, Box: box, Bus: bus, Drivers: []clients.Driver{fake},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	q, err := queue.New(context.Background(), queue.Options{
		Clients: remote, Store: st, Bus: bus, Client: transfer.NewClient("test"), DownloadDir: t.TempDir(),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	reg := plugin.NewRegistry(nil, nil)
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	accs := accounts.New(st, box, reg, discard)
	notifier, err := notify.New(context.Background(), st, box, discard, "test")
	if err != nil {
		t.Fatal(err)
	}
	s := New(Deps{
		Notify:   notifier,
		Clients:  remote,
		Accounts: accs, Carriers: carriers.New(reg, accs, transfer.NewClient("test"), discard),
		Auth: auth.New(st), AuthMode: mode, Bus: bus, Version: "test", Queue: q,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Web: web,
	})
	srv := httptest.NewServer(s)
	t.Cleanup(func() {
		bus.Close()
		srv.Close()
		_ = st.Close()
	})
	jar, _ := cookiejar.New(nil)
	return &env{t: t, srv: srv, c: &http.Client{Jar: jar}, bus: bus, fake: fake}
}

// do sends a request and decodes the JSON answer into out (if not nil).
func (e *env) do(method, path, body string, out any, headers ...string) int {
	e.t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := e.c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			e.t.Fatalf("%s %s: unreadable answer: %v", method, path, err)
		}
	}
	return resp.StatusCode
}

func TestHealthIsPublic(t *testing.T) {
	e := newEnv(t, config.AuthPassword)
	var out map[string]string
	if code := e.do("GET", "/api/v1/health", "", &out); code != 200 || out["status"] != "ok" {
		t.Fatalf("health = %d %v", code, out)
	}
}

func TestFirstRunFlow(t *testing.T) {
	e := newEnv(t, config.AuthPassword)

	var st authStateResponse
	e.do("GET", "/api/v1/auth/state", "", &st)
	if !st.SetupRequired || st.Authenticated {
		t.Fatalf("initial state = %+v", st)
	}
	if code := e.do("GET", "/api/v1/tokens", "", nil); code != 401 {
		t.Errorf("private route without session = %d", code)
	}
	if code := e.do("POST", "/api/v1/auth/setup", `{"password":"short"}`, nil); code != 400 {
		t.Errorf("password too short = %d", code)
	}
	if code := e.do("POST", "/api/v1/auth/setup", `{"password":"correct-horse"}`, nil); code != 201 {
		t.Fatalf("setup = %d", code)
	}
	e.do("GET", "/api/v1/auth/state", "", &st)
	if st.SetupRequired || !st.Authenticated {
		t.Fatalf("state after setup = %+v", st)
	}
	if code := e.do("POST", "/api/v1/auth/setup", `{"password":"other-password"}`, nil); code != 409 {
		t.Errorf("second setup = %d", code)
	}
	if code := e.do("GET", "/api/v1/tokens", "", nil); code != 200 {
		t.Errorf("private route with session = %d", code)
	}

	// Sign out, then sign in again.
	if code := e.do("POST", "/api/v1/auth/logout", "", nil); code != 204 {
		t.Errorf("logout = %d", code)
	}
	if code := e.do("GET", "/api/v1/tokens", "", nil); code != 401 {
		t.Errorf("private route after logout = %d", code)
	}
	if code := e.do("POST", "/api/v1/auth/login", `{"password":"wrong-password"}`, nil); code != 401 {
		t.Errorf("login with a wrong password = %d", code)
	}
	if code := e.do("POST", "/api/v1/auth/login", `{"password":"correct-horse"}`, nil); code != 200 {
		t.Errorf("login = %d", code)
	}
}

func TestAPITokenAuth(t *testing.T) {
	e := newEnv(t, config.AuthPassword)
	e.do("POST", "/api/v1/auth/setup", `{"password":"correct-horse"}`, nil)

	var created struct {
		Token  auth.APIToken `json:"token"`
		Secret string        `json:"secret"`
	}
	if code := e.do("POST", "/api/v1/tokens", `{"name":"CLI"}`, &created); code != 201 {
		t.Fatalf("token creation = %d", code)
	}

	// A client without cookie (the CLI) authenticates with the token.
	cli := &env{t: t, srv: e.srv, c: &http.Client{}}
	if code := cli.do("GET", "/api/v1/tokens", "", nil, "Authorization", "Bearer "+created.Secret); code != 200 {
		t.Errorf("valid token = %d", code)
	}
	if code := cli.do("GET", "/api/v1/tokens", "", nil, "Authorization", "Bearer fret_wrong"); code != 401 {
		t.Errorf("invalid token = %d", code)
	}
	if code := e.do("DELETE", "/api/v1/tokens/"+itoa(created.Token.ID), "", nil); code != 204 {
		t.Errorf("revocation = %d", code)
	}
	if code := cli.do("GET", "/api/v1/tokens", "", nil, "Authorization", "Bearer "+created.Secret); code != 401 {
		t.Errorf("revoked token = %d", code)
	}
}

func TestCrossSiteRequestRejected(t *testing.T) {
	e := newEnv(t, config.AuthPassword)
	e.do("POST", "/api/v1/auth/setup", `{"password":"correct-horse"}`, nil)
	code := e.do("POST", "/api/v1/tokens", `{"name":"pirate"}`, nil, "Sec-Fetch-Site", "cross-site")
	if code != http.StatusForbidden {
		t.Errorf("request from another site = %d, want 403", code)
	}
}

func TestLoginRateLimited(t *testing.T) {
	e := newEnv(t, config.AuthPassword)
	e.do("POST", "/api/v1/auth/setup", `{"password":"correct-horse"}`, nil)
	last := 0
	for range 6 {
		last = e.do("POST", "/api/v1/auth/login", `{"password":"wrong-password"}`, nil)
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("6th attempt = %d, want 429", last)
	}
}

func TestAuthNone(t *testing.T) {
	e := newEnv(t, config.AuthNone)
	var st authStateResponse
	e.do("GET", "/api/v1/auth/state", "", &st)
	if st.Mode != config.AuthNone || !st.Authenticated || st.SetupRequired {
		t.Errorf("state without auth = %+v", st)
	}
	if code := e.do("GET", "/api/v1/tokens", "", nil); code != 200 {
		t.Errorf("private route without auth = %d", code)
	}
}

func TestErrorsAreJSON(t *testing.T) {
	e := newEnv(t, config.AuthPassword)
	var out struct {
		Error apiError `json:"error"`
	}
	if code := e.do("GET", "/api/v1/unknown", "", &out); code != 404 || out.Error.Code != "not_found" {
		t.Errorf("unknown route = %d %+v", code, out)
	}
	if code := e.do("POST", "/api/v1/auth/setup", `{"password":"x","admin":true}`, &out); code != 400 || out.Error.Code != "bad_json" {
		t.Errorf("unknown field = %d %+v", code, out)
	}
}

func TestSPAFallbackAndCache(t *testing.T) {
	e := newEnv(t, config.AuthPassword)
	get := func(path string) *http.Response {
		resp, err := e.c.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if r := get("/settings"); r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
		t.Errorf("route client = %d %s", r.StatusCode, r.Header.Get("Content-Type"))
	}
	if r := get("/_app/immutable/app.js"); !strings.Contains(r.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("immutable files cache = %q", r.Header.Get("Cache-Control"))
	}
	if r := get("/"); r.Header.Get("Cache-Control") != "no-cache" || r.Header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("page headers = %v", r.Header)
	}
}

func TestEventsStream(t *testing.T) {
	e := newEnv(t, config.AuthNone)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/v1/events", nil)
	resp, err := e.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %s", ct)
	}

	r := bufio.NewReader(resp.Body)
	readEvent := func() (name, data string) {
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			line = strings.TrimRight(line, "\n")
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
			case line == "" && name != "":
				return name, data
			}
		}
	}
	if name, _ := readEvent(); name != "hello" {
		t.Fatalf("first event = %s", name)
	}
	e.bus.Publish("queue.state", map[string]bool{"open": true})
	name, data := readEvent()
	if name != "queue.state" || !strings.Contains(data, `"open":true`) {
		t.Errorf("event received = %s %s", name, data)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestPackagesAPI(t *testing.T) {
	e := newEnv(t, config.AuthNone)

	// The queue is not running (no Run): files stay queued, which is enough to test the API.
	var pkg queue.PackageView
	code := e.do("POST", "/api/v1/packages", `{"links":["https://example.com/a.zip\nhttps://example.com/b.zip"],"dir":"games","priority":"express"}`, &pkg)
	if code != 201 || len(pkg.Files) != 2 || pkg.Dir != "games" || pkg.Priority != "express" {
		t.Fatalf("creation = %d %+v", code, pkg)
	}
	if code := e.do("POST", "/api/v1/packages", `{"links":["nothing"]}`, nil); code != 400 {
		t.Errorf("package without link = %d", code)
	}

	var snap queue.Snapshot
	e.do("GET", "/api/v1/queue", "", &snap)
	if len(snap.Packages) != 1 || !snap.State.Settings.Open {
		t.Errorf("queue = %+v", snap)
	}

	id := pkg.Files[0].ID
	var detail queue.FileDetail
	if code := e.do("GET", "/api/v1/files/"+pkg.Files[0].Number, "", &detail); code != 200 || detail.File.ID != id {
		t.Errorf("detail by FR- number = %d %+v", code, detail.File)
	}
	var fv queue.FileView
	if code := e.do("POST", "/api/v1/files/"+itoa(id)+"/pause", "", &fv); code != 200 || fv.Status != "paused" {
		t.Errorf("pause = %d %s", code, fv.Status)
	}
	if code := e.do("POST", "/api/v1/files/"+itoa(id)+"/resume", "", &fv); code != 200 || fv.Status != "queued" {
		t.Errorf("reprise = %d %s", code, fv.Status)
	}
	if code := e.do("GET", "/api/v1/files/999", "", nil); code != 404 {
		t.Errorf("unknown file = %d", code)
	}

	var settings queue.Settings
	if code := e.do("PUT", "/api/v1/settings/queue", `{"slots":5,"speedLimit":1048576}`, &settings); code != 200 || settings.Slots != 5 || settings.Segments != 4 {
		t.Errorf("settings = %d %+v", code, settings)
	}
	if code := e.do("PUT", "/api/v1/settings/queue", `{"slots":0}`, nil); code != 400 {
		t.Errorf("invalid setting = %d", code)
	}

	if code := e.do("DELETE", "/api/v1/packages/"+itoa(pkg.ID), "", nil); code != 204 {
		t.Errorf("deletion = %d", code)
	}
	e.do("GET", "/api/v1/queue", "", &snap)
	if len(snap.Packages) != 0 {
		t.Errorf("package still present: %+v", snap.Packages)
	}
}

func TestCarriersAPI(t *testing.T) {
	e := newEnv(t, config.AuthNone)
	var list struct {
		Debrids []any `json:"debrids"`
		Hosters []any `json:"hosters"`
	}
	if code := e.do("GET", "/api/v1/carriers", "", &list); code != 200 || list.Debrids == nil || list.Hosters == nil {
		t.Errorf("carriers = %d %+v", code, list)
	}
	if code := e.do("POST", "/api/v1/accounts", `{"plugin":"unknown","apiKey":"x"}`, nil); code != 400 {
		t.Errorf("unknown service = %d", code)
	}
	if code := e.do("POST", "/api/v1/accounts/99/check", "", nil); code != 404 {
		t.Errorf("unknown account = %d", code)
	}

	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "absent.zip") {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "a.iso", time.Time{}, strings.NewReader("file content here!"))
	}))
	defer files.Close()
	var out struct {
		Results []carriers.CheckResult `json:"results"`
	}
	body := `{"links":["` + files.URL + `/a.iso ` + files.URL + `/absent.zip"]}`
	if code := e.do("POST", "/api/v1/links/check", body, &out); code != 200 || len(out.Results) != 2 {
		t.Fatalf("check = %d %+v", code, out)
	}
	if out.Results[0].Online != plugin.Online || out.Results[0].Size != 18 || out.Results[1].Online != plugin.Offline {
		t.Errorf("availability = %+v", out.Results)
	}
}

func TestWarehouseAPI(t *testing.T) {
	e := newEnv(t, config.AuthNone)

	var page queue.WarehousePage
	if code := e.do("GET", "/api/v1/warehouse?q=FR-0001&period=30d&limit=10", "", &page); code != 200 || page.Total != 0 || page.Packages == nil {
		t.Errorf("empty warehouse = %d %+v", code, page)
	}
	if code := e.do("GET", "/api/v1/warehouse?period=1y", "", nil); code != 400 {
		t.Errorf("unknown period = %d", code)
	}
	if code := e.do("GET", "/api/v1/warehouse?limit=-1", "", nil); code != 400 {
		t.Errorf("negative limit = %d", code)
	}
	var stock queue.Stock
	if code := e.do("GET", "/api/v1/warehouse/stock", "", &stock); code != 200 || stock.Stored.Parcels != 0 || stock.Dirs == nil {
		t.Errorf("stock = %d %+v", code, stock)
	}
	// The aisles: an empty list, then an edited one, and a refused one.
	var aisles queue.AisleSettings
	if code := e.do("GET", "/api/v1/settings/aisles", "", &aisles); code != 200 || aisles.Aisles == nil || len(aisles.Aisles) != 0 {
		t.Errorf("aisles = %d %+v", code, aisles)
	}
	if code := e.do("PUT", "/api/v1/settings/aisles", `{"aisles":[{"name":"Films","dir":"films","extensions":[".MKV"]}]}`, &aisles); code != 200 || aisles.Aisles[0].Extensions[0] != "mkv" || aisles.Aisles[0].Words == nil {
		t.Errorf("edited aisles = %d %+v", code, aisles)
	}
	if code := e.do("PUT", "/api/v1/settings/aisles", `{"aisles":[{"name":"Films","dir":"../films"}]}`, nil); code != 400 {
		t.Errorf("aisle outside the warehouse = %d", code)
	}
	if code := e.do("PUT", "/api/v1/settings/aisles", `{}`, nil); code != 400 {
		t.Errorf("missing list of aisles = %d", code)
	}
	if code := e.do("GET", "/api/v1/settings/aisles", "", &aisles); code != 200 || len(aisles.Aisles) != 1 {
		t.Errorf("aisles after a refused edit = %d %+v", code, aisles)
	}
	if code := e.do("PUT", "/api/v1/settings/aisles", `{"aisles":[]}`, nil); code != 200 {
		t.Errorf("no aisle = %d", code)
	}

	// The notifications: off at first, the token never comes back, a test tells the answer.
	var notif notify.Settings
	if code := e.do("GET", "/api/v1/settings/notifications", "", &notif); code != 200 || notif.Ntfy.Topic != "" || notif.Webhook.URL != "" {
		t.Errorf("notifications = %d %+v", code, notif)
	}
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	defer hook.Close()
	var raw map[string]any
	if code := e.do("PUT", "/api/v1/settings/notifications", `{"lang":"fr","webhook":{"url":"`+hook.URL+`","token":"s3cret"}}`, &raw); code != 200 || strings.Contains(fmt.Sprint(raw), "s3cret") {
		t.Errorf("edited notifications = %d %v", code, raw)
	}
	var tested struct {
		Received bool
		Error    string
	}
	if code := e.do("POST", "/api/v1/settings/notifications/test", `{"target":"webhook"}`, &tested); code != 200 || tested.Received || tested.Error != "HTTP 418" {
		t.Errorf("test = %d %+v", code, tested)
	}
	if code := e.do("POST", "/api/v1/settings/notifications/test", `{"target":"ntfy"}`, nil); code != 400 {
		t.Errorf("test of a service not set up = %d", code)
	}
	if code := e.do("PUT", "/api/v1/settings/notifications", `{"webhook":{"url":"ftp://x"}}`, nil); code != 400 {
		t.Errorf("bad address = %d", code)
	}

	var stats queue.Statistics
	if code := e.do("GET", "/api/v1/warehouse/statistics", "", &stats); code != 200 || stats.Period != "30d" || len(stats.Buckets) != 30 || stats.Carriers == nil {
		t.Errorf("statistics = %d %+v", code, stats)
	}
	if code := e.do("GET", "/api/v1/warehouse/statistics?period=2w", "", nil); code != 400 {
		t.Errorf("statistics of an unknown period = %d", code)
	}

	// A shipment still at the dock cannot be stored; an unknown one is not found.
	var pkg queue.PackageView
	e.do("POST", "/api/v1/packages", `{"links":["https://example.com/a.zip"]}`, &pkg)
	var apiErr struct {
		Error struct{ Code string } `json:"error"`
	}
	if code := e.do("POST", "/api/v1/packages/"+itoa(pkg.ID)+"/store", "", &apiErr); code != 409 || apiErr.Error.Code != "not_storable" {
		t.Errorf("store a waiting shipment = %d %+v", code, apiErr)
	}
	if code := e.do("POST", "/api/v1/packages/9999/store", "", nil); code != 404 {
		t.Errorf("store an unknown shipment = %d", code)
	}
	var stored struct{ Stored int }
	if code := e.do("POST", "/api/v1/warehouse/store", "", &stored); code != 200 || stored.Stored != 0 {
		t.Errorf("store delivered = %d %+v", code, stored)
	}
	if code := e.do("DELETE", "/api/v1/packages/"+itoa(pkg.ID)+"?files=true", "", nil); code != 204 {
		t.Errorf("delete with files = %d", code)
	}
}
