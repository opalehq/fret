package carriers

import (
	"context"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/opalehq/fret/internal/accounts"
	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/secret"
	"github.com/opalehq/fret/internal/store"
	"github.com/opalehq/fret/internal/transfer"
)

// fakeDebrid answers according to the account key.
type fakeDebrid struct {
	name  string
	hosts []string
	calls []string
}

func (d *fakeDebrid) Name() string  { return d.name }
func (d *fakeDebrid) Title() string { return strings.ToUpper(d.name) }
func (d *fakeDebrid) Hosts(context.Context, plugin.Account) ([]string, error) {
	return d.hosts, nil
}
func (d *fakeDebrid) Unrestrict(_ context.Context, link, _ string, acc plugin.Account) (plugin.Delivery, error) {
	d.calls = append(d.calls, acc.APIKey)
	switch acc.APIKey {
	case "refused":
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrAuth, "key refused")
	case "quota":
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrQuota, "quota reached")
	case "dead":
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrOffline, "dead link")
	case "preparing":
		return plugin.Delivery{}, plugin.WaitFor(time.Minute, "being fetched")
	}
	return plugin.Delivery{URL: "https://cdn.example/" + d.name, Size: -1, Via: d.Title()}, nil
}
func (d *fakeDebrid) AccountInfo(_ context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	if acc.APIKey == "invalid" {
		return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrAuth, "unknown key")
	}
	return plugin.AccountStatus{Premium: true, ExpiresAt: time.Now().Add(24 * time.Hour)}, nil
}

// fakeHoster: premium with an account, free link otherwise.
type fakeHoster struct{ premiumCalls, freeCalls int }

func (h *fakeHoster) Name() string      { return "hoster" }
func (h *fakeHoster) Title() string     { return "Hoster" }
func (h *fakeHoster) Domains() []string { return []string{"hoster.example"} }
func (h *fakeHoster) Match(u *url.URL) bool {
	return plugin.MatchDomain(u.Hostname(), "hoster.example")
}
func (h *fakeHoster) FreeSlots() int { return 1 }
func (h *fakeHoster) Check(context.Context, string) (plugin.FileInfo, error) {
	return plugin.FileInfo{Name: "f.bin", Size: 10, Online: plugin.Online}, nil
}
func (h *fakeHoster) Resolve(_ context.Context, _ string, _ string, acc *plugin.Account) (plugin.Delivery, error) {
	if acc != nil {
		h.premiumCalls++
		if acc.APIKey == "refused" {
			return plugin.Delivery{}, plugin.Errorf(plugin.ErrAuth, "key refused")
		}
		return plugin.Delivery{URL: "https://premium.example/f", Size: -1}, nil
	}
	h.freeCalls++
	return plugin.Delivery{URL: "https://free.example/f", Size: -1, MaxSegments: 1}, nil
}
func (h *fakeHoster) AccountInfo(_ context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{Premium: true}, nil
}

type env struct {
	acc *accounts.Service
	res *Resolver
	d1  *fakeDebrid
	d2  *fakeDebrid
	h   *fakeHoster
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	box, _ := secret.New(make([]byte, 32))
	e := &env{
		d1: &fakeDebrid{name: "first", hosts: []string{"hoster.example", "other.example"}},
		d2: &fakeDebrid{name: "second", hosts: []string{"hoster.example"}},
		h:  &fakeHoster{},
	}
	reg := plugin.NewRegistry([]plugin.Hoster{e.h}, []plugin.Debrid{e.d1, e.d2})
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e.acc = accounts.New(st, box, reg, log)
	e.res = New(reg, e.acc, transfer.NewClient("test"), log)
	return e
}

