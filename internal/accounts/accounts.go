// Package accounts manages carrier and forwarder accounts: API keys encrypted at rest,
// checks with the services, and selection of the accounts usable for a link.
package accounts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/secret"
	"github.com/opalehq/fret/internal/store"
	"github.com/opalehq/fret/internal/store/db"
)

// Status is the state of an account.
type Status string

const (
	StatusUnknown Status = "unknown" // not checked yet
	StatusOK      Status = "ok"      // Approved: valid premium
	StatusFree    Status = "free"    // valid key, account without subscription
	StatusExpired Status = "expired" // subscription ended
	StatusInvalid Status = "invalid" // key refused by the service
	StatusError   Status = "error"   // check impossible (service unreachable…)
)

var (
	ErrNotFound      = errors.New("account not found")
	ErrUnknownPlugin = errors.New("unknown service")
	ErrBadInput      = errors.New("invalid input")
)

// View is an account as the API shows it: never the key, only its last 4 characters.
type View struct {
	ID        int64       `json:"id"`
	Kind      plugin.Kind `json:"kind"`
	Plugin    string      `json:"plugin"`
	Label     string      `json:"label"`
	Enabled   bool        `json:"enabled"`
	Status    Status      `json:"status"`
	Premium   bool        `json:"premium"`
	Username  string      `json:"username"`
	Detail    string      `json:"detail"`
	Error     string      `json:"error"`
	ExpiresAt *time.Time  `json:"expiresAt"`
	CheckedAt *time.Time  `json:"checkedAt"`
	KeyHint   string      `json:"keyHint"` // "…a1b2"
	Login     string      `json:"login,omitempty"`
}

type credentials struct {
	Login  string `json:"login,omitempty"`
	APIKey string `json:"apiKey"`
}

// checkCredentials validates what an account of this plugin is made of.
func (s *Service) checkCredentials(pluginName, login, apiKey string) error {
	switch s.reg.Credentials(pluginName) {
	case plugin.CredNone:
		return errors.Join(ErrBadInput, errors.New("this carrier works without an account"))
	case plugin.CredLoginPassword, plugin.CredLoginKey:
		if login == "" || len(login) > 256 {
			return errors.Join(ErrBadInput, errors.New("the user name is empty or too long"))
		}
	default:
		if login != "" {
			return errors.Join(ErrBadInput, errors.New("this service takes an API key only"))
		}
	}
	if apiKey == "" || len(apiKey) > 512 {
		return errors.Join(ErrBadInput, errors.New("the API key is empty or too long"))
	}
	return nil
}

// Service manages the accounts.
type Service struct {
	st  *store.Store
	box *secret.Box
	reg *plugin.Registry
	log *slog.Logger
	now func() time.Time

	mu         sync.Mutex
	hosts      map[string]hostCache // forwarder → supported domains
	refreshing map[string]bool      // refreshes in progress
	cooldown   map[int64]time.Time  // account → not to be used before (quota reached)
}

type hostCache struct {
	domains []string
	fetched time.Time
}

const (
	hostsTTL       = 6 * time.Hour
	quotaCooldown  = time.Hour
	checkTimeout   = 20 * time.Second
	recheckEvery   = 12 * time.Hour
	maxLabelLength = 60
)

// New creates the service.
func New(st *store.Store, box *secret.Box, reg *plugin.Registry, log *slog.Logger) *Service {
	return &Service{
		st: st, box: box, reg: reg, log: log, now: time.Now,
		hosts: map[string]hostCache{}, cooldown: map[int64]time.Time{}, refreshing: map[string]bool{},
	}
}

// Registry returns the plugin registry.
func (s *Service) Registry() *plugin.Registry { return s.reg }

// List returns every account.
func (s *Service) List(ctx context.Context) ([]View, error) {
	rows, err := s.st.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(rows))
	for _, a := range rows {
		out = append(out, s.view(a))
	}
	return out, nil
}

// Create stores an account, then checks it with the service. login is only for services
// that ask for a user name (see plugin.Credentials).
func (s *Service) Create(ctx context.Context, pluginName, label, login, apiKey string) (View, error) {
	kind, ok := s.reg.Known(pluginName)
	if !ok {
		return View{}, ErrUnknownPlugin
	}
	apiKey, login = strings.TrimSpace(apiKey), strings.TrimSpace(login)
	label = strings.TrimSpace(label)
	if err := s.checkCredentials(pluginName, login, apiKey); err != nil {
		return View{}, err
	}
	if utf8.RuneCountInString(label) > maxLabelLength {
		return View{}, errors.Join(ErrBadInput, errors.New("the account name is limited to 60 characters"))
	}
	sealed, err := s.seal(credentials{Login: login, APIKey: apiKey})
	if err != nil {
		return View{}, err
	}
	a, err := s.st.CreateAccount(ctx, db.CreateAccountParams{
		Kind: string(kind), Plugin: pluginName, Label: label, Credentials: sealed, CreatedAt: s.now().Unix(),
	})
	if err != nil {
		return View{}, err
	}
	return s.Check(ctx, a.ID)
}

