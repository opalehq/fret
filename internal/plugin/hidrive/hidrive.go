// Package hidrive is the HiDrive carrier (IONOS and STRATO), for shared links.
//
// The site's API tells whether a password is needed and serves the files, without an account. A
// file has a link of its own (/lnk/ID); a folder (/share/ID) is read with a temporary token, its
// files being linked as /share/ID#FILE and its subfolders as /share/ID#/path.
package hidrive

import (
	"context"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

const pageSize = 5000

var (
	domains = []string{"my.hidrive.com", "hidrive.ionos.com", "hidrive.strato.com"}
	pathRe  = regexp.MustCompile(`^/(?:lnk|wget)/([A-Za-z0-9]{5,})/?$`)
	dirRe   = regexp.MustCompile(`^/share/([A-Za-z0-9.-]{5,})/?$`)
)

// Hoster is the HiDrive carrier.
type Hoster struct {
	Base string // "" to use the site of the link
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Web: web} }

func (h *Hoster) Name() string                    { return "hidrive" }
func (h *Hoster) Title() string                   { return "HiDrive" }
func (h *Hoster) Domains() []string               { return domains }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// parse returns the site and the share of a link.
func parse(u *url.URL) (host, id string) {
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil {
		m = dirRe.FindStringSubmatch(u.Path)
	}
	if m == nil {
		return "", ""
	}
	for _, d := range domains {
		if plugin.MatchDomain(u.Hostname(), d) {
			return d, m[1]
		}
	}
	return "", ""
}

func inShare(u *url.URL) bool { return dirRe.MatchString(u.Path) }

// Match recognises /lnk/ID and /share/ID links.
func (h *Hoster) Match(u *url.URL) bool { _, id := parse(u); return id != "" }

// IsFolder reports /share/ID links, except those to one file of the folder.
func (h *Hoster) IsFolder(u *url.URL) bool {
	return h.Match(u) && inShare(u) && (u.Fragment == "" || strings.HasPrefix(u.Fragment, "/"))
}

func (h *Hoster) base(host string) string {
	if h.Base != "" {
		return h.Base
	}
	return "https://" + host
}

// share opens a shared folder, and returns its name and the token that reads it.
func (h *Hoster) share(ctx context.Context, base, id, password string) (name, token string, err error) {
	form := url.Values{"id": {id}}
	if password != "" {
		form.Set("password", password)
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: base + "/api/share/token", Form: form})
	switch {
	case err != nil:
		return "", "", err
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return "", "", plugin.Errorf(plugin.ErrOffline, "HiDrive: folder not found")
	case resp.Status == http.StatusUnauthorized || resp.Status == http.StatusForbidden:
		if password == "" {
			return "", "", plugin.Errorf(plugin.ErrPassword, "HiDrive: this folder needs a password")
		}
		return "", "", plugin.Errorf(plugin.ErrPassword, "HiDrive: wrong password")
	case resp.Status >= 400:
		return "", "", plugin.HTTPStatusError(resp.Status, "HiDrive")
	}
	var r struct {
		Token string `json:"access_token"`
		Name  string `json:"root_name"`
	}
	if err := resp.DecodeJSON(&r); err != nil {
		return "", "", err
	}
	if r.Token == "" {
		return "", "", plugin.Errorf(plugin.ErrTemporary, "HiDrive did not open the folder")
	}
	return unescape(r.Name), r.Token, nil
}

// unescape reads a name of the API, which percent-encodes them.
func unescape(s string) string {
	if t, err := url.PathUnescape(s); err == nil {
		return t
	}
	return s
}

func bearer(token string) http.Header { return http.Header{"Authorization": {"Bearer " + token}} }

// List returns the files of a folder, its subfolders being opened in turn.
func (h *Hoster) List(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Listing, error) {
	u, err := url.Parse(link)
	if err != nil || !h.IsFolder(u) {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrPermanent, "invalid HiDrive link")
	}
	host, id := parse(u)
	base := h.base(host)
	name, token, err := h.share(ctx, base, id, password)
	if err != nil {
		return plugin.Listing{}, err
	}
	dir := u.Fragment
	if dir == "" {
		dir = "/"
	} else {
		name = path.Base(dir)
	}
	out := plugin.Listing{Name: name}
	here := "https://" + host + "/share/" + id
	for {
		q := url.Values{
			"path": {dir}, "members": {"all"}, "sort": {"none"}, "limit": {strconv.Itoa(len(out.Files)) + "," + strconv.Itoa(pageSize)},
			"fields": {"members.id,members.name,members.type,members.size"},
		}
		resp, err := h.Web.Do(ctx, plugin.Request{URL: base + "/api/dir?" + q.Encode(), Header: bearer(token)})
		if err != nil {
			return plugin.Listing{}, err
		}
		if resp.Status == http.StatusNotFound {
			return plugin.Listing{}, plugin.Errorf(plugin.ErrOffline, "HiDrive: folder not found")
		}
		if resp.Status >= 400 {
			return plugin.Listing{}, plugin.HTTPStatusError(resp.Status, "HiDrive")
		}
		var r struct {
			Members []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Type string `json:"type"`
				Size int64  `json:"size"`
			} `json:"members"`
		}
		if err := resp.DecodeJSON(&r); err != nil {
			return plugin.Listing{}, err
		}
		for _, m := range r.Members {
			e := plugin.Entry{Name: unescape(m.Name), Size: m.Size}
			if m.Type == "dir" {
				e.Folder, e.Size = true, -1
				e.URL = here + "#" + (&url.URL{Path: path.Join(dir, e.Name)}).EscapedPath()
			} else {
				e.URL = here + "#" + m.ID
			}
			out.Files = append(out.Files, e)
		}
		if len(r.Members) < pageSize {
			return out, nil
		}
	}
}

