// Package archiveorg is the Internet Archive carrier (https://archive.org/developers/md-read.html).
//
// An item page opens as a folder: its files come from the public metadata API. The copies the
// Archive derives from them (thumbnails, other formats) and its own records are left out; a link
// to one of them still downloads.
package archiveorg

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the site address, with the metadata API under /metadata.
const DefaultBaseURL = "https://archive.org"

const (
	pageSize = 1000
	maxFiles = 100_000 // far above what a shipment takes: stops a listing that would never end
)

// Hoster is the Internet Archive carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: DefaultBaseURL, Web: web} }

func (h *Hoster) Name() string                    { return "archiveorg" }
func (h *Hoster) Title() string                   { return "Internet Archive" }
func (h *Hoster) Domains() []string               { return []string{"archive.org"} }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// parse reads /details/ITEM and /download/ITEM[/PATH]. A path that is empty or ends with a slash
// is a folder.
func parse(u *url.URL) (item, file string) {
	host := strings.ToLower(u.Hostname())
	if host != "archive.org" && host != "www.archive.org" { // not the Wayback Machine, nor file servers
		return "", ""
	}
	kind, rest, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	item, file, _ = strings.Cut(rest, "/")
	switch kind {
	case "details":
		return item, "" // what follows is a page or a view of the item
	case "download":
		return item, file
	}
	return "", ""
}

func isFolder(file string) bool { return file == "" || strings.HasSuffix(file, "/") }

// Match recognises item pages and download links.
func (h *Hoster) Match(u *url.URL) bool { item, _ := parse(u); return item != "" }

// IsFolder recognises item pages and the folders of an item.
func (h *Hoster) IsFolder(u *url.URL) bool {
	item, file := parse(u)
	return item != "" && isFolder(file)
}

// address is the download link of a file; a name may hold slashes and any character.
func (h *Hoster) address(item, file string) string {
	parts := strings.Split(file, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return h.Base + "/download/" + url.PathEscape(item) + "/" + strings.Join(parts, "/")
}

// Check asks for the headers of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	d, err := h.Resolve(ctx, link, "", nil)
	if plugin.KindOf(err) == plugin.ErrOffline {
		return plugin.FileInfo{Size: -1, Online: plugin.Offline}, nil
	}
	if err != nil {
		return plugin.FileInfo{}, err
	}
	return plugin.FileInfo{Name: d.Filename, Size: d.Size, Online: plugin.Online}, nil
}

// Resolve returns the download link once the Archive has confirmed the file.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	u, err := url.Parse(link)
	if err != nil {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrPermanent, "invalid Internet Archive link")
	}
	item, file := parse(u)
	if item == "" || isFolder(file) {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrPermanent, "invalid Internet Archive link")
	}
	direct := h.address(item, file)
	resp, err := h.Web.Do(ctx, plugin.Request{Method: http.MethodHead, URL: direct})
	if err != nil {
		return plugin.Delivery{}, err
	}
	switch {
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrOffline, "Internet Archive: file not found")
	case resp.Status == http.StatusUnauthorized || resp.Status == http.StatusForbidden:
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "Internet Archive: this file is not open to downloads")
	case resp.Status >= 400:
		return plugin.Delivery{}, plugin.HTTPStatusError(resp.Status, "Internet Archive")
	}
	return plugin.Delivery{URL: direct, Filename: path.Base(file), Size: size(resp.Header.Get("Content-Length"))}, nil
}

func size(s string) int64 {
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
		return n
	}
	return -1
}

// metadata reads a part of an item's record: {"result":…}, or {"error":…} for an unknown item.
func (h *Hoster) metadata(ctx context.Context, part string, out any) error {
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/metadata/" + part})
	if err != nil {
		return err
	}
	if resp.Status >= 400 {
		return plugin.HTTPStatusError(resp.Status, "Internet Archive")
	}
	var r struct {
		Result json.RawMessage `json:"result"`
	}
	if err := resp.DecodeJSON(&r); err != nil {
		return err
	}
	if len(r.Result) == 0 {
		return plugin.Errorf(plugin.ErrOffline, "Internet Archive: item not found")
	}
	if err := json.Unmarshal(r.Result, out); err != nil {
		return plugin.Errorf(plugin.ErrTemporary, "unexpected answer from the Internet Archive")
	}
	return nil
}

// List returns the files that were put in the item, with their folders.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	u, err := url.Parse(link)
	if err != nil {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrPermanent, "invalid Internet Archive link")
	}
	item, folder := parse(u)
	if item == "" {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrPermanent, "invalid Internet Archive link")
	}
	out := plugin.Listing{Name: item}
	closed := false
	for start := 0; start < maxFiles; start += pageSize {
		var files []struct {
			Name    string `json:"name"`
			Source  string `json:"source"`
			Format  string `json:"format"`
			Size    string `json:"size"`
			Private string `json:"private"`
		}
		q := url.Values{"start": {strconv.Itoa(start)}, "count": {strconv.Itoa(pageSize)}}
		if err := h.metadata(ctx, url.PathEscape(item)+"/files?"+q.Encode(), &files); err != nil {
			return plugin.Listing{}, err
		}
		for _, f := range files {
			name, inside := strings.CutPrefix(f.Name, folder)
			if !inside || name == "" || f.Source != "original" || f.Format == "Metadata" || f.Format == "Item Tile" {
				continue
			}
			if f.Private == "true" {
				closed = true
				continue
			}
			dir := path.Dir(name)
			if dir == "." {
				dir = ""
			}
			out.Files = append(out.Files, plugin.Entry{URL: h.address(item, f.Name), Name: path.Base(name), Size: size(f.Size), Dir: dir})
		}
		if len(files) < pageSize {
			break
		}
	}
	if len(out.Files) == 0 && closed {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrUnsupported, "Internet Archive: the files of this item are not open to downloads")
	}
	var title string // a few items have several: their identifier is kept
	if h.metadata(ctx, url.PathEscape(item)+"/metadata/title", &title) == nil && title != "" && folder == "" {
		out.Name = title
	}
	return out, nil
}

// AccountInfo: the Internet Archive works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "the Internet Archive works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
