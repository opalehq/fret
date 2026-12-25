// Package stackstorage is the STACK carrier (TransIP and team.blue), for shared links.
//
// Every customer has their own subdomain. The site's API opens a share, with its password if it has
// one, and gives a token to read it. A link opens as a folder; its files are linked as
// /s/ID#file=NODE and its subfolders as /s/ID#folder=NODE.
package stackstorage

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

const (
	domain   = "stackstorage.com"
	pageSize = 100
	maxPages = 1000 // stops a listing that would never end
)

var (
	hostRe = regexp.MustCompile(`^[a-z0-9_-]+\.stackstorage\.com$`)
	pathRe = regexp.MustCompile(`^/s/([A-Za-z0-9_-]{8,})/?$`)
	nodeRe = regexp.MustCompile(`^(file|folder)=(\d+)$`)
)

// Hoster is the STACK carrier.
type Hoster struct {
	Base string // "" to use the site of the link
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Web: web} }

func (h *Hoster) Name() string                    { return "stackstorage" }
func (h *Hoster) Title() string                   { return "STACK" }
func (h *Hoster) Domains() []string               { return []string{domain} }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

type target struct {
	host, id string
	kind     string // "file" or "folder" for a node of the share, "" for the share itself
	node     string
}

func (t target) link() string { return "https://" + t.host + "/s/" + t.id }

func parse(u *url.URL) (target, bool) {
	host := strings.ToLower(u.Hostname())
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || !hostRe.MatchString(host) {
		return target{}, false
	}
	t := target{host: host, id: m[1]}
	if n := nodeRe.FindStringSubmatch(u.Fragment); n != nil {
		t.kind, t.node = n[1], n[2]
	}
	return t, true
}

func open(link string) (target, error) {
	if u, err := url.Parse(link); err == nil {
		if t, ok := parse(u); ok {
			return t, nil
		}
	}
	return target{}, plugin.Errorf(plugin.ErrPermanent, "invalid STACK link")
}

// Match recognises NAME.stackstorage.com/s/ID links.
func (h *Hoster) Match(u *url.URL) bool { _, ok := parse(u); return ok }

// IsFolder reports links to a share or to one of its folders.
func (h *Hoster) IsFolder(u *url.URL) bool { t, ok := parse(u); return ok && t.kind != "file" }

// share is an open share.
type share struct {
	api   string
	token http.Header
}

// open gives access to a share. 401 is the answer to a wrong or missing password.
func (h *Hoster) open(ctx context.Context, t target, password string) (share, error) {
	base := h.Base
	if base == "" {
		base = "https://" + t.host
	}
	s := share{api: base + "/api/v2/share/" + t.id}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: s.api, JSON: map[string]string{"password": password}})
	if err != nil {
		return s, err
	}
	switch {
	case resp.Status == http.StatusUnauthorized && password != "":
		return s, plugin.Errorf(plugin.ErrPassword, "STACK: wrong password")
	case resp.Status == http.StatusUnauthorized:
		return s, plugin.Errorf(plugin.ErrPassword, "STACK: this link needs a password")
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return s, plugin.Errorf(plugin.ErrOffline, "STACK: link not found or no longer shared")
	case resp.Status == http.StatusPreconditionFailed:
		return s, plugin.Errorf(plugin.ErrUnsupported, "STACK: this link is only open to some accounts")
	case resp.Status >= 400:
		return s, plugin.HTTPStatusError(resp.Status, "STACK")
	}
	token := resp.Header.Get("X-Sharetoken")
	if token == "" {
		return s, plugin.Errorf(plugin.ErrTemporary, "STACK did not open the link")
	}
	s.token = http.Header{"X-Sharetoken": {token}}
	return s, nil
}

func (h *Hoster) get(ctx context.Context, s share, address string, out any) error {
	resp, err := h.Web.Do(ctx, plugin.Request{URL: s.api + address, Header: s.token})
	if err != nil {
		return err
	}
	if resp.Status == http.StatusNotFound {
		return plugin.Errorf(plugin.ErrOffline, "STACK: this file is no longer shared")
	}
	if resp.Status >= 400 {
		return plugin.HTTPStatusError(resp.Status, "STACK")
	}
	return resp.DecodeJSON(out)
}

type node struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Folder bool   `json:"dir"`
	Size   int64  `json:"size"`
}

// find reads the node a link leads to.
func (h *Hoster) find(ctx context.Context, link, password string) (target, share, node, error) {
	t, err := open(link)
	if err != nil {
		return t, share{}, node{}, err
	}
	s, err := h.open(ctx, t, password)
	if err != nil {
		return t, s, node{}, err
	}
	address := "" // the share itself
	if t.node != "" {
		address = "/nodes/" + t.node
	}
	var n node
	err = h.get(ctx, s, address, &n)
	return t, s, n, err
}

// Check reads the name and weight of the file; those of a protected one stay unknown.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, _, n, err := h.find(ctx, link, "")
	if plugin.KindOf(err) == plugin.ErrPassword {
		return plugin.FileInfo{Size: -1, Online: plugin.Online}, nil
	}
	return plugin.OfflineInfo(plugin.FileInfo{Name: n.Name, Size: n.Size, Online: plugin.Online}, err)
}

// Resolve returns the address of the file, which answers to the token of the share.
func (h *Hoster) Resolve(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Delivery, error) {
	_, s, n, err := h.find(ctx, link, password)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if n.Folder {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "STACK: this link is not a file")
	}
	direct := s.api + "/files/" + strconv.FormatInt(n.ID, 10) + "/download/" + url.PathEscape(n.Name)
	return plugin.Delivery{URL: direct, Filename: n.Name, Size: n.Size, Header: s.token}, nil
}

// List returns the files of a folder, its subfolders being opened in turn, or the shared file.
func (h *Hoster) List(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Listing, error) {
	t, s, root, err := h.find(ctx, link, password)
	if err != nil {
		return plugin.Listing{}, err
	}
	out := plugin.Listing{Name: root.Name}
	add := func(n node) {
		e := plugin.Entry{URL: t.link() + "#file=" + strconv.FormatInt(n.ID, 10), Name: n.Name, Size: n.Size}
		if n.Folder {
			e.URL, e.Size, e.Folder = t.link()+"#folder="+strconv.FormatInt(n.ID, 10), -1, true
		}
		out.Files = append(out.Files, e)
	}
	if !root.Folder {
		out.Name = strings.TrimSuffix(root.Name, path.Ext(root.Name))
		add(root)
		return out, nil
	}
	for range maxPages {
		q := url.Values{
			"parentID": {strconv.FormatInt(root.ID, 10)}, "limit": {strconv.Itoa(pageSize)}, "offset": {strconv.Itoa(len(out.Files))},
		}
		var r struct {
			Nodes []node `json:"nodes"`
			Total int    `json:"total"`
		}
		if err := h.get(ctx, s, "/nodes?"+q.Encode(), &r); err != nil {
			return plugin.Listing{}, err
		}
		for _, n := range r.Nodes {
			add(n)
		}
		if len(r.Nodes) == 0 || len(out.Files) >= r.Total {
			break
		}
	}
	return out, nil
}

// AccountInfo: STACK works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "STACK works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
