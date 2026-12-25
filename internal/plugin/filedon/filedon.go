// Package filedon is the Filedon carrier.
//
// The page of a file describes it in JSON. Its download button posts a request, after which
// the page carries a temporary link.
package filedon

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

const domain = "filedon.co"

var (
	pathRe  = regexp.MustCompile(`^/(?:view|embed)/([A-Za-z0-9]{6,})/?$`)
	dataRe  = regexp.MustCompile(`data-page="([^"]*)"`)
	tokenRe = regexp.MustCompile(`csrf-token" content="([^"]+)"`)
)

// Hoster is the Filedon carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: "https://" + domain, Web: web} }

func (h *Hoster) Name() string                    { return "filedon" }
func (h *Hoster) Title() string                   { return "Filedon" }
func (h *Hoster) Domains() []string               { return []string{"filedon.co"} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// AccountInfo: Filedon works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Filedon works without an account")
}

// props is what Fret reads of the page. The rest is ignored on purpose.
type props struct {
	Files *struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	} `json:"files"`
	Sharing *struct {
		AllowDownload *bool `json:"allow_download"`
		Expired       bool  `json:"is_expired"`
		LimitReached  bool  `json:"limit_reached"`
	} `json:"sharing_meta"`
	Flash struct {
		Download string `json:"download_url"`
	} `json:"flash"`
}

func parse(u *url.URL) string {
	if m := pathRe.FindStringSubmatch(u.Path); m != nil && plugin.MatchDomain(u.Hostname(), domain) {
		return m[1]
	}
	return ""
}

// Match recognises /view/ID and /embed/ID links.
func (h *Hoster) Match(u *url.URL) bool { return parse(u) != "" }

// read decodes the description of the file in a page.
func read(resp *plugin.Response) (props, error) {
	switch {
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return props{}, plugin.Errorf(plugin.ErrOffline, "Filedon: file not found")
	case resp.Status == http.StatusTooManyRequests:
		return props{}, plugin.WaitFor(time.Minute, "Filedon: too many requests")
	case resp.Status >= 400:
		return props{}, plugin.HTTPStatusError(resp.Status, "Filedon")
	}
	var page struct {
		Props props `json:"props"`
	}
	m := dataRe.FindSubmatch(resp.Body)
	if m == nil || json.Unmarshal([]byte(html.UnescapeString(string(m[1]))), &page) != nil {
		return props{}, plugin.Errorf(plugin.ErrTemporary, "Filedon: unreadable page")
	}
	p := page.Props
	if s := p.Sharing; s != nil {
		switch {
		case s.Expired || s.LimitReached:
			return props{}, plugin.Errorf(plugin.ErrOffline, "Filedon: this share has ended")
		case s.AllowDownload != nil && !*s.AllowDownload:
			return props{}, plugin.Errorf(plugin.ErrUnsupported, "Filedon: the owner of this file does not allow downloads")
		}
	}
	if p.Files == nil {
		return props{}, plugin.Errorf(plugin.ErrUnsupported, "Filedon: this share asks for a password, which Fret does not support here")
	}
	return p, nil
}

func (h *Hoster) open(ctx context.Context, link string, client *http.Client) (string, *plugin.Response, props, error) {
	id := ""
	if u, err := url.Parse(link); err == nil {
		id = parse(u)
	}
	if id == "" {
		return "", nil, props{}, plugin.Errorf(plugin.ErrPermanent, "invalid Filedon link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/view/" + id, Client: client})
	if err != nil {
		return "", nil, props{}, err
	}
	p, err := read(resp)
	return id, resp, p, err
}

// Check reads the name and size of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, _, p, err := h.open(ctx, link, nil)
	if err != nil {
		return plugin.OfflineInfo(plugin.FileInfo{}, err)
	}
	return plugin.FileInfo{Name: p.Files.Name, Size: p.Files.Size, Online: plugin.Online}, nil
}

// Resolve posts the request of the download button and reads the link it gives.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	id, resp, p, err := h.open(ctx, link, client)
	if err != nil {
		return plugin.Delivery{}, err
	}
	token := tokenRe.FindSubmatch(resp.Body)
	if token == nil {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "Filedon: unreadable page")
	}
	resp, err = h.Web.Do(ctx, plugin.Request{
		Method: http.MethodPost, URL: h.Base + "/download/" + id, Client: client, JSON: struct{}{},
		// The site answers with a redirection to the page the visitor comes from.
		Header: http.Header{"X-Csrf-Token": {string(token[1])}, "X-Requested-With": {"XMLHttpRequest"}},
	})
	if err != nil {
		return plugin.Delivery{}, err
	}
	after, err := read(resp)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if after.Flash.Download == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "Filedon did not give a link")
	}
	return plugin.Delivery{URL: after.Flash.Download, Filename: p.Files.Name, Size: -1}, nil
}

var _ plugin.Hoster = (*Hoster)(nil)
