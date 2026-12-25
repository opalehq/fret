// Package androidfilehost is the AndroidFileHost carrier: the page of a file names it, and the site
// lists the servers ("mirrors") that hold it, with a temporary link on each.
package androidfilehost

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"regexp"

	"github.com/opalehq/fret/internal/plugin"
)

const domain = "androidfilehost.com"

var (
	idRe   = regexp.MustCompile(`^\d{5,30}$`)
	nameRe = regexp.MustCompile(`(?s)<title>\s*(.+?)\s+\|\s+by\s`)
	sizeRe = regexp.MustCompile(`(?s)file-attr-value">\s*([\d.,]+)\s*([KMGT]?B)\s*<`)
)

// Hoster is the AndroidFileHost carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: "https://" + domain, Web: web} }

func (h *Hoster) Name() string                    { return "androidfilehost" }
func (h *Hoster) Title() string                   { return "AndroidFileHost" }
func (h *Hoster) Domains() []string               { return []string{domain} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// AccountInfo: AndroidFileHost works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "AndroidFileHost works without an account")
}

func parse(u *url.URL) string {
	if id := u.Query().Get("fid"); idRe.MatchString(id) && plugin.MatchDomain(u.Hostname(), domain) {
		return id
	}
	return ""
}

// Match recognises androidfilehost.com/?fid=ID links.
func (h *Hoster) Match(u *url.URL) bool { return parse(u) != "" }

func (h *Hoster) open(ctx context.Context, link string) (string, plugin.FileInfo, error) {
	id := ""
	if u, err := url.Parse(link); err == nil {
		id = parse(u)
	}
	if id == "" {
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrPermanent, "invalid AndroidFileHost link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/?fid=" + id})
	if err != nil {
		return "", plugin.FileInfo{}, err
	}
	if resp.Status >= 400 && resp.Status != http.StatusNotFound {
		return "", plugin.FileInfo{}, plugin.HTTPStatusError(resp.Status, "AndroidFileHost")
	}
	name := nameRe.FindSubmatch(resp.Body)
	if name == nil { // an unknown file gets the general title of the site
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrOffline, "AndroidFileHost: file not found")
	}
	info := plugin.FileInfo{Name: plugin.Text(string(name[1])), Size: -1, Online: plugin.Online}
	if m := sizeRe.FindSubmatch(resp.Body); m != nil {
		info.Size = plugin.ParseSize(string(m[1]), string(m[2]))
	}
	return id, info, nil
}

// Check reads the name and weight on the page of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, info, err := h.open(ctx, link)
	return plugin.OfflineInfo(info, err)
}

// Resolve returns the link of the first server that answers with the file.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	id, page, err := h.open(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	resp, err := h.Web.Do(ctx, plugin.Request{
		URL:  h.Base + "/libs/otf/mirrors.otf.php",
		Form: url.Values{"submit": {"submit"}, "action": {"getdownloadmirrors"}, "fid": {id}},
	})
	if err != nil {
		return plugin.Delivery{}, err
	}
	if resp.Status >= 400 {
		return plugin.Delivery{}, plugin.HTTPStatusError(resp.Status, "AndroidFileHost")
	}
	var list struct {
		Mirrors []struct {
			URL string `json:"url"`
		} `json:"MIRRORS"`
	}
	if err := resp.DecodeJSON(&list); err != nil {
		return plugin.Delivery{}, err
	}
	err = plugin.Errorf(plugin.ErrOffline, "AndroidFileHost: no server holds this file any more")
	for _, m := range list.Mirrors {
		if m.URL == "" {
			continue
		}
		var info plugin.FileInfo
		if info, err = h.Web.FileAt(ctx, plugin.Request{URL: m.URL}, "AndroidFileHost"); err == nil {
			return plugin.Delivery{URL: m.URL, Filename: cmp.Or(page.Name, info.Name), Size: info.Size}, nil
		}
	}
	return plugin.Delivery{}, err
}

var _ plugin.Hoster = (*Hoster)(nil)
