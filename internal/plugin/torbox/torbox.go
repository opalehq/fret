// Package torbox is the TorBox forwarder (https://api.torbox.app/openapi.json, "web downloads").
//
// TorBox first fetches the file on its side, unless someone already asked for it. A file that is
// not ready soon enough makes the parcel wait; the web download is remembered, so that coming back
// neither creates another one nor counts against the limits of the plan.
package torbox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the API address.
const DefaultBaseURL = "https://api.torbox.app/v1/api"

// Debrid is the TorBox forwarder.
type Debrid struct {
	Base string
	Web  *plugin.Web
	Poll time.Duration // interval between two looks at a file being fetched
	Max  time.Duration // longest wait before the parcel gives its dock door back

	mu      sync.Mutex
	pending map[string]started // key and link → web download being fetched
}

type started struct {
	id int64
	at time.Time
}

// giveUp is how long TorBox may take to fetch a file before the next route is tried.
const giveUp = 6 * time.Hour

// New creates the forwarder.
func New(web *plugin.Web) *Debrid {
	return &Debrid{Base: DefaultBaseURL, Web: web, Poll: 5 * time.Second, Max: 30 * time.Second, pending: map[string]started{}}
}

func (d *Debrid) Name() string  { return "torbox" }
func (d *Debrid) Title() string { return "TorBox" }

const notFound = "ITEM_NOT_FOUND"

// call reads an answer: {"success":…,"error":"CODE","detail":"…","data":…}. It returns the error
// code next to the classified error.
func (d *Debrid) call(ctx context.Context, path string, form url.Values, key string, out any) (string, error) {
	resp, err := d.Web.Do(ctx, plugin.Request{URL: d.Base + path, Form: form, Bearer: key})
	if err != nil {
		return "", err
	}
	var env struct {
		Success bool            `json:"success"`
		Error   string          `json:"error"`
		Detail  string          `json:"detail"`
		Data    json.RawMessage `json:"data"`
	}
	if json.Unmarshal(resp.Body, &env) != nil || (!env.Success && env.Error == "") {
		if resp.Status >= 400 {
			return "", plugin.HTTPStatusError(resp.Status, "TorBox")
		}
		return "", plugin.Errorf(plugin.ErrTemporary, "unreadable answer from TorBox (HTTP %d)", resp.Status)
	}
	if env.Error == notFound { // documented with "success": true
		return notFound, plugin.Errorf(plugin.ErrTemporary, "TorBox no longer has this download")
	}
	if !env.Success {
		return env.Error, mapError(env.Error, env.Detail)
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return "", plugin.Errorf(plugin.ErrTemporary, "unexpected answer from TorBox")
	}
	return "", nil
}

// mapError classifies the documented error codes.
func mapError(code, msg string) error {
	if msg == "" {
		msg = code
	}
	e := &plugin.Error{Msg: "TorBox: " + msg}
	switch code {
	case "NO_AUTH", "BAD_TOKEN":
		e.Kind = plugin.ErrAuth
	case "UNSUPPORTED_SITE", "INVALID_OPTION", "ITEM_NOT_ALLOWED", "TEMPORARILY_DISABLED":
		e.Kind = plugin.ErrUnsupported
	case "DOWNLOAD_LIMIT_REACHED": // limit of one hoster: the account still serves the others
		e.Kind, e.Wait = plugin.ErrTemporary, time.Hour
	case "PLAN_RESTRICTED_FEATURE", "MONTHLY_LIMIT", "COOLDOWN_LIMIT":
		e.Kind = plugin.ErrQuota
	case "ACTIVE_LIMIT", "DIFF_ISSUE": // too many at once, or already in TorBox's own queue
		e.Kind, e.Wait = plugin.ErrWait, 5*time.Minute
	case "RATE_LIMIT_EXCEEDED": // adding: 60 an hour
		e.Kind, e.Wait = plugin.ErrWait, 10*time.Minute
	default: // AUTH_ERROR, AUTH_UNAVAILABLE, DATABASE_ERROR, UNKNOWN_ERROR…
		e.Kind = plugin.ErrTemporary
	}
	return e
}

// Hosts returns the domains of the hosters that are up (public list).
func (d *Debrid) Hosts(ctx context.Context, _ plugin.Account) ([]string, error) {
	var hosters []struct {
		Domains []string `json:"domains"`
		Status  bool     `json:"status"`
	}
	if _, err := d.call(ctx, "/webdl/hosters", nil, "", &hosters); err != nil {
		return nil, err
	}
	var out []string
	for _, h := range hosters {
		if h.Status {
			out = append(out, h.Domains...)
		}
	}
	return out, nil
}

// item is a web download of the account.
type item struct {
	State    string `json:"download_state"`
	Present  bool   `json:"download_present"`
	Finished bool   `json:"download_finished"`
	Files    []struct {
		ID        int64  `json:"id"`
		ShortName string `json:"short_name"`
		Size      int64  `json:"size"`
	} `json:"files"`
}

