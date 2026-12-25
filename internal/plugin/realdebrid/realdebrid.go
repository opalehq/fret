// Package realdebrid is the Real-Debrid forwarder (https://api.real-debrid.com, REST 1.0).
package realdebrid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the API address.
const DefaultBaseURL = "https://api.real-debrid.com/rest/1.0"

// Debrid is the Real-Debrid forwarder.
type Debrid struct {
	Base string
	Web  *plugin.Web
}

// New creates the forwarder.
func New(web *plugin.Web) *Debrid { return &Debrid{Base: DefaultBaseURL, Web: web} }

func (d *Debrid) Name() string  { return "realdebrid" }
func (d *Debrid) Title() string { return "Real-Debrid" }

type apiError struct {
	Error string `json:"error"`
	Code  *int   `json:"error_code"`
}

func (d *Debrid) call(ctx context.Context, method, path string, form url.Values, key string, out any) error {
	return d.request(ctx, plugin.Request{Method: method, URL: d.Base + path, Form: form, Bearer: key}, out)
}

func (d *Debrid) request(ctx context.Context, r plugin.Request, out any) error {
	resp, err := d.Web.Do(ctx, r)
	if err != nil {
		return err
	}
	if resp.Status >= 400 {
		var e apiError
		if json.Unmarshal(resp.Body, &e) == nil && e.Code != nil {
			if *e.Code == 21 && strings.HasPrefix(r.URL, d.Base+"/torrents/") {
				return plugin.WaitFor(tooMany, "Real-Debrid: %s", e.Error)
			}
			return mapError(*e.Code, e.Error)
		}
		if resp.Status == http.StatusForbidden {
			return plugin.Errorf(plugin.ErrAuth, "Real-Debrid refuses access (account blocked or not premium)")
		}
		return plugin.HTTPStatusError(resp.Status, "Real-Debrid")
	}
	if out != nil && resp.Status != http.StatusNoContent {
		return resp.DecodeJSON(out)
	}
	return nil
}

// mapError classifies the documented numeric codes.
func mapError(code int, msg string) error {
	e := &plugin.Error{Msg: fmt.Sprintf("Real-Debrid: %s (code %d)", msg, code)}
	switch code {
	case 8, 9, 10, 11, 12, 14, 15, 22:
		e.Kind = plugin.ErrAuth // token, access denied, account locked, IP refused…
	case 16, 28, 37:
		e.Kind = plugin.ErrUnsupported
	case 7, 24, 35:
		e.Kind = plugin.ErrOffline // unknown, unavailable or removed
	case 29, 30:
		e.Kind = plugin.ErrPermanent // torrent too big or invalid
	case 33:
		e.Kind, e.Err = plugin.ErrPermanent, errActive
	case 13:
		e.Kind = plugin.ErrPassword
	case 18, 20, 21, 23, 36:
		e.Kind = plugin.ErrQuota // hoster limit, traffic exhausted, fair usage…
	case 5, 34:
		e.Kind, e.Wait = plugin.ErrTemporary, time.Minute
	default: // maintenance, hoster unavailable, service unavailable, internal error…
		e.Kind = plugin.ErrTemporary
	}
	return e
}

// Hosts returns the supported domains (public list).
func (d *Debrid) Hosts(ctx context.Context, _ plugin.Account) ([]string, error) {
	var hosts []string
	if err := d.call(ctx, "GET", "/hosts/domains", nil, "", &hosts); err != nil {
		return nil, err
	}
	return hosts, nil
}

// Unrestrict unlocks a link.
func (d *Debrid) Unrestrict(ctx context.Context, link, password string, acc plugin.Account) (plugin.Delivery, error) {
	form := url.Values{"link": {link}}
	if password != "" {
		form.Set("password", password)
	}
	var u struct {
		Filename string `json:"filename"`
		Filesize int64  `json:"filesize"`
		Download string `json:"download"`
		Chunks   int    `json:"chunks"`
	}
	if err := d.call(ctx, "POST", "/unrestrict/link", form, acc.APIKey, &u); err != nil {
		return plugin.Delivery{}, err
	}
	if u.Download == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "Real-Debrid did not return a link")
	}
	out := plugin.Delivery{URL: u.Download, Filename: u.Filename, Size: -1, Via: d.Title()}
	if u.Filesize > 0 {
		out.Size = u.Filesize
	}
	if u.Chunks > 0 {
		out.MaxSegments = u.Chunks
	}
	return out, nil
}

// AccountInfo checks the token and returns the account state.
func (d *Debrid) AccountInfo(ctx context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	var u struct {
		Username   string `json:"username"`
		Type       string `json:"type"`
		Points     int64  `json:"points"`
		Expiration string `json:"expiration"`
	}
	if err := d.call(ctx, "GET", "/user", nil, acc.APIKey, &u); err != nil {
		return plugin.AccountStatus{}, err
	}
	st := plugin.AccountStatus{Premium: u.Type == "premium", Username: u.Username}
	if t, err := time.Parse(time.RFC3339, u.Expiration); err == nil {
		st.ExpiresAt = t.UTC()
	}
	if u.Points > 0 {
		st.Detail = fmt.Sprintf("%d fidelity points", u.Points)
	}
	return st, nil
}
