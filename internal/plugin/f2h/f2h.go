// Package f2h is the F2H carrier (File2Host).
//
// The site's API describes a file, then gives its address after the countdown of free downloads.
package f2h

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

const (
	domain  = "f2h.io"
	maxWait = 2 * time.Minute // longer waits are left to the queue
)

var pathRe = regexp.MustCompile(`^/(?:[a-z]{2}/)?(?:m?thanks/|m/)?([a-z0-9]{10,32})/?$`)

// Hoster is the F2H carrier.
type Hoster struct {
	Base string // address of the API
	Web  *plugin.Web
	Wait func(ctx context.Context, d time.Duration) error // countdown, replaced in tests
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster {
	return &Hoster{Base: "https://api." + domain + "/v2", Web: web, Wait: plugin.Sleep}
}

func (h *Hoster) Name() string                    { return "f2h" }
func (h *Hoster) Title() string                   { return "F2H" }
func (h *Hoster) Domains() []string               { return []string{domain} }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

func parse(u *url.URL) string {
	if m := pathRe.FindStringSubmatch(u.Path); m != nil && plugin.MatchDomain(u.Hostname(), domain) {
		return m[1]
	}
	return ""
}

// Match recognises f2h.io/ID links.
func (h *Hoster) Match(u *url.URL) bool { return parse(u) != "" }

type file struct {
	Name      string `json:"name"`
	Size      int64  `json:"sizeBytes"`
	Protected bool   `json:"isPasswordProtected"`
	Encrypted any    `json:"encryptedName"` // set when the browser of the sender encrypted the file
}

// find reads the description of a file and returns its address in the API.
func (h *Hoster) find(ctx context.Context, link string) (string, file, error) {
	id := ""
	if u, err := url.Parse(link); err == nil {
		id = parse(u)
	}
	if id == "" {
		return "", file{}, plugin.Errorf(plugin.ErrPermanent, "invalid F2H link")
	}
	address := h.Base + "/files/" + id
	resp, err := h.Web.Do(ctx, plugin.Request{URL: address})
	if err != nil {
		return "", file{}, err
	}
	if resp.Status == http.StatusNotFound || resp.Status == http.StatusGone {
		return "", file{}, plugin.Errorf(plugin.ErrOffline, "F2H: file not found")
	}
	if resp.Status >= 400 {
		return "", file{}, plugin.HTTPStatusError(resp.Status, "F2H")
	}
	var f file
	err = resp.DecodeJSON(&f)
	return address, f, err
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, f, err := h.find(ctx, link)
	return plugin.OfflineInfo(plugin.FileInfo{Name: f.Name, Size: f.Size, Online: plugin.Online}, err)
}

// Resolve asks for the file, waits as told, then asks again.
func (h *Hoster) Resolve(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Delivery, error) {
	address, f, err := h.find(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if f.Encrypted != nil {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "F2H: this file is encrypted by its sender, which Fret does not decrypt")
	}
	if f.Protected && password == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrPassword, "F2H: this file needs a password")
	}
	ask := map[string]string{}
	if f.Protected {
		ask["password"] = password
	}
	for range 2 {
		resp, err := h.Web.Do(ctx, plugin.Request{URL: address + "/download", JSON: ask})
		if err != nil {
			return plugin.Delivery{}, err
		}
		if resp.Status == http.StatusForbidden && f.Protected {
			return plugin.Delivery{}, plugin.Errorf(plugin.ErrPassword, "F2H: wrong password")
		}
		if resp.Status >= 400 {
			return plugin.Delivery{}, plugin.HTTPStatusError(resp.Status, "F2H")
		}
		var a struct {
			URL   string `json:"url"`
			Wait  int    `json:"waitSeconds"`
			Token string `json:"waitToken"`
		}
		if err := resp.DecodeJSON(&a); err != nil {
			return plugin.Delivery{}, err
		}
		if a.URL != "" {
			return plugin.Delivery{URL: a.URL, Filename: f.Name, Size: f.Size, MaxSegments: 1}, nil
		}
		wait := time.Duration(a.Wait+1) * time.Second
		if wait > maxWait {
			return plugin.Delivery{}, plugin.WaitFor(wait, "F2H imposes a wait before this download")
		}
		if err := h.Wait(ctx, wait); err != nil {
			return plugin.Delivery{}, err
		}
		ask["waitToken"] = a.Token
	}
	return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "F2H did not give a link")
}

// AccountInfo: F2H works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "F2H works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