func (e *env) add(t *testing.T, plug, key string) accounts.View {
	t.Helper()
	v, err := e.acc.Create(context.Background(), plug, "", "", key)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDebridFirstThenFallback(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	// Without an account: the carrier's free mode, limited to one door.
	r, err := e.res.Resolve(ctx, "https://hoster.example/f", "")
	if err != nil || r.URL != "https://free.example/f" || r.MaxSegments != 1 {
		t.Fatalf("free = %+v, %v", r, err)
	}
	if e.res.SlotLimit(ctx, "hoster") != 1 {
		t.Error("one-door limit expected without an account")
	}

	// First forwarder refused, second approved: the second one unlocks.
	bad := e.add(t, "first", "refused")
	e.add(t, "second", "good")
	r, err = e.res.Resolve(ctx, "https://hoster.example/f", "")
	if err != nil || r.Via != "SECOND" {
		t.Fatalf("fallback to the second forwarder = %+v, %v", r, err)
	}
	views, _ := e.acc.List(ctx)
	for _, v := range views {
		if v.ID == bad.ID && v.Status != accounts.StatusInvalid {
			t.Errorf("the refused account should be marked invalid: %s", v.Status)
		}
	}
	if e.res.SlotLimit(ctx, "hoster") != 0 {
		t.Error("a forwarder covers the hoster: no door limit")
	}
	if e.res.HosterOf("https://www.hoster.example/x") != "hoster" || e.res.HosterOf("https://unknown.example/x") != "unknown.example" {
		t.Error("HosterOf incorrect")
	}
}

func TestQuotaCooldownAndOffline(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.add(t, "first", "quota")
	e.add(t, "second", "good")

	if r, err := e.res.Resolve(ctx, "https://hoster.example/f", ""); err != nil || r.Via != "SECOND" {
		t.Fatalf("quota: %+v, %v", r, err)
	}
	// The out-of-quota account is set aside: not called for the next file.
	before := len(e.d1.calls)
	_, _ = e.res.Resolve(ctx, "https://hoster.example/g", "")
	if len(e.d1.calls) != before {
		t.Error("the out-of-quota account was reused")
	}

	e2 := newEnv(t)
	e2.add(t, "first", "dead")
	if _, err := e2.res.Resolve(ctx, "https://hoster.example/f", ""); plugin.KindOf(err) != plugin.ErrOffline {
		t.Errorf("dead link seen by the forwarder: %v", err)
	}
	if e2.h.freeCalls != 0 {
		t.Error("a dead link must not be retried in free mode")
	}
}

func TestHosterPremiumFallsBackToFree(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.add(t, "hoster", "refused")
	r, err := e.res.Resolve(ctx, "https://hoster.example/f", "")
	if err != nil || r.URL != "https://free.example/f" || e.h.premiumCalls != 1 {
		t.Fatalf("free fallback = %+v, %v (premium %d)", r, err, e.h.premiumCalls)
	}
}

func TestUnknownHostIsDirect(t *testing.T) {
	e := newEnv(t)
	r, err := e.res.Resolve(context.Background(), "https://unknown.example/f.iso", "")
	if err != nil || !r.Direct || r.URL != "https://unknown.example/f.iso" {
		t.Errorf("direct link = %+v, %v", r, err)
	}
}

func TestAccountsService(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.acc.Create(ctx, "unknown", "", "", "key"); err == nil {
		t.Error("unknown service accepted")
	}
	v := e.add(t, "first", "invalid-long-key")
	if v.Status != accounts.StatusOK || v.KeyHint != "…-key" {
		t.Errorf("approved account = %+v", v)
	}
	bad := e.add(t, "second", "invalid")
	if bad.Status != accounts.StatusInvalid || bad.Error == "" {
		t.Errorf("refused key = %+v", bad)
	}
	off := false
	v, err := e.acc.Update(ctx, v.ID, nil, &off, nil, nil)
	if err != nil || v.Enabled {
		t.Fatalf("disabling = %+v, %v", v, err)
	}
	if got := e.acc.DebridsFor(ctx, "hoster.example"); len(got) != 0 {
		t.Errorf("disabled or invalid accounts offered: %d", len(got))
	}
	if err := e.acc.Delete(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.acc.Delete(ctx, v.ID); err == nil {
		t.Error("double deletion accepted")
	}
}

// A forwarder fetching the file is waited for, unless another one delivers it now.
func TestForwarderPreparingTheFile(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.add(t, "first", "preparing")
	if _, err := e.res.Resolve(ctx, "https://hoster.example/f", ""); plugin.KindOf(err) != plugin.ErrWait {
		t.Errorf("alone: %v, want a wait", err)
	}
	if e.h.freeCalls != 0 {
		t.Error("fell back to the free mode instead of waiting")
	}
	e.add(t, "second", "good")
	if r, err := e.res.Resolve(ctx, "https://hoster.example/f", ""); err != nil || r.Via != "SECOND" {
		t.Errorf("with another forwarder = %+v, %v", r, err)
	}
}

// The premium account of the carrier delivers now: no need to wait for the forwarder.
func TestForwarderPreparingWithPremiumAccount(t *testing.T) {
	e := newEnv(t)
	e.add(t, "first", "preparing")
	e.add(t, "hoster", "good")
	if _, err := e.res.Resolve(context.Background(), "https://hoster.example/f", ""); err != nil || e.h.premiumCalls != 1 || e.h.freeCalls != 0 {
		t.Errorf("premium %d, free %d, %v", e.h.premiumCalls, e.h.freeCalls, err)
	}
}
