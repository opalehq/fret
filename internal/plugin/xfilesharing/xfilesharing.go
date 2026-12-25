// Package xfilesharing is the carrier of the sites that run the XFileSharing script.
//
// These sites share one engine: a page describes the file, one or two forms ("download1",
// "download2") lead to its link, after a countdown. They have no public API, so the pages are read.
// Each site is a carrier of its own (see Sites), listed only once its free downloads were seen to
// work without a captcha: Fret never answers one, and says so when a site starts asking.
package xfilesharing

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// Site is a site that runs the script.
type Site struct {
	Name    string // carrier identifier
	Title   string
	Domains []string // the first one is where pages are asked for
}

// Sites are the supported sites.
var Sites = []Site{
	{"apkadmin", "APKadmin", []string{"apkadmin.com"}},
	{"dosya", "Dosya.co", []string{"dosya.co"}},
	{"downloadwella", "DownloadWella", []string{"downloadwella.com"}},
	{"hotlink", "Hotlink.cc", []string{"hotlink.cc"}},
	{"modsbase", "ModsBase", []string{"modsbase.com"}},
	{"sendnow", "Send.now", []string{"send.now", "send.cm"}},
	{"sharemods", "ShareMods", []string{"sharemods.com"}},
	{"takefile", "TakeFile", []string{"takefile.link"}},
	{"upload42", "Upload42", []string{"upload42.com"}},
	{"wetafiles", "WetaFiles", []string{"wetafiles.com"}},
}

const (
	maxSteps     = 4               // forms followed before giving up
	minCountdown = 3 * time.Second // some sites refuse a form sent back at once, countdown or not
	maxCountdown = 2 * time.Minute // longer waits are left to the queue
)

var (
	pathRe    = regexp.MustCompile(`^/([a-z0-9]{12})(?:/([^/]+))?/?$`)
	scriptRe  = regexp.MustCompile(`(?is)<(script|style)\b.*?</(?:script|style)>|<!--.*?-->`)
	tagRe     = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRe   = regexp.MustCompile(`\s+`)
	formRe    = regexp.MustCompile(`(?is)<form\b.*?</form>`)
	offlineRe = regexp.MustCompile(`(?i)\b(?:file not found|no such file|file (?:was|has been) (?:removed|deleted)|file could not be found|no longer available)`)
	premiumRe = regexp.MustCompile(`(?i)(?:available|only|downloaded) (?:for|by) premium users|upgrade (?:your account|to premium)[^.]{0,20} to download|you can download files up to`)
	waitRe    = regexp.MustCompile(`(?i)you have to wait ((?:\d+ (?:hours?|minutes?|seconds?)[, ]*(?:and )?)+)`)
	longRe    = regexp.MustCompile(`(?i)hour|minute`)
	limitRe   = regexp.MustCompile(`(?i)reached (?:your|the) (?:daily )?download[- ]limit`)
	partRe    = regexp.MustCompile(`(?i)(\d+) (hour|minute|second)`)
	captchaRe = regexp.MustCompile(`(?i)g-recaptcha|h-captcha|cf-turnstile|/captchas?/|solvemedia|enter (?:the )?code|name="code"`)
	countRe   = regexp.MustCompile(`(?is)(?:id="?countdown|class="seconds[^"]*"|id="?countdown_str)[^>]*>(?:<[^>]*>|[^<\d]){0,8}(\d+)`)
	hrefRe    = regexp.MustCompile(`(?i)href="(https?://[^"]+)"`)
	directRe  = regexp.MustCompile(`^/(?:cgi-bin/[a-z0-9]+\.cgi|d|files/\d+)/[a-z0-9]{20,}/`)
	exactRe   = regexp.MustCompile(`[\]>]([^\[\]<>]+) - (\d{4,})(?:\s|\[|'|<)`) // name and size in bytes, in the code offered to forums
	sizeRe    = regexp.MustCompile(`([\d.,]+)\s?([KMGT]i?B)\b[^/]`)
)

// Hoster is the carrier of one site.
type Hoster struct {
	Site
	Base string // https://site
	Web  *plugin.Web
	Wait func(ctx context.Context, d time.Duration) error // countdown, replaced in tests
}

// New creates the carrier of a site.
func New(web *plugin.Web, site Site) *Hoster {
	return &Hoster{Site: site, Base: "https://" + site.Domains[0], Web: web, Wait: plugin.Sleep}
}

// All creates the carriers of every supported site.
func All(web *plugin.Web) []plugin.Hoster {
	out := make([]plugin.Hoster, len(Sites))
	for i, s := range Sites {
		out[i] = New(web, s)
	}
	return out
}

