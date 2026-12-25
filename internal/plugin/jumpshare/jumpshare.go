// Package jumpshare is the Jumpshare carrier, for links to a shared file.
//
// The page of a file carries its name, its weight and its direct link.
package jumpshare

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the address of the site.
const DefaultBaseURL = "https://jumpshare.com"

var (
	pathRe = regexp.MustCompile(`^/(?:v|share)/([A-Za-z0-9]{6,})/?$`)
	nameRe = regexp.MustCompile(`data-gridname="([^"]+)"`)
	sizeRe = regexp.MustCompile(`data-size="(\d+)"`)
	linkRe = regexp.MustCompile(`data-link="(https?://[^"]+/download/[^"]+)"`)
)

// Hoster is the Jumpshare carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: DefaultBaseURL, Web: web} }

func (h *Hoster) Name() string                    { return "jumpshare" }
func (h *Hoster) Title() string                   { return "Jumpshare" }
func (h *Hoster) Domains() []string               { return []string{"jumpshare.com"} }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// Match recognises /v/ID and /share/ID links.
func (h *Hoster) Match(u *url.URL) bool {
	return plugin.MatchDomain(u.Hostname(), "jumpshare.com") && pathRe.MatchString(u.Path)
}

// page returns the direct link of a file, "" when its owner turned downloads off.
func (h *Hoster) page(ctx context.Context, link string) (string, plugin.FileInfo, error) {
	u, err := url.Parse(link)
	if err != nil || !h.Match(u) {
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrPermanent, "invalid Jumpshare link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/v/" + pathRe.FindStringSubmatch(u.Path)[1]})
	switch {
	case err != nil:
		return "", plugin.FileInfo{}, err
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrOffline, "Jumpshare: file not found")
	case resp.Status >= 400:
		return "", plugin.FileInfo{}, plugin.HTTPStatusError(resp.Status, "Jumpshare")
	}
	name := nameRe.FindSubmatch(resp.Body)
	if name == nil {
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrUnsupported, "Jumpshare: this link does not show a file")
	}
	info := plugin.FileInfo{Name: plugin.Text(string(name[1])), Size: -1, Online: plugin.Online}
	if m := sizeRe.FindSubmatch(resp.Body); m != nil {
		if n, err := strconv.ParseInt(string(m[1]), 10, 64); err == nil {
			info.Size = n
		}
	}
	direct := ""
	if m := linkRe.FindSubmatch(resp.Body); m != nil {
		direct = plugin.Text(string(m[1]))
	}
	return direct, info, nil
}

// Check reads the name and weight on the page of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, info, err := h.page(ctx, link)
	return plugin.OfflineInfo(info, err)
}

// Resolve returns the temporary link found on the page.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	direct, info, err := h.page(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if direct == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "Jumpshare: the owner does not allow this file to be downloaded")
	}
	return plugin.Delivery{URL: direct, Filename: info.Name, Size: info.Size}, nil
}

// AccountInfo: Jumpshare works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Jumpshare works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
