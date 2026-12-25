// Package linksnappy is the LinkSnappy forwarder (https://linksnappy.com/api/).
//
// Signing in with the user name and password opens a cookie session, kept in memory and opened
// again when LinkSnappy forgets it. The API has no error codes, only messages.
package linksnappy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the API address.
const DefaultBaseURL = "https://linksnappy.com/api"

// Debrid is the LinkSnappy forwarder.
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

func (d *Debrid) Name() string                    { return "linksnappy" }
func (d *Debrid) Title() string                   { return "LinkSnappy" }
func (d *Debrid) Credentials() plugin.Credentials { return plugin.CredLoginPassword }

// errSession says nothing about the account: signing in tells whether it is accepted.
var errSession = plugin.Errorf(plugin.ErrTemporary, "LinkSnappy: session expired")

// result is what every answer, and every link of an answer, starts with.
type result struct {
	Status string          `json:"status"`
	Error  json.RawMessage `json:"error"` // false or a message
}

func (r result) err() error {
	if strings.EqualFold(r.Status, "OK") {
		return nil
	}
	var msg string
	if json.Unmarshal(r.Error, &msg) != nil || msg == "" {
		return plugin.Errorf(plugin.ErrTemporary, "LinkSnappy returned an error without details")
	}
	return mapError(msg)
}

// mapError classifies the known messages.
func mapError(msg string) error {
	low := strings.ToLower(msg)
	if i := strings.IndexByte(msg, '<'); i > 0 {
		msg = strings.TrimRight(msg[:i], " ,") // some messages end with an HTML link
	}
	has := func(marks ...string) bool {
		for _, m := range marks {
			if strings.Contains(low, m) {
				return true
			}
		}
		return false
	}
	e := &plugin.Error{Msg: "LinkSnappy: " + msg}
	switch {
	case has("not logged in"):
		return errSession
	case has("incorrect username or password", "account has expired", "two-factor verification"):
		e.Kind = plugin.ErrAuth
	case has("file not found", "file deleted"):
		e.Kind = plugin.ErrOffline
	case has("requires password"):
		e.Kind = plugin.ErrPassword
	case has("invalid file url format"):
		e.Kind = plugin.ErrUnsupported
	case has("max download limit", "daily quota", "upgrade to elite"):
		e.Kind = plugin.ErrQuota
	case has("max download request"):
		e.Kind, e.Wait = plugin.ErrTemporary, 5*time.Minute
	default: // "No server available for this filehost, Please retry after few minutes"…
		e.Kind = plugin.ErrTemporary
	}
	return e
}

