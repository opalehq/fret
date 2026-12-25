// Package top4top is the Top4toP carrier, a file sharing site of the Arab world.
//
// It has no public API: the page of a file carries its temporary direct link.
package top4top

import (
	"context"
	"net/http"
	"net/url"
	"regexp"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the address of the site.
const DefaultBaseURL = "https://top4top.io"

var (
	pathRe = regexp.MustCompile(`^/downloadf-([a-z0-9]{6,})(?:-[a-z0-9]+)?\.html$`)
	linkRe = regexp.MustCompile(`name="link"[^>]*value="(https?://[^"]+/f_[^"]+)"`)
	nameRe = regexp.MustCompile(`<title>\s*([^<]+?)\s*\|`)
	sizeRe = regexp.MustCompile(`>\s*حجم الملف\s*</td>\s*<td[^>]*>\s*([\d.,]+)\s*([A-Za-z]+)`)
	extRe  = regexp.MustCompile(`\.[A-Za-z0-9]{1,8}$`)
)

// Hoster is the Top4toP carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: DefaultBaseURL, Web: web} }

func (h *Hoster) Name() string                    { return "top4top" }
func (h *Hoster) Title() string                   { return "Top4toP" }
func (h *Hoster) Domains() []string               { return []string{"top4top.io", "top4top.net"} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// Match recognises /downloadf-ID-ext.html links.
func (h *Hoster) Match(u *url.URL) bool {
	return (plugin.MatchDomain(u.Hostname(), "top4top.io") || plugin.MatchDomain(u.Hostname(), "top4top.net")) && pathRe.MatchString(u.Path)
}

// page returns the direct link of a file, its name and its approximate weight.
func (h *Hoster) page(ctx context.Context, link string) (string, plugin.FileInfo, error) {
	u, err := url.Parse(link)
	if err != nil || !h.Match(u) {
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrPermanent, "invalid Top4toP link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + u.Path})
	if err != nil {
		return "", plugin.FileInfo{}, err
	}
	m := linkRe.FindSubmatch(resp.Body)
	switch {
	case resp.Status == http.StatusNotFound || resp.Status < 400 && m == nil:
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrOffline, "Top4toP: file not found")
	case resp.Status >= 400:
		return "", plugin.FileInfo{}, plugin.HTTPStatusError(resp.Status, "Top4toP")
	}
	direct := plugin.Text(string(m[1]))
	info := plugin.FileInfo{Size: -1, Online: plugin.Online}
	if n := nameRe.FindSubmatch(resp.Body); n != nil {
		info.Name = plugin.Text(string(n[1]))
		if ext := extRe.FindString(direct); !extRe.MatchString(info.Name) || extRe.FindString(info.Name) != ext {
			info.Name += ext // the title leaves the extension out
		}
	}
	if s := sizeRe.FindSubmatch(resp.Body); s != nil {
		info.Size = plugin.ParseSize(string(s[1]), string(s[2]))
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
	return plugin.Delivery{URL: direct, Filename: info.Name, Size: -1}, nil
}

// AccountInfo: Top4toP works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Top4toP works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
