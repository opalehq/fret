// Package cloudmailru is the Cloud Mail.ru carrier, for public links.
//
// The API of the site needs no account to read a public link. Nothing in a link tells a file from
// a folder: it opens as a folder, and a file found there is linked with the fragment "#file".
package cloudmailru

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

// DefaultBaseURL is the address of the API.
const DefaultBaseURL = "https://cloud.mail.ru/api/v2"

const (
	domain   = "cloud.mail.ru"
	site     = "https://cloud.mail.ru/public/"
	fileMark = "file" // fragment of a link known to be a file
	pageSize = 500
	maxFiles = 100_000 // far above what a shipment takes: stops a listing that would never end
)

var pathRe = regexp.MustCompile(`^/public/([\w-]+/[\w-]+(?:/.+?)?)/?$`)

// Hoster is the Cloud Mail.ru carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: DefaultBaseURL, Web: web} }

func (h *Hoster) Name() string                    { return "cloudmailru" }
func (h *Hoster) Title() string                   { return "Cloud Mail.ru" }
func (h *Hoster) Domains() []string               { return []string{domain} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// weblink returns what the API calls a public link: "XXXX/YYYY", and a path inside it.
func weblink(u *url.URL) string {
	if m := pathRe.FindStringSubmatch(u.Path); m != nil && plugin.MatchDomain(u.Hostname(), domain) {
		return m[1]
	}
	return ""
}

func parse(link string) (string, error) {
	if u, err := url.Parse(link); err == nil {
		if w := weblink(u); w != "" {
			return w, nil
		}
	}
	return "", plugin.Errorf(plugin.ErrPermanent, "invalid Cloud Mail.ru link")
}

// Match recognises /public/XXXX/YYYY links, and paths inside them.
func (h *Hoster) Match(u *url.URL) bool { return weblink(u) != "" }

// IsFolder reports the links that may lead to a folder.
func (h *Hoster) IsFolder(u *url.URL) bool { return weblink(u) != "" && u.Fragment != fileMark }

func (h *Hoster) call(ctx context.Context, method string, q url.Values, out any) error {
	q.Set("api", "2")
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + method + "?" + q.Encode()})
	switch {
	case err != nil:
		return err
	case resp.Status == http.StatusNotFound:
		return plugin.Errorf(plugin.ErrOffline, "Cloud Mail.ru: file not found")
	case resp.Status == http.StatusForbidden:
		return plugin.Errorf(plugin.ErrUnsupported, "Cloud Mail.ru: this link is not open to everyone")
	case resp.Status >= 400:
		return plugin.HTTPStatusError(resp.Status, "Cloud Mail.ru")
	}
	return resp.DecodeJSON(out)
}

type item struct {
	Type    string `json:"type"` // "file" or "folder"
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Weblink string `json:"weblink"`
}

func (h *Hoster) file(ctx context.Context, link string) (item, error) {
	w, err := parse(link)
	if err != nil {
		return item{}, err
	}
	var r struct {
		Body item `json:"body"`
	}
	if err := h.call(ctx, "/file", url.Values{"weblink": {w}}, &r); err != nil {
		return item{}, err
	}
	if r.Body.Type != "file" {
		return item{}, plugin.Errorf(plugin.ErrUnsupported, "Cloud Mail.ru: this link is not a file")
	}
	r.Body.Weblink = w
	return r.Body, nil
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	f, err := h.file(ctx, link)
	return plugin.OfflineInfo(plugin.FileInfo{Name: f.Name, Size: f.Size, Online: plugin.Online}, err)
}

// Resolve asks which server delivers public files, and builds the address of the file there.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	f, err := h.file(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	var r struct {
		Body struct {
			Get []struct {
				URL string `json:"url"`
			} `json:"weblink_get"`
		} `json:"body"`
	}
	if err := h.call(ctx, "/dispatcher", url.Values{}, &r); err != nil {
		return plugin.Delivery{}, err
	}
	if len(r.Body.Get) == 0 || r.Body.Get[0].URL == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "Cloud Mail.ru did not name a server")
	}
	direct := strings.TrimSuffix(r.Body.Get[0].URL, "/") + "/" + escape(f.Weblink)
	return plugin.Delivery{URL: direct, Filename: f.Name, Size: f.Size}, nil
}

func escape(p string) string { return strings.TrimPrefix((&url.URL{Path: "/" + p}).EscapedPath(), "/") }

// List returns the files of a folder, its subfolders being opened in turn, or the file itself.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	w, err := parse(link)
	if err != nil {
		return plugin.Listing{}, err
	}
	var out plugin.Listing
	for offset := 0; offset < maxFiles; offset += pageSize {
		var r struct {
			Body struct {
				Name string `json:"name"`
				List []item `json:"list"`
			} `json:"body"`
		}
		q := url.Values{"weblink": {w}, "offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(pageSize)}}
		if err := h.call(ctx, "/folder", q, &r); err != nil {
			return plugin.Listing{}, err
		}
		if out.Name = r.Body.Name; out.Name == "/" { // the link is a file, listed in a nameless folder
			out.Name = ""
			if len(r.Body.List) == 1 {
				out.Name = strings.TrimSuffix(r.Body.List[0].Name, path.Ext(r.Body.List[0].Name))
			}
		}
		for _, it := range r.Body.List {
			if it.Type == "folder" {
				out.Files = append(out.Files, plugin.Entry{URL: site + escape(it.Weblink), Name: it.Name, Size: -1, Folder: true})
				continue
			}
			out.Files = append(out.Files, plugin.Entry{URL: site + escape(it.Weblink) + "#" + fileMark, Name: it.Name, Size: it.Size})
		}
		if len(r.Body.List) < pageSize {
			break
		}
	}
	return out, nil
}

// AccountInfo: Cloud Mail.ru works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Cloud Mail.ru works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