// Update changes an account's name, activation or credentials. New credentials trigger a check;
// a new user name comes with its key.
func (s *Service) Update(ctx context.Context, id int64, label *string, enabled *bool, login, apiKey *string) (View, error) {
	a, err := s.get(ctx, id)
	if err != nil {
		return View{}, err
	}
	if label != nil {
		l := strings.TrimSpace(*label)
		if utf8.RuneCountInString(l) > maxLabelLength {
			return View{}, errors.Join(ErrBadInput, errors.New("the account name is limited to 60 characters"))
		}
		a.Label = l
	}
	if enabled != nil {
		a.Enabled = boolInt(*enabled)
	}
	if login != nil && apiKey == nil {
		return View{}, errors.Join(ErrBadInput, errors.New("a new user name comes with its key or password"))
	}
	if apiKey != nil {
		c := credentials{APIKey: strings.TrimSpace(*apiKey)}
		if login != nil {
			c.Login = strings.TrimSpace(*login)
		} else if old, err := s.open(a); err == nil {
			c.Login = old.Login
		}
		if err := s.checkCredentials(a.Plugin, c.Login, c.APIKey); err != nil {
			return View{}, err
		}
		if a.Credentials, err = s.seal(c); err != nil {
			return View{}, err
		}
	}
	if err := s.st.UpdateAccountSettings(ctx, db.UpdateAccountSettingsParams{
		Label: a.Label, Enabled: a.Enabled, Credentials: a.Credentials, ID: id,
	}); err != nil {
		return View{}, err
	}
	s.mu.Lock()
	delete(s.cooldown, id)
	s.mu.Unlock()
	if apiKey != nil {
		return s.Check(ctx, id)
	}
	a, err = s.get(ctx, id)
	if err != nil {
		return View{}, err
	}
	return s.view(a), nil
}

