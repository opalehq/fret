// Package highway is the High-Way.me forwarder.
//
// Signing in opens a cookie session, kept in memory and opened again when it is forgotten.
// Every answer carries a numeric code, 0 when all is well.
package highway

import (
	"context"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the address of the service.
const DefaultBaseURL = "https://high-way.me"

// Debrid is the High-Way.me forwarder.
type Debrid struct {
	Base string
	Web  *plugin.Web

	mu       sync.Mutex
	sessions map[string]*http.Client // user name and password → client holding the cookies
}

// New creates the forwarder.
func New(web *plugin.Web) *Debrid {
	return &Debrid{Base: DefaultBaseURL, Web: web, sessions: map[string]*http.Client{}}
}

func (d *Debrid) Name() string                    { return "highway" }
func (d *Debrid) Title() string                   { return "High-Way.me" }
func (d *Debrid) Credentials() plugin.Credentials { return plugin.CredLoginPassword }

// errSession says nothing about the account: signing in tells whether it is accepted.
var errSession = plugin.Errorf(plugin.ErrTemporary, "High-Way.me: session expired")

// result is what every answer starts with.
type result struct {
	Code  int    `json:"code"`
	Error string `json:"error"`
	Retry int    `json:"retry_in_seconds"`
}

func (r result) err() error {
	e := &plugin.Error{Kind: plugin.ErrTemporary, Msg: "High-Way.me: " + r.Error, Wait: time.Duration(r.Retry) * time.Second}
	switch r.Code {
	case 0:
		return nil
	case 1:
		e.Kind = plugin.ErrAuth
	case 2:
		return errSession
	case 9:
		e.Kind = plugin.ErrOffline
	case 10:
		e.Kind = plugin.ErrUnsupported
	case 13:
		e.Kind = plugin.ErrPassword
	}
	return e
}

func (d *Debrid) call(ctx context.Context, c *http.Client, r plugin.Request, out any) error {
	r.Client = c
	resp, err := d.Web.Do(ctx, r)
	if err != nil {
		return err
	}
	if resp.Status >= 400 {
		return plugin.HTTPStatusError(resp.Status, "High-Way.me")
	}
	var res result
	if err := resp.DecodeJSON(&res); err != nil {
		return err
	}
	if err := res.err(); err != nil || out == nil {
		return err
	}
	return resp.DecodeJSON(out)
}

// session returns a signed-in client, the known one unless fresh.
func (d *Debrid) session(ctx context.Context, acc plugin.Account, fresh bool) (*http.Client, error) {
	k := acc.Login + "\n" + acc.APIKey
	d.mu.Lock()
	c := d.sessions[k]
	d.mu.Unlock()
	if c != nil && !fresh {
		return c, nil
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	copied := *d.Web.Client
	copied.Jar = jar
	if err := d.call(ctx, &copied, plugin.Request{
		Method: http.MethodPost, URL: d.Base + "/apiV2.php?login", Form: url.Values{"user": {acc.Login}, "pass": {acc.APIKey}},
	}, nil); err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.sessions[k] = &copied
	d.mu.Unlock()
	return &copied, nil
}

// signedIn makes a call signed in, signing in again once if the session was forgotten.
func (d *Debrid) signedIn(ctx context.Context, acc plugin.Account, path string, out any) (*http.Client, error) {
	c, err := d.session(ctx, acc, false)
	if err != nil {
		return nil, err
	}
	if err = d.call(ctx, c, plugin.Request{URL: d.Base + path}, out); !errors.Is(err, errSession) {
		return c, err
	}
	if c, err = d.session(ctx, acc, true); err != nil {
		return nil, err
	}
	return c, d.call(ctx, c, plugin.Request{URL: d.Base + path}, out)
}

// Hosts returns the hosters that are up.
func (d *Debrid) Hosts(ctx context.Context, acc plugin.Account) ([]string, error) {
	var r struct {
		Hoster []struct {
			Name   string `json:"name"`
			Active int    `json:"active"`
		} `json:"hoster"`
	}
	if _, err := d.signedIn(ctx, acc, "/apiV2.php?hoster&user", &r); err != nil {
		return nil, err
	}
	var out []string
	for _, h := range r.Hoster {
		if h.Active == 1 && strings.Contains(h.Name, ".") { // "usenet", "TV Recorder"… are not sites
			out = append(out, h.Name)
		}
	}
	return out, nil
}

// Unrestrict unlocks a link.
func (d *Debrid) Unrestrict(ctx context.Context, link, password string, acc plugin.Account) (plugin.Delivery, error) {
	q := url.Values{"link": {link}}
	if password != "" {
		q.Set("pass", password)
	}
	var r struct {
		Download string `json:"download"`
		Cache    string `json:"cache"` // address telling how far High-Way.me is with the file
	}
	c, err := d.signedIn(ctx, acc, "/load.php?json=1&"+q.Encode(), &r)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if cache, err := url.Parse(r.Cache); err == nil && cache.Host != "" {
		var p struct {
			Status   string  `json:"cacheStatus"`
			Retry    int     `json:"retry_in_seconds"`
			Percent  float64 `json:"percentage_Complete"`
			Download string  `json:"download"`
		}
		if err := d.call(ctx, c, plugin.Request{URL: r.Cache}, &p); err != nil {
			return plugin.Delivery{}, err
		}
		if s := strings.ToLower(p.Status); s != "i" && s != "s" { // neither direct nor ready
			wait := time.Duration(p.Retry) * time.Second
			return plugin.Delivery{}, plugin.WaitFor(max(wait, 15*time.Second), "High-Way.me is fetching the file (%.0f%%)", p.Percent)
		}
		if p.Download != "" {
			r.Download = p.Download
		}
	}
	u, err := url.Parse(r.Download)
	if err != nil || u.Host == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "High-Way.me did not return a link")
	}
	// Fret keeps the link in its database: it must not hold the password of the account.
	if raw, _ := url.QueryUnescape(r.Download); acc.APIKey != "" && strings.Contains(raw, acc.APIKey) {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "High-Way.me returned a link holding the account's password: refused")
	}
	return plugin.Delivery{URL: r.Download, Size: -1, Via: d.Title()}, nil
}

// AccountInfo signs in and reads the subscription.
func (d *Debrid) AccountInfo(ctx context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	if _, err := d.session(ctx, acc, true); err != nil {
		return plugin.AccountStatus{}, err
	}
	var r struct {
		Premium bool `json:"premium"`
		User    struct {
			Until int64  `json:"premium_bis"`
			Type  string `json:"type"`
		} `json:"user"`
	}
	if _, err := d.signedIn(ctx, acc, "/apiV2.php?hoster&user", &r); err != nil {
		return plugin.AccountStatus{}, err
	}
	st := plugin.AccountStatus{Username: acc.Login, Premium: r.Premium, Detail: r.User.Type}
	if r.User.Until > 0 {
		st.ExpiresAt = time.Unix(r.User.Until, 0).UTC()
	}
	return st, nil
}

var _ plugin.Debrid = (*Debrid)(nil)
