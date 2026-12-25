// Package fexnet is the FEX.NET carrier, a file sharing site from Ukraine.
//
// The site's API gives visitors an anonymous token, which reads shared folders and downloads their
// files. A file found in a share is linked as /s/ID#file=FILE and a subfolder as /s/ID#FOLDER, the
// way the site does.
package fexnet

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the address of the API.
const DefaultBaseURL = "https://api.fex.net/api"

const maxPages = 1000 // stops a listing that would never end

var (
	pathRe = regexp.MustCompile(`^/(?:[a-z]{2}/)?s/([a-z0-9]{3,})/?$`)
	idRe   = regexp.MustCompile(`^\d+$`)
)

// Hoster is the FEX.NET carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: DefaultBaseURL, Web: web} }

func (h *Hoster) Name() string                    { return "fexnet" }
func (h *Hoster) Title() string                   { return "FEX.NET" }
func (h *Hoster) Domains() []string               { return []string{"fex.net"} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

type target struct{ share, file, folder string }

func parse(u *url.URL) (target, bool) {
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || !plugin.MatchDomain(u.Hostname(), "fex.net") {
		return target{}, false
	}
	t := target{share: m[1]}
	if id, ok := strings.CutPrefix(u.Fragment, "file="); ok && idRe.MatchString(id) {
		t.file = id
	} else if idRe.MatchString(u.Fragment) {
		t.folder = u.Fragment
	}
	return t, true
}

func open(link string) (target, error) {
	if u, err := url.Parse(link); err == nil {
		if t, ok := parse(u); ok {
			return t, nil
		}
	}
	return target{}, plugin.Errorf(plugin.ErrPermanent, "invalid FEX.NET link")
}

// Match recognises /s/ID links.
func (h *Hoster) Match(u *url.URL) bool { _, ok := parse(u); return ok }

// IsFolder reports links to a share or to one of its folders.
func (h *Hoster) IsFolder(u *url.URL) bool { t, ok := parse(u); return ok && t.file == "" }

func bearer(token string) http.Header { return http.Header{"Authorization": {"Bearer " + token}} }

// token opens an anonymous session, allowed to read a protected share once its password is given.
func (h *Hoster) token(ctx context.Context, share, password string) (string, error) {
	var r struct {
		Token string `json:"token"`
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/v1/anonymous/upload-token"})
	if err != nil {
		return "", err
	}
	if resp.Status >= 400 || resp.DecodeJSON(&r) != nil || r.Token == "" {
		return "", plugin.Errorf(plugin.ErrTemporary, "FEX.NET did not open an anonymous session (HTTP %d)", resp.Status)
	}
	if password == "" {
		return r.Token, nil
	}
	anonymous := r.Token
	resp, err = h.Web.Do(ctx, plugin.Request{
		URL: h.Base + "/v2/file/share/" + share + "/auth", JSON: map[string]string{"password": password}, Header: bearer(anonymous),
	})
	if err != nil {
		return "", err
	}
	if resp.Status >= 500 {
		return "", plugin.HTTPStatusError(resp.Status, "FEX.NET")
	}
	r.Token = ""
	if resp.Status >= 400 || resp.DecodeJSON(&r) != nil || r.Token == "" {
		return "", plugin.Errorf(plugin.ErrPassword, "FEX.NET: wrong password")
	}
	return r.Token, nil
}

func (h *Hoster) call(ctx context.Context, token, address string, out any) error {
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/v2/file/share/" + address, Header: bearer(token)})
	switch {
	case err != nil:
		return err
	case resp.Status == http.StatusUnauthorized || resp.Status == http.StatusForbidden:
		return plugin.Errorf(plugin.ErrPassword, "FEX.NET: this link needs a password")
	case resp.Status == http.StatusBadRequest || resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return plugin.Errorf(plugin.ErrOffline, "FEX.NET: link not found or no longer shared")
	case resp.Status >= 400:
		return plugin.HTTPStatusError(resp.Status, "FEX.NET")
	}
	return resp.DecodeJSON(out)
}

type item struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Folder   bool   `json:"is_dir"`
	Download string `json:"download_url"`
}

func (h *Hoster) file(ctx context.Context, t target, password string) (item, string, error) {
	if t.file == "" {
		return item{}, "", plugin.Errorf(plugin.ErrPermanent, "FEX.NET: this link is not a file")
	}
	token, err := h.token(ctx, t.share, password)
	if err != nil {
		return item{}, "", err
	}
	var r struct {
		File item `json:"file"`
	}
	err = h.call(ctx, token, t.share+"/"+t.file, &r)
	return r.File, token, err
}

// Check reads the name and weight of the file; those of a protected one stay unknown.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	t, err := open(link)
	if err != nil {
		return plugin.FileInfo{}, err
	}
	f, _, err := h.file(ctx, t, "")
	if plugin.KindOf(err) == plugin.ErrPassword {
		return plugin.FileInfo{Size: -1, Online: plugin.Online}, nil
	}
	return plugin.OfflineInfo(plugin.FileInfo{Name: f.Name, Size: f.Size, Online: plugin.Online}, err)
}

// Resolve returns the address of the file. It answers to the anonymous token only, and always
// sends the whole file.
func (h *Hoster) Resolve(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Delivery, error) {
	t, err := open(link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	f, token, err := h.file(ctx, t, password)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if f.Download == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "FEX.NET did not return a link")
	}
	return plugin.Delivery{URL: f.Download, Filename: f.Name, Size: f.Size, Header: bearer(token), NoRanges: true}, nil
}

// List returns the files of a folder, its subfolders being opened in turn.
func (h *Hoster) List(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Listing, error) {
	t, err := open(link)
	if err != nil {
		return plugin.Listing{}, err
	}
	token, err := h.token(ctx, t.share, password)
	if err != nil {
		return plugin.Listing{}, err
	}
	address, children := t.share, "children/"+t.share
	if t.folder != "" {
		address += "/" + t.folder
		children += "/" + t.folder
	}
	var self struct {
		File item `json:"file"`
	}
	if err := h.call(ctx, token, address, &self); err != nil {
		return plugin.Listing{}, err
	}
	out := plugin.Listing{Name: self.File.Name}
	here := "https://fex.net/s/" + t.share + "#"
	for page := 1; page <= maxPages; page++ {
		var r struct {
			Children   []item `json:"children"`
			Pagination struct {
				Pages int `json:"pages"`
			} `json:"pagination"`
		}
		if err := h.call(ctx, token, children+"?page="+strconv.Itoa(page)+"&per_page=50", &r); err != nil {
			return plugin.Listing{}, err
		}
		for _, c := range r.Children {
			id := strconv.FormatInt(c.ID, 10)
			if c.Folder {
				out.Files = append(out.Files, plugin.Entry{URL: here + id, Name: c.Name, Size: -1, Folder: true})
				continue
			}
			out.Files = append(out.Files, plugin.Entry{URL: here + "file=" + id, Name: c.Name, Size: c.Size})
		}
		if page >= r.Pagination.Pages {
			break
		}
	}
	return out, nil
}

// AccountInfo: FEX.NET works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "FEX.NET works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