func (h *Hoster) Name() string                    { return h.Site.Name }
func (h *Hoster) Title() string                   { return h.Site.Title }
func (h *Hoster) Domains() []string               { return h.Site.Domains }
func (h *Hoster) FreeSlots() int                  { return 1 } // most of these sites refuse a second free download
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// parse returns the identifier of the file, and its name when the link gives it.
func (h *Hoster) parse(u *url.URL) (id, name string) {
	m := pathRe.FindStringSubmatch(strings.TrimSuffix(strings.TrimSuffix(u.Path, ".html"), ".htm"))
	if m == nil {
		return "", ""
	}
	for _, d := range h.Site.Domains {
		if plugin.MatchDomain(u.Hostname(), d) {
			return m[1], m[2]
		}
	}
	return "", ""
}

// Match recognises site/ID, site/ID/name and site/ID/name.html links.
func (h *Hoster) Match(u *url.URL) bool { id, _ := h.parse(u); return id != "" }

// page is a page of the site.
type page struct {
	url  *url.URL
	html string // without scripts, styles and comments
	text string // what a visitor reads
}

func read(resp *plugin.Response) page {
	p := page{url: resp.URL, html: scriptRe.ReplaceAllString(string(resp.Body), " ")}
	p.text = spaceRe.ReplaceAllString(plugin.Text(tagRe.ReplaceAllString(p.html, " ")), " ")
	return p
}

// refusal tells why a page does not lead further, or nil.
func (h *Hoster) refusal(p page) error {
	if offlineRe.MatchString(p.text) {
		return plugin.Errorf(plugin.ErrOffline, "%s: file not found", h.Title())
	}
	if m := waitRe.FindStringSubmatch(p.text); m != nil {
		var d time.Duration
		for _, part := range partRe.FindAllStringSubmatch(m[1], -1) {
			n, _ := strconv.Atoi(part[1])
			d += time.Duration(n) * map[string]time.Duration{"hour": time.Hour, "minute": time.Minute, "second": time.Second}[strings.ToLower(part[2])]
		}
		return plugin.WaitFor(d, "%s imposes a wait between two free downloads", h.Title())
	}
	if limitRe.MatchString(p.text) {
		return plugin.WaitFor(time.Hour, "%s: the free download limit is reached for now", h.Title())
	}
	if premiumRe.MatchString(p.text) {
		return plugin.Errorf(plugin.ErrPremium, "%s: this file is for premium accounts only", h.Title())
	}
	return nil
}

// open loads the page of a file.
func (h *Hoster) open(ctx context.Context, link string, client *http.Client) (page, string, error) {
	var id, name string
	if u, err := url.Parse(link); err == nil {
		id, name = h.parse(u)
	}
	if id == "" {
		return page{}, "", plugin.Errorf(plugin.ErrPermanent, "invalid %s link", h.Title())
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/" + id, Client: client})
	if err != nil {
		return page{}, "", err
	}
	if resp.Status == http.StatusNotFound || resp.Status == http.StatusGone {
		return page{}, "", plugin.Errorf(plugin.ErrOffline, "%s: file not found", h.Title())
	}
	if resp.Status >= 400 {
		return page{}, "", plugin.HTTPStatusError(resp.Status, h.Title())
	}
	p := read(resp)
	if f, _, ok := next(p); ok && f.Inputs["fname"] != "" {
		name = f.Inputs["fname"]
	}
	return p, name, nil
}

// client is a browser-like session, in English: messages are recognised by their text.
func (h *Hoster) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	if u, err := url.Parse(h.Base); err == nil {
		jar.SetCookies(u, []*http.Cookie{{Name: "lang", Value: "english", Path: "/"}}) //nolint:gosec // language preference
	}
	return &http.Client{Jar: jar, Timeout: 30 * time.Second}
}

// Check reads the name and weight on the page of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	p, name, err := h.open(ctx, link, h.client())
	if err == nil && offlineRe.MatchString(p.text) {
		err = h.refusal(p)
	}
	if err != nil {
		return plugin.OfflineInfo(plugin.FileInfo{}, err)
	}
	info := plugin.FileInfo{Name: name, Size: -1, Online: plugin.Online}
	if m := exactRe.FindStringSubmatch(p.html); m != nil {
		info.Size, _ = strconv.ParseInt(m[2], 10, 64)
		if name == "" {
			info.Name = plugin.Text(m[1])
		}
	} else if m := sizeRe.FindStringSubmatch(p.text); m != nil {
		info.Size = plugin.ParseSize(m[1], m[2])
	}
	return info, nil
}

