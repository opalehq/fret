// Package rootz is the Rootz carrier.
//
// The page of a file holds a token that the API of the site wants with each request; the API
// describes the file, then redirects to the storage service.
package rootz

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

const domain = "rootz.so"

var (
	pathRe  = regexp.MustCompile(`^/d/([A-Za-z0-9]{4,12})/?$`)
	tokenRe = regexp.MustCompile(`pageToken\\?"\s*:\s*\\?"([^"\\]+)`)
	idRe    = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
)

// Hoster is the Rootz carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: "https://www." + domain, Web: web} }

func (h *Hoster) Name() string                    { return "rootz" }
func (h *Hoster) Title() string                   { return "Rootz" }
func (h *Hoster) Domains() []string               { return []string{domain} }
func (h *Hoster) FreeSlots() int                  { return 1 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

func parse(u *url.URL) string {
	if m := pathRe.FindStringSubmatch(u.Path); m != nil && plugin.MatchDomain(u.Hostname(), domain) {
		return m[1]
	}
	return ""
}

// Match recognises rootz.so/d/ID links.
func (h *Hoster) Match(u *url.URL) bool { return parse(u) != "" }

type file struct {
	ID        string `json:"fileId"`
	Name      string `json:"fileName"`
	Size      int64  `json:"size"`
	Status    string `json:"status"`
	Allowed   bool   `json:"downloadAllowed"`
	Protected bool   `json:"passwordProtected"`
	Cooldown  int    `json:"cooldownRemaining"` // seconds
}

// find reads the description of a file, and the token of its page.
func (h *Hoster) find(ctx context.Context, link string) (file, http.Header, error) {
	id := ""
	if u, err := url.Parse(link); err == nil {
		id = parse(u)
	}
	if id == "" {
		return file{}, nil, plugin.Errorf(plugin.ErrPermanent, "invalid Rootz link")
	}
	page, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/d/" + id})
	if err != nil {
		return file{}, nil, err
	}
	if page.Status == http.StatusNotFound {
		return file{}, nil, plugin.Errorf(plugin.ErrOffline, "Rootz: file not found")
	}
	if page.Status >= 400 {
		return file{}, nil, plugin.HTTPStatusError(page.Status, "Rootz")
	}
	m := tokenRe.FindSubmatch(page.Body)
	if m == nil {
		return file{}, nil, plugin.Errorf(plugin.ErrTemporary, "Rootz: unreadable page")
	}
	header := http.Header{"X-Page-Token": {string(m[1])}}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/api/files/download-by-short/" + id, Header: header})
	if err != nil {
		return file{}, nil, err
	}
	if resp.Status == http.StatusNotFound || resp.Status == http.StatusGone {
		return file{}, nil, plugin.Errorf(plugin.ErrOffline, "Rootz: file not found")
	}
	if resp.Status >= 400 {
		return file{}, nil, plugin.HTTPStatusError(resp.Status, "Rootz")
	}
	var a struct {
		Data file `json:"data"`
	}
	if err := resp.DecodeJSON(&a); err != nil {
		return file{}, nil, err
	}
	if a.Data.Status == "deleted" {
		return file{}, nil, plugin.Errorf(plugin.ErrOffline, "Rootz: this file was deleted")
	}
	return a.Data, header, nil
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	f, _, err := h.find(ctx, link)
	return plugin.OfflineInfo(plugin.FileInfo{Name: f.Name, Size: f.Size, Online: plugin.Online}, err)
}

// Resolve returns the address of the file on the storage service.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	f, header, err := h.find(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	switch {
	case f.Protected:
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "Rootz: files with a password are not supported")
	case f.Cooldown > 0:
		return plugin.Delivery{}, plugin.WaitFor(time.Duration(f.Cooldown)*time.Second, "Rootz imposes a wait between two free downloads")
	case !f.Allowed || !idRe.MatchString(f.ID):
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrPremium, "Rootz does not give this file without an account")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/api/files/proxy-download/" + f.ID, Header: header, SkipFile: true})
	if err != nil {
		return plugin.Delivery{}, err
	}
	if resp.Status == http.StatusGone {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrOffline, "Rootz: this file was deleted")
	}
	if resp.Status >= 400 {
		return plugin.Delivery{}, plugin.HTTPStatusError(resp.Status, "Rootz")
	}
	if !plugin.IsFile(resp.Header) {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "Rootz did not return the file")
	}
	return plugin.Delivery{URL: resp.URL.String(), Filename: f.Name, Size: f.Size, MaxSegments: 1}, nil
}

// AccountInfo: Rootz works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Rootz works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
