// Package megadebrid is the Mega-Debrid forwarder (https://www.mega-debrid.eu/index.php?page=api).
//
// Signing in gives a token, valid until the next sign-in: it is kept in memory and renewed only
// when refused, because four failed sign-ins ban the IP address for some minutes.
package megadebrid

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the API address.
const DefaultBaseURL = "https://www.mega-debrid.eu/api.php"

// Debrid is the Mega-Debrid forwarder.
type Debrid struct {
	Base string
	Web  *plugin.Web

	mu     sync.Mutex        // held while signing in: two sign-ins at once would cancel each other
	tokens map[string]string // user name and password → token
}

// New creates the forwarder.
func New(web *plugin.Web) *Debrid {
	return &Debrid{Base: DefaultBaseURL, Web: web, tokens: map[string]string{}}
}

func (d *Debrid) Name() string                    { return "megadebrid" }
func (d *Debrid) Title() string                   { return "Mega-Debrid" }
func (d *Debrid) Credentials() plugin.Credentials { return plugin.CredLoginPassword }

// errToken says nothing about the account: another sign-in cancels the token.
var errToken = plugin.Errorf(plugin.ErrTemporary, "Mega-Debrid: session expired")

// call runs an action; answers carry "response_code": "ok" or an error code.
func (d *Debrid) call(ctx context.Context, action string, q, form url.Values, out any) error {
	if q == nil {
		q = url.Values{}
	}
	q.Set("action", action)
	resp, err := d.Web.Do(ctx, plugin.Request{URL: d.Base + "?" + q.Encode(), Form: form})
	if err != nil {
		return err
	}
	if resp.Status == http.StatusMethodNotAllowed { // how a banned address is answered
		return banned()
	}
	var r struct {
		Code string `json:"response_code"`
		Text string `json:"response_text"`
	}
	if json.Unmarshal(resp.Body, &r) != nil || r.Code == "" {
		if resp.Status >= 400 {
			return plugin.HTTPStatusError(resp.Status, "Mega-Debrid")
		}
		return plugin.Errorf(plugin.ErrTemporary, "unreadable answer from Mega-Debrid (HTTP %d)", resp.Status)
	}
	switch r.Code {
	case "ok":
		if out == nil {
			return nil
		}
		return resp.DecodeJSON(out)
	case "TOKEN_ERROR":
		return errToken
	case "UNKNOWN_USER":
		return plugin.Errorf(plugin.ErrAuth, "Mega-Debrid refuses the login")
	case "UNALLOWED_IP":
		return banned()
	}
	if r.Text == "" {
		r.Text = r.Code
	}
	return plugin.Errorf(plugin.ErrTemporary, "Mega-Debrid: %s", r.Text)
}

func banned() error {
	return &plugin.Error{Kind: plugin.ErrTemporary, Wait: 10 * time.Minute, Msg: "Mega-Debrid refuses this IP address for now"}
}

type user struct {
	Token  string          `json:"token"`
	VIPEnd json.RawMessage `json:"vip_end"` // timestamp, number or text; 0 without a subscription
}

// login opens a session; d.mu is held.
func (d *Debrid) login(ctx context.Context, acc plugin.Account) (user, error) {
	var u user
	if err := d.call(ctx, "connectUser", url.Values{"login": {acc.Login}, "password": {acc.APIKey}}, nil, &u); err != nil {
		return u, err
	}
	if u.Token == "" {
		return u, plugin.Errorf(plugin.ErrTemporary, "Mega-Debrid did not open a session")
	}
	d.tokens[acc.Login+"\n"+acc.APIKey] = u.Token
	return u, nil
}

// token returns the known token, signing in when there is none or when it is the refused one.
func (d *Debrid) token(ctx context.Context, acc plugin.Account, refused string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if tok := d.tokens[acc.Login+"\n"+acc.APIKey]; tok != "" && tok != refused {
		return tok, nil
	}
	u, err := d.login(ctx, acc)
	return u.Token, err
}

// Hosts returns the domains of the hosters that are up (public list).
func (d *Debrid) Hosts(ctx context.Context, _ plugin.Account) ([]string, error) {
	var r struct {
		Hosters []struct {
			Status  string          `json:"status"`
			Domains json.RawMessage `json:"domains"`
		} `json:"hosters"`
	}
	if err := d.call(ctx, "getHostersList", nil, nil, &r); err != nil {
		return nil, err
	}
	var out []string
	for _, h := range r.Hosters {
		var domains []string
		if h.Status == "up" && json.Unmarshal(h.Domains, &domains) == nil {
			out = append(out, domains...)
		}
	}
	return out, nil
}

// Unrestrict unlocks a link. The API describes the password of a protected link in an ambiguous
// way (plain or hashed): such links are left to the next route.
func (d *Debrid) Unrestrict(ctx context.Context, link, password string, acc plugin.Account) (plugin.Delivery, error) {
	if password != "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "Mega-Debrid: links with a password are not supported")
	}
	tok, err := d.token(ctx, acc, "")
	if err != nil {
		return plugin.Delivery{}, err
	}
	var r struct {
		Link string `json:"debridLink"`
	}
	ask := func() error {
		return d.call(ctx, "getLink", url.Values{"token": {tok}}, url.Values{"link": {link}}, &r)
	}
	if err = ask(); errors.Is(err, errToken) {
		if tok, err = d.token(ctx, acc, tok); err != nil {
			return plugin.Delivery{}, err
		}
		err = ask()
	}
	if err != nil {
		return plugin.Delivery{}, err
	}
	direct := strings.Trim(r.Link, `"`)
	if !strings.HasPrefix(direct, "http") { // "cantDebridLink"
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "Mega-Debrid could not unlock the link")
	}
	return plugin.Delivery{URL: direct, Size: -1, Via: d.Title()}, nil
}

// AccountInfo signs in and reads the subscription.
func (d *Debrid) AccountInfo(ctx context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	d.mu.Lock()
	u, err := d.login(ctx, acc)
	d.mu.Unlock()
	if err != nil {
		return plugin.AccountStatus{}, err
	}
	st := plugin.AccountStatus{Username: acc.Login}
	if ts, err := strconv.ParseInt(strings.Trim(string(u.VIPEnd), `"`), 10, 64); err == nil && ts > 0 {
		st.ExpiresAt = time.Unix(ts, 0).UTC()
		st.Premium = st.ExpiresAt.After(time.Now())
	}
	return st, nil
}

var _ plugin.Debrid = (*Debrid)(nil)
