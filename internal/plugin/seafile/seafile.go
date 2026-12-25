// Package seafile is the carrier of the servers built on Seafile, for shared links
// (https://seafile-api.readme.io/reference/share-links).
//
// The API lists a shared folder without an account, and "dl=1" makes the link of a file serve the
// file itself. Any server can run Seafile: the carrier takes the links of the clouds listed in
// Clouds and of the servers whose name holds "seafile". The links to the files and subfolders of a folder are those of the site.
package seafile

import (
	"context"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

// Clouds are the domains of the public clouds known to work, when their name does not tell.
var Clouds = []string{
	"keeper.mpdl.mpg.de",    // Max Planck Society
	"cloud.tsinghua.edu.cn", // Tsinghua University
	"box.nju.edu.cn",        // Nanjing University
}

var (
	pathRe   = regexp.MustCompile(`^((?:/seafile)?)(/[df]/.*)$`) // some servers keep it in a folder
	dirRe    = regexp.MustCompile(`^/d/([a-f0-9]{10,20})/?$`)
	inDirRe  = regexp.MustCompile(`^/d/([a-f0-9]{10,20})/files/?$`)
	singleRe = regexp.MustCompile(`^/f/([a-f0-9]{10,20})/?$`)
	nameRe   = regexp.MustCompile(`dirName:\s*'([^']+)'`)
)

// Hoster is the carrier of these clouds.
type Hoster struct {
	Base string // "" to use the server of the link
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Web: web} }

