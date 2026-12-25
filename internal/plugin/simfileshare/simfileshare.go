// Package simfileshare is the SimFileShare carrier, which shares content for The Sims.
//
// A /download/ID/ link serves the file itself; the page of a /folder/ID/ link lists its files.
package simfileshare

import (
	"context"
	"net/http"
	"net/url"
	"regexp"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the address of the site.
const DefaultBaseURL = "https://simfileshare.net"

var (
	pathRe  = regexp.MustCompile(`^/download/(\d+)/?$`)
	dirRe   = regexp.MustCompile(`^/folder/(\d+)/?$`)
	titleRe = regexp.MustCompile(`<h4>\s*Folder:\s*([^<]*)</h4>`)
	rowRe   = regexp.MustCompile(`(?s)<tr>(.*?)</tr>`)
	entryRe = regexp.MustCompile(`<td[^>]*>\s*<a href="/(download|folder)/(\d+)/?"[^>]*>([^<]+)</a>`)
	sizeRe  = regexp.MustCompile(`<td>\s*([\d.,]+)\s*([A-Za-z]+)\s*</td>`)
)

// Hoster is the SimFileShare carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: DefaultBaseURL, Web: web} }

func (h *Hoster) Name() string                    { return "simfileshare" }
func (h *Hoster) Title() string                   { return "SimFileShare" }
func (h *Hoster) Domains() []string               { return []string{"simfileshare.net"} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// Match recognises /download/ID/ and /folder/ID/ links.
func (h *Hoster) Match(u *url.URL) bool {
	return plugin.MatchDomain(u.Hostname(), "simfileshare.net") && (pathRe.MatchString(u.Path) || dirRe.MatchString(u.Path))
}

// IsFolder reports /folder/ID/ links.
func (h *Hoster) IsFolder(u *url.URL) bool { return h.Match(u) && dirRe.MatchString(u.Path) }

func (h *Hoster) file(ctx context.Context, link string) (string, plugin.FileInfo, error) {
	u, err := url.Parse(link)
	if err != nil || !h.Match(u) || h.IsFolder(u) {
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrPermanent, "invalid SimFileShare link")
	}
	direct := h.Base + "/download/" + pathRe.FindStringSubmatch(u.Path)[1] + "/"
	info, err := h.Web.FileAt(ctx, plugin.Request{URL: direct}, "SimFileShare")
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

// List returns the files of a folder, its subfolders being opened in turn.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	u, err := url.Parse(link)
	if err != nil || !h.IsFolder(u) {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrPermanent, "invalid SimFileShare link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/folder/" + dirRe.FindStringSubmatch(u.Path)[1] + "/"})
	if err != nil {
		return plugin.Listing{}, err
	}
	title := titleRe.FindSubmatch(resp.Body)
	switch {
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return plugin.Listing{}, plugin.Errorf(plugin.ErrOffline, "SimFileShare: folder not found")
	case resp.Status >= 400:
		return plugin.Listing{}, plugin.HTTPStatusError(resp.Status, "SimFileShare")
	case title == nil:
		return plugin.Listing{}, plugin.Errorf(plugin.ErrTemporary, "SimFileShare: unreadable folder")
	}
	out := plugin.Listing{Name: plugin.Text(string(title[1]))}
	for _, row := range rowRe.FindAllSubmatch(resp.Body, -1) {
		m := entryRe.FindSubmatch(row[1])
		if m == nil {
			continue
		}
		e := plugin.Entry{URL: DefaultBaseURL + "/" + string(m[1]) + "/" + string(m[2]) + "/", Name: plugin.Text(string(m[3])), Size: -1}
		if e.Folder = string(m[1]) == "folder"; !e.Folder {
			if w := sizeRe.FindSubmatch(row[1]); w != nil {
				e.Size = plugin.ParseSize(string(w[1]), string(w[2])) // rounded by the site
			}
		}
		out.Files = append(out.Files, e)
	}
	return out, nil
}

// AccountInfo: SimFileShare works without an account.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "SimFileShare works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
