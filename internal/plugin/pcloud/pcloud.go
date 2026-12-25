// Package pcloud is the pCloud carrier, for public links (https://docs.pcloud.com/methods/public_links/).
//
// The API reads a public link and gives temporary direct links, without an account. An account is
// kept either in the United States or in Europe, each region with its own API; the link tells which.
// A link opens as a folder; its files are linked as the public link and "#FILE".
package pcloud

import (
	"context"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

const (
	// DefaultUSURL is the API of the accounts kept in the United States.
	DefaultUSURL = "https://api.pcloud.com"
	// DefaultEUURL is the API of the accounts kept in Europe.
	DefaultEUURL = "https://eapi.pcloud.com"
)

// Results of the API (https://docs.pcloud.com/errors/).
const (
	resultAccessDenied   = 2003
	resultPasswordNeeded = 2258
	resultPasswordWrong  = 1125
	resultInvalidCode    = 7001
	resultDeleted        = 7002
	resultExpired        = 7003
	resultTraffic        = 7005
)

var (
	codeRe = regexp.MustCompile(`^[A-Za-z0-9]{3,}$`)
	fileRe = regexp.MustCompile(`^\d+$`)
)

// Hoster is the pCloud carrier.
type Hoster struct {
	US, EU string
	Web    *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{US: DefaultUSURL, EU: DefaultEUURL, Web: web} }

func (h *Hoster) Name() string  { return "pcloud" }
func (h *Hoster) Title() string { return "pCloud" }
func (h *Hoster) Domains() []string {
	return []string{"pcloud.link", "u.pcloud.com", "e.pcloud.com", "my.pcloud.com"}
}
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

type target struct {
	host, code string
	file       string // a file of the link, "" for all of it
}

func parse(u *url.URL) (target, bool) {
	host := strings.ToLower(u.Hostname())
	switch host {
	case "u.pcloud.link", "e.pcloud.link", "u.pcloud.com", "e.pcloud.com", "my.pcloud.com":
	default:
		return target{}, false
	}
	t := target{host: host, code: u.Query().Get("code")}
	if u.Path != "/publink/show" || !codeRe.MatchString(t.code) {
		return target{}, false
	}
	if fileRe.MatchString(u.Fragment) {
		t.file = u.Fragment
	}
	return t, true
}

// Match recognises /publink/show?code=CODE links.
func (h *Hoster) Match(u *url.URL) bool { _, ok := parse(u); return ok }

// IsFolder reports the links to everything a public link shares.
func (h *Hoster) IsFolder(u *url.URL) bool { t, ok := parse(u); return ok && t.file == "" }

func (h *Hoster) call(ctx context.Context, t target, method, password string, out any) error {
	base := h.US
	if strings.HasPrefix(t.host, "e.") {
		base = h.EU
	}
	q := url.Values{"code": {t.code}}
	if t.file != "" {
		q.Set("fileid", t.file)
	}
	if password != "" {
		q.Set("linkpassword", password)
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: base + "/" + method + "?" + q.Encode()})
	if err != nil {
		return err
	}
	if resp.Status >= 400 {
		return plugin.HTTPStatusError(resp.Status, "pCloud")
	}
	var r struct {
		Result int    `json:"result"`
		Error  string `json:"error"`
	}
	if err := resp.DecodeJSON(&r); err != nil {
		return err
	}
	switch r.Result {
	case 0:
		return resp.DecodeJSON(out)
	case resultPasswordNeeded, resultPasswordWrong:
		if password != "" {
			return plugin.Errorf(plugin.ErrPassword, "pCloud: wrong password")
		}
		return plugin.Errorf(plugin.ErrPassword, "pCloud: this link needs a password")
	case resultInvalidCode, resultDeleted, resultExpired:
		return plugin.Errorf(plugin.ErrOffline, "pCloud: link not found or expired")
	case resultAccessDenied:
		return plugin.Errorf(plugin.ErrUnsupported, "pCloud: the owner does not allow this file to be downloaded")
	case resultTraffic:
		return plugin.Errorf(plugin.ErrTemporary, "pCloud: this link reached its traffic limit")
	}
	return plugin.Errorf(plugin.ErrTemporary, "pCloud: %s (%d)", r.Error, r.Result)
}

