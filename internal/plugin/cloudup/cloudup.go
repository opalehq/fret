// Package cloudup is the Cloudup carrier, the file sharing service of Automattic.
//
// The page of a share, called a stream, carries the list of its files with their direct
// links. The page of a single file carries the same list.
package cloudup

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

const domain = "cloudup.com"

var (
	pathRe   = regexp.MustCompile(`^/([ci][A-Za-z0-9_-]{10})/?$`)
	configRe = regexp.MustCompile(`cldup_api_config\s*=\s*`)
)

// Hoster is the Cloudup carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: "https://" + domain, Web: web} }

func (h *Hoster) Name() string                    { return "cloudup" }
func (h *Hoster) Title() string                   { return "Cloudup" }
func (h *Hoster) Domains() []string               { return []string{"cloudup.com"} }
func (h *Hoster) FreeSlots() int                  { return 3 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// AccountInfo: Cloudup works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Cloudup works without an account")
}

type item struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	Direct   string `json:"direct_url"`
}

type stream struct {
	Title     string `json:"title"`
	Protected bool   `json:"protected"`
	Items     []item `json:"items"`
}

func parse(u *url.URL) string {
	if m := pathRe.FindStringSubmatch(u.Path); m != nil && plugin.MatchDomain(u.Hostname(), domain) {
		return m[1]
	}
	return ""
}

// Match recognises cloudup.com/ID links: c for a stream, i for a file.
func (h *Hoster) Match(u *url.URL) bool { return parse(u) != "" }

// IsFolder reports links to a stream.
func (h *Hoster) IsFolder(u *url.URL) bool { return strings.HasPrefix(parse(u), "c") }

// open reads the stream on the page of a link.
func (h *Hoster) open(ctx context.Context, link string) (string, stream, error) {
	id := ""
	if u, err := url.Parse(link); err == nil {
		id = parse(u)
	}
	if id == "" {
		return "", stream{}, plugin.Errorf(plugin.ErrPermanent, "invalid Cloudup link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/" + id})
	if err != nil {
		return "", stream{}, err
	}
	if resp.Status == http.StatusNotFound || resp.Status == http.StatusGone {
		return "", stream{}, plugin.Errorf(plugin.ErrOffline, "Cloudup: file not found")
	}
	if resp.Status >= 400 {
		return "", stream{}, plugin.HTTPStatusError(resp.Status, "Cloudup")
	}
	var config struct {
		Preload map[string]json.RawMessage `json:"preload"`
	}
	loc := configRe.FindIndex(resp.Body)
	if loc == nil || json.NewDecoder(strings.NewReader(string(resp.Body[loc[1]:]))).Decode(&config) != nil {
		return "", stream{}, plugin.Errorf(plugin.ErrTemporary, "Cloudup: unreadable page")
	}
	for path, raw := range config.Preload {
		var s stream
		if strings.HasPrefix(path, "/streams/") && json.Unmarshal(raw, &s) == nil {
			if s.Protected && len(s.Items) == 0 {
				return "", stream{}, plugin.Errorf(plugin.ErrUnsupported, "Cloudup: this share asks for a password, which Fret does not support here")
			}
			return id, s, nil
		}
	}
	return "", stream{}, plugin.Errorf(plugin.ErrTemporary, "Cloudup: unreadable page")
}

// List returns the files of a stream. Its bookmarks and notes are left out.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	_, s, err := h.open(ctx, link)
	if err != nil {
		return plugin.Listing{}, err
	}
	l := plugin.Listing{Name: s.Title}
	for _, it := range s.Items {
		if it.Type == "file" && it.Direct != "" {
			l.Files = append(l.Files, plugin.Entry{URL: "https://" + domain + "/" + it.ID, Name: it.Filename, Size: it.Size})
		}
	}
	return l, nil
}

// file finds the file of an /iID link in its stream.
func (h *Hoster) file(ctx context.Context, link string) (item, error) {
	id, s, err := h.open(ctx, link)
	if err != nil {
		return item{}, err
	}
	for _, it := range s.Items {
		if it.ID == id && it.Direct != "" {
			return it, nil
		}
	}
	return item{}, plugin.Errorf(plugin.ErrOffline, "Cloudup: file not found")
}

// Check reads the name and size of a file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	it, err := h.file(ctx, link)
	return plugin.OfflineInfo(plugin.FileInfo{Name: it.Filename, Size: it.Size, Online: plugin.Online}, err)
}

// Resolve gives the direct link of a file.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	it, err := h.file(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	return plugin.Delivery{URL: it.Direct, Filename: it.Filename, Size: -1}, nil
}

var _ plugin.Hoster = (*Hoster)(nil)