// Delete deletes an account.
func (s *Service) Delete(ctx context.Context, id int64) error {
	n, err := s.st.DeleteAccount(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Check checks an account with its service and stores the result.
func (s *Service) Check(ctx context.Context, id int64) (View, error) {
	a, err := s.get(ctx, id)
	if err != nil {
		return View{}, err
	}
	acc, err := s.open(a)
	if err != nil {
		return View{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()

	var st plugin.AccountStatus
	switch plugin.Kind(a.Kind) {
	case plugin.KindDebrid:
		d := s.reg.Debrid(a.Plugin)
		if d == nil {
			return View{}, ErrUnknownPlugin
		}
		st, err = d.AccountInfo(cctx, acc)
	default:
		h := s.reg.Hoster(a.Plugin)
		if h == nil {
			return View{}, ErrUnknownPlugin
		}
		st, err = h.AccountInfo(cctx, acc)
	}

	p := db.SetAccountStatusParams{ID: id, CheckedAt: s.now().Unix()}
	switch {
	case err != nil && plugin.KindOf(err) == plugin.ErrAuth:
		p.Status, p.Error = string(StatusInvalid), err.Error()
	case err != nil:
		p.Status, p.Error = string(StatusError), err.Error()
		// The previous state stays as a hint: keep premium and expiry.
		p.Premium, p.Username, p.Detail, p.ExpiresAt = a.Premium, a.Username, a.Detail, a.ExpiresAt
	default:
		p.Premium, p.Username, p.Detail = boolInt(st.Premium), st.Username, st.Detail
		if !st.ExpiresAt.IsZero() {
			p.ExpiresAt = st.ExpiresAt.Unix()
		}
		switch {
		case st.Premium:
			p.Status = string(StatusOK)
		case !st.ExpiresAt.IsZero() && st.ExpiresAt.Before(s.now()):
			p.Status = string(StatusExpired)
		default:
			p.Status = string(StatusFree)
		}
	}
	if err := s.st.SetAccountStatus(ctx, p); err != nil {
		return View{}, err
	}
	// Approved forwarder account: load its hoster list to display it and to pick accounts.
	if p.Status == string(StatusOK) && plugin.Kind(a.Kind) == plugin.KindDebrid {
		if d := s.reg.Debrid(a.Plugin); d != nil {
			_, _ = s.refreshHosts(ctx, Usable{ID: a.ID, Account: acc, Debrid: d})
		}
	}
	if a, err = s.get(ctx, id); err != nil {
		return View{}, err
	}
	return s.view(a), nil
}

// Run re-checks active accounts regularly, until ctx is cancelled.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		rows, err := s.st.ListAccounts(ctx)
		if err == nil {
			for _, a := range rows {
				if a.Enabled == 1 && s.now().Unix()-a.CheckedAt > int64(recheckEvery.Seconds()) {
					if _, err := s.Check(ctx, a.ID); err != nil && ctx.Err() == nil {
						s.log.Warn("account check", "account", a.ID, "err", err)
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Usable is an account ready to use, with its plugin.
type Usable struct {
	ID      int64
	Account plugin.Account
	Debrid  plugin.Debrid // forwarder, or nil
	Hoster  plugin.Hoster // carrier, or nil
}

// usable returns the active, approved accounts not in quota cooldown, of a given kind.
func (s *Service) usable(ctx context.Context, kind plugin.Kind) []Usable {
	rows, err := s.st.ListAccounts(ctx)
	if err != nil {
		s.log.Error("reading accounts", "err", err)
		return nil
	}
	now := s.now()
	var out []Usable
	for _, a := range rows {
		if plugin.Kind(a.Kind) != kind || a.Enabled != 1 {
			continue
		}
		if !usableStatus(a) {
			continue
		}
		if a.ExpiresAt > 0 && a.ExpiresAt < now.Unix() {
			continue
		}
		s.mu.Lock()
		until := s.cooldown[a.ID]
		s.mu.Unlock()
		if now.Before(until) {
			continue
		}
		acc, err := s.open(a)
		if err != nil {
			s.log.Error("unreadable account key", "account", a.ID, "err", err)
			continue
		}
		u := Usable{ID: a.ID, Account: acc}
		if kind == plugin.KindDebrid {
			if u.Debrid = s.reg.Debrid(a.Plugin); u.Debrid == nil {
				continue
			}
		} else if u.Hoster = s.reg.Hoster(a.Plugin); u.Hoster == nil {
			continue
		}
		out = append(out, u)
	}
	return out
}

// Debrids returns the usable forwarder accounts.
func (s *Service) Debrids(ctx context.Context) []Usable { return s.usable(ctx, plugin.KindDebrid) }

// DebridAccount returns a forwarder account that is turned on, whatever its state, or nil: what it already
// holds stays readable when its quota is reached.
func (s *Service) DebridAccount(ctx context.Context, id int64) *Usable {
	a, err := s.get(ctx, id)
	if err != nil || a.Enabled != 1 || plugin.Kind(a.Kind) != plugin.KindDebrid {
		return nil
	}
	d := s.reg.Debrid(a.Plugin)
	acc, err := s.open(a)
	if err != nil || d == nil {
		return nil
	}
	return &Usable{ID: a.ID, Account: acc, Debrid: d}
}

// DebridsFor returns the usable forwarder accounts that support this domain.
// The domain list is refreshed when needed (request to the service).
func (s *Service) DebridsFor(ctx context.Context, host string) []Usable {
	var out []Usable
	for _, u := range s.usable(ctx, plugin.KindDebrid) {
		if s.supports(ctx, u, host, true) {
			out = append(out, u)
		}
	}
	return out
}

// Covered reports, without waiting for the network, whether a forwarder or a premium account covers this carrier.
// Used by the scheduler to lift the door limit of free accounts.
func (s *Service) Covered(ctx context.Context, h plugin.Hoster) bool {
	if s.HosterAccount(ctx, h.Name()) != nil {
		return true
	}
	for _, u := range s.usable(ctx, plugin.KindDebrid) {
		for _, d := range h.Domains()[:1] {
			if s.supports(ctx, u, d, false) {
				return true
			}
		}
	}
	return false
}

// HosterAccount returns a usable premium account for this carrier, or nil.
func (s *Service) HosterAccount(ctx context.Context, hoster string) *Usable {
	for _, u := range s.usable(ctx, plugin.KindHoster) {
		if u.Hoster.Name() == hoster {
			return &u
		}
	}
	return nil
}

// supports looks up a forwarder's domain list. If it is missing or stale, it is
// refreshed: right away if wait, otherwise in the background (optimistic answer meanwhile).
func (s *Service) supports(ctx context.Context, u Usable, host string, wait bool) bool {
	name := u.Debrid.Name()
	s.mu.Lock()
	c, ok := s.hosts[name]
	s.mu.Unlock()
	if !ok || s.now().Sub(c.fetched) > hostsTTL {
		if !wait {
			s.mu.Lock()
			if !s.refreshing[name] {
				s.refreshing[name] = true
				go func() {
					_, _ = s.refreshHosts(context.WithoutCancel(ctx), u)
					s.mu.Lock()
					delete(s.refreshing, name)
					s.mu.Unlock()
				}()
			}
			s.mu.Unlock()
			if !ok {
				return true
			}
		} else if fresh, err := s.refreshHosts(ctx, u); err == nil {
			c = fresh
		} else if !ok {
			return true // unknown list: try anyway, the forwarder will say if it refuses
		}
	}
	if len(c.domains) == 0 {
		return true // list never obtained: try, the forwarder will say if it refuses
	}
	for _, d := range c.domains {
		if plugin.MatchDomain(host, d) {
			return true
		}
	}
	return false
}

func (s *Service) refreshHosts(ctx context.Context, u Usable) (hostCache, error) {
	hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	domains, err := u.Debrid.Hosts(hctx, u.Account)
	if err != nil {
		s.log.Warn("forwarder hoster list", "debrid", u.Debrid.Name(), "err", err)
		// Try again in 5 minutes, keeping the old list.
		s.mu.Lock()
		old := s.hosts[u.Debrid.Name()]
		s.hosts[u.Debrid.Name()] = hostCache{domains: old.domains, fetched: s.now().Add(5*time.Minute - hostsTTL)}
		s.mu.Unlock()
		return hostCache{}, err
	}
	c := hostCache{domains: domains, fetched: s.now()}
	s.mu.Lock()
	s.hosts[u.Debrid.Name()] = c
	s.mu.Unlock()
	return c, nil
}

// HostsCount returns the number of known domains of a forwarder (0 if not loaded yet).
func (s *Service) HostsCount(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.hosts[name].domains)
}

// Report accounts for a failed use: key refused → invalid account; quota → one-hour cooldown.
func (s *Service) Report(ctx context.Context, id int64, err error) {
	switch plugin.KindOf(err) {
	case plugin.ErrAuth:
		a, gerr := s.get(ctx, id)
		if gerr != nil {
			return
		}
		_ = s.st.SetAccountStatus(ctx, db.SetAccountStatusParams{
			ID: id, Status: string(StatusInvalid), Error: err.Error(), CheckedAt: s.now().Unix(),
			Premium: a.Premium, Username: a.Username, Detail: a.Detail, ExpiresAt: a.ExpiresAt,
		})
		s.log.Warn("account refused by the service", "account", id, "err", err)
	case plugin.ErrQuota:
		s.mu.Lock()
		s.cooldown[id] = s.now().Add(quotaCooldown)
		s.mu.Unlock()
		s.log.Info("account cooling down: limit reached", "account", id, "err", err)
	}
}

func (s *Service) get(ctx context.Context, id int64) (db.Account, error) {
	a, err := s.st.GetAccount(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return db.Account{}, ErrNotFound
	}
	return a, err
}

func (s *Service) seal(c credentials) ([]byte, error) {
	raw, err := json.Marshal(c) //nolint:gosec // serialised to be encrypted right after, never stored in clear
	if err != nil {
		return nil, err
	}
	return s.box.Seal(raw)
}

func (s *Service) open(a db.Account) (plugin.Account, error) {
	raw, err := s.box.Open(a.Credentials)
	if err != nil {
		return plugin.Account{}, errors.New("unreadable key: the encryption key data/secret.key has changed")
	}
	var c credentials
	if err := json.Unmarshal(raw, &c); err != nil {
		return plugin.Account{}, err
	}
	return plugin.Account{ID: a.ID, Plugin: a.Plugin, Login: c.Login, APIKey: c.APIKey}, nil
}

func (s *Service) view(a db.Account) View {
	v := View{
		ID: a.ID, Kind: plugin.Kind(a.Kind), Plugin: a.Plugin, Label: a.Label, Enabled: a.Enabled == 1,
		Status: Status(a.Status), Premium: a.Premium == 1, Username: a.Username, Detail: a.Detail, Error: a.Error,
	}
	if a.ExpiresAt > 0 {
		t := time.Unix(a.ExpiresAt, 0).UTC()
		v.ExpiresAt = &t
	}
	if a.CheckedAt > 0 {
		t := time.Unix(a.CheckedAt, 0).UTC()
		v.CheckedAt = &t
	}
	if acc, err := s.open(a); err == nil {
		v.Login = acc.Login
		// A password is never hinted, even partly; a key shows its last 4 characters.
		if len(acc.APIKey) >= 8 && s.reg.Credentials(a.Plugin) != plugin.CredLoginPassword {
			v.KeyHint = "…" + acc.APIKey[len(acc.APIKey)-4:]
		}
	}
	return v
}

// usableStatus: approved, not checked yet, or failing its check while it was premium
// (the service was maybe just unreachable).
func usableStatus(a db.Account) bool {
	switch Status(a.Status) {
	case StatusOK, StatusUnknown:
		return true
	case StatusError:
		return a.Premium == 1
	}
	return false
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
