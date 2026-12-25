// Package debriditalia is the DebridItalia forwarder.
//
// Its API is a single address that takes the user name and password with each call, and
// answers in XML, in plain text or in JSON depending on the action.
package debriditalia

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the API address.
const DefaultBaseURL = "https://debriditalia.com/api.php"

// Debrid is the DebridItalia forwarder.
type Debrid struct {
	Base string
	Web  *plugin.Web
}

// New creates the forwarder.
func New(web *plugin.Web) *Debrid { return &Debrid{Base: DefaultBaseURL, Web: web} }

func (d *Debrid) Name() string                    { return "debriditalia" }
func (d *Debrid) Title() string                   { return "DebridItalia" }
func (d *Debrid) Credentials() plugin.Credentials { return plugin.CredLoginPassword }

func (d *Debrid) call(ctx context.Context, query string) (string, error) {
	resp, err := d.Web.Do(ctx, plugin.Request{URL: d.Base + "?" + query})
	if err != nil {
		return "", err
	}
	body := strings.TrimSpace(string(resp.Body))
	// Refusals come with a 401 and the same body as a normal answer.
	if resp.Status >= 400 && !strings.HasPrefix(body, "ERROR:") && !strings.Contains(body, "<status>") {
		return "", plugin.HTTPStatusError(resp.Status, "DebridItalia")
	}
	return body, nil
}

func credentials(acc plugin.Account) url.Values {
	return url.Values{"u": {acc.Login}, "p": {acc.APIKey}}
}

// Hosts returns the supported domains (public list).
func (d *Debrid) Hosts(ctx context.Context, _ plugin.Account) ([]string, error) {
	body, err := d.call(ctx, "hosts")
	if err != nil {
		return nil, err
	}
	var hosts []string
	if json.Unmarshal([]byte("["+strings.Trim(body, "[], ")+"]"), &hosts) != nil || len(hosts) == 0 {
		return nil, plugin.Errorf(plugin.ErrTemporary, "unreadable answer from DebridItalia")
	}
	return hosts, nil
}

// Unrestrict unlocks a link.
func (d *Debrid) Unrestrict(ctx context.Context, link, password string, acc plugin.Account) (plugin.Delivery, error) {
	q := credentials(acc)
	q.Set("generate", "on")
	q.Set("link", link)
	if password != "" {
		q.Set("pass", password)
	}
	body, err := d.call(ctx, q.Encode())
	if err != nil {
		return plugin.Delivery{}, err
	}
	if reason, failed := strings.CutPrefix(body, "ERROR:"); failed {
		reason = strings.TrimSpace(reason)
		kind := plugin.ErrTemporary // "not_available"…
		switch strings.ToLower(reason) {
		case "login_error":
			kind = plugin.ErrAuth
		case "not_supported":
			kind = plugin.ErrUnsupported
		case "bandwidth_limit":
			kind = plugin.ErrQuota
		}
		return plugin.Delivery{}, plugin.Errorf(kind, "DebridItalia: %s", strings.ReplaceAll(reason, "_", " "))
	}
	u, err := url.Parse(body)
	if err != nil || u.Host == "" || !strings.HasPrefix(u.Scheme, "http") {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "DebridItalia did not return a link")
	}
	// Fret keeps the link in its database: it must not hold the password of the account.
	if raw, _ := url.QueryUnescape(body); acc.APIKey != "" && strings.Contains(raw, acc.APIKey) {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "DebridItalia returned a link holding the account's password: refused")
	}
	return plugin.Delivery{URL: body, Size: -1, Via: d.Title()}, nil
}

// AccountInfo reads the state and the end of the subscription.
func (d *Debrid) AccountInfo(ctx context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	q := credentials(acc)
	q.Set("check", "on")
	body, err := d.call(ctx, q.Encode())
	if err != nil {
		return plugin.AccountStatus{}, err
	}
	var r struct {
		Status     string `xml:"status"`
		Expiration string `xml:"expiration"`
	}
	if xml.Unmarshal([]byte(body), &r) != nil || r.Status == "" {
		return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrTemporary, "unreadable answer from DebridItalia")
	}
	if strings.EqualFold(strings.TrimSpace(r.Status), "invalid") {
		return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrAuth, "DebridItalia refuses this user name or password")
	}
	st := plugin.AccountStatus{Username: acc.Login}
	if ts, err := strconv.ParseInt(strings.TrimSpace(r.Expiration), 10, 64); err == nil && ts > 0 {
		st.ExpiresAt = time.Unix(ts, 0).UTC()
		st.Premium = st.ExpiresAt.After(time.Now())
	}
	return st, nil
}

var _ plugin.Debrid = (*Debrid)(nil)
