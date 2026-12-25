// Package nextcloud is the carrier of the servers built on Nextcloud and ownCloud, for shared links
// (https://docs.nextcloud.com/server/latest/user_manual/en/files/access_webdav.html).
//
// A shared link is read with WebDAV: its ID is the user name, its password the password. Any server
// can run Nextcloud: the carrier takes the links that only Nextcloud writes (/index.php/s/ID, on any
// server), and the short ones (/s/ID) of the clouds it knows or whose name tells. A link
// opens as a folder; its files are linked as /s/ID#/path and its subfolders as /s/ID#/path/.
package nextcloud

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

// Clouds are the domains of the public clouds known to work; customers may have a subdomain.
var Clouds = []string{
	"magentacloud.de",        // Deutsche Telekom
	"your-storageshare.de",   // Hetzner Storage Share
	"sciebo.de",              // universities of North Rhine-Westphalia
	"bwsyncandshare.kit.edu", // universities of Baden-Württemberg
	"owncloud.gwdg.de",       // Max Planck Society and University of Göttingen
	"polybox.ethz.ch",        // ETH Zurich
	"cloud.disroot.org",      // Disroot
	"murena.io",              // Murena
	"tabdigital.cloud",       // Tab.Digital
	oldTabDigital,            // its links before 2026
}

const (
	wholeFile     = "file" // fragment of the link to a share that is a single file
	oldTabDigital = "tab.digital"
)

var (
	pathRe  = regexp.MustCompile(`^((?:/[A-Za-z0-9_.-]+)?)(/index\.php)?/s/([A-Za-z0-9]{8,32})(/download)?/?$`)
	ownRe   = regexp.MustCompile(`^[A-Za-z0-9]{15}$`) // IDs written by the software itself
	nameRe  = regexp.MustCompile(`(?i)(?:^|[.-])(?:nextcloud|owncloud)[.-]`)
	titleRe = regexp.MustCompile(`<meta property="og:title" content="([^"]+)"`)
	inputRe = regexp.MustCompile(`name="filename" value="([^"]+)"`)
)

// Hoster is the carrier of these clouds.
type Hoster struct {
	Base string // "" to use the server of the link
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Web: web} }

func (h *Hoster) Name() string                    { return "nextcloud" }
func (h *Hoster) Title() string                   { return "Nextcloud" }
func (h *Hoster) Domains() []string               { return Clouds }
func (h *Hoster) FreeSlots() int                  { return 3 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

type target struct {
	host, id string
	server   string // scheme and host of the server
	root     string // folder of the server the software lives in, often ""
	path     string // of a file or folder in the share, percent-encoded; "" for the share itself
	single   bool   // the share is known to be a file
}

func (t target) link() string { return t.server + t.root + "/index.php/s/" + t.id }

func parse(u *url.URL) (target, bool) {
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || u.Hostname() == "" {
		return target{}, false
	}
	if m[1] == "/index.php" {
		m[1], m[2] = "", m[1]
	}
	host := strings.ToLower(u.Host)
	if server, ok := strings.CutSuffix(host, "."+oldTabDigital); ok {
		host = server + ".tabdigital.cloud" // same servers, new name
	}
	t := target{host: strings.ToLower(u.Hostname()), id: m[3], server: "https://" + host, root: m[1]}
	known := false
	for _, cloud := range Clouds {
		known = known || t.root == "" && plugin.MatchDomain(u.Hostname(), cloud)
	}
	if !known {
		if !ownRe.MatchString(t.id) || m[2] == "" && !nameRe.MatchString(t.host) {
			return target{}, false
		}
		if u.Scheme == "http" { // a server at home may not have a certificate
			t.server = "http://" + strings.ToLower(u.Host)
		}
	}
	if f := u.EscapedFragment(); strings.HasPrefix(f, "/") {
		t.path = f
	} else {
		t.single = f == wholeFile
	}
	// /download?path=/sub&files=NAME is the link the site gives to one file of a folder.
	if files := u.Query().Get("files"); m[4] != "" && t.path == "" && files != "" {
		if strings.HasPrefix(files, "[") { // several files at once
			return target{}, false
		}
		t.path = (&url.URL{Path: path.Join("/", u.Query().Get("path"), files)}).EscapedPath()
	}
	return t, true
}

func open(link string) (target, error) {
	if u, err := url.Parse(link); err == nil {
		if t, ok := parse(u); ok {
			return t, nil
		}
	}
	return target{}, plugin.Errorf(plugin.ErrPermanent, "invalid Nextcloud link")
}

// Match recognises /index.php/s/ID links, and the /s/ID links of the known clouds.
func (h *Hoster) Match(u *url.URL) bool { _, ok := parse(u); return ok }

// IsFolder reports links to a share or to one of its folders.
func (h *Hoster) IsFolder(u *url.URL) bool {
	t, ok := parse(u)
	return ok && !t.single && (t.path == "" || strings.HasSuffix(t.path, "/"))
}

func (h *Hoster) base(t target) string {
	if h.Base != "" {
		return h.Base + t.root
	}
	return t.server + t.root
}

func (h *Hoster) address(t target) string {
	p := t.path
	if p == "" {
		p = "/"
	}
	return h.base(t) + "/public.php/webdav" + p
}

// access is what identifies a share; servers refuse public WebDAV without X-Requested-With.
func access(t target, password string) http.Header {
	return http.Header{
		"Authorization":    {"Basic " + base64.StdEncoding.EncodeToString([]byte(t.id+":"+password))},
		"X-Requested-With": {"XMLHttpRequest"},
	}
}

type entry struct {
	Href  string `xml:"DAV: href"`
	Props []struct {
		Folder *struct{} `xml:"DAV: prop>resourcetype>collection"`
		Size   *int64    `xml:"DAV: prop>getcontentlength"`
	} `xml:"DAV: propstat"`
}

func (e entry) folder() bool {
	for _, p := range e.Props {
		if p.Folder != nil {
			return true
		}
	}
	return false
}

func (e entry) size() int64 {
	for _, p := range e.Props {
		if p.Size != nil {
			return *p.Size
		}
	}
	return -1
}

// rel returns the path of an entry in the share, percent-encoded.
func (e entry) rel() string {
	_, p, _ := strings.Cut(e.Href, "/public.php/webdav")
	return p
}

// read lists what a link leads to: itself first, then what it contains.
func (h *Hoster) read(ctx context.Context, t target, password string) ([]entry, error) {
	header := access(t, password)
	header.Set("Depth", "1")
	resp, err := h.Web.Do(ctx, plugin.Request{Method: "PROPFIND", URL: h.address(t), Header: header})
	switch {
	case err != nil:
		return nil, err
	case resp.Status == http.StatusUnauthorized:
		return nil, h.refused(ctx, t, password)
	case resp.Status == http.StatusNotFound:
		return nil, plugin.Errorf(plugin.ErrOffline, "%s: file not found", t.host)
	case resp.Status == http.StatusMethodNotAllowed: // "file drop": made to receive files
		return nil, plugin.Errorf(plugin.ErrUnsupported, "%s: this link does not open its files", t.host)
	case resp.Status != http.StatusMultiStatus:
		return nil, plugin.HTTPStatusError(resp.Status, t.host)
	}
	var r struct {
		Entries []entry `xml:"DAV: response"`
	}
	if err := xml.Unmarshal(resp.Body, &r); err != nil || len(r.Entries) == 0 {
		return nil, plugin.Errorf(plugin.ErrTemporary, "%s: unreadable answer", t.host)
	}
	return r.Entries, nil
}

// refused tells a missing share from a protected one: WebDAV answers the same to both.
func (h *Hoster) refused(ctx context.Context, t target, password string) error {
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.base(t) + "/index.php/s/" + t.id})
	switch {
	case err != nil:
		return err
	case resp.Status == http.StatusNotFound:
		return plugin.Errorf(plugin.ErrOffline, "%s: link not found or no longer shared", t.host)
	case resp.Status >= 400:
		return plugin.HTTPStatusError(resp.Status, t.host)
	case password != "":
		return plugin.Errorf(plugin.ErrPassword, "%s: wrong password", t.host)
	}
	return plugin.Errorf(plugin.ErrPassword, "%s: this link needs a password", t.host)
}

