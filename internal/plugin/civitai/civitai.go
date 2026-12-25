// Package civitai is the Civitai carrier, for the model files that download without an account.
//
// The public API lists the files of a model. The page of a model opens as a folder with the files
// of the version it shows; a file is linked as /api/download/models/VERSION?fileId=FILE.
package civitai

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

const domain = "civitai.com"

var (
	modelRe = regexp.MustCompile(`^/models/(\d+)(?:/[^/]*)?/?$`)
	fileRe  = regexp.MustCompile(`^/api/download/models/(\d+)/?$`)
	numRe   = regexp.MustCompile(`^\d+$`)
)

// Hoster is the Civitai carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: "https://" + domain, Web: web} }

func (h *Hoster) Name() string                    { return "civitai" }
func (h *Hoster) Title() string                   { return "Civitai" }
func (h *Hoster) Domains() []string               { return []string{domain} }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// Match recognises the pages of models and the links of their files.
func (h *Hoster) Match(u *url.URL) bool {
	return plugin.MatchDomain(u.Hostname(), domain) && (modelRe.MatchString(u.Path) || fileRe.MatchString(u.Path))
}

// IsFolder reports the pages of models.
func (h *Hoster) IsFolder(u *url.URL) bool { return h.Match(u) && modelRe.MatchString(u.Path) }

// deliver asks for a file and follows its link up to the storage service, without reading it.
func (h *Hoster) deliver(ctx context.Context, link string) (plugin.Delivery, error) {
	u, err := url.Parse(link)
	if err != nil || !h.Match(u) || h.IsFolder(u) {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrPermanent, "invalid Civitai link")
	}
	address := h.Base + u.Path
	if u.RawQuery != "" {
		q := u.Query()
		q.Del("token") // the key of an account has no place in a link
		address += "?" + q.Encode()
	}
	jar, _ := cookiejar.New(nil)
	resp, err := h.Web.Do(ctx, plugin.Request{URL: address, Client: &http.Client{Jar: jar, Timeout: 30 * time.Second}, SkipFile: true})
	if err != nil {
		return plugin.Delivery{}, err
	}
	switch {
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrOffline, "Civitai: file not found")
	case resp.Status == http.StatusUnauthorized, resp.Status == http.StatusForbidden, resp.Status < 400 && !plugin.IsFile(resp.Header):
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "Civitai only gives this file to its members")
	case resp.Status >= 400:
		return plugin.Delivery{}, plugin.HTTPStatusError(resp.Status, "Civitai")
	}
	d := plugin.Delivery{URL: resp.URL.String(), Filename: plugin.DispositionName(resp.Header), Size: -1}
	if n, err := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64); err == nil {
		d.Size = n
	}
	return d, nil
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	d, err := h.deliver(ctx, link)
	return plugin.OfflineInfo(plugin.FileInfo{Name: d.Filename, Size: d.Size, Online: plugin.Online}, err)
}

// Resolve returns the signed address of the file.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	return h.deliver(ctx, link)
}

// List returns the files of a version of a model: the one of the link, otherwise the latest.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	u, err := url.Parse(link)
	if err != nil || !h.IsFolder(u) {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrPermanent, "invalid Civitai link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/api/v1/models/" + modelRe.FindStringSubmatch(u.Path)[1]})
	if err != nil {
		return plugin.Listing{}, err
	}
	if resp.Status == http.StatusNotFound {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrOffline, "Civitai: model not found")
	}
	if resp.Status >= 400 {
		return plugin.Listing{}, plugin.HTTPStatusError(resp.Status, "Civitai")
	}
	var model struct {
		Name     string `json:"name"`
		Versions []struct {
			ID    int64  `json:"id"`
			Name  string `json:"name"`
			Files []struct {
				ID     int64   `json:"id"`
				Name   string  `json:"name"`
				SizeKB float64 `json:"sizeKB"`
			} `json:"files"`
		} `json:"modelVersions"`
	}
	if err := resp.DecodeJSON(&model); err != nil {
		return plugin.Listing{}, err
	}
	want := u.Query().Get("modelVersionId")
	for _, v := range model.Versions {
		id := strconv.FormatInt(v.ID, 10)
		if numRe.MatchString(want) && id != want {
			continue
		}
		out := plugin.Listing{Name: model.Name + " " + v.Name}
		for _, f := range v.Files {
			out.Files = append(out.Files, plugin.Entry{
				URL:  "https://" + domain + "/api/download/models/" + id + "?fileId=" + strconv.FormatInt(f.ID, 10),
				Name: f.Name, Size: int64(f.SizeKB*1024 + 0.5),
			})
		}
		return out, nil
	}
	return plugin.Listing{}, plugin.Errorf(plugin.ErrOffline, "Civitai: this version of the model is no longer online")
}

// AccountInfo: Civitai works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "Civitai works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
