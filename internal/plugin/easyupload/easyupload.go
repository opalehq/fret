// Package easyupload is the EasyUpload.us carrier.
//
// The page of a file shows a countdown, after which the site creates the link of the file.
package easyupload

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

const (
	domain  = "easyupload.us"
	maxWait = 2 * time.Minute // longer waits are left to the queue
)

var (
	pathRe  = regexp.MustCompile(`^/([A-Za-z0-9]{10,24})(?:/(?:file|preview))?/?$`)
	nameRe  = regexp.MustCompile(`class="filebox-title[^"]*">\s*([^<]+?)\s*<`)
	sizeRe  = regexp.MustCompile(`File size\s*:?\s*</strong>\s*([\d.,]+)\s*([KMGT]?B)`)
	tokenRe = regexp.MustCompile(`csrf-token"\s*content\s*=\s*"([^"]+)"`)
	waitRe  = regexp.MustCompile(`downloadWaitingTime = "(\d+)"`)
)

// Hoster is the EasyUpload.us carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
	Wait func(ctx context.Context, d time.Duration) error // countdown, replaced in tests
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster {
	return &Hoster{Base: "https://" + domain, Web: web, Wait: plugin.Sleep}
}

func (h *Hoster) Name() string                    { return "easyupload" }
func (h *Hoster) Title() string                   { return "EasyUpload.us" }
func (h *Hoster) Domains() []string               { return []string{domain} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

func parse(u *url.URL) string {
	if m := pathRe.FindStringSubmatch(u.Path); m != nil && plugin.MatchDomain(u.Hostname(), domain) {
		return m[1]
	}
	return ""
}

// Match recognises easyupload.us/ID/file links.
func (h *Hoster) Match(u *url.URL) bool { return parse(u) != "" }

// open reads the page of a file.
func (h *Hoster) open(ctx context.Context, link string, client *http.Client) (string, string, plugin.FileInfo, error) {
	id := ""
	if u, err := url.Parse(link); err == nil {
		id = parse(u)
	}
	if id == "" {
		return "", "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrPermanent, "invalid EasyUpload.us link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/" + id + "/file", Client: client})
	if err != nil {
		return "", "", plugin.FileInfo{}, err
	}
	if resp.Status == http.StatusNotFound || resp.Status == http.StatusGone {
		return "", "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrOffline, "EasyUpload.us: file not found")
	}
	if resp.Status >= 400 {
		return "", "", plugin.FileInfo{}, plugin.HTTPStatusError(resp.Status, "EasyUpload.us")
	}
	page := string(resp.Body)
	info := plugin.FileInfo{Size: -1, Online: plugin.Online}
	if m := nameRe.FindStringSubmatch(page); m != nil {
		info.Name = plugin.Text(m[1])
	}
	if m := sizeRe.FindStringSubmatch(page); m != nil {
		info.Size = plugin.ParseSize(m[1], m[2])
	}
	return id, page, info, nil
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, _, info, err := h.open(ctx, link, nil)
	return plugin.OfflineInfo(info, err)
}

// Resolve waits as the page asks, then has the link of the file created.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	id, page, info, err := h.open(ctx, link, client)
	if err != nil {
		return plugin.Delivery{}, err
	}
	token := tokenRe.FindStringSubmatch(page)
	if token == nil {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "EasyUpload.us: unreadable page")
	}
	wait := time.Second
	if m := waitRe.FindStringSubmatch(page); m != nil {
		n, _ := strconv.Atoi(m[1])
		wait += time.Duration(n) * time.Second
	}
	if wait > maxWait {
		return plugin.Delivery{}, plugin.WaitFor(wait, "EasyUpload.us imposes a wait before this download")
	}
	if err := h.Wait(ctx, wait); err != nil {
		return plugin.Delivery{}, err
	}
	resp, err := h.Web.Do(ctx, plugin.Request{
		Method: http.MethodPost, URL: h.Base + "/" + id + "/download/create", Client: client,
		Header: http.Header{"X-Csrf-Token": {plugin.Text(token[1])}, "X-Requested-With": {"XMLHttpRequest"}},
	})
	if err != nil {
		return plugin.Delivery{}, err
	}
	if resp.Status >= 400 {
		return plugin.Delivery{}, plugin.HTTPStatusError(resp.Status, "EasyUpload.us")
	}
	var a struct {
		Link string `json:"download_link"`
	}
	if err := resp.DecodeJSON(&a); err != nil {
		return plugin.Delivery{}, err
	}
	if !strings.HasPrefix(a.Link, "http") {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "EasyUpload.us did not give a link")
	}
	// The size of the page is rounded: the transfer reads the exact one.
	return plugin.Delivery{URL: a.Link, Filename: info.Name, Size: -1, MaxSegments: 1}, nil
}

// AccountInfo: EasyUpload.us works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "EasyUpload.us works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