// member returns the delivery of one file of a folder.
func (h *Hoster) member(ctx context.Context, u *url.URL, password string) (plugin.Delivery, error) {
	host, id := parse(u)
	base := h.base(host)
	_, token, err := h.share(ctx, base, id, password)
	if err != nil {
		return plugin.Delivery{}, err
	}
	d := plugin.Delivery{URL: base + "/api/file?attachment=true&pid=" + url.QueryEscape(u.Fragment), Header: bearer(token)}
	info, err := h.Web.FileAt(ctx, plugin.Request{URL: d.URL, Header: d.Header}, "HiDrive")
	d.Filename, d.Size = info.Name, info.Size
	return d, err
}

// open checks the share, and returns the address that serves its file.
func (h *Hoster) open(ctx context.Context, link, password string) (string, error) {
	u, err := url.Parse(link)
	if err != nil {
		return "", plugin.Errorf(plugin.ErrPermanent, "invalid HiDrive link")
	}
	host, id := parse(u)
	if id == "" {
		return "", plugin.Errorf(plugin.ErrPermanent, "invalid HiDrive link")
	}
	base := h.base(host)
	resp, err := h.Web.Do(ctx, plugin.Request{URL: base + "/api/sharelink/info?id=" + id})
	if err != nil {
		return "", err
	}
	if resp.Status == http.StatusNotFound || resp.Status == http.StatusGone {
		return "", plugin.Errorf(plugin.ErrOffline, "HiDrive: file not found")
	}
	if resp.Status >= 400 {
		return "", plugin.HTTPStatusError(resp.Status, "HiDrive")
	}
	var info struct {
		Password bool `json:"has_password"`
	}
	if err := resp.DecodeJSON(&info); err != nil {
		return "", err
	}
	q := url.Values{"id": {id}}
	if info.Password {
		if password == "" {
			return "", plugin.Errorf(plugin.ErrPassword, "HiDrive: this file needs a password")
		}
		q.Set("password", password)
	}
	return base + "/api/sharelink/download?" + q.Encode(), nil
}

// file reads what the service serves at an address given by open.
func (h *Hoster) file(ctx context.Context, direct string) (plugin.FileInfo, error) {
	info, err := h.Web.FileAt(ctx, plugin.Request{URL: direct}, "HiDrive")
	if plugin.KindOf(err) == plugin.ErrAuth && strings.Contains(direct, "password=") {
		return info, plugin.Errorf(plugin.ErrPassword, "HiDrive: wrong password")
	}
	return info, err
}

// Check reads the name and weight of the file; those of a protected file stay unknown.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	if u, err := url.Parse(link); err == nil && h.Match(u) && inShare(u) {
		d, err := h.member(ctx, u, "")
		if plugin.KindOf(err) == plugin.ErrPassword {
			return plugin.FileInfo{Size: -1, Online: plugin.Online}, nil
		}
		return plugin.OfflineInfo(plugin.FileInfo{Name: d.Filename, Size: d.Size, Online: plugin.Online}, err)
	}
	direct, err := h.open(ctx, link, "")
	if plugin.KindOf(err) == plugin.ErrPassword {
		return plugin.FileInfo{Size: -1, Online: plugin.Online}, nil
	}
	if err != nil {
		return plugin.OfflineInfo(plugin.FileInfo{}, err)
	}
	return plugin.OfflineInfo(h.file(ctx, direct))
}

// Resolve returns the address that serves the file.
func (h *Hoster) Resolve(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Delivery, error) {
	if u, err := url.Parse(link); err == nil && h.Match(u) && inShare(u) {
		return h.member(ctx, u, password)
	}
	direct, err := h.open(ctx, link, password)
	if err != nil {
		return plugin.Delivery{}, err
	}
	info, err := h.file(ctx, direct)
	if err != nil {
		return plugin.Delivery{}, err
	}
	return plugin.Delivery{URL: direct, Filename: info.Name, Size: info.Size}, nil
}

// AccountInfo: HiDrive works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "HiDrive works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
