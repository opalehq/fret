// Package get24 is the GeT24 forwarder, through its public API (https://get24.org/docs/api).
//
// The key is the secret of an API integration, created in the settings of the account.
package get24

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the API address.
const DefaultBaseURL = "https://get24.org/api/v0"

// An open request is dropped by the service when nobody asks about it for some minutes.
const pollEvery = 30 * time.Second

// Debrid is the GeT24 forwarder.
type Debrid struct {
	Base string
	Web  *plugin.Web
}

// New creates the forwarder.
func New(web *plugin.Web) *Debrid { return &Debrid{Base: DefaultBaseURL, Web: web} }

func (d *Debrid) Name() string  { return "get24" }
func (d *Debrid) Title() string { return "GeT24" }

// problem is an error, of a call or of one link.
type problem struct {
	Reason   string     `json:"reason"`
	Category string     `json:"category"`
	Title    string     `json:"title"`
	RetryAt  *time.Time `json:"retry_at"`
}

func (p problem) err() error {
	e := &plugin.Error{Msg: "GeT24: " + p.Title}
	if p.RetryAt != nil {
		e.Wait = max(0, time.Until(*p.RetryAt))
	}
	switch p.Reason {
	case "invalid_credentials", "email_confirmation_required", "wrong_integration_kind":
		e.Kind = plugin.ErrAuth
		return e
	case "file_removed", "file_damaged":
		e.Kind = plugin.ErrOffline
		return e
	case "rate_limit":
		e.Kind = plugin.ErrTemporary
		return e
	}
	switch p.Category {
	case "limit_reached":
		e.Kind = plugin.ErrQuota
	case "source_unusable", "invalid_request", "not_allowed":
		e.Kind = plugin.ErrUnsupported
	default:
		e.Kind = plugin.ErrTemporary
	}
	return e
}

func (d *Debrid) call(ctx context.Context, method, path string, body any, acc plugin.Account, out any) error {
	resp, err := d.Web.Do(ctx, plugin.Request{Method: method, URL: d.Base + path, Bearer: acc.APIKey, JSON: body})
	if err != nil {
		return err
	}
	if resp.Status >= 400 {
		var p problem
		if json.Unmarshal(resp.Body, &p) == nil && p.Reason != "" {
			return p.err()
		}
		return plugin.HTTPStatusError(resp.Status, "GeT24")
	}
	return resp.DecodeJSON(out)
}

// Hosts returns the domains the service handles.
func (d *Debrid) Hosts(ctx context.Context, acc plugin.Account) ([]string, error) {
	var r struct {
		Hosts []struct {
			Domain string `json:"domain"`
		} `json:"hosts"`
	}
	if err := d.call(ctx, http.MethodGet, "/hosts", nil, acc, &r); err != nil {
		return nil, err
	}
	out := make([]string, len(r.Hosts))
	for i, h := range r.Hosts {
		out[i] = h.Domain
	}
	return out, nil
}

// Unrestrict asks for a link. Asking again answers with the same request, at no new charge.
func (d *Debrid) Unrestrict(ctx context.Context, link, _ string, acc plugin.Account) (plugin.Delivery, error) {
	var r struct {
		Requests []struct {
			State          string  `json:"state"`
			URL            string  `json:"url"`
			Filename       string  `json:"filename"`
			Filesize       int64   `json:"filesize"`
			SizeApprox     bool    `json:"size_approx"`
			MaxConnections int     `json:"max_connections"`
			Error          problem `json:"error"`
		} `json:"requests"`
	}
	if err := d.call(ctx, http.MethodPost, "/requests", map[string][]string{"links": {link}}, acc, &r); err != nil {
		return plugin.Delivery{}, err
	}
	if len(r.Requests) == 0 {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "GeT24 did not answer about this link")
	}
	switch q := r.Requests[0]; q.State {
	case "ready":
		if q.URL == "" {
			return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "GeT24 did not return a link")
		}
		if q.SizeApprox || q.Filesize <= 0 {
			q.Filesize = -1
		}
		return plugin.Delivery{URL: q.URL, Filename: q.Filename, Size: q.Filesize, MaxSegments: q.MaxConnections, Via: d.Title()}, nil
	case "failed":
		return plugin.Delivery{}, q.Error.err()
	case "cancelled":
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "GeT24 cancelled the request")
	default: // waiting, preparing, fetching
		return plugin.Delivery{}, plugin.WaitFor(pollEvery, "GeT24 is preparing the file (%s)", q.State)
	}
}

// AccountInfo reads the plan and what is left of its limits.
func (d *Debrid) AccountInfo(ctx context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	var r struct {
		Plan      string     `json:"plan"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if err := d.call(ctx, http.MethodGet, "/account", nil, acc, &r); err != nil {
		return plugin.AccountStatus{}, err
	}
	st := plugin.AccountStatus{Premium: r.Plan != "" && r.Plan != "free", Detail: r.Plan}
	if r.ExpiresAt != nil {
		st.ExpiresAt = r.ExpiresAt.UTC()
	}
	return st, nil
}

var _ plugin.Debrid = (*Debrid)(nil)
