// Package yetishare is the carrier of the sites built on YetiShare (https://yetishare.com), a
// script behind many small file hosts. Each site is a carrier of its own, listed in Sites.
//
// The page of a file gives its number, and the panel the site opens for that number holds the
// temporary link of the file, without an account. Some sites show a page with a countdown first.
package yetishare

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// Site is one of the sites built on YetiShare.
type Site struct {
	Name  string
	Title string
	Hosts []string // the first one is asked
	Slots int
}

// Sites are the sites known to give their files to visitors without a captcha.
var Sites = []Site{
	{Name: "bowfile", Title: "BowFile", Hosts: []string{"bowfile.com"}, Slots: 1},
	{Name: "cyberfile", Title: "CyberFile", Hosts: []string{"cyberfile.me", "cyberfile.su", "cyberfile.is"}, Slots: 2},
	{Name: "mediafilecc", Title: "Mediafile.cc", Hosts: []string{"mediafile.cc"}, Slots: 1},
}

var (
	pathRe   = regexp.MustCompile(`^/([A-Za-z0-9]{3,16})(?:/[^/]*)?/?$`)
	numberRe = regexp.MustCompile(`showFileInformation\((\d+)(?:, *(true))?\)`)
	linkRe   = regexp.MustCompile(`openUrl\('(https?://[^']+)'`)
	// The page with a countdown: its length, the page it opens, the name and weight of the file.
	waitRe    = regexp.MustCompile(`var seconds = (\d{1,5});`)
	nextRe    = regexp.MustCompile(`(?:href=|let next = )['"](https?://[^'"\s]+\?pt=[^'"\s]+)['"]`)
	weightRe  = regexp.MustCompile(`>\s*([^<>]+?)\s+\(([\d.,]+) ([KMGT]?B)\)\s*<`)
	captchaRe = regexp.MustCompile(`g-recaptcha|h-captcha|cf-turnstile`)
	// Pages of the script itself, which look like short links.
	pages = map[string]bool{
		"account": true, "ajax": true, "api": true, "assets": true, "contact": true, "error": true, "faq": true, "folder": true,
		"index": true, "login": true, "logout": true, "pricing": true, "privacy": true, "register": true, "shared": true,
		"terms": true, "themes": true, "upgrade": true, "upload": true,
	}
)

// Hoster is the carrier of one site.
type Hoster struct {
	Site Site
	Base string
	Web  *plugin.Web
	Wait func(context.Context, time.Duration) error // sleeps out a countdown, replaced in tests
}

// New creates the carrier of a site.
func New(web *plugin.Web, site Site) *Hoster {
	return &Hoster{Site: site, Base: "https://" + site.Hosts[0], Web: web, Wait: plugin.Sleep}
}

// All returns the carriers of every site.
func All(web *plugin.Web) []plugin.Hoster {
	out := make([]plugin.Hoster, 0, len(Sites))
	for _, s := range Sites {
		out = append(out, New(web, s))
	}
	return out
}

func (h *Hoster) Name() string                    { return h.Site.Name }
func (h *Hoster) Title() string                   { return h.Site.Title }
func (h *Hoster) Domains() []string               { return h.Site.Hosts }
func (h *Hoster) FreeSlots() int                  { return h.Site.Slots }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

func (h *Hoster) id(u *url.URL) string {
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || pages[strings.ToLower(m[1])] {
		return ""
	}
	for _, d := range h.Site.Hosts {
		if plugin.MatchDomain(u.Hostname(), d) {
			return m[1]
		}
	}
	return ""
}

// Match recognises /ID and /ID/name links.
func (h *Hoster) Match(u *url.URL) bool { return h.id(u) != "" }

// maxWait bounds the countdown waited for on the spot.
const maxWait = 3 * time.Minute

