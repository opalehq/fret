// Package sharepoint is the SharePoint carrier, for the links open to anyone that organisations
// share from SharePoint and OneDrive for work or school.
//
// Such a link opens a guest session (one cookie) limited to what it shares. A file is then asked
// for by its link, and a folder is read through the REST API of its site: its files are linked as
// LINK#file=PATH and its subfolders as LINK#folder=PATH.
package sharepoint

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

const (
	domain   = "sharepoint.com"
	pageSize = 1000
	maxPages = 1000 // stops a listing that would never end
)

var (
	hostRe = regexp.MustCompile(`^[a-z0-9-]+\.sharepoint\.com$`)
	// /:TYPE:/SCOPE/...: f is a folder, the other types are files (u: any, b: PDF, w: Word...).
	pathRe = regexp.MustCompile(`^/:([a-z]):/[a-z]/[^:]+$`)
	siteRe = regexp.MustCompile(`^/(?:personal|sites|teams)/[^/]+`)
)

// Hoster is the SharePoint carrier.
type Hoster struct {
	Base string // "" to use the site of the link
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Web: web} }

func (h *Hoster) Name() string                    { return "sharepoint" }
func (h *Hoster) Title() string                   { return "SharePoint" }
func (h *Hoster) Domains() []string               { return []string{domain} }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

type target struct {
	link   string // the shared link, without its parameters
	path   string // path of the link on its site
	folder bool   // the link is the one of a folder
	kind   string // "file" or "folder" for an item of a shared folder
	item   string // its path on the server
}

func parse(u *url.URL) (target, bool) {
	host := strings.ToLower(u.Hostname())
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || !hostRe.MatchString(host) {
		return target{}, false
	}
	t := target{link: "https://" + host + u.EscapedPath(), path: u.EscapedPath(), folder: m[1] == "f"}
	if kind, item, ok := strings.Cut(u.Fragment, "="); ok && t.folder && (kind == "file" || kind == "folder") && strings.HasPrefix(item, "/") {
		t.kind, t.item = kind, item
	}
	return t, true
}

// Match recognises the sharing links of SharePoint: NAME.sharepoint.com/:TYPE:/...
func (h *Hoster) Match(u *url.URL) bool { _, ok := parse(u); return ok }

// IsFolder reports links to a shared folder or to one of its subfolders.
func (h *Hoster) IsFolder(u *url.URL) bool {
	t, ok := parse(u)
	return ok && t.folder && t.kind != "file"
}

// session is the guest session a link opened.
type session struct {
	client *http.Client
	page   *plugin.Response // what the link led to
}

// cookie is the header that carries the session.
func (s session) cookie(address string) http.Header {
	u, err := url.Parse(address)
	if err != nil {
		return nil
	}
	var all []string
	for _, c := range s.client.Jar.Cookies(u) {
		all = append(all, c.Name+"="+c.Value)
	}
	if len(all) == 0 {
		return nil
	}
	return http.Header{"Cookie": {strings.Join(all, "; ")}}
}

// open follows a link, with its password if it has one.
func (h *Hoster) open(ctx context.Context, link, password string) (target, session, error) {
	var t target
	ok := false
	if u, err := url.Parse(link); err == nil {
		t, ok = parse(u)
	}
	if !ok {
		return t, session{}, plugin.Errorf(plugin.ErrPermanent, "invalid SharePoint link")
	}
	address := t.link
	if h.Base != "" {
		address = h.Base + t.path
	}
	if !t.folder {
		address += "?download=1"
	}
	jar, _ := cookiejar.New(nil)
	s := session{client: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: address, Client: s.client, SkipFile: true})
	if err != nil {
		return t, s, err
	}
	if f, ok := passwordForm(resp); ok {
		if password == "" {
			return t, s, plugin.Errorf(plugin.ErrPassword, "SharePoint: this link needs a password")
		}
		form := url.Values{}
		for k, v := range f.Inputs {
			form.Set(k, v)
		}
		form.Del("btnSubmitPassword") // its script names itself in __EVENTTARGET
		form.Set("txtPassword", password)
		form.Set("__EVENTTARGET", "btnSubmitPassword")
		to, err := resp.URL.Parse(f.Action)
		if err != nil || to.Host != resp.URL.Host {
			return t, s, plugin.Errorf(plugin.ErrTemporary, "SharePoint: unexpected password page")
		}
		if resp, err = h.Web.Do(ctx, plugin.Request{URL: to.String(), Form: form, Client: s.client, SkipFile: true}); err != nil {
			return t, s, err
		}
		if _, again := passwordForm(resp); again {
			return t, s, plugin.Errorf(plugin.ErrPassword, "SharePoint: wrong password")
		}
	}
	s.page = resp
	switch {
	case strings.HasPrefix(resp.URL.Hostname(), "login."), resp.Status == http.StatusForbidden, resp.Status == http.StatusUnauthorized:
		return t, s, plugin.Errorf(plugin.ErrUnsupported, "SharePoint: this link is only open to the members of an organisation")
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return t, s, plugin.Errorf(plugin.ErrOffline, "SharePoint: link not found or no longer shared")
	case resp.Status >= 400:
		return t, s, plugin.HTTPStatusError(resp.Status, "SharePoint")
	case pathRe.MatchString(resp.URL.Path) && !plugin.IsFile(resp.Header):
		// The link stays on itself with a page that says, in the language of its owner, that it
		// was removed, expired or blocked.
		return t, s, plugin.Errorf(plugin.ErrOffline, "SharePoint: this link was removed or has expired")
	}
	return t, s, nil
}

