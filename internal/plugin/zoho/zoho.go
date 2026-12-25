// Package zoho is the Zoho WorkDrive carrier, for external share links.
//
// The page of a link opens a session (cookies) and names the shared item, which the API of the
// service then describes. A link opens as a folder; the files are linked as LINK#file=ID and the
// subfolders as LINK#folder=ID.
package zoho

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
	pageSize = 50
	maxPages = 2000 // stops a listing that would never end
)

var (
	hostRe = regexp.MustCompile(`^workdrive\.zoho(?:external|public)\.(?:com|eu|in|com\.au|jp|sa|ca|com\.cn)$`)
	pathRe = regexp.MustCompile(`^/external/([a-f0-9]{64})(?:/download)?/?$`)
	nodeRe = regexp.MustCompile(`^(file|folder)=([a-z0-9]{20,60})$`)
	itemRe = regexp.MustCompile(`^[a-z0-9]{30,45}$`) // the session has a cookie named after the shared item
)

// Hoster is the Zoho WorkDrive carrier.
type Hoster struct {
	Base string // "" to use the site of the link
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Web: web} }

func (h *Hoster) Name() string                    { return "zoho" }
func (h *Hoster) Title() string                   { return "Zoho WorkDrive" }
func (h *Hoster) Domains() []string               { return []string{"zohoexternal.com", "zohopublic.com"} }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

type target struct {
	host, id string
	kind     string // "file" or "folder" for an item of the share, "" for the share itself
	item     string
}

func (t target) link() string { return "https://" + t.host + "/external/" + t.id }

func parse(u *url.URL) (target, bool) {
	host := strings.ToLower(u.Hostname())
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || !hostRe.MatchString(host) {
		return target{}, false
	}
	t := target{host: host, id: m[1]}
	if n := nodeRe.FindStringSubmatch(u.Fragment); n != nil {
		t.kind, t.item = n[1], n[2]
	}
	return t, true
}

// Match recognises workdrive.zohoexternal.com/external/ID links.
func (h *Hoster) Match(u *url.URL) bool { _, ok := parse(u); return ok }

// IsFolder reports links to a share or to one of its folders.
func (h *Hoster) IsFolder(u *url.URL) bool { t, ok := parse(u); return ok && t.kind != "file" }

type item struct {
	ID         string `json:"id"`
	Attributes struct {
		Name    string `json:"name"`
		Folder  bool   `json:"is_folder"`
		Address string `json:"download_url"`
		Rights  struct {
			Download *bool `json:"can_download"`
		} `json:"capabilities"`
		Storage struct {
			Size int64 `json:"size_in_bytes"`
		} `json:"storage_info"`
	} `json:"attributes"`
}

// share is an open share.
type share struct {
	base   string
	client *http.Client
}

func (h *Hoster) call(ctx context.Context, s share, address string, out any) error {
	resp, err := h.Web.Do(ctx, plugin.Request{
		URL: s.base + "/public/api/v1/files/" + address, Client: s.client, Header: http.Header{"Accept": {"application/vnd.api+json"}},
	})
	if err != nil {
		return err
	}
	if resp.Status == http.StatusNotFound || resp.Status == http.StatusUnauthorized {
		return plugin.Errorf(plugin.ErrOffline, "Zoho WorkDrive: this item is no longer shared")
	}
	if resp.Status >= 400 {
		return plugin.HTTPStatusError(resp.Status, "Zoho WorkDrive")
	}
	return resp.DecodeJSON(out)
}

// find opens the share of a link and reads the item it leads to.
func (h *Hoster) find(ctx context.Context, link string) (target, share, item, error) {
	var t target
	ok := false
	if u, err := url.Parse(link); err == nil {
		t, ok = parse(u)
	}
	if !ok {
		return t, share{}, item{}, plugin.Errorf(plugin.ErrPermanent, "invalid Zoho WorkDrive link")
	}
	jar, _ := cookiejar.New(nil)
	s := share{base: h.Base, client: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	if s.base == "" {
		s.base = "https://" + t.host
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: s.base + "/external/" + t.id, Client: s.client})
	if err != nil {
		return t, s, item{}, err
	}
	// The page of a removed link is a 500 error.
	if resp.Status == http.StatusNotFound || resp.Status == http.StatusInternalServerError {
		return t, s, item{}, plugin.Errorf(plugin.ErrOffline, "Zoho WorkDrive: link not found or no longer shared")
	}
	if resp.Status >= 400 {
		return t, s, item{}, plugin.HTTPStatusError(resp.Status, "Zoho WorkDrive")
	}
	if t.item == "" {
		for _, c := range jar.Cookies(resp.URL) {
			if itemRe.MatchString(c.Name) {
				t.item = c.Name
			}
		}
		if t.item == "" {
			return t, s, item{}, plugin.Errorf(plugin.ErrUnsupported, "Zoho WorkDrive: this link asks for a password or an account, which Fret does not handle")
		}
	}
	var a struct {
		Data item `json:"data"`
	}
	err = h.call(ctx, s, t.item, &a)
	return t, s, a.Data, err
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, _, i, err := h.find(ctx, link)
	return plugin.OfflineInfo(plugin.FileInfo{Name: i.Attributes.Name, Size: i.Attributes.Storage.Size, Online: plugin.Online}, err)
}

// Resolve returns the address of the file, which names the share.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	_, s, i, err := h.find(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if i.Attributes.Folder {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "Zoho WorkDrive: this link is not a file")
	}
	u, err := url.Parse(i.Attributes.Address)
	if allowed := i.Attributes.Rights.Download; err != nil || u.Host == "" || allowed != nil && !*allowed {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "Zoho WorkDrive: the owner of this link does not allow downloads")
	}
	d := plugin.Delivery{Filename: i.Attributes.Name, Size: i.Attributes.Storage.Size}
	// The file servers want to know the share. Without its cookie, the address says it.
	for _, c := range s.client.Jar.Cookies(u) {
		if share, ok := strings.CutSuffix(c.Name, "_user_uuid"); ok {
			q := u.Query()
			q.Set("x-cli-msg", `{"linkId":"`+share+`"}`)
			u.RawQuery = q.Encode()
		}
	}
	d.URL = u.String()
	return d, nil
}

// List returns the files of a folder, its subfolders being opened in turn, or the shared file.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	t, s, root, err := h.find(ctx, link)
	if err != nil {
		return plugin.Listing{}, err
	}
	out := plugin.Listing{Name: root.Attributes.Name}
	add := func(i item) {
		e := plugin.Entry{URL: t.link() + "#file=" + i.ID, Name: i.Attributes.Name, Size: i.Attributes.Storage.Size}
		if i.Attributes.Folder {
			e.URL, e.Size, e.Folder = t.link()+"#folder="+i.ID, -1, true
		}
		out.Files = append(out.Files, e)
	}
	if !root.Attributes.Folder {
		out.Name = strings.TrimSuffix(out.Name, path.Ext(out.Name))
		add(root)
		return out, nil
	}
	for n := range maxPages {
		q := url.Values{"page[limit]": {strconv.Itoa(pageSize)}, "page[offset]": {strconv.Itoa(n * pageSize)}}
		var page struct {
			Data []item `json:"data"`
		}
		if err := h.call(ctx, s, t.item+"/files?"+q.Encode(), &page); err != nil {
			return plugin.Listing{}, err
		}
		for _, i := range page.Data {
			add(i)
		}
		if len(page.Data) < pageSize {
			break
		}
	}
	return out, nil
}

// AccountInfo: these links open without an account.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Zoho WorkDrive works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