// file returns the temporary link of a file, and what the server says of it. With check, a page
// with a countdown is only read: the link stays empty.
func (h *Hoster) file(ctx context.Context, link string, check bool) (string, plugin.FileInfo, error) {
	none := plugin.FileInfo{}
	u, err := url.Parse(link)
	if err != nil || !h.Match(u) {
		return "", none, plugin.Errorf(plugin.ErrPermanent, "invalid %s link", h.Site.Title)
	}
	jar, _ := cookiejar.New(nil) // the countdown is tied to the visit
	client := *h.Web.Client
	client.Jar = jar
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/" + h.id(u), Client: &client})
	switch {
	case err != nil:
		return "", none, err
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return "", none, plugin.Errorf(plugin.ErrOffline, "%s: file not found", h.Site.Title)
	case resp.Status >= 400:
		return "", none, plugin.HTTPStatusError(resp.Status, h.Site.Title)
	case strings.HasPrefix(resp.URL.Path, "/error"):
		return "", none, h.refused(resp.URL.Query().Get("e"))
	}
	if next := nextRe.FindSubmatch(resp.Body); next != nil {
		info := plugin.FileInfo{Size: -1, Online: plugin.Online}
		if w := weightRe.FindSubmatch(resp.Body); w != nil {
			info.Name, info.Size = plugin.Text(string(w[1])), plugin.ParseSize(string(w[2]), string(w[3]))
		}
		if check {
			return "", info, nil
		}
		if resp, err = h.countdown(ctx, &client, resp.Body, plugin.Text(string(next[1]))); err != nil {
			return "", none, err
		}
		if plugin.IsFile(resp.Header) { // some sites lead straight to the file
			direct := resp.URL.String()
			info, err := h.Web.FileAt(ctx, plugin.Request{URL: direct}, h.Site.Title)
			return direct, info, err
		}
	}
	m := numberRe.FindSubmatch(resp.Body)
	if m == nil {
		if captchaRe.Match(resp.Body) {
			return "", none, plugin.Errorf(plugin.ErrUnsupported, "%s asks for a captcha before this file", h.Site.Title)
		}
		return "", none, plugin.Errorf(plugin.ErrUnsupported, "%s: this link does not show a file", h.Site.Title)
	}
	form := url.Values{"u": {string(m[1])}}
	if len(m[2]) > 0 {
		form.Set("p", string(m[2]))
	}
	resp, err = h.Web.Do(ctx, plugin.Request{
		URL: h.Base + "/account/ajax/file_details", Form: form, Client: &client,
		Header: http.Header{"X-Requested-With": {"XMLHttpRequest"}},
	})
	if err != nil {
		return "", none, err
	}
	if resp.Status >= 400 {
		return "", none, plugin.HTTPStatusError(resp.Status, h.Site.Title)
	}
	var panel struct {
		HTML string `json:"html"`
	}
	if err := resp.DecodeJSON(&panel); err != nil {
		return "", none, err
	}
	direct := linkRe.FindStringSubmatch(panel.HTML)
	if direct == nil {
		return "", none, plugin.Errorf(plugin.ErrUnsupported, "%s does not offer this file to visitors", h.Site.Title)
	}
	info, err := h.Web.FileAt(ctx, plugin.Request{URL: direct[1]}, h.Site.Title)
	return direct[1], info, err
}

// countdown waits as long as the page asks, then opens the page it leads to.
func (h *Hoster) countdown(ctx context.Context, client *http.Client, page []byte, next string) (*plugin.Response, error) {
	u, err := url.Parse(next)
	base, _ := url.Parse(h.Base)
	if err != nil || u.Host != base.Host {
		return nil, plugin.Errorf(plugin.ErrTemporary, "%s: unreadable page", h.Site.Title)
	}
	m := waitRe.FindSubmatch(page)
	if m == nil {
		return nil, plugin.Errorf(plugin.ErrTemporary, "%s: unreadable page", h.Site.Title)
	}
	seconds, _ := strconv.Atoi(string(m[1]))
	wait := time.Duration(seconds+1) * time.Second
	if wait > maxWait {
		return nil, plugin.WaitFor(wait, "%s imposes a wait before this download", h.Site.Title)
	}
	if err := h.Wait(ctx, wait); err != nil {
		return nil, err
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: next, Client: client, SkipFile: true})
	if err == nil && resp.Status >= 400 {
		err = plugin.HTTPStatusError(resp.Status, h.Site.Title)
	}
	return resp, err
}

// refused reads the message of the error page.
func (h *Hoster) refused(message string) error {
	low := strings.ToLower(message)
	for _, gone := range []string{"removed", "not found", "deleted", "expired", "no longer"} {
		if strings.Contains(low, gone) {
			return plugin.Errorf(plugin.ErrOffline, "%s: file not found", h.Site.Title)
		}
	}
	return plugin.Errorf(plugin.ErrTemporary, "%s: %s", h.Site.Title, message)
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, info, err := h.file(ctx, link, true)
	return plugin.OfflineInfo(info, err)
}

// Resolve returns the temporary link of the file.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	direct, info, err := h.file(ctx, link, false)
	if err != nil {
		return plugin.Delivery{}, err
	}
	return plugin.Delivery{URL: direct, Filename: info.Name, Size: info.Size}, nil
}

// AccountInfo: these sites work without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "%s works without an account", h.Site.Title)
}

var _ plugin.Hoster = (*Hoster)(nil)
