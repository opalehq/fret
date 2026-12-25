// Package filesfm is the Files.fm carrier, for public links
// (https://api.files.fm/api/docs/filesfm_api_v2.md).
//
// A file shared by link (/f/ID) is served without an account. The API needs one to list a folder
// (/u/ID), so its files are read from the page.
package filesfm

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the address of the site.
const DefaultBaseURL = "https://files.fm"

var (
	domains = []string{"files.fm", "failiem.lv"}
	pathRe  = regexp.MustCompile(`^/f/([a-z0-9]{6,})/?$`)
	dirRe   = regexp.MustCompile(`^/u/([a-z0-9]{6,})/?$`)
	idRe    = regexp.MustCompile(`^[a-z0-9]{6,}$`)
	filesRe = regexp.MustCompile(`var\s+objFilesData\s*=\s*(\{.*?\});`)
	titleRe = regexp.MustCompile(`<title>\s*([^<]*?)\s*(?:\|[^<|]*)?</title>`)
)

// Hoster is the Files.fm carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: DefaultBaseURL, Web: web} }

func (h *Hoster) Name() string                    { return "filesfm" }
func (h *Hoster) Title() string                   { return "Files.fm" }
func (h *Hoster) Domains() []string               { return domains }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

func ours(u *url.URL) bool {
	return plugin.MatchDomain(u.Hostname(), domains[0]) || plugin.MatchDomain(u.Hostname(), domains[1])
}

func fileID(u *url.URL) string {
	if !ours(u) {
		return ""
	}
	if m := pathRe.FindStringSubmatch(u.Path); m != nil {
		return m[1]
	}
	if id := u.Query().Get("i"); u.Path == "/down.php" && idRe.MatchString(id) {
		return id
	}
	return ""
}

// Match recognises /f/ID and /down.php?i=ID links, and /u/ID folders.
func (h *Hoster) Match(u *url.URL) bool { return fileID(u) != "" || h.IsFolder(u) }

// IsFolder reports /u/ID links.
func (h *Hoster) IsFolder(u *url.URL) bool { return ours(u) && dirRe.MatchString(u.Path) }

// onPageOnly tells whether the site shows the page of a file instead of serving it, as it does
// with some files when nobody comes from that page.
func (h *Hoster) onPageOnly(ctx context.Context, direct string) bool {
	resp, err := h.Web.Do(ctx, plugin.Request{URL: direct, SkipFile: true})
	return err == nil && resp.Status == http.StatusOK && pathRe.MatchString(resp.URL.Path)
}

func (h *Hoster) file(ctx context.Context, link string) (string, plugin.FileInfo, error) {
	u, err := url.Parse(link)
	if err != nil || fileID(u) == "" {
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrPermanent, "invalid Files.fm link")
	}
	direct := h.Base + "/down.php?i=" + fileID(u)
	info, err := h.Web.FileAt(ctx, plugin.Request{URL: direct}, "Files.fm")
	if plugin.KindOf(err) == plugin.ErrTemporary && h.onPageOnly(ctx, direct) {
		err = plugin.Errorf(plugin.ErrUnsupported, "Files.fm only gives this file to visitors of its page: download it there")
	}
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

// List returns the files of a folder.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	u, err := url.Parse(link)
	if err != nil || !h.IsFolder(u) {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrPermanent, "invalid Files.fm link")
	}
	id := dirRe.FindStringSubmatch(u.Path)[1]
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/u/" + id + "?view=gallery&items_only=true&index=0&count=10000"})
	if err != nil {
		return plugin.Listing{}, err
	}
	m := filesRe.FindSubmatch(resp.Body)
	switch {
	case resp.Status == http.StatusNotFound:
		return plugin.Listing{}, plugin.Errorf(plugin.ErrOffline, "Files.fm: folder not found")
	case resp.Status >= 400:
		return plugin.Listing{}, plugin.HTTPStatusError(resp.Status, "Files.fm")
	case m == nil && strings.Contains(string(resp.Body), "upl_passw"):
		return plugin.Listing{}, plugin.Errorf(plugin.ErrUnsupported, "Files.fm: folders with a password are not supported")
	case m == nil:
		return plugin.Listing{}, plugin.Errorf(plugin.ErrOffline, "Files.fm: folder not found or empty")
	}
	var files map[string]struct {
		Hash string      `json:"hash"`
		Name string      `json:"display_name"`
		Size json.Number `json:"size"`
	}
	if err := json.Unmarshal(m[1], &files); err != nil {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrTemporary, "Files.fm: unreadable folder")
	}
	var out plugin.Listing
	if t := titleRe.FindSubmatch(resp.Body); t != nil {
		out.Name = plugin.Text(string(t[1]))
	}
	for _, f := range files {
		if !idRe.MatchString(f.Hash) {
			continue
		}
		size, err := strconv.ParseInt(f.Size.String(), 10, 64)
		if err != nil {
			size = -1
		}
		out.Files = append(out.Files, plugin.Entry{URL: DefaultBaseURL + "/f/" + f.Hash, Name: html.UnescapeString(f.Name), Size: size})
	}
	sort.Slice(out.Files, func(i, j int) bool { return out.Files[i].Name < out.Files[j].Name })
	return out, nil
}

// AccountInfo: Files.fm works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Files.fm works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
