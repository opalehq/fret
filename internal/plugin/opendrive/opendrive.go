// Package opendrive is the OpenDrive carrier, for public file links (od.lk, opendrive.com).
//
// The API used by the site describes a public file and serves it, without an account.
package opendrive

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the address of the API.
const DefaultBaseURL = "https://web.opendrive.com/api"

var (
	domains = []string{"od.lk", "opendrive.com"}
	shortRe = regexp.MustCompile(`^/(?:[df]/([\w-]{8,})(?:/[^/]*)?|s/([\w-]{8,})/[^/]+)/?$`)
	longRe  = regexp.MustCompile(`^/files?/([\w-]{8,})(?:/[^/]*)?/?$`)
	idRe    = regexp.MustCompile(`^[\w-]{8,}$`)
)

// Hoster is the OpenDrive carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster { return &Hoster{Base: DefaultBaseURL, Web: web} }

func (h *Hoster) Name() string                    { return "opendrive" }
func (h *Hoster) Title() string                   { return "OpenDrive" }
func (h *Hoster) Domains() []string               { return domains }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

func fileID(u *url.URL) string {
	switch {
	case plugin.MatchDomain(u.Hostname(), "od.lk"):
		if m := shortRe.FindStringSubmatch(u.Path); m != nil {
			return m[1] + m[2]
		}
	case plugin.MatchDomain(u.Hostname(), "opendrive.com"):
		if m := longRe.FindStringSubmatch(u.Path); m != nil {
			return m[1]
		}
		if u.Path == "/files" && idRe.MatchString(u.RawQuery) {
			return u.RawQuery
		}
	}
	return ""
}

// Match recognises od.lk/f/ID, od.lk/d/ID, od.lk/s/ID/name and opendrive.com/files?ID links.
func (h *Hoster) Match(u *url.URL) bool { return fileID(u) != "" }

type file struct {
	ID       string `json:"FileId"`
	Name     string `json:"Name"`
	Size     string `json:"Size"`
	Exceeded int    `json:"BWExceeded"`
}

func (f file) size() int64 {
	if n, err := strconv.ParseInt(f.Size, 10, 64); err == nil && n > 0 {
		return n
	}
	return -1
}

func (h *Hoster) file(ctx context.Context, link string) (file, error) {
	u, err := url.Parse(link)
	if err != nil || fileID(u) == "" {
		return file{}, plugin.Errorf(plugin.ErrPermanent, "invalid OpenDrive link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/file/info.json/" + fileID(u)})
	if err != nil {
		return file{}, err
	}
	if resp.Status >= 400 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = resp.DecodeJSON(&e)
		switch msg := e.Error.Message; {
		case resp.Status == http.StatusNotFound, strings.HasPrefix(msg, "Invalid File ID"), strings.HasPrefix(msg, "This link has expired"):
			return file{}, plugin.Errorf(plugin.ErrOffline, "OpenDrive: file not found")
		case resp.Status < 500 && msg != "":
			return file{}, plugin.Errorf(plugin.ErrUnsupported, "OpenDrive: %s", msg)
		}
		return file{}, plugin.HTTPStatusError(resp.Status, "OpenDrive")
	}
	var f file
	if err := resp.DecodeJSON(&f); err != nil {
		return file{}, err
	}
	if f.ID == "" {
		return file{}, plugin.Errorf(plugin.ErrTemporary, "OpenDrive did not describe the file")
	}
	return f, nil
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	f, err := h.file(ctx, link)
	return plugin.OfflineInfo(plugin.FileInfo{Name: f.Name, Size: f.size(), Online: plugin.Online}, err)
}

// Resolve returns the address that serves the file.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	f, err := h.file(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if f.Exceeded != 0 {
		return plugin.Delivery{}, plugin.WaitFor(time.Hour, "OpenDrive: the owner of this file has used up the daily traffic")
	}
	return plugin.Delivery{
		URL:      h.Base + "/v1/download/file.json/" + url.PathEscape(f.ID) + "?inline=0",
		Filename: f.Name, Size: f.size(),
	}, nil
}

// AccountInfo: OpenDrive works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "OpenDrive works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
