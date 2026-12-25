// Package debridlink is the Debrid-Link forwarder (https://debrid-link.com/api_doc/v2, API v2).
package debridlink

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the API address.
const DefaultBaseURL = "https://debrid-link.com/api/v2"

// Debrid is the Debrid-Link forwarder.
type Debrid struct {
	Base string
	Web  *plugin.Web
	now  func() time.Time
}

// New creates the forwarder.
func New(web *plugin.Web) *Debrid { return &Debrid{Base: DefaultBaseURL, Web: web, now: time.Now} }

func (d *Debrid) Name() string  { return "debridlink" }
func (d *Debrid) Title() string { return "Debrid-Link" }

// envelope is the common answer shape: {"success":true,"value":…} or {"success":false,"error":"code"}.
type envelope struct {
	Success     bool            `json:"success"`
	Value       json.RawMessage `json:"value"`
	Error       string          `json:"error"`
	Description string          `json:"error_description"`
}

func (d *Debrid) call(ctx context.Context, path string, form url.Values, key string, out any) error {
	resp, err := d.Web.Do(ctx, plugin.Request{URL: d.Base + path, Form: form, Bearer: key})
	if err != nil {
		return err
	}
	var env envelope
	if json.Unmarshal(resp.Body, &env) != nil || (!env.Success && env.Error == "") {
		if resp.Status >= 400 {
			return plugin.HTTPStatusError(resp.Status, "Debrid-Link")
		}
		return plugin.Errorf(plugin.ErrTemporary, "unreadable answer from Debrid-Link (HTTP %d)", resp.Status)
	}
	if !env.Success {
		return mapError(env.Error, env.Description)
	}
	if err := json.Unmarshal(env.Value, out); err != nil {
		return plugin.Errorf(plugin.ErrTemporary, "unexpected answer from Debrid-Link")
	}
	return nil
}

// mapError classifies the documented error codes.
func mapError(code, msg string) error {
	if msg == "" {
		msg = code
	}
	e := &plugin.Error{Msg: "Debrid-Link: " + msg}
	switch code {
	case "badToken", "access_denied", "unverifiedEmail":
		e.Kind = plugin.ErrAuth
	case "hostNotValid", "badFileUrl", "infringingFile":
		e.Kind = plugin.ErrUnsupported
	case "fileNotFound":
		e.Kind = plugin.ErrOffline
	case "badFilePassword":
		e.Kind = plugin.ErrPassword
	case "maxLink", "maxData":
		e.Kind = plugin.ErrQuota
	case "maxLinkHost", "maxDataHost": // limits of one hoster: the account still serves the others
		e.Kind, e.Wait = plugin.ErrTemporary, time.Hour
	case "notFreeHost":
		e.Kind = plugin.ErrUnsupported
	case "floodDetected": // "too many requests on this endpoint, please retry later (~1h)"
		e.Kind = plugin.ErrQuota
	default: // notDebrid, fileNotAvailable, freeServerOverload, maintenanceHost, internalError…
		e.Kind = plugin.ErrTemporary
	}
	return e
}

// Hosts returns the domains of the hosts that are up (public list).
func (d *Debrid) Hosts(ctx context.Context, _ plugin.Account) ([]string, error) {
	var hosts []struct {
		Status  int      `json:"status"`
		Domains []string `json:"domains"`
	}
	if err := d.call(ctx, "/downloader/hosts?keys=status,domains", nil, "", &hosts); err != nil {
		return nil, err
	}
	var out []string
	for _, h := range hosts {
		if h.Status >= 1 { // documented: a host is online from 1
			out = append(out, h.Domains...)
		}
	}
	return out, nil
}

// Unrestrict unlocks a link.
func (d *Debrid) Unrestrict(ctx context.Context, link, password string, acc plugin.Account) (plugin.Delivery, error) {
	form := url.Values{"url": {link}}
	if password != "" {
		form.Set("password", password)
	}
	var raw json.RawMessage
	if err := d.call(ctx, "/downloader/add", form, acc.APIKey, &raw); err != nil {
		return plugin.Delivery{}, err
	}
	var u struct {
		Name         string `json:"name"`
		DownloadURL  string `json:"downloadUrl"`
		Chunk        int    `json:"chunk"`
		IsProcessing bool   `json:"isProcessing"`
	}
	if len(raw) > 0 && raw[0] == '[' {
		// Documented: a folder answers a list. Taking one of its files would lose the others.
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "Debrid-Link: this link holds several files")
	}
	if err := json.Unmarshal(raw, &u); err != nil {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "unexpected answer from Debrid-Link")
	}
	if u.IsProcessing {
		return plugin.Delivery{}, plugin.WaitFor(time.Minute, "Debrid-Link is preparing the file")
	}
	if u.DownloadURL == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "Debrid-Link did not return a link")
	}
	// The announced size "can be an estimation of the final size": the file server gives the real one.
	return plugin.Delivery{URL: u.DownloadURL, Filename: u.Name, Size: -1, MaxSegments: max(u.Chunk, 0), Via: d.Title()}, nil
}

// AccountInfo checks the key and returns the account state.
func (d *Debrid) AccountInfo(ctx context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	var u struct {
		Username    string `json:"username"`
		AccountType int    `json:"accountType"` // 0 free, 1 premium, 2 lifetime
		PremiumLeft int64  `json:"premiumLeft"` // seconds
		Points      int64  `json:"pts"`
	}
	if err := d.call(ctx, "/account/infos", nil, acc.APIKey, &u); err != nil {
		return plugin.AccountStatus{}, err
	}
	st := plugin.AccountStatus{Premium: u.AccountType > 0, Username: u.Username}
	if u.AccountType == 1 && u.PremiumLeft > 0 {
		st.ExpiresAt = d.now().Add(time.Duration(u.PremiumLeft) * time.Second).UTC()
	}
	if u.Points > 0 {
		st.Detail = fmt.Sprintf("%d points", u.Points)
	}
	return st, nil
}

var _ plugin.Debrid = (*Debrid)(nil)