func (d *Debrid) get(ctx context.Context, c *http.Client, method string, q url.Values, out any) error {
	resp, err := d.Web.Do(ctx, plugin.Request{URL: d.Base + "/" + method + "?" + q.Encode(), Client: c})
	if err != nil {
		return err
	}
	var r result
	if json.Unmarshal(resp.Body, &r) != nil || (r.Status == "" && resp.Status >= 400) {
		if resp.Status >= 400 {
			return plugin.HTTPStatusError(resp.Status, "LinkSnappy")
		}
		return plugin.Errorf(plugin.ErrTemporary, "unreadable answer from LinkSnappy (HTTP %d)", resp.Status)
	}
	if r.Status != "" { // the answer about links has its status on each link
		if err := r.err(); err != nil {
			return err
		}
	}
	if out == nil {
		return nil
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
	if err := d.get(ctx, &copied, "AUTHENTICATE", url.Values{"username": {acc.Login}, "password": {acc.APIKey}}, nil); err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.sessions[k] = &copied
	d.mu.Unlock()
	return &copied, nil
}

// withSession calls fn signed in, signing in again once if the session was forgotten.
func (d *Debrid) withSession(ctx context.Context, acc plugin.Account, fn func(c *http.Client) error) error {
	c, err := d.session(ctx, acc, false)
	if err != nil {
		return err
	}
	if err = fn(c); !errors.Is(err, errSession) {
		return err
	}
	if c, err = d.session(ctx, acc, true); err != nil {
		return err
	}
	return fn(c)
}

// Hosts returns the domains of the hosters that are up (public list).
func (d *Debrid) Hosts(ctx context.Context, _ plugin.Account) ([]string, error) {
	var r struct {
		Return map[string]struct {
			Status json.RawMessage `json:"Status"` // "1" when up
			Alias  json.RawMessage `json:"alias"`
		} `json:"return"`
	}
	if err := d.get(ctx, nil, "FILEHOSTS", nil, &r); err != nil {
		return nil, err
	}
	var out []string
	for domain, h := range r.Return {
		if strings.Trim(string(h.Status), `"`) != "1" {
			continue
		}
		var alias []string
		_ = json.Unmarshal(h.Alias, &alias) // absent for most
		out = append(append(out, domain), alias...)
	}
	return out, nil
}

// Unrestrict unlocks a link.
func (d *Debrid) Unrestrict(ctx context.Context, link, password string, acc plugin.Account) (plugin.Delivery, error) {
	var out plugin.Delivery
	err := d.withSession(ctx, acc, func(c *http.Client) error {
		ask := map[string]string{"link": link, "type": ""}
		if password != "" {
			ask["linkpass"] = password
		}
		b, err := json.Marshal(ask)
		if err != nil {
			return err
		}
		var r struct {
			Links []struct {
				result
				Filename  string          `json:"filename"`
				Generated string          `json:"generated"`
				Hash      string          `json:"hash"`
				CacheDL   json.RawMessage `json:"cacheDL"`
			} `json:"links"`
		}
		if err := d.get(ctx, c, "linkgen", url.Values{"genLinks": {string(b)}}, &r); err != nil {
			return err
		}
		if len(r.Links) == 0 {
			return plugin.Errorf(plugin.ErrTemporary, "LinkSnappy did not return a link")
		}
		l := r.Links[0]
		if err := l.err(); err != nil {
			return err
		}
		u, err := url.Parse(l.Generated)
		if err != nil || u.Host == "" {
			return plugin.Errorf(plugin.ErrTemporary, "LinkSnappy did not return a link")
		}
		// The link comes at once, even when LinkSnappy must first fetch the file.
		if s := string(l.CacheDL); s != "" && s != "false" && s != "null" && s != "0" {
			var p struct {
				Return struct {
					Percent json.RawMessage `json:"percent"` // number or text, absent when there is nothing to fetch
				} `json:"return"`
			}
			if err := d.get(ctx, c, "CACHEDLSTATUS", url.Values{"id": {l.Hash}}, &p); err != nil {
				return err
			}
			if pc, err := strconv.ParseFloat(strings.Trim(string(p.Return.Percent), `"`), 64); err == nil && pc < 100 {
				return plugin.WaitFor(time.Minute, "LinkSnappy is fetching the file (%.0f%%)", pc)
			}
		}
		out = plugin.Delivery{URL: l.Generated, Filename: l.Filename, Size: -1, Via: d.Title()}
		if cookies := c.Jar.Cookies(u); len(cookies) > 0 { // servers under the domain of the session
			parts := make([]string, len(cookies))
			for i, ck := range cookies {
				parts[i] = ck.Name + "=" + ck.Value
			}
			out.Header = http.Header{"Cookie": {strings.Join(parts, "; ")}}
		}
		return nil
	})
	return out, err
}

// AccountInfo signs in and reads the subscription.
func (d *Debrid) AccountInfo(ctx context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	c, err := d.session(ctx, acc, true)
	if err != nil {
		return plugin.AccountStatus{}, err
	}
	var r struct {
		Return struct {
			Expire json.RawMessage `json:"expire"` // timestamp (number or text), "lifetime" or "expired"
		} `json:"return"`
	}
	if err := d.get(ctx, c, "USERDETAILS", nil, &r); err != nil {
		return plugin.AccountStatus{}, err
	}
	st := plugin.AccountStatus{Username: acc.Login}
	switch expire := strings.Trim(string(r.Return.Expire), `"`); {
	case strings.EqualFold(expire, "lifetime"):
		st.Premium, st.Detail = true, "Lifetime"
	default:
		if ts, err := strconv.ParseInt(expire, 10, 64); err == nil && ts > 0 {
			st.ExpiresAt = time.Unix(ts, 0).UTC()
			st.Premium = st.ExpiresAt.After(time.Now())
		}
	}
	return st, nil
}

var _ plugin.Debrid = (*Debrid)(nil)