type item struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Folder   bool   `json:"isfolder"`
	FileID   int64  `json:"fileid"`
	Contents []item `json:"contents"`
}

// show reads everything a public link shares, subfolders included.
func (h *Hoster) show(ctx context.Context, t target, password string) (item, error) {
	t.file = ""
	var r struct {
		Metadata item `json:"metadata"`
	}
	err := h.call(ctx, t, "showpublink", password, &r)
	return r.Metadata, err
}

// walk calls visit for each file under it, with the folder that holds it.
func walk(it item, dir string, visit func(item, string)) {
	if !it.Folder {
		visit(it, dir)
		return
	}
	for _, c := range it.Contents {
		sub := dir
		if c.Folder {
			sub = path.Join(dir, strings.ReplaceAll(c.Name, "/", "_"))
		}
		walk(c, sub, visit)
	}
}

func open(link string) (target, error) {
	if u, err := url.Parse(link); err == nil {
		if t, ok := parse(u); ok {
			return t, nil
		}
	}
	return target{}, plugin.Errorf(plugin.ErrPermanent, "invalid pCloud link")
}

// file finds the file of a link among what the link shares.
func (h *Hoster) file(ctx context.Context, t target, password string) (plugin.FileInfo, error) {
	root, err := h.show(ctx, t, password)
	if err != nil {
		return plugin.FileInfo{}, err
	}
	var info plugin.FileInfo
	walk(root, "", func(it item, _ string) {
		if strconv.FormatInt(it.FileID, 10) == t.file {
			info = plugin.FileInfo{Name: it.Name, Size: it.Size, Online: plugin.Online}
		}
	})
	if info.Online != plugin.Online {
		return info, plugin.Errorf(plugin.ErrOffline, "pCloud: this file is no longer shared")
	}
	return info, nil
}

// Check reads the name and weight of the file; those of a protected link stay unknown.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	t, err := open(link)
	if err != nil {
		return plugin.FileInfo{}, err
	}
	info, err := h.file(ctx, t, "")
	if plugin.KindOf(err) == plugin.ErrPassword {
		return plugin.FileInfo{Size: -1, Online: plugin.Online}, nil
	}
	return plugin.OfflineInfo(info, err)
}

// Resolve returns the temporary link of the file.
func (h *Hoster) Resolve(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Delivery, error) {
	t, err := open(link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	info, err := h.file(ctx, t, password)
	if err != nil {
		return plugin.Delivery{}, err
	}
	var r struct {
		Path  string   `json:"path"`
		Hosts []string `json:"hosts"`
	}
	if err := h.call(ctx, t, "getpublinkdownload", password, &r); err != nil {
		return plugin.Delivery{}, err
	}
	if len(r.Hosts) == 0 || r.Path == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "pCloud did not return a link")
	}
	return plugin.Delivery{URL: "https://" + r.Hosts[0] + r.Path, Filename: info.Name, Size: info.Size}, nil
}

// List returns every file of the link, subfolders included.
func (h *Hoster) List(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Listing, error) {
	t, err := open(link)
	if err != nil {
		return plugin.Listing{}, err
	}
	root, err := h.show(ctx, t, password)
	if err != nil {
		return plugin.Listing{}, err
	}
	out := plugin.Listing{Name: root.Name}
	if !root.Folder {
		out.Name = strings.TrimSuffix(root.Name, path.Ext(root.Name))
	}
	here := "https://" + t.host + "/publink/show?code=" + t.code + "#"
	walk(root, "", func(it item, dir string) {
		out.Files = append(out.Files, plugin.Entry{URL: here + strconv.FormatInt(it.FileID, 10), Name: it.Name, Size: it.Size, Dir: dir})
	})
	return out, nil
}

// AccountInfo: pCloud works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "pCloud works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
