// Package sfile is the Sfile carrier, a file sharing site from Indonesia.
//
// It has no public API: the page of a file leads to a second page, whose button holds the
// temporary link. The second page only answers within the session the first one opens.
package sfile

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the address of the site.
const DefaultBaseURL = "https://sfile.co"

var (
	domains = []string{"sfile.co", "sfile.mobi"}
	pathRe  = regexp.MustCompile(`^/([A-Za-z0-9]{8,16})/?$`)
	nextRe  = regexp.MustCompile(`data-dw-url="[^"]*(/download/[A-Za-z0-9]+\?fid=[^"]+)"`)
	// The address is written in a script, with its slashes escaped.
	buttonRe = regexp.MustCompile(`downloadButton\.href\s*=\s*("https?:[^"]+/download\\?/\d+[^"]+")`)
)

// Hoster is the Sfile carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: DefaultBaseURL, Web: web} }

func (h *Hoster) Name() string                    { return "sfile" }
func (h *Hoster) Title() string                   { return "Sfile" }
func (h *Hoster) Domains() []string               { return domains }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// Match recognises /ID links.
func (h *Hoster) Match(u *url.URL) bool {
	return (plugin.MatchDomain(u.Hostname(), domains[0]) || plugin.MatchDomain(u.Hostname(), domains[1])) && pathRe.MatchString(u.Path)
}

func (h *Hoster) page(ctx context.Context, client *http.Client, address string) ([]byte, error) {
	resp, err := h.Web.Do(ctx, plugin.Request{URL: address, Client: client})
	switch {
	case err != nil:
		return nil, err
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return nil, plugin.Errorf(plugin.ErrOffline, "Sfile: file not found")
	case resp.Status >= 400:
		return nil, plugin.HTTPStatusError(resp.Status, "Sfile")
	}
	return resp.Body, nil
}

func (h *Hoster) file(ctx context.Context, link string) (string, plugin.FileInfo, error) {
	none := plugin.FileInfo{}
	u, err := url.Parse(link)
	if err != nil || !h.Match(u) {
		return "", none, plugin.Errorf(plugin.ErrPermanent, "invalid Sfile link")
	}
	jar, _ := cookiejar.New(nil) // never fails without options
	client := &http.Client{Timeout: h.Web.Client.Timeout, Jar: jar}
	body, err := h.page(ctx, client, h.Base+"/"+pathRe.FindStringSubmatch(u.Path)[1])
	if err != nil {
		return "", none, err
	}
	next := nextRe.FindSubmatch(body)
	if next == nil {
		return "", none, plugin.Errorf(plugin.ErrUnsupported, "Sfile: this link does not show a file")
	}
	if body, err = h.page(ctx, client, h.Base+plugin.Text(string(next[1]))); err != nil {
		return "", none, err
	}
	direct := ""
	if m := buttonRe.FindSubmatch(body); m == nil || json.Unmarshal(m[1], &direct) != nil {
		return "", none, plugin.Errorf(plugin.ErrTemporary, "Sfile did not return a link")
	}
	// The button also answers within the session only; it redirects to a server that does not mind.
	resp, err := h.Web.Do(ctx, plugin.Request{URL: direct, Client: client, SkipFile: true})
	if err != nil {
		return "", none, err
	}
	direct = resp.URL.String()
	info, err := h.Web.FileAt(ctx, plugin.Request{URL: direct}, "Sfile")
	return direct, info, err
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, info, err := h.file(ctx, link)
	return plugin.OfflineInfo(info, err)
}

// Resolve returns the temporary link of the file.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	direct, info, err := h.file(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	return plugin.Delivery{URL: direct, Filename: info.Name, Size: info.Size}, nil
}

// AccountInfo: Sfile works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Sfile works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