// stopped reports a state that never leads to a file.
func stopped(state string) bool {
	state = strings.ToLower(state)
	for _, p := range []string{"failed", "missing", "expired", "reported missing"} {
		if strings.HasPrefix(state, p) {
			return true
		}
	}
	return false
}

func (d *Debrid) remember(k string, id int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if id == 0 {
		delete(d.pending, k)
	} else {
		d.pending[k] = started{id, time.Now()}
	}
}

// Unrestrict hands the link to TorBox, waits a little for the file, then asks for its direct link.
func (d *Debrid) Unrestrict(ctx context.Context, link, password string, acc plugin.Account) (plugin.Delivery, error) {
	k := acc.APIKey + "\n" + link
	d.mu.Lock()
	p := d.pending[k]
	d.mu.Unlock()

	if p.id != 0 {
		out, code, err := d.fetch(ctx, k, p.id, acc.APIKey)
		if plugin.KindOf(err) == plugin.ErrWait && time.Since(p.at) > giveUp {
			d.remember(k, 0)
			return out, plugin.Errorf(plugin.ErrTemporary, "TorBox is taking too long to fetch the file")
		}
		if code != notFound {
			return out, err
		}
		d.remember(k, 0) // deleted on TorBox's side meanwhile: add it again
	}

	form := url.Values{"link": {link}}
	if password != "" {
		form.Set("password", password)
	}
	var created struct {
		ID int64 `json:"webdownload_id"`
	}
	if _, err := d.call(ctx, "/webdl/createwebdownload", form, acc.APIKey, &created); err != nil {
		return plugin.Delivery{}, err
	}
	if created.ID == 0 {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "TorBox did not start the download")
	}
	d.remember(k, created.ID)
	out, _, err := d.fetch(ctx, k, created.ID, acc.APIKey)
	return out, err
}

// fetch waits for a web download to be ready and returns its link.
func (d *Debrid) fetch(ctx context.Context, k string, id int64, key string) (plugin.Delivery, string, error) {
	deadline := time.Now().Add(d.Max)
	var it item
	for {
		it = item{}
		q := url.Values{"id": {strconv.FormatInt(id, 10)}, "bypass_cache": {"true"}}
		if code, err := d.call(ctx, "/webdl/myitem?"+q.Encode(), nil, key, &it); err != nil {
			return plugin.Delivery{}, code, err
		}
		if it.Present && it.Finished {
			break
		}
		if stopped(it.State) {
			d.remember(k, 0)
			return plugin.Delivery{}, "", plugin.Errorf(plugin.ErrTemporary, "TorBox could not fetch the file: %s", it.State)
		}
		if !time.Now().Before(deadline) {
			return plugin.Delivery{}, "", plugin.WaitFor(time.Minute, "TorBox is fetching the file")
		}
		select {
		case <-ctx.Done():
			return plugin.Delivery{}, "", ctx.Err()
		case <-time.After(d.Poll):
		}
	}
	d.remember(k, 0)
	switch {
	case len(it.Files) > 1:
		return plugin.Delivery{}, "", plugin.Errorf(plugin.ErrUnsupported, "TorBox: this link holds several files")
	case len(it.Files) == 0:
		return plugin.Delivery{}, "", plugin.Errorf(plugin.ErrTemporary, "TorBox returned no file")
	}
	f := it.Files[0]
	// This method takes the key as a parameter; the link it returns, which Fret stores, must not hold it.
	q := url.Values{"token": {key}, "web_id": {strconv.FormatInt(id, 10)}, "file_id": {strconv.FormatInt(f.ID, 10)}}
	var direct string
	if code, err := d.call(ctx, "/webdl/requestdl?"+q.Encode(), nil, key, &direct); err != nil {
		return plugin.Delivery{}, code, err
	}
	if direct == "" {
		return plugin.Delivery{}, "", plugin.Errorf(plugin.ErrTemporary, "TorBox did not return a link")
	}
	if strings.Contains(direct, key) {
		return plugin.Delivery{}, "", plugin.Errorf(plugin.ErrUnsupported, "TorBox returned a link that holds the API key")
	}
	out := plugin.Delivery{URL: direct, Filename: f.ShortName, Size: -1, Via: d.Title()}
	if f.Size > 0 {
		out.Size = f.Size
	}
	return out, "", nil
}

// AccountInfo checks the key and returns the account state.
func (d *Debrid) AccountInfo(ctx context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	var u struct {
		Email   string `json:"email"`
		Plan    int    `json:"plan"`
		Expires string `json:"premium_expires_at"`
	}
	if _, err := d.call(ctx, "/user/me", nil, acc.APIKey, &u); err != nil {
		return plugin.AccountStatus{}, err
	}
	st := plugin.AccountStatus{Premium: u.Plan > 0, Username: u.Email}
	if t, err := time.Parse(time.RFC3339, u.Expires); err == nil && u.Plan > 0 {
		st.ExpiresAt = t.UTC()
	}
	if name := map[int]string{1: "Essential", 2: "Pro", 3: "Standard"}[u.Plan]; name != "" {
		st.Detail = fmt.Sprintf("Plan %s", name)
	}
	return st, nil
}

var _ plugin.Debrid = (*Debrid)(nil)
