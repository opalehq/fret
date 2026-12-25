// Package docdroid is the DocDroid carrier, a document sharing service.
//
// Its public API (https://www.docdroid.com/api) describes a document. The page of the
// document carries a signed download link, when its owner allows downloads.
package docdroid

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

var (
	domains = []string{"docdroid.com", "docdroid.net", "docdro.id"}
	pathRe  = regexp.MustCompile(`^/([A-Za-z0-9]{4,8})(?:/[^/]*)?/?$`)
	idRe    = regexp.MustCompile(`[A-Z0-9]`)
	linkRe  = regexp.MustCompile(`href="(https?://[^"]+/file/download/[^"]+[?&;]s=[^"]+)"`)
)

// Hoster is the DocDroid carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: "https://www.docdroid.com", Web: web} }

func (h *Hoster) Name() string                    { return "docdroid" }
func (h *Hoster) Title() string                   { return "DocDroid" }
func (h *Hoster) Domains() []string               { return []string{"docdroid.com", "docdroid.net", "docdro.id"} }
func (h *Hoster) FreeSlots() int                  { return 3 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// AccountInfo: DocDroid works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "DocDroid works without an account")
}

// parse returns the ID of a document. IDs mix cases and digits, unlike the pages of the site.
func parse(u *url.URL) string {
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || !idRe.MatchString(m[1]) {
		return ""
	}
	for _, d := range domains {
		if plugin.MatchDomain(u.Hostname(), d) {
			return m[1]
		}
	}
	return ""
}

// Match recognises docdroid.com/ID/name and docdro.id/ID links.
func (h *Hoster) Match(u *url.URL) bool { return parse(u) != "" }

type document struct {
	Data struct {
		Filename      string `json:"filename"`
		AllowDownload *bool  `json:"allow_download"`
	} `json:"data"`
}

func failure(status int) error {
	switch {
	case status == http.StatusNotFound || status == http.StatusGone:
		return plugin.Errorf(plugin.ErrOffline, "DocDroid: document not found")
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return plugin.Errorf(plugin.ErrUnsupported, "DocDroid: this document is private or asks for a password")
	case status >= 400:
		return plugin.HTTPStatusError(status, "DocDroid")
	}
	return nil
}

// read asks the API about a document.
func (h *Hoster) read(ctx context.Context, link string) (string, document, error) {
	id := ""
	if u, err := url.Parse(link); err == nil {
		id = parse(u)
	}
	if id == "" {
		return "", document{}, plugin.Errorf(plugin.ErrPermanent, "invalid DocDroid link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/api/document/" + id, Header: http.Header{"Accept": {"application/json"}}})
	if err == nil {
		err = failure(resp.Status)
	}
	if err != nil {
		return "", document{}, err
	}
	var d document
	return id, d, resp.DecodeJSON(&d)
}

// Check reads the name of the document. DocDroid does not give its size.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, d, err := h.read(ctx, link)
	return plugin.OfflineInfo(plugin.FileInfo{Name: d.Data.Filename, Size: -1, Online: plugin.Online}, err)
}

// Resolve takes the signed link on the page of the document.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	id, d, err := h.read(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if a := d.Data.AllowDownload; a != nil && !*a {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "DocDroid: the owner of this document does not allow downloads")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/" + id + "/document"})
	if err == nil {
		err = failure(resp.Status)
	}
	if err != nil {
		return plugin.Delivery{}, err
	}
	// The original comes first or alone; a document converted to PDF has a second link.
	links := linkRe.FindAllSubmatch(resp.Body, -1)
	if links == nil {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "DocDroid did not give a link")
	}
	direct := plugin.Text(string(links[0][1]))
	for _, m := range links {
		if l := plugin.Text(string(m[1])); strings.HasSuffix(strings.SplitN(l, "?", 2)[0], ext(d.Data.Filename)) {
			direct = l
			break
		}
	}
	return plugin.Delivery{URL: direct, Filename: d.Data.Filename, Size: -1}, nil
}

func ext(name string) string { return name[max(0, strings.LastIndexByte(name, '.')):] }

var _ plugin.Hoster = (*Hoster)(nil)
