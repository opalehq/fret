// Package yandexdisk is the Yandex Disk carrier, for public links
// (https://yandex.com/dev/disk-api/doc/en/reference/public).
//
// The public API needs no account. A /d/ link leads to a file or to a folder, which only the API
// tells: it opens as a folder, and a file found there is linked as "/d/ID#/its/path".
package yandexdisk

import (
	"context"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the address of the public resources API.
const DefaultBaseURL = "https://cloud-api.yandex.net/v1/disk/public/resources"

const (
	site     = "https://disk.yandex.com"
	pageSize = 500
	maxFiles = 100_000 // far above what a shipment takes: stops a listing that would never end
)

var (
	hostRe = regexp.MustCompile(`^(?:disk\.(?:360\.)?yandex\.(?:com|com\.tr|ru|by|kz|uz)|yadi\.sk)$`)
	pathRe = regexp.MustCompile(`^/([di])/([\w-]+)(/.*)?$`)
)

// Hoster is the Yandex Disk carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: DefaultBaseURL, Web: web} }

func (h *Hoster) Name() string                    { return "yandexdisk" }
func (h *Hoster) Title() string                   { return "Yandex Disk" }
func (h *Hoster) Domains() []string               { return []string{"disk.yandex.com", "disk.yandex.ru", "yadi.sk"} }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// target is what a link leads to: a public resource, and a path inside it.
type target struct {
	key  string // address of the resource, which the API takes as its key
	path string // "/" for the resource itself
	file bool   // known to be a file
}

func parse(u *url.URL) (target, bool) {
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || !hostRe.MatchString(strings.ToLower(u.Hostname())) {
		return target{}, false
	}
	t := target{key: site + "/" + m[1] + "/" + m[2], path: "/", file: m[1] == "i"}
	if m[3] != "" {
		t.path = path.Clean(m[3])
	}
	if strings.HasPrefix(u.Fragment, "/") {
		t.path, t.file = path.Clean(u.Fragment), true
	}
	return t, true
}

// Match recognises public links: /d/ID, /d/ID/a/folder and /i/ID.
func (h *Hoster) Match(u *url.URL) bool { _, ok := parse(u); return ok }

// IsFolder reports the links that may lead to a folder.
func (h *Hoster) IsFolder(u *url.URL) bool { t, ok := parse(u); return ok && !t.file }

func (h *Hoster) call(ctx context.Context, method string, t target, q url.Values, out any) error {
	q.Set("public_key", t.key)
	q.Set("path", t.path)
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + method + "?" + q.Encode()})
	if err != nil {
		return err
	}
	if resp.Status < 400 {
		return resp.DecodeJSON(out)
	}
	var e struct {
		Error       string `json:"error"`
		Description string `json:"description"`
	}
	_ = resp.DecodeJSON(&e)
	switch {
	case resp.Status == http.StatusNotFound:
		return plugin.Errorf(plugin.ErrOffline, "Yandex Disk: file not found")
	case e.Error == "DiskResourceDownloadLimitExceededError":
		return plugin.WaitFor(time.Hour, "Yandex Disk: this file was downloaded too many times, its owner's limit is reached")
	case e.Description != "" && (resp.Status == http.StatusUnauthorized || resp.Status == http.StatusForbidden):
		return plugin.Errorf(plugin.ErrUnsupported, "Yandex Disk: %s", e.Description)
	}
	return plugin.HTTPStatusError(resp.Status, "Yandex Disk")
}

type resource struct {
	Type string `json:"type"` // "file" or "dir"
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

func (r resource) size() int64 {
	if r.Size > 0 {
		return r.Size
	}
	return -1
}

func (h *Hoster) file(ctx context.Context, link string) (target, resource, error) {
	var t target
	u, err := url.Parse(link)
	ok := err == nil
	if ok {
		t, ok = parse(u)
	}
	if !ok {
		return t, resource{}, plugin.Errorf(plugin.ErrPermanent, "invalid Yandex Disk link")
	}
	var r resource
	if err := h.call(ctx, "", t, url.Values{"fields": {"type,name,path,size"}}, &r); err != nil {
		return t, r, err
	}
	if r.Type != "file" {
		return t, r, plugin.Errorf(plugin.ErrUnsupported, "Yandex Disk: this link is not a file")
	}
	return t, r, nil
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, r, err := h.file(ctx, link)
	if plugin.KindOf(err) == plugin.ErrOffline {
		return plugin.FileInfo{Size: -1, Online: plugin.Offline}, nil
	}
	if err != nil {
		return plugin.FileInfo{}, err
	}
	return plugin.FileInfo{Name: r.Name, Size: r.size(), Online: plugin.Online}, nil
}

// Resolve asks for the direct link of the file.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	t, r, err := h.file(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	var d struct {
		Href string `json:"href"`
	}
	if err := h.call(ctx, "/download", t, url.Values{}, &d); err != nil {
		return plugin.Delivery{}, err
	}
	if d.Href == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "Yandex Disk did not return a link")
	}
	return plugin.Delivery{URL: d.Href, Filename: r.Name, Size: r.size()}, nil
}

// List returns the files of a folder, its subfolders being opened in turn, or the file itself.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	u, err := url.Parse(link)
	if err != nil {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrPermanent, "invalid Yandex Disk link")
	}
	t, ok := parse(u)
	if !ok {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrPermanent, "invalid Yandex Disk link")
	}
	entry := func(r resource) plugin.Entry {
		if r.Type == "dir" {
			return plugin.Entry{URL: t.key + (&url.URL{Path: r.Path}).EscapedPath(), Name: r.Name, Size: -1, Folder: true}
		}
		return plugin.Entry{URL: t.key + "#" + (&url.URL{Fragment: r.Path}).EscapedFragment(), Name: r.Name, Size: r.size()}
	}
	var out plugin.Listing
	for offset := 0; offset < maxFiles; offset += pageSize {
		var r struct {
			resource
			Embedded struct {
				Items []resource `json:"items"`
			} `json:"_embedded"`
		}
		q := url.Values{
			"limit": {strconv.Itoa(pageSize)}, "offset": {strconv.Itoa(offset)},
			"fields": {"type,name,path,size,_embedded.items.type,_embedded.items.name,_embedded.items.path,_embedded.items.size"},
		}
		if err := h.call(ctx, "", t, q, &r); err != nil {
			return plugin.Listing{}, err
		}
		if r.Type == "file" {
			return plugin.Listing{Name: strings.TrimSuffix(r.Name, path.Ext(r.Name)), Files: []plugin.Entry{entry(r.resource)}}, nil
		}
		out.Name = r.Name
		for _, it := range r.Embedded.Items {
			out.Files = append(out.Files, entry(it))
		}
		if len(r.Embedded.Items) < pageSize {
			break
		}
	}
	return out, nil
}

// AccountInfo: Yandex Disk works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Yandex Disk works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
