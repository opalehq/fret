// Package icedrive is the Icedrive carrier, for public links.
//
// The page of a link names the item it shares; the site's API then gives the direct links of the
// file, or of every file of the folder, without an account. A link opens as a folder; its files
// are linked as /s/ID#FILE.
package icedrive

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

const (
	// DefaultBaseURL is the address of the site.
	DefaultBaseURL = "https://icedrive.net"
	// DefaultAPIURL is the address of its API.
	DefaultAPIURL = "https://apis.icedrive.net/v3/webapp"
)

var (
	pathRe = regexp.MustCompile(`^/s/([A-Za-z0-9]{6,})/?$`)
	fileRe = regexp.MustCompile(`^\d+$`)
	itemRe = regexp.MustCompile(`\[?'((?:file|folder)-\d+)'\]?,\s*'(?:#btn-public-dl|public)'`)
	nameRe = regexp.MustCompile(`(?is)>\s*Filename\s*</p>\s*<p\s+class\s*=\s*"value"\s*>\s*(.*?)\s*<`)
)

// Hoster is the Icedrive carrier.
type Hoster struct {
	Base string
	API  string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster {
	return &Hoster{Base: DefaultBaseURL, API: DefaultAPIURL, Web: web}
}

func (h *Hoster) Name() string                    { return "icedrive" }
func (h *Hoster) Title() string                   { return "Icedrive" }
func (h *Hoster) Domains() []string               { return []string{"icedrive.net"} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// parse returns the share, and the file inside it if the link names one.
func parse(u *url.URL) (id, file string) {
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || !plugin.MatchDomain(u.Hostname(), "icedrive.net") {
		return "", ""
	}
	if fileRe.MatchString(u.Fragment) {
		file = u.Fragment
	}
	return m[1], file
}

// Match recognises /s/ID links.
func (h *Hoster) Match(u *url.URL) bool { id, _ := parse(u); return id != "" }

// IsFolder reports links to a whole share.
func (h *Hoster) IsFolder(u *url.URL) bool { id, file := parse(u); return id != "" && file == "" }

type file struct {
	ID   json.Number `json:"id"`
	Name string      `json:"filename"`
	Size int64       `json:"filesize"`
	Path string      `json:"path"` // folders from the shared one, itself included
	URL  string      `json:"url"`
}

// share reads the page of a link: the name of what it shares, and its files.
func (h *Hoster) share(ctx context.Context, id string) (string, []file, error) {
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/s/" + id})
	switch {
	case err != nil:
		return "", nil, err
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return "", nil, plugin.Errorf(plugin.ErrOffline, "Icedrive: file not found")
	case resp.Status >= 400:
		return "", nil, plugin.HTTPStatusError(resp.Status, "Icedrive")
	}
	m := itemRe.FindSubmatch(resp.Body)
	if m == nil {
		if !nameRe.Match(resp.Body) { // the site shows its home page or a message instead
			return "", nil, plugin.Errorf(plugin.ErrOffline, "Icedrive: this link shares nothing any more")
		}
		return "", nil, plugin.Errorf(plugin.ErrTemporary, "Icedrive: unreadable page")
	}
	name := ""
	if n := nameRe.FindSubmatch(resp.Body); n != nil {
		name = plugin.Text(string(n[1]))
	}
	resp, err = h.Web.Do(ctx, plugin.Request{URL: h.API + "/download-multi?items=" + string(m[1]) + "&public=1"})
	if err != nil {
		return "", nil, err
	}
	if resp.Status >= 400 {
		return "", nil, plugin.HTTPStatusError(resp.Status, "Icedrive")
	}
	var r struct {
		Error   bool   `json:"error"`
		Message string `json:"message"`
		URLs    []file `json:"urls"`
	}
	if err := resp.DecodeJSON(&r); err != nil {
		return "", nil, err
	}
	if r.Error {
		return "", nil, plugin.Errorf(plugin.ErrTemporary, "Icedrive: %s", r.Message)
	}
	return name, r.URLs, nil
}

func open(link string) (id, fileID string, err error) {
	if u, perr := url.Parse(link); perr == nil {
		id, fileID = parse(u)
	}
	if id == "" {
		return "", "", plugin.Errorf(plugin.ErrPermanent, "invalid Icedrive link")
	}
	return id, fileID, nil
}

func (h *Hoster) file(ctx context.Context, link string) (file, error) {
	id, fileID, err := open(link)
	if err != nil {
		return file{}, err
	}
	_, files, err := h.share(ctx, id)
	if err != nil {
		return file{}, err
	}
	for _, f := range files {
		if f.ID.String() == fileID {
			return f, nil
		}
	}
	return file{}, plugin.Errorf(plugin.ErrOffline, "Icedrive: this file is no longer shared")
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	f, err := h.file(ctx, link)
	return plugin.OfflineInfo(plugin.FileInfo{Name: f.Name, Size: f.Size, Online: plugin.Online}, err)
}

// Resolve returns the temporary link of the file.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	f, err := h.file(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if f.URL == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "Icedrive did not return a link")
	}
	return plugin.Delivery{URL: f.URL, Filename: f.Name, Size: f.Size}, nil
}

// List returns every file of the share, subfolders included.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	id, _, err := open(link)
	if err != nil {
		return plugin.Listing{}, err
	}
	name, files, err := h.share(ctx, id)
	if err != nil {
		return plugin.Listing{}, err
	}
	out := plugin.Listing{Name: name}
	if len(files) == 1 && files[0].Name == name {
		out.Name = strings.TrimSuffix(name, path.Ext(name))
	}
	for _, f := range files {
		_, dir, _ := strings.Cut(strings.Trim(f.Path, "/"), "/") // the first one is the shared folder
		out.Files = append(out.Files, plugin.Entry{URL: DefaultBaseURL + "/s/" + id + "#" + f.ID.String(), Name: f.Name, Size: f.Size, Dir: dir})
	}
	return out, nil
}

// AccountInfo: Icedrive works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Icedrive works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