// title reads the name of a share on its page, which hides it when there is a password.
func (h *Hoster) title(ctx context.Context, t target) string {
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.base(t) + "/index.php/s/" + t.id})
	if err == nil && resp.Status == http.StatusOK {
		for _, re := range []*regexp.Regexp{inputRe, titleRe} { // ownCloud, then Nextcloud
			if m := re.FindSubmatch(resp.Body); m != nil {
				return plugin.Text(string(m[1]))
			}
		}
	}
	return t.id
}

func name(escaped string) string {
	s, err := url.PathUnescape(path.Base(escaped))
	if err != nil {
		return path.Base(escaped)
	}
	return s
}

// file reads the name and weight of the file of a link.
func (h *Hoster) file(ctx context.Context, t target, password string) (plugin.FileInfo, error) {
	entries, err := h.read(ctx, t, password)
	if err != nil {
		return plugin.FileInfo{}, err
	}
	if entries[0].folder() {
		return plugin.FileInfo{}, plugin.Errorf(plugin.ErrUnsupported, "%s: this link is not a file", t.host)
	}
	info := plugin.FileInfo{Size: entries[0].size(), Online: plugin.Online}
	if t.path != "" {
		info.Name = name(t.path)
		return info, nil
	}
	served, err := h.Web.FileAt(ctx, plugin.Request{URL: h.address(t), Header: access(t, password)}, t.host)
	info.Name = served.Name
	return info, err
}

// Check reads the name and weight of the file; those of a protected one stay unknown.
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

// Resolve returns the WebDAV address of the file.
func (h *Hoster) Resolve(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Delivery, error) {
	t, err := open(link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	info, err := h.file(ctx, t, password)
	if err != nil {
		return plugin.Delivery{}, err
	}
	return plugin.Delivery{URL: h.address(t), Filename: info.Name, Size: info.Size, Header: access(t, password)}, nil
}

// List returns the files of a folder, its subfolders being opened in turn, or the shared file.
func (h *Hoster) List(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Listing, error) {
	t, err := open(link)
	if err != nil {
		return plugin.Listing{}, err
	}
	entries, err := h.read(ctx, t, password)
	if err != nil {
		return plugin.Listing{}, err
	}
	out := plugin.Listing{}
	if t.path == "" {
		out.Name = h.title(ctx, t)
	} else {
		out.Name = name(t.path)
	}
	if !entries[0].folder() {
		info, err := h.file(ctx, t, password)
		if err != nil {
			return plugin.Listing{}, err
		}
		out.Name = strings.TrimSuffix(info.Name, path.Ext(info.Name))
		out.Files = []plugin.Entry{{URL: t.link() + "#" + wholeFile, Name: info.Name, Size: info.Size}}
		return out, nil
	}
	for _, e := range entries[1:] {
		rel := e.rel()
		if rel == "" || rel == "/" {
			continue
		}
		f := plugin.Entry{URL: t.link() + "#" + rel, Name: name(rel), Size: e.size()}
		if e.folder() {
			f.URL, f.Size, f.Folder = strings.TrimSuffix(f.URL, "/")+"/", -1, true
		}
		out.Files = append(out.Files, f)
	}
	return out, nil
}

// AccountInfo: these clouds work without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "shared links work without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