func passwordForm(r *plugin.Response) (plugin.Form, bool) {
	for _, f := range plugin.Forms(string(r.Body)) {
		if _, ok := f.Inputs["txtPassword"]; ok {
			return f, true
		}
	}
	return plugin.Form{}, false
}

// site is the address of the site that holds the shared folder.
func (s session) site() string {
	u := s.page.URL
	return u.Scheme + "://" + u.Host + (&url.URL{Path: siteRe.FindString(u.Path)}).EscapedPath()
}

// quoted writes a path in a call of the REST API.
func quoted(p string) string {
	return "(DecodedUrl='" + url.PathEscape(strings.ReplaceAll(p, "'", "''")) + "')"
}

type item struct {
	Name   string `json:"Name"`
	Path   string `json:"ServerRelativeUrl"`
	Length string `json:"Length"`
}

func (i item) size() int64 {
	if n, err := strconv.ParseInt(i.Length, 10, 64); err == nil {
		return n
	}
	return -1
}

// call reads an answer of the REST API of the site.
func (h *Hoster) call(ctx context.Context, s session, address string, out any) error {
	resp, err := h.Web.Do(ctx, plugin.Request{
		URL: s.site() + "/_api/web/" + address, Client: s.client,
		Header: http.Header{"Accept": {"application/json;odata=nometadata"}},
	})
	if err != nil {
		return err
	}
	if resp.Status == http.StatusNotFound {
		return plugin.Errorf(plugin.ErrOffline, "SharePoint: this item is no longer shared")
	}
	if resp.Status >= 400 {
		return plugin.HTTPStatusError(resp.Status, "SharePoint")
	}
	return resp.DecodeJSON(out)
}

// deliver finds the file a link leads to.
func (h *Hoster) deliver(ctx context.Context, link, password string) (plugin.Delivery, error) {
	t, s, err := h.open(ctx, link, password)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if t.kind == "file" {
		var i item
		if err := h.call(ctx, s, "GetFileByServerRelativePath"+quoted(t.item)+"?$select=Name,Length", &i); err != nil {
			return plugin.Delivery{}, err
		}
		direct := s.site() + "/_layouts/15/download.aspx?SourceUrl=" + url.QueryEscape(t.item)
		return plugin.Delivery{URL: direct, Filename: i.Name, Size: i.size(), Header: s.cookie(direct)}, nil
	}
	if t.folder || !plugin.IsFile(s.page.Header) {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "SharePoint: this link is not a file")
	}
	direct := s.page.URL.String()
	d := plugin.Delivery{URL: direct, Filename: plugin.DispositionName(s.page.Header), Size: -1, Header: s.cookie(direct)}
	if n, err := strconv.ParseInt(s.page.Header.Get("Content-Length"), 10, 64); err == nil {
		d.Size = n
	}
	return d, nil
}

// Check reads the name and weight of the file; those of a protected one stay unknown.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	d, err := h.deliver(ctx, link, "")
	if plugin.KindOf(err) == plugin.ErrPassword {
		return plugin.FileInfo{Size: -1, Online: plugin.Online}, nil
	}
	return plugin.OfflineInfo(plugin.FileInfo{Name: d.Filename, Size: d.Size, Online: plugin.Online}, err)
}

// Resolve returns the address of the file, which answers to the guest session.
func (h *Hoster) Resolve(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Delivery, error) {
	return h.deliver(ctx, link, password)
}

// List returns the files of a folder, its subfolders being opened in turn.
func (h *Hoster) List(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Listing, error) {
	t, s, err := h.open(ctx, link, password)
	if err != nil {
		return plugin.Listing{}, err
	}
	folder := t.item
	if folder == "" {
		q := s.page.URL.Query()
		if folder = q.Get("id"); folder == "" {
			folder = q.Get("RootFolder")
		}
	}
	if !strings.HasPrefix(folder, "/") {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrTemporary, "SharePoint did not open the folder")
	}
	out := plugin.Listing{Name: path.Base(folder)}
	for _, kind := range []string{"folder", "file"} {
		set, fields := "Folders", "Name,ServerRelativeUrl"
		if kind == "file" {
			set, fields = "Files", "Name,ServerRelativeUrl,Length"
		}
		for n := range maxPages {
			var page struct {
				Value []item `json:"value"`
			}
			address := "GetFolderByServerRelativePath" + quoted(folder) + "/" + set + "?$select=" + fields +
				"&$top=" + strconv.Itoa(pageSize) + "&$skip=" + strconv.Itoa(n*pageSize)
			if err := h.call(ctx, s, address, &page); err != nil {
				return plugin.Listing{}, err
			}
			for _, i := range page.Value {
				// url.URL escapes the path in the fragment.
				to := t.link + "#" + (&url.URL{Fragment: kind + "=" + i.Path}).EscapedFragment()
				out.Files = append(out.Files, plugin.Entry{URL: to, Name: i.Name, Size: i.size(), Folder: kind == "folder"})
			}
			if len(page.Value) < pageSize {
				break
			}
		}
	}
	return out, nil
}

// AccountInfo: these links open without an account.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "SharePoint works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
