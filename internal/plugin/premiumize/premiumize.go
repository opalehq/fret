// Package premiumize is the Premiumize.me forwarder (https://www.premiumize.me/api).
package premiumize

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the API address.
const DefaultBaseURL = "https://www.premiumize.me/api"

// Debrid is the Premiumize.me forwarder.
type Debrid struct {
	Base string
	Web  *plugin.Web
}

// New creates the forwarder.
func New(web *plugin.Web) *Debrid { return &Debrid{Base: DefaultBaseURL, Web: web} }

func (d *Debrid) Name() string  { return "premiumize" }
func (d *Debrid) Title() string { return "Premiumize.me" }

// call reads an answer; errors come with HTTP 200, as {"status":"error","code":…,"message":…}.
func (d *Debrid) call(ctx context.Context, p string, form url.Values, key string, out any) error {
	resp, err := d.Web.Do(ctx, plugin.Request{URL: d.Base + p, Form: form, Bearer: key})
	if err != nil {
		return err
	}
	var st struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	if json.Unmarshal(resp.Body, &st) != nil || st.Status == "" {
		if resp.Status >= 400 {
			return plugin.HTTPStatusError(resp.Status, "Premiumize.me")
		}
		return plugin.Errorf(plugin.ErrTemporary, "unreadable answer from Premiumize.me (HTTP %d)", resp.Status)
	}
	if st.Status != "success" {
		return mapError(st.Code, st.Message)
	}
	return resp.DecodeJSON(out)
}

// mapError classifies the documented error codes.
func mapError(code, msg string) error {
	if msg == "" {
		msg = code
	}
	e := &plugin.Error{Msg: "Premiumize.me: " + msg}
	switch code {
	case "authentication_failed", "permission_denied":
		e.Kind = plugin.ErrAuth
	case "service_unsupported", "invalid_request":
		e.Kind = plugin.ErrUnsupported
	case "not_found":
		e.Kind = plugin.ErrOffline
	case "service_limit_reached", "account_limit_reached":
		e.Kind = plugin.ErrQuota
	case "rate_limit_reached":
		e.Kind, e.Wait = plugin.ErrTemporary, time.Minute
	default: // link_generation_failed, transient_error, service_down, permanent_error, unknown_error…
		e.Kind = plugin.ErrTemporary
	}
	return e
}

// Hosts returns the domains whose links give a direct link at once (public list). Services that
// Premiumize.me only fetches into its cloud ("queue") are left out.
func (d *Debrid) Hosts(ctx context.Context, _ plugin.Account) ([]string, error) {
	var l struct {
		DirectDL []string            `json:"directdl"`
		Aliases  map[string][]string `json:"aliases"`
	}
	if err := d.call(ctx, "/services/list", nil, "", &l); err != nil {
		return nil, err
	}
	var out []string
	for _, name := range l.DirectDL {
		out = append(append(out, name), l.Aliases[name]...)
	}
	return out, nil
}

// Unrestrict unlocks a link. The API takes no file password.
func (d *Debrid) Unrestrict(ctx context.Context, link, _ string, acc plugin.Account) (plugin.Delivery, error) {
	var r struct {
		Content []struct {
			Path string `json:"path"`
			Size int64  `json:"size"`
			Link string `json:"link"`
		} `json:"content"`
	}
	if err := d.call(ctx, "/transfer/directdl", url.Values{"src": {link}}, acc.APIKey, &r); err != nil {
		return plugin.Delivery{}, err
	}
	switch {
	case len(r.Content) > 1:
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "Premiumize.me: this link holds several files")
	case len(r.Content) == 0 || r.Content[0].Link == "":
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "Premiumize.me did not return a link")
	}
	f := r.Content[0]
	out := plugin.Delivery{URL: f.Link, Size: -1, Via: d.Title()}
	if f.Path != "" {
		out.Filename = path.Base(f.Path)
	}
	if f.Size > 0 {
		out.Size = f.Size
	}
	return out, nil
}

// AccountInfo checks the key and returns the account state.
func (d *Debrid) AccountInfo(ctx context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	var u struct {
		CustomerID   json.RawMessage `json:"customer_id"`
		PremiumUntil json.RawMessage `json:"premium_until"` // timestamp; null (formerly false) when free
		LimitUsed    float64         `json:"limit_used"`    // share of the fair use, 0 to 1
	}
	if err := d.call(ctx, "/account/info", nil, acc.APIKey, &u); err != nil {
		return plugin.AccountStatus{}, err
	}
	var st plugin.AccountStatus
	var id json.Number
	if json.Unmarshal(u.CustomerID, &id) == nil {
		st.Username = id.String()
	}
	var until int64
	if json.Unmarshal(u.PremiumUntil, &until) == nil && until > 0 {
		st.ExpiresAt = time.Unix(until, 0).UTC()
		st.Premium = st.ExpiresAt.After(time.Now())
	}
	if st.Premium {
		st.Detail = fmt.Sprintf("Fair use: %.0f%%", u.LimitUsed*100)
	}
	return st, nil
}

var _ plugin.Debrid = (*Debrid)(nil)
