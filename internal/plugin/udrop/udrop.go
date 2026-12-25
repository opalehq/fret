// Package udrop is the Udrop carrier.
//
// /file/ID/name redirects to the temporary link of the file, without an account.
package udrop

import (
	"context"
	"net/url"
	"path"
	"regexp"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the address of the site.
const DefaultBaseURL = "https://www.udrop.com"

// A short ID is four characters or more; the name is what tells a file from a page of the site.
var pathRe = regexp.MustCompile(`^/(?:file/)?([A-Za-z0-9]{4,12})/([^/]*\.[^/]+)$`)

// Hoster is the Udrop carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: DefaultBaseURL, Web: web} }

func (h *Hoster) Name() string                    { return "udrop" }
func (h *Hoster) Title() string                   { return "Udrop" }
func (h *Hoster) Domains() []string               { return []string{"udrop.com"} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// Match recognises /ID/name.ext and /file/ID/name.ext links.
func (h *Hoster) Match(u *url.URL) bool {
	return plugin.MatchDomain(u.Hostname(), "udrop.com") && pathRe.MatchString(u.Path)
}

func (h *Hoster) file(ctx context.Context, link string) (string, plugin.FileInfo, error) {
	u, err := url.Parse(link)
	if err != nil || !h.Match(u) {
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrPermanent, "invalid Udrop link")
	}
	m := pathRe.FindStringSubmatch(u.Path)
	direct := h.Base + "/file/" + m[1] + "/" + url.PathEscape(m[2])
	info, err := h.Web.FileAt(ctx, plugin.Request{URL: direct}, "Udrop")
	if err == nil && info.Name == "" {
		info.Name = path.Base(m[2])
	}
	return direct, info, err
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, info, err := h.file(ctx, link)
	return plugin.OfflineInfo(info, err)
}

// Resolve returns the address that serves the file.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	direct, info, err := h.file(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	return plugin.Delivery{URL: direct, Filename: info.Name, Size: info.Size}, nil
}

// AccountInfo: Udrop works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Udrop works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