func (h *Hoster) Name() string                    { return "seafile" }
func (h *Hoster) Title() string                   { return "Seafile" }
func (h *Hoster) Domains() []string               { return Clouds }
func (h *Hoster) FreeSlots() int                  { return 3 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

type target struct {
	host, id string
	server   string // scheme and host of the server
	root     string // folder of the server Seafile lives in, often ""
	path     string // in the shared folder
	folder   bool
	inFolder bool // a file of a shared folder
}

func parse(u *url.URL) (target, bool) {
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil {
		return target{}, false
	}
	t := target{host: strings.ToLower(u.Hostname()), server: "https://" + strings.ToLower(u.Host), root: m[1], path: u.Query().Get("p")}
	known := strings.Contains(t.host, "seafile")
	if known && u.Scheme == "http" { // a server at home may not have a certificate
		t.server = "http://" + strings.ToLower(u.Host)
	}
	for _, cloud := range Clouds {
		known = known || t.host == cloud
	}
	if !known {
		return target{}, false
	}
	in := m[2]
	if m := dirRe.FindStringSubmatch(in); m != nil {
		t.id, t.folder = m[1], true
		if t.path == "" {
			t.path = "/"
		}
	} else if m := inDirRe.FindStringSubmatch(in); m != nil && t.path != "" {
		t.id, t.inFolder = m[1], true
	} else if m := singleRe.FindStringSubmatch(in); m != nil {
		t.id = m[1]
	}
	return t, t.id != ""
}

func open(link string) (target, error) {
	if u, err := url.Parse(link); err == nil {
		if t, ok := parse(u); ok {
			return t, nil
		}
	}
	return target{}, plugin.Errorf(plugin.ErrPermanent, "invalid Seafile link")
}

// Match recognises /d/ID and /f/ID links of the listed clouds.
func (h *Hoster) Match(u *url.URL) bool { _, ok := parse(u); return ok }

// IsFolder reports /d/ID links, except those to one file of the folder.
func (h *Hoster) IsFolder(u *url.URL) bool { t, ok := parse(u); return ok && t.folder }

func (h *Hoster) base(t target) string {
	if h.Base != "" {
		return h.Base + t.root
	}
	return t.server + t.root
}

func (h *Hoster) file(ctx context.Context, link string) (string, plugin.FileInfo, error) {
	t, err := open(link)
	if err != nil {
		return "", plugin.FileInfo{}, err
	}
	var direct string
	switch {
	case t.folder:
		return "", plugin.FileInfo{}, plugin.Errorf(plugin.ErrUnsupported, "%s: this link is not a file", t.host)
	case t.inFolder:
		direct = h.base(t) + "/d/" + t.id + "/files/?p=" + url.QueryEscape(t.path) + "&dl=1"
	default:
		direct = h.base(t) + "/f/" + t.id + "/?dl=1"
	}
	info, err := h.Web.FileAt(ctx, plugin.Request{URL: direct}, t.host)
	if plugin.KindOf(err) == plugin.ErrTemporary {
		if e := h.page(ctx, t, direct); e != nil {
			err = e
		}
	}
	return direct, info, err
}

// page explains why the site shows a page instead of the file: the link is dead or protected.
// It does so with the status of a normal page.
func (h *Hoster) page(ctx context.Context, t target, address string) error {
	resp, err := h.Web.Do(ctx, plugin.Request{URL: address, SkipFile: true})
	if err != nil || resp.Status != http.StatusOK || plugin.IsFile(resp.Header) {
		return nil //nolint:nilerr // no explanation: the caller keeps its own error
	}
	if strings.Contains(string(resp.Body), `name="password"`) {
		return plugin.Errorf(plugin.ErrUnsupported, "%s: links with a password are not supported", t.host)
	}
	return plugin.Errorf(plugin.ErrOffline, "%s: link not found or no longer shared", t.host)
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

// List returns the files of a folder, its subfolders being opened in turn.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	t, err := open(link)
	if err != nil {
		return plugin.Listing{}, err
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.base(t) + "/api/v2.1/share-links/" + t.id + "/dirents/?path=" + url.QueryEscape(t.path)})
	switch {
	case err != nil:
		return plugin.Listing{}, err
	case resp.Status == http.StatusNotFound:
		return plugin.Listing{}, plugin.Errorf(plugin.ErrOffline, "%s: folder not found or no longer shared", t.host)
	case resp.Status == http.StatusUnauthorized || resp.Status == http.StatusForbidden:
		return plugin.Listing{}, plugin.Errorf(plugin.ErrUnsupported, "%s: links with a password are not supported", t.host)
	case resp.Status >= 400:
		return plugin.Listing{}, plugin.HTTPStatusError(resp.Status, t.host)
	}
	var r struct {
		Entries []struct {
			Folder     bool   `json:"is_dir"`
			FileName   string `json:"file_name"`
			FilePath   string `json:"file_path"`
			FolderName string `json:"folder_name"`
			FolderPath string `json:"folder_path"`
			Size       int64  `json:"size"`
		} `json:"dirent_list"`
	}
	if err := resp.DecodeJSON(&r); err != nil {
		return plugin.Listing{}, err
	}
	out := plugin.Listing{Name: path.Base(t.path)}
	if out.Name == "/" {
		out.Name = h.title(ctx, t)
	}
	here := t.server + t.root + "/d/" + t.id
	for _, e := range r.Entries {
		if e.Folder {
			out.Files = append(out.Files, plugin.Entry{URL: here + "/?p=" + url.QueryEscape(e.FolderPath), Name: e.FolderName, Size: -1, Folder: true})
			continue
		}
		out.Files = append(out.Files, plugin.Entry{URL: here + "/files/?p=" + url.QueryEscape(e.FilePath), Name: e.FileName, Size: e.Size})
	}
	return out, nil
}

// title reads the name of the shared folder on its page.
func (h *Hoster) title(ctx context.Context, t target) string {
	if resp, err := h.Web.Do(ctx, plugin.Request{URL: h.base(t) + "/d/" + t.id + "/"}); err == nil {
		if m := nameRe.FindSubmatch(resp.Body); m != nil {
			return plugin.Text(string(m[1]))
		}
	}
	return t.id
}

// AccountInfo: these clouds work without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "shared links work without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
