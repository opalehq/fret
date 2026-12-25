// Package anonymninja is the anonym.ninja carrier: the page of a file names it, and a fixed
// address next to it delivers it.
package anonymninja

import (
	"context"
	"net/http"
	"net/url"
	"regexp"

	"github.com/opalehq/fret/internal/plugin"
)

const domain = "anonym.ninja"

var (
	pathRe = regexp.MustCompile(`^/download/([A-Za-z0-9]{6,})/?$`)
	nameRe = regexp.MustCompile(`/images/icons/[^"]*"\s+alt="([^"]+)"`)
	bodyRe = regexp.MustCompile(`The name of this file is\s*([^<]+?), which is a `)
	sizeRe = regexp.MustCompile(`Download File \(([\d.,]+)\s*([KMGT]?B)`)
)

// Hoster is the anonym.ninja carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: "https://" + domain, Web: web} }

func (h *Hoster) Name() string                    { return "anonymninja" }
func (h *Hoster) Title() string                   { return "anonym.ninja" }
func (h *Hoster) Domains() []string               { return []string{"anonym.ninja"} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// AccountInfo: anonym.ninja works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "anonym.ninja works without an account")
}

func parse(u *url.URL) string {
	if m := pathRe.FindStringSubmatch(u.Path); m != nil && plugin.MatchDomain(u.Hostname(), domain) {
		return m[1]
	}
	return ""
}

// Match recognises anonym.ninja/download/ID links.
func (h *Hoster) Match(u *url.URL) bool { return parse(u) != "" }

func (h *Hoster) open(ctx context.Context, link string) (string, plugin.FileInfo, error) {
	id := ""
	if u, err := url.Parse(link); err == nil {
		id = parse(u)
	}
	if id == "" {
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrPermanent, "invalid anonym.ninja link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/download/" + id})
	if err != nil {
		return "", plugin.FileInfo{}, err
	}
	size := sizeRe.FindSubmatch(resp.Body)
	switch {
	case resp.Status == http.StatusNotFound,
		resp.Status == http.StatusInternalServerError && len(resp.Body) == 0: // its answer to an unknown file
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrOffline, "anonym.ninja: file not found")
	case resp.Status >= 400:
		return "", plugin.FileInfo{}, plugin.HTTPStatusError(resp.Status, "anonym.ninja")
	case size == nil:
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrTemporary, "anonym.ninja: unreadable page")
	}
	info := plugin.FileInfo{Size: plugin.ParseSize(string(size[1]), string(size[2])), Online: plugin.Online}
	for _, re := range []*regexp.Regexp{nameRe, bodyRe} {
		if m := re.FindSubmatch(resp.Body); m != nil && info.Name == "" {
			info.Name = plugin.Text(string(m[1]))
		}
	}
	return id, info, nil
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, info, err := h.open(ctx, link)
	return plugin.OfflineInfo(info, err)
}

// Resolve gives the address of the file. The site cannot resume a download.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	id, info, err := h.open(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	return plugin.Delivery{URL: h.Base + "/download/file/request/" + id, Filename: info.Name, Size: -1, MaxSegments: 1, NoRanges: true}, nil
}

var _ plugin.Hoster = (*Hoster)(nil)
