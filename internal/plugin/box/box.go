// Package box is the Box carrier (box.com), for links shared with everyone.
//
// The page of a shared folder carries its content as JSON; a file is served by the address behind
// the site's download button. A /s/ link leads to a file or to a folder, which only its page
// tells: it opens as a folder, and a file found there is linked as /s/NAME/file/ID.
package box

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

const maxPages = 1000 // stops a listing that would never end

var (
	pathRe = regexp.MustCompile(`^/(s|v)/([\w-]+)(?:/(file|folder)/(\d+))?/?$`)
	dataRe = regexp.MustCompile(`(?s)Box\.postStreamData\s*=\s*(\{.*?\});\s*</script>`)
	hostRe = regexp.MustCompile(`^(?:[a-z0-9-]+\.)*box\.com$`)
)

// Hoster is the Box carrier.
type Hoster struct {
	Base string // "" to use the site of the link
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Web: web} }

func (h *Hoster) Name() string                    { return "box" }
func (h *Hoster) Title() string                   { return "Box" }
func (h *Hoster) Domains() []string               { return []string{"box.com"} }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

type target struct {
	host string // site of the company that shares, or app.box.com
	kind string // "s" (shared name) or "v" (custom name)
	name string
	file string // ID of a file, "" for a folder or an unknown item
	sub  string // ID of a subfolder
}

func (t target) link() string { return "https://" + t.host + "/" + t.kind + "/" + t.name }

func parse(u *url.URL) (target, bool) {
	host := strings.ToLower(u.Hostname())
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || !hostRe.MatchString(host) {
		return target{}, false
	}
	if host == "box.com" || host == "www.box.com" {
		host = "app.box.com"
	}
	t := target{host: host, kind: m[1], name: m[2]}
	switch m[3] {
	case "file":
		t.file = m[4]
	case "folder":
		t.sub = m[4]
	}
	return t, true
}

func open(link string) (target, error) {
	if u, err := url.Parse(link); err == nil {
		if t, ok := parse(u); ok {
			return t, nil
		}
	}
	return target{}, plugin.Errorf(plugin.ErrPermanent, "invalid Box link")
}

// Match recognises /s/NAME and /v/NAME links, and the files and subfolders inside them.
func (h *Hoster) Match(u *url.URL) bool { _, ok := parse(u); return ok }

// IsFolder reports the links that may lead to a folder.
func (h *Hoster) IsFolder(u *url.URL) bool { t, ok := parse(u); return ok && t.file == "" }

func (h *Hoster) base(t target) string {
	if h.Base != "" {
		return h.Base
	}
	return "https://" + t.host
}

type item struct {
	Type string      `json:"type"` // "file" or "folder"
	ID   json.Number `json:"id"`
	Name string      `json:"name"`
	Size int64       `json:"itemSize"`
}

type data struct {
	Item struct {
		SharedName string      `json:"sharedName"`
		ID         json.Number `json:"itemID"`
		Type       string      `json:"itemType"`
	} `json:"/app-api/enduserapp/shared-item"`
	Folder struct {
		Name  string `json:"currentFolderName"`
		Pages int    `json:"pageCount"`
		Items []item `json:"items"`
	} `json:"/app-api/enduserapp/shared-folder"`
}

// page reads what the site knows about a shared item.
func (h *Hoster) page(ctx context.Context, t target, n int) (data, error) {
	address := h.base(t) + "/" + t.kind + "/" + t.name
	if t.sub != "" {
		address += "/folder/" + t.sub
	}
	if n > 1 {
		address += "?page=" + strconv.Itoa(n)
	}
	var d data
	resp, err := h.Web.Do(ctx, plugin.Request{URL: address})
	if err != nil {
		return d, err
	}
	m := dataRe.FindSubmatch(resp.Body)
	switch {
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return d, plugin.Errorf(plugin.ErrOffline, "Box: file not found")
	case strings.Contains(string(resp.Body), "passwordRequired"):
		return d, plugin.Errorf(plugin.ErrUnsupported, "Box: links with a password are not supported")
	case strings.HasPrefix(resp.URL.Path, "/login") || resp.Status == http.StatusForbidden:
		return d, plugin.Errorf(plugin.ErrUnsupported, "Box: this link is not open to everyone")
	case resp.Status >= 400:
		return d, plugin.HTTPStatusError(resp.Status, "Box")
	case m == nil:
		return d, plugin.Errorf(plugin.ErrTemporary, "Box: unreadable page")
	}
	if err := json.Unmarshal(m[1], &d); err != nil {
		return d, plugin.Errorf(plugin.ErrTemporary, "Box: unreadable page")
	}
	return d, nil
}

// file returns the address that serves a file, which redirects to a temporary one, and what it serves.
func (h *Hoster) file(ctx context.Context, link string) (string, plugin.FileInfo, error) {
	t, err := open(link)
	if err != nil {
		return "", plugin.FileInfo{}, err
	}
	if t.file == "" || t.kind == "v" {
		d, err := h.page(ctx, t, 1)
		if err != nil {
			return "", plugin.FileInfo{}, err
		}
		if t.file == "" {
			if d.Item.Type != "file" {
				return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrUnsupported, "Box: this link is not a file")
			}
			t.file = d.Item.ID.String()
		}
		t.name = d.Item.SharedName
	}
	direct := h.base(t) + "/index.php?rm=box_download_shared_file&shared_name=" + t.name + "&file_id=f_" + t.file
	info, err := h.Web.FileAt(ctx, plugin.Request{URL: direct}, "Box")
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

// List returns the files of a folder, its subfolders being opened in turn, or the file itself.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	t, err := open(link)
	if err != nil {
		return plugin.Listing{}, err
	}
	var out plugin.Listing
	for n := 1; n <= maxPages; n++ {
		d, err := h.page(ctx, t, n)
		if err != nil {
			return plugin.Listing{}, err
		}
		if d.Item.Type == "file" {
			one := t.link() + "/file/" + d.Item.ID.String()
			info, err := h.Check(ctx, one)
			if err != nil {
				return plugin.Listing{}, err
			}
			return plugin.Listing{
				Name:  strings.TrimSuffix(info.Name, path.Ext(info.Name)),
				Files: []plugin.Entry{{URL: one, Name: info.Name, Size: info.Size}},
			}, nil
		}
		out.Name = d.Folder.Name
		for _, it := range d.Folder.Items {
			switch it.Type {
			case "file":
				out.Files = append(out.Files, plugin.Entry{URL: t.link() + "/file/" + it.ID.String(), Name: it.Name, Size: it.Size})
			case "folder":
				out.Files = append(out.Files, plugin.Entry{URL: t.link() + "/folder/" + it.ID.String(), Name: it.Name, Size: -1, Folder: true})
			}
		}
		if n >= d.Folder.Pages {
			break
		}
	}
	return out, nil
}

// AccountInfo: Box works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Box works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
