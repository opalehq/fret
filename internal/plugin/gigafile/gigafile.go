// Package gigafile is the GigaFile carrier (gigafile.nu), a Japanese service for sending files.
//
// The page of a link sets the cookie its server asks for before it delivers. A link holding
// several files is delivered whole, as the zip archive the site makes of them.
package gigafile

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

var (
	hostRe = regexp.MustCompile(`^\d+\.gigafile\.nu$`)
	pathRe = regexp.MustCompile(`^/(\d{4}-[a-z0-9]{20,})/?$`)
	fileRe = regexp.MustCompile(`var file = "([\w-]+)"`)
	sizeRe = regexp.MustCompile(`var size = (\d+)`)
	nameRe = regexp.MustCompile(`(?s)<span[^>]*\bid="dl"[^>]*>([^<]+)`)
	zipRe  = regexp.MustCompile(`(?s)matomete_zip_filename[^>]*>([^<]+)`)
	keyRe  = regexp.MustCompile(`download(?:_zip)?\('[\w-]+',\s*true`)
)

// Hoster is the GigaFile carrier.
type Hoster struct {
	Base string // "" to use the server of the link
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Web: web} }

func (h *Hoster) Name() string                    { return "gigafile" }
func (h *Hoster) Title() string                   { return "GigaFile" }
func (h *Hoster) Domains() []string               { return []string{"gigafile.nu"} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// Match recognises NN.gigafile.nu/MMDD-ID links.
func (h *Hoster) Match(u *url.URL) bool {
	return hostRe.MatchString(strings.ToLower(u.Hostname())) && pathRe.MatchString(u.Path)
}

type page struct {
	base   string
	file   string
	name   string
	size   int64
	locked bool // needs a download key
	zip    bool // archive of several files
	cookie http.Header
}

func (h *Hoster) open(ctx context.Context, link string) (page, error) {
	u, err := url.Parse(link)
	if err != nil || !h.Match(u) {
		return page{}, plugin.Errorf(plugin.ErrPermanent, "invalid GigaFile link")
	}
	p := page{base: h.Base, size: -1}
	if p.base == "" {
		p.base = "https://" + strings.ToLower(u.Hostname())
	}
	jar, _ := cookiejar.New(nil)
	id := pathRe.FindStringSubmatch(u.Path)[1]
	resp, err := h.Web.Do(ctx, plugin.Request{URL: p.base + "/" + id, Client: &http.Client{Jar: jar, Timeout: 30 * time.Second}})
	if err != nil {
		return page{}, err
	}
	if resp.Status >= 400 && resp.Status != http.StatusNotFound {
		return page{}, plugin.HTTPStatusError(resp.Status, "GigaFile")
	}
	body := string(resp.Body)
	m := fileRe.FindStringSubmatch(body)
	if resp.Status == http.StatusNotFound || !strings.HasSuffix(strings.TrimSuffix(resp.URL.Path, "/"), id) {
		return page{}, plugin.Errorf(plugin.ErrOffline, "GigaFile: file not found or expired") // sent back to the home page
	}
	if m == nil {
		return page{}, plugin.Errorf(plugin.ErrTemporary, "GigaFile: unreadable page")
	}
	p.file = m[1]
	p.zip = strings.Contains(body, "download_zip('"+p.file)
	p.locked = keyRe.MatchString(body)
	re := nameRe
	if p.zip {
		re = zipRe
	}
	if m := re.FindStringSubmatch(body); m != nil {
		p.name = plugin.Text(m[1])
	}
	if m := sizeRe.FindStringSubmatch(body); m != nil && !p.zip {
		p.size, _ = strconv.ParseInt(m[1], 10, 64)
	}
	base, _ := url.Parse(p.base)
	var cookies []string
	for _, c := range jar.Cookies(base) {
		cookies = append(cookies, c.Name+"="+c.Value)
	}
	if len(cookies) > 0 {
		p.cookie = http.Header{"Cookie": {strings.Join(cookies, "; ")}}
	}
	return p, nil
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	p, err := h.open(ctx, link)
	return plugin.OfflineInfo(plugin.FileInfo{Name: p.name, Size: p.size, Online: plugin.Online}, err)
}

// Resolve returns the address that delivers the file, with the cookie of its page.
func (h *Hoster) Resolve(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Delivery, error) {
	p, err := h.open(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	script, q := "/download.php?", url.Values{"file": {p.file}}
	if p.zip {
		script = "/dl_zip.php?"
	}
	if p.locked {
		if password == "" {
			return plugin.Delivery{}, plugin.Errorf(plugin.ErrPassword, "GigaFile: this file needs its download key")
		}
		q.Set("dlkey", password)
	}
	direct := p.base + script + q.Encode()
	info, err := h.Web.FileAt(ctx, plugin.Request{URL: direct, Header: p.cookie}, "GigaFile")
	if err != nil {
		if p.locked && plugin.KindOf(err) == plugin.ErrTemporary {
			return plugin.Delivery{}, plugin.Errorf(plugin.ErrPassword, "GigaFile: wrong download key")
		}
		return plugin.Delivery{}, err
	}
	if info.Name == "" {
		info.Name = p.name
	}
	return plugin.Delivery{URL: direct, Filename: info.Name, Size: info.Size, Header: p.cookie}, nil
}

// AccountInfo: GigaFile works without an account.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "GigaFile works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
