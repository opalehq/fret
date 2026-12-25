// Package filester is the Filester carrier.
//
// The page of a file gives its name, a public call gives a temporary link. Folders are
// paginated and may have a password.
package filester

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

const (
	domain   = "filester.me"
	maxPages = 200
)

var (
	pathRe  = regexp.MustCompile(`^/(?:d/([A-Za-z0-9]{2,})|f/([a-f0-9]{16}))/?$`)
	nameRe  = regexp.MustCompile(`window\.fileName = ("(?:[^"\\]|\\.)*")`)
	sizeRe  = regexp.MustCompile(`>\s*Size\s*</span>\s*<span[^>]*>\s*([\d.,]+)\s*([KMGT]?B)`)
	titleRe = regexp.MustCompile(`property="og:title" content="([^"]*)"`)
	itemRe  = regexp.MustCompile(`(?s)data-name="([^"]*)"\s+data-size="(\d+)".{0,200}?/d/([A-Za-z0-9]+)'`)
	subRe   = regexp.MustCompile(`href(?:="|=')/f/([a-f0-9]{16})["']`)
	pagesRe = regexp.MustCompile(`page-info[^>]*>\s*\d+\s*/\s*(\d+)`)
	nonceRe = regexp.MustCompile(`name="nonce" value="([^"]+)"`)
)

// Hoster is the Filester carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: "https://" + domain, Web: web} }

func (h *Hoster) Name() string                    { return "filester" }
func (h *Hoster) Title() string                   { return "Filester" }
func (h *Hoster) Domains() []string               { return []string{"filester.me"} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// AccountInfo: Filester works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Filester works without an account")
}

// parse returns the ID of a file or the one of a folder.
func parse(link string) (file, folder string) {
	u, err := url.Parse(link)
	if err != nil || !plugin.MatchDomain(u.Hostname(), domain) {
		return "", ""
	}
	if m := pathRe.FindStringSubmatch(u.Path); m != nil {
		return m[1], m[2]
	}
	return "", ""
}

// Match recognises /d/ID (file) and /f/ID (folder) links.
func (h *Hoster) Match(u *url.URL) bool {
	file, folder := parse(u.String())
	return file != "" || folder != ""
}

// IsFolder reports /f/ID links.
func (h *Hoster) IsFolder(u *url.URL) bool {
	_, folder := parse(u.String())
	return folder != ""
}

func failure(status int, what string) error {
	switch {
	case status == http.StatusNotFound || status == http.StatusGone:
		return plugin.Errorf(plugin.ErrOffline, "Filester: %s not found", what)
	case status == http.StatusTooManyRequests:
		return plugin.WaitFor(time.Minute, "Filester: too many requests")
	case status >= 400:
		return plugin.HTTPStatusError(status, "Filester")
	}
	return nil
}

// Check reads the name and weight on the page of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	id, _ := parse(link)
	if id == "" {
		return plugin.FileInfo{}, plugin.Errorf(plugin.ErrPermanent, "invalid Filester link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/d/" + id})
	if err == nil {
		err = failure(resp.Status, "file")
	}
	info := plugin.FileInfo{Size: -1, Online: plugin.Online}
	if err != nil {
		return plugin.OfflineInfo(info, err)
	}
	if m := nameRe.FindSubmatch(resp.Body); m != nil {
		if s, err := strconv.Unquote(string(m[1])); err == nil {
			info.Name = s
		}
	}
	if m := sizeRe.FindSubmatch(resp.Body); m != nil {
		info.Size = plugin.ParseSize(string(m[1]), string(m[2]))
	}
	return info, nil
}

// Resolve asks for a temporary link, tied to the address of this machine.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	id, _ := parse(link)
	if id == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrPermanent, "invalid Filester link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{
		Method: http.MethodPost, URL: h.Base + "/v2/api/public/download", JSON: map[string]string{"file_slug": id},
	})
	if err == nil {
		err = failure(resp.Status, "file")
	}
	if err != nil {
		return plugin.Delivery{}, err
	}
	var a struct {
		Success                            bool
		File, Name, Server, Token, Message string
	}
	if err := resp.DecodeJSON(&a); err != nil {
		return plugin.Delivery{}, err
	}
	if !a.Success || a.File == "" || a.Server == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "Filester: %s", a.Message)
	}
	q := url.Values{"token": {a.Token}, "download": {"true"}, "n": {a.Name}}
	return plugin.Delivery{URL: a.Server + "/v2/" + url.PathEscape(a.File) + "?" + q.Encode(), Filename: a.Name, Size: -1}, nil
}

// List reads the pages of a folder.
func (h *Hoster) List(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Listing, error) {
	_, id := parse(link)
	if id == "" {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrPermanent, "invalid Filester folder link")
	}
	jar, _ := cookiejar.New(nil) // carries the access to a folder with a password
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	base := h.Base + "/f/" + id
	resp, err := h.page(ctx, plugin.Request{URL: base, Client: client})
	if err != nil {
		return plugin.Listing{}, err
	}
	if m := nonceRe.FindSubmatch(resp.Body); m != nil {
		if password == "" {
			return plugin.Listing{}, plugin.Errorf(plugin.ErrPassword, "Filester: this folder asks for a password")
		}
		nonce := string(m[1])
		secret := base64.StdEncoding.EncodeToString([]byte(password + "|" + strconv.FormatInt(time.Now().UnixMilli(), 10) + "|" + nonce))
		resp, err = h.page(ctx, plugin.Request{
			Method: http.MethodPost, URL: base, Client: client, Form: url.Values{"nonce": {nonce}, "password": {secret}},
		})
		if err != nil {
			return plugin.Listing{}, err
		}
		if nonceRe.Match(resp.Body) {
			return plugin.Listing{}, plugin.Errorf(plugin.ErrPassword, "Filester: wrong password")
		}
	}
	l := plugin.Listing{}
	if m := titleRe.FindSubmatch(resp.Body); m != nil {
		l.Name = plugin.Text(string(m[1]))
	}
	pages := 1
	if m := pagesRe.FindSubmatch(resp.Body); m != nil {
		pages, _ = strconv.Atoi(string(m[1]))
	}
	if pages > maxPages {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrUnsupported, "Filester: this folder has more than %d pages", maxPages)
	}
	seen := map[string]bool{id: true}
	for page := 1; ; {
		for _, m := range itemRe.FindAllSubmatch(resp.Body, -1) {
			file := string(m[3])
			if seen[file] {
				continue
			}
			seen[file] = true
			size, _ := strconv.ParseInt(string(m[2]), 10, 64)
			l.Files = append(l.Files, plugin.Entry{URL: "https://" + domain + "/d/" + file, Name: plugin.Text(string(m[1])), Size: size})
		}
		for _, m := range subRe.FindAllSubmatch(resp.Body, -1) {
			if sub := string(m[1]); !seen[sub] {
				seen[sub] = true
				l.Files = append(l.Files, plugin.Entry{URL: "https://" + domain + "/f/" + sub, Size: -1, Folder: true})
			}
		}
		if page++; page > pages {
			return l, nil
		}
		if resp, err = h.page(ctx, plugin.Request{URL: fmt.Sprintf("%s?page=%d", base, page), Client: client}); err != nil {
			return plugin.Listing{}, err
		}
	}
}

func (h *Hoster) page(ctx context.Context, r plugin.Request) (*plugin.Response, error) {
	resp, err := h.Web.Do(ctx, r)
	if err != nil {
		return nil, err
	}
	return resp, failure(resp.Status, "folder")
}

var _ plugin.Hoster = (*Hoster)(nil)