// next returns the form that leads to the file, and its HTML.
func next(p page) (plugin.Form, string, bool) {
	for _, raw := range formRe.FindAllString(p.html, -1) {
		if f := plugin.Forms(raw); len(f) == 1 && strings.HasPrefix(f[0].Inputs["op"], "download") {
			return f[0], raw, true
		}
	}
	return plugin.Form{}, "", false
}

// direct finds the link of the file in the last page: on a delivery server of the site, or signed
// on a storage service.
func direct(p page) string {
	for _, m := range hrefRe.FindAllStringSubmatch(p.html, -1) {
		link := plugin.Text(m[1])
		if u, err := url.Parse(link); err == nil && isDirect(u) {
			return link
		}
	}
	return ""
}

// isDirect tells the link of a file: on a server of the site, or signed on a storage service.
func isDirect(u *url.URL) bool {
	return directRe.MatchString(u.Path) || u.Query().Get("X-Amz-Signature") != ""
}

// Resolve goes through the forms of the site, countdown included, up to the link of the file.
func (h *Hoster) Resolve(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Delivery, error) {
	client := h.client()
	p, _, err := h.open(ctx, link, client)
	if err != nil {
		return plugin.Delivery{}, err
	}
	// The last form may answer with a redirection to the file, which is not followed: some links
	// serve only once.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for range maxSteps {
		// A page may tell to come back later and still show its form.
		if m := waitRe.FindStringSubmatch(p.text); m != nil && longRe.MatchString(m[1]) {
			return plugin.Delivery{}, h.refusal(p)
		}
		f, raw, ok := next(p)
		if !ok {
			break
		}
		if captchaRe.MatchString(raw) {
			return plugin.Delivery{}, plugin.Errorf(plugin.ErrPremium, "%s asks for a captcha before this download, which Fret does not answer", h.Title())
		}
		if _, asked := f.Inputs["password"]; asked {
			if password == "" {
				return plugin.Delivery{}, plugin.Errorf(plugin.ErrPassword, "%s: this file needs a password", h.Title())
			}
			f.Inputs["password"] = password
		}
		if err := h.countdown(ctx, p, f); err != nil {
			return plugin.Delivery{}, err
		}
		form := url.Values{}
		for k, v := range f.Inputs {
			form.Set(k, v)
		}
		form.Del("method_premium")
		if form.Get("method_free") == "" {
			form.Set("method_free", "Free Download")
		}
		resp, err := h.Web.Do(ctx, plugin.Request{
			URL: p.url.String(), Form: form, Client: client, Header: http.Header{"Referer": {p.url.String()}},
		})
		if err != nil {
			return plugin.Delivery{}, err
		}
		if to, err := resp.URL.Parse(resp.Header.Get("Location")); err == nil && resp.Status >= 300 && resp.Status < 400 {
			if !isDirect(to) {
				return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "%s did not accept the download request", h.Title())
			}
			return delivery(to.String()), nil
		}
		if resp.Status >= 400 {
			return plugin.Delivery{}, plugin.HTTPStatusError(resp.Status, h.Title())
		}
		asked := f.Inputs["password"] != ""
		p = read(resp)
		if to := direct(p); to != "" {
			return delivery(to), nil
		}
		if asked && strings.Contains(strings.ToLower(p.text), "wrong password") {
			return plugin.Delivery{}, plugin.Errorf(plugin.ErrPassword, "%s: wrong password", h.Title())
		}
	}
	if err := h.refusal(p); err != nil {
		return plugin.Delivery{}, err
	}
	return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "%s did not give a link (has its page changed?)", h.Title())
}

// countdown waits as the page asks before its last form.
func (h *Hoster) countdown(ctx context.Context, p page, f plugin.Form) error {
	if f.Inputs["op"] == "download1" {
		return nil
	}
	d := minCountdown
	if m := countRe.FindStringSubmatch(p.html); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			d = max(d, time.Duration(n+1)*time.Second)
		}
	}
	if d > maxCountdown {
		return plugin.WaitFor(d, "%s imposes a wait before this download", h.Title())
	}
	return h.Wait(ctx, d)
}

// delivery names the file as its link does: the servers often announce it without a name.
func delivery(link string) plugin.Delivery {
	d := plugin.Delivery{URL: link, Size: -1, MaxSegments: 1}
	if u, err := url.Parse(link); err == nil && directRe.MatchString(u.Path) {
		d.Filename = path.Base(u.Path)
	}
	return d
}

// AccountInfo: these sites work without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "%s works without an account", h.Title())
}

var _ plugin.Hoster = (*Hoster)(nil)
