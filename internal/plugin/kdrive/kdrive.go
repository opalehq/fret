// Package kdrive is the kDrive carrier (Infomaniak), for shared links.
//
// The service's API opens a share without an account; a protected one trades its password for a
// token. A link opens as a folder; its files are linked as /app/share/DRIVE/ID#file=NODE and its
// subfolders as /app/share/DRIVE/ID#folder=NODE.
package kdrive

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
	domain   = "kdrive.infomaniak.com"
	pageSize = 200
	maxPages = 1000 // stops a listing that would never end
)

var (
	pathRe = regexp.MustCompile(`^/app/share/(\d+)/([a-fA-F0-9-]{36})(?:/|$)`)
	nodeRe = regexp.MustCompile(`^(file|folder)=(\d+)$`)
)

// Hoster is the kDrive carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: "https://" + domain, Web: web} }

func (h *Hoster) Name() string                    { return "kdrive" }
func (h *Hoster) Title() string                   { return "kDrive" }
func (h *Hoster) Domains() []string               { return []string{domain} }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

type target struct {
	drive, id string
	kind      string // "file" or "folder" for a node of the share, "" for the share itself
	node      string
}

func (t target) link() string { return "https://" + domain + "/app/share/" + t.drive + "/" + t.id }

func parse(u *url.URL) (target, bool) {
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || !strings.EqualFold(u.Hostname(), domain) {
		return target{}, false
	}
	t := target{drive: m[1], id: strings.ToLower(m[2])}
	if n := nodeRe.FindStringSubmatch(u.Fragment); n != nil {
		t.kind, t.node = n[1], n[2]
	}
	return t, true
}

// Match recognises kdrive.infomaniak.com/app/share/DRIVE/ID links.
func (h *Hoster) Match(u *url.URL) bool { _, ok := parse(u); return ok }

// IsFolder reports links to a share or to one of its folders.
func (h *Hoster) IsFolder(u *url.URL) bool { t, ok := parse(u); return ok && t.kind != "file" }

// share is an open share.
type share struct {
	address string // after the version of the API
	token   string // "" without a password
	node    string // what the link leads to
}

// query adds the token of a protected share to the parameters of a request.
func (s share) query(q url.Values) string {
	if s.token != "" {
		q.Set("sharelink_token", s.token)
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

// call sends a request and reads the "data" of its answer into out.
func (h *Hoster) call(ctx context.Context, r plugin.Request, out any) error {
	resp, err := h.Web.Do(ctx, r)
	if err != nil {
		return err
	}
	if resp.Status < 400 {
		return resp.DecodeJSON(out)
	}
	var fail struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = resp.DecodeJSON(&fail)
	switch {
	case fail.Error.Code == "password_not_valid":
		return plugin.Errorf(plugin.ErrPassword, "kDrive: this link needs a password")
	case resp.Status == http.StatusNotFound || fail.Error.Code == "link_is_not_valid":
		return plugin.Errorf(plugin.ErrOffline, "kDrive: link not found or no longer shared")
	}
	return plugin.HTTPStatusError(resp.Status, "kDrive")
}

type node struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"` // "dir" or "file"
	Size int64  `json:"size"`
}

// find opens the share of a link and reads the node it leads to.
func (h *Hoster) find(ctx context.Context, link, password string) (target, share, node, error) {
	var t target
	ok := false
	if u, err := url.Parse(link); err == nil {
		t, ok = parse(u)
	}
	if !ok {
		return t, share{}, node{}, plugin.Errorf(plugin.ErrPermanent, "invalid kDrive link")
	}
	s := share{address: "/app/" + t.drive + "/share/" + t.id, node: t.node}
	var root struct {
		Data struct {
			File         int64 `json:"file_id"`
			Blocked      bool  `json:"access_blocked"`
			Capabilities struct {
				Download bool `json:"can_download"`
			} `json:"capabilities"`
		} `json:"data"`
	}
	err := h.call(ctx, plugin.Request{URL: h.Base + "/2" + s.address + "/init"}, &root)
	if plugin.KindOf(err) == plugin.ErrPassword && password != "" {
		var auth struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}
		err = h.call(ctx, plugin.Request{URL: h.Base + "/2" + s.address + "/auth", JSON: map[string]string{"password": password}}, &auth)
		if plugin.KindOf(err) == plugin.ErrPassword {
			return t, s, node{}, plugin.Errorf(plugin.ErrPassword, "kDrive: wrong password")
		}
		if err != nil {
			return t, s, node{}, err
		}
		s.token = auth.Data.Token
		err = h.call(ctx, plugin.Request{
			URL: h.Base + "/2" + s.address + "/init" + s.query(url.Values{}), Header: http.Header{"Sharelink-Token": {s.token}},
		}, &root)
	}
	if err != nil {
		return t, s, node{}, err
	}
	if root.Data.Blocked || !root.Data.Capabilities.Download {
		return t, s, node{}, plugin.Errorf(plugin.ErrUnsupported, "kDrive: the owner of this link does not allow downloads")
	}
	if s.node == "" {
		s.node = strconv.FormatInt(root.Data.File, 10)
	}
	var n struct {
		Data node `json:"data"`
	}
	err = h.call(ctx, plugin.Request{URL: h.Base + "/3" + s.address + "/files/" + s.node + s.query(url.Values{})}, &n)
	return t, s, n.Data, err
}

// Check reads the name and weight of the file; those of a protected one stay unknown.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, _, n, err := h.find(ctx, link, "")
	if plugin.KindOf(err) == plugin.ErrPassword {
		return plugin.FileInfo{Size: -1, Online: plugin.Online}, nil
	}
	return plugin.OfflineInfo(plugin.FileInfo{Name: n.Name, Size: n.Size, Online: plugin.Online}, err)
}

// Resolve returns the address of the file, which redirects to a delivery server.
func (h *Hoster) Resolve(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Delivery, error) {
	_, s, n, err := h.find(ctx, link, password)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if n.Type == "dir" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "kDrive: this link is not a file")
	}
	direct := h.Base + "/2" + s.address + "/files/" + s.node + "/download" + s.query(url.Values{})
	return plugin.Delivery{URL: direct, Filename: n.Name, Size: n.Size}, nil
}

// List returns the files of a folder, its subfolders being opened in turn, or the shared file.
func (h *Hoster) List(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Listing, error) {
	t, s, root, err := h.find(ctx, link, password)
	if err != nil {
		return plugin.Listing{}, err
	}
	out := plugin.Listing{Name: root.Name}
	add := func(n node) {
		id := strconv.FormatInt(n.ID, 10)
		e := plugin.Entry{URL: t.link() + "#file=" + id, Name: n.Name, Size: n.Size}
		if n.Type == "dir" {
			e.URL, e.Size, e.Folder = t.link()+"#folder="+id, -1, true
		}
		out.Files = append(out.Files, e)
	}
	if root.Type != "dir" {
		out.Name = strings.TrimSuffix(root.Name, path.Ext(root.Name))
		add(root)
		return out, nil
	}
	cursor := ""
	for range maxPages {
		q := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page struct {
			Data   []node `json:"data"`
			Cursor string `json:"cursor"`
			More   bool   `json:"has_more"`
		}
		if err := h.call(ctx, plugin.Request{URL: h.Base + "/3" + s.address + "/files/" + s.node + "/files" + s.query(q)}, &page); err != nil {
			return plugin.Listing{}, err
		}
		for _, n := range page.Data {
			add(n)
		}
		if !page.More || page.Cursor == "" {
			break
		}
		cursor = page.Cursor
	}
	return out, nil
}

// AccountInfo: kDrive shares open without an account.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "kDrive works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
