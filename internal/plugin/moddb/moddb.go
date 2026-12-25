// Package moddb is the ModDB carrier, which shares mods and games, with its sister site IndieDB.
//
// The page that starts a download links to a mirror, which redirects to the temporary link of the
// file. The page that presents a file leads there.
package moddb

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

var (
	domains = []string{"moddb.com", "indiedb.com"}
	// /downloads/start/ID and /addons/start/ID start a download, /mods/NAME/downloads/FILE presents one.
	startRe  = regexp.MustCompile(`^/(?:downloads|addons)/start/\d+(?:/all)?/?$`)
	fileRe   = regexp.MustCompile(`^/(?:(?:mods|games|engines|members|company|groups)/[\w-]+/)?(?:downloads|addons)/[\w-]+/?$`)
	linkRe   = regexp.MustCompile(`href="(?:https?://[^"/]+)?(/(?:downloads|addons)/start/\d+)`)
	mirrorRe = regexp.MustCompile(`href="(/(?:downloads|addons)/mirror/\d+/\d+/[0-9a-f]+[^"]*)"[^>]*>\s*(?:download\s+)?([^<]*)<`)
)

// Hoster is the ModDB carrier.
type Hoster struct {
	Base string // "" to use the site of the link
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Web: web} }

func (h *Hoster) Name() string                    { return "moddb" }
func (h *Hoster) Title() string                   { return "ModDB" }
func (h *Hoster) Domains() []string               { return domains }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// Match recognises the links that start a download and the pages that present a file.
func (h *Hoster) Match(u *url.URL) bool {
	return h.site(u) != "" && (startRe.MatchString(u.Path) || fileRe.MatchString(u.Path))
}

func (h *Hoster) site(u *url.URL) string {
	for _, d := range domains {
		if plugin.MatchDomain(u.Hostname(), d) {
			if h.Base != "" {
				return h.Base
			}
			return "https://www." + d
		}
	}
	return ""
}

// find looks for a link in a page of the site, and returns what re captures.
func (h *Hoster) find(ctx context.Context, address string, re *regexp.Regexp) ([][]byte, error) {
	resp, err := h.Web.Do(ctx, plugin.Request{URL: address})
	switch {
	case err != nil:
		return nil, err
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return nil, plugin.Errorf(plugin.ErrOffline, "ModDB: file not found")
	case resp.Status >= 400:
		return nil, plugin.HTTPStatusError(resp.Status, "ModDB")
	}
	m := re.FindSubmatch(resp.Body)
	if m == nil && strings.Contains(string(resp.Body), "not available via any mirrors") {
		return nil, plugin.Errorf(plugin.ErrTemporary, "ModDB: no mirror has this file for now")
	}
	if m == nil {
		return nil, plugin.Errorf(plugin.ErrUnsupported, "ModDB: this page does not offer a file")
	}
	return m, nil
}

func (h *Hoster) file(ctx context.Context, link string) (string, plugin.FileInfo, error) {
	u, err := url.Parse(link)
	if err != nil || !h.Match(u) {
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrPermanent, "invalid ModDB link")
	}
	site, start := h.site(u), u.Path
	if !startRe.MatchString(start) {
		m, err := h.find(ctx, site+start, linkRe)
		if err != nil {
			return "", plugin.FileInfo{}, err
		}
		start = string(m[1])
	}
	m, err := h.find(ctx, site+start, mirrorRe)
	if err != nil {
		return "", plugin.FileInfo{}, err
	}
	mirror := plugin.Text(string(m[1]))
	info, err := h.Web.FileAt(ctx, plugin.Request{URL: site + mirror}, "ModDB")
	if err == nil && info.Name == "" {
		info.Name = plugin.Text(string(m[2])) // the mirrors do not tell it
	}
	return site + mirror, info, err
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, info, err := h.file(ctx, link)
	return plugin.OfflineInfo(info, err)
}

// Resolve returns the mirror that serves the file.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	direct, info, err := h.file(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	return plugin.Delivery{URL: direct, Filename: info.Name, Size: info.Size}, nil
}

// AccountInfo: ModDB works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "ModDB works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
