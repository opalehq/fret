// Package alldebrid is the AllDebrid forwarder (https://docs.alldebrid.com, API v4).
package alldebrid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the API address.
const DefaultBaseURL = "https://api.alldebrid.com"

// Debrid is the AllDebrid forwarder.
type Debrid struct {
	Base string
	Web  *plugin.Web
	// DelayedPoll is the polling interval for delayed links (5 s minimum per the docs).
	DelayedPoll time.Duration
	// DelayedMax is the longest wait for a delayed link before retrying later.
	DelayedMax time.Duration
}

// New creates the forwarder.
func New(web *plugin.Web) *Debrid {
	return &Debrid{Base: DefaultBaseURL, Web: web, DelayedPoll: 5 * time.Second, DelayedMax: 3 * time.Minute}
}

func (d *Debrid) Name() string  { return "alldebrid" }
func (d *Debrid) Title() string { return "AllDebrid" }

// envelope is the common answer shape: {"status":"success","data":{…}} or {"status":"error","error":{…}}.
type envelope struct {
	Status string          `json:"status"`
	Data   json.RawMessage `json:"data"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (d *Debrid) call(ctx context.Context, method, path string, form url.Values, key string, out any) error {
	return d.request(ctx, plugin.Request{Method: method, URL: d.Base + path, Form: form, Bearer: key}, out)
}

func (d *Debrid) request(ctx context.Context, r plugin.Request, out any) error {
	resp, err := d.Web.Do(ctx, r)
	if err != nil {
		return err
	}
	var env envelope
	if jerr := json.Unmarshal(resp.Body, &env); jerr != nil || env.Status == "" {
		if resp.Status >= 400 {
			return plugin.HTTPStatusError(resp.Status, "AllDebrid")
		}
		return plugin.Errorf(plugin.ErrTemporary, "unreadable answer from AllDebrid (HTTP %d)", resp.Status)
	}
	if env.Status != "success" {
		if env.Error == nil {
			return plugin.Errorf(plugin.ErrTemporary, "AllDebrid returned an error without details")
		}
		return mapError(env.Error.Code, env.Error.Message)
	}
	if out != nil {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return plugin.Errorf(plugin.ErrTemporary, "unexpected answer from AllDebrid")
		}
	}
	return nil
}

// mapError classifies the documented error codes.
func mapError(code, msg string) error {
	e := &plugin.Error{Msg: "AllDebrid: " + msg}
	switch code {
	case "AUTH_MISSING_APIKEY", "AUTH_BAD_APIKEY", "AUTH_BLOCKED", "AUTH_USER_BANNED", "ACCOUNT_INVALID", "NO_SERVER":
		e.Kind = plugin.ErrAuth
	case "LINK_HOST_NOT_SUPPORTED", "LINK_NOT_SUPPORTED", "REDIRECTOR_NOT_SUPPORTED", "BAD_LINK":
		e.Kind = plugin.ErrUnsupported
	case "LINK_DOWN":
		e.Kind = plugin.ErrOffline
	case "LINK_PASS_PROTECTED":
		e.Kind = plugin.ErrPassword
	case "MUST_BE_PREMIUM", "FREE_TRIAL_LIMIT_REACHED", "LINK_HOST_LIMIT_REACHED":
		e.Kind = plugin.ErrQuota
	case "LINK_TOO_MANY_DOWNLOADS", "LINK_HOST_FULL":
		e.Kind, e.Wait = plugin.ErrTemporary, 2*time.Minute
	case "MAGNET_NO_URI", "MAGNET_INVALID_URI", "MAGNET_INVALID_FILE", "MAGNET_NO_SERVER":
		e.Kind = plugin.ErrPermanent
	case "MAGNET_MUST_BE_PREMIUM":
		e.Kind = plugin.ErrPremium
	case "MAGNET_INVALID_ID":
		e.Kind = plugin.ErrOffline
	case "MAGNET_TOO_MANY_ACTIVE":
		e.Kind, e.Wait = plugin.ErrWait, tooMany
	default: // LINK_HOST_UNAVAILABLE, LINK_TEMPORARY_UNAVAILABLE, LINK_ERROR, MAINTENANCE, GENERIC…
		e.Kind = plugin.ErrTemporary
	}
	return e
}

// Hosts returns the supported domains (public list).
func (d *Debrid) Hosts(ctx context.Context, _ plugin.Account) ([]string, error) {
	var data struct {
		Hosts []string `json:"hosts"`
	}
	if err := d.call(ctx, "GET", "/v4/hosts/domains", nil, "", &data); err != nil {
		return nil, err
	}
	return data.Hosts, nil
}

type unlockData struct {
	Link     string `json:"link"`
	Filename string `json:"filename"`
	Filesize int64  `json:"filesize"`
	ID       any    `json:"id"`
	Delayed  int64  `json:"delayed"`
	Streams  []struct {
		ID       any   `json:"id"`
		Filesize int64 `json:"filesize"`
	} `json:"streams"`
}

// Unrestrict unlocks a link: immediate direct link, delayed (to wait for) or quality choice.
func (d *Debrid) Unrestrict(ctx context.Context, link, password string, acc plugin.Account) (plugin.Delivery, error) {
	form := url.Values{"link": {link}}
	if password != "" {
		form.Set("password", password)
	}
	var u unlockData
	if err := d.call(ctx, "POST", "/v4/link/unlock", form, acc.APIKey, &u); err != nil {
		return plugin.Delivery{}, err
	}
	out := plugin.Delivery{URL: u.Link, Filename: u.Filename, Size: sizeOr(u.Filesize), Via: d.Title()}

	// Several qualities (video): take the heaviest.
	if len(u.Streams) > 1 {
		best := u.Streams[0]
		for _, s := range u.Streams[1:] {
			if s.Filesize > best.Filesize {
				best = s
			}
		}
		var st struct {
			Link     string `json:"link"`
			Filename string `json:"filename"`
			Filesize int64  `json:"filesize"`
			Delayed  int64  `json:"delayed"`
		}
		f := url.Values{"id": {fmt.Sprint(u.ID)}, "stream": {fmt.Sprint(best.ID)}}
		if err := d.call(ctx, "POST", "/v4/link/streaming", f, acc.APIKey, &st); err != nil {
			return plugin.Delivery{}, err
		}
		out.URL, out.Filename, out.Size, u.Delayed = st.Link, st.Filename, sizeOr(st.Filesize), st.Delayed
	}

	if u.Delayed != 0 {
		link, err := d.waitDelayed(ctx, u.Delayed, acc.APIKey)
		if err != nil {
			return plugin.Delivery{}, err
		}
		out.URL = link
	}
	if out.URL == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "AllDebrid did not return a link")
	}
	return out, nil
}

// waitDelayed waits for a delayed link to be ready (status 2); gives up after DelayedMax.
func (d *Debrid) waitDelayed(ctx context.Context, id int64, key string) (string, error) {
	deadline := time.Now().Add(d.DelayedMax)
	for {
		var st struct {
			Status   int    `json:"status"`
			TimeLeft int64  `json:"time_left"`
			Link     string `json:"link"`
		}
		if err := d.call(ctx, "POST", "/v4/link/delayed", url.Values{"id": {strconv.FormatInt(id, 10)}}, key, &st); err != nil {
			return "", err
		}
		switch st.Status {
		case 2:
			return st.Link, nil
		case 3:
			return "", plugin.Errorf(plugin.ErrTemporary, "AllDebrid could not prepare the link")
		}
		if time.Now().After(deadline) {
			return "", &plugin.Error{Kind: plugin.ErrTemporary, Wait: time.Duration(st.TimeLeft) * time.Second, Msg: "AllDebrid is still preparing the link"}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(d.DelayedPoll):
		}
	}
}

// AccountInfo checks the key and returns the account state.
func (d *Debrid) AccountInfo(ctx context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	var data struct {
		User struct {
			Username       string          `json:"username"`
			IsPremium      bool            `json:"isPremium"`
			IsTrial        bool            `json:"isTrial"`
			PremiumUntil   json.RawMessage `json:"premiumUntil"` // integer or string depending on versions
			FidelityPoints int64           `json:"fidelityPoints"`
		} `json:"user"`
	}
	if err := d.call(ctx, "GET", "/v4/user", nil, acc.APIKey, &data); err != nil {
		return plugin.AccountStatus{}, err
	}
	u := data.User
	st := plugin.AccountStatus{Premium: u.IsPremium, Username: u.Username}
	if ts, err := strconv.ParseInt(strings.Trim(string(u.PremiumUntil), `"`), 10, 64); err == nil && ts > 0 {
		st.ExpiresAt = time.Unix(ts, 0).UTC()
	}
	switch {
	case u.IsTrial:
		st.Detail = "Free trial"
	case u.FidelityPoints > 0:
		st.Detail = fmt.Sprintf("%d fidelity points", u.FidelityPoints)
	}
	return st, nil
}

func sizeOr(n int64) int64 {
	if n <= 0 {
		return -1
	}
	return n
}
