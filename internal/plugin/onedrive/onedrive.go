// Package onedrive is the OneDrive carrier, for links shared from a personal account.
//
// The site gives visitors an anonymous token ("badger") to read shared links through Microsoft's
// shares API (https://learn.microsoft.com/onedrive/developer/rest-api/api/shares_get). A file or a
// subfolder found in a shared folder is linked by the shared link and "#file=ID" or "#folder=ID".
package onedrive

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

const (
	// DefaultBaseURL is the address of the API for personal accounts.
	DefaultBaseURL = "https://my.microsoftpersonalcontent.com"
	// DefaultTokenURL gives anonymous tokens.
	DefaultTokenURL = "https://api-badgerp.svc.ms/v1.0/token" //nolint:gosec // an address, not a secret

	appID     = "5cbed6ac-a083-4e14-b191-b4ba07653de2" // the public web viewer
	maxPages  = 1000                                   // stops a listing that would never end
	tokenLife = time.Hour                              // renewed well before it expires
)

var (
	shortRe = regexp.MustCompile(`^/([a-z])/[\w!/-]{8,}$`)
	longRe  = regexp.MustCompile(`^/:[a-z]:/`)
)

// Hoster is the OneDrive carrier.
type Hoster struct {
	Base     string
	TokenURL string
	Web      *plugin.Web

	mu      sync.Mutex
	token   string
	expires time.Time
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster {
	return &Hoster{Base: DefaultBaseURL, TokenURL: DefaultTokenURL, Web: web}
}

func (h *Hoster) Name() string                    { return "onedrive" }
func (h *Hoster) Title() string                   { return "OneDrive" }
func (h *Hoster) Domains() []string               { return []string{"1drv.ms", "onedrive.live.com"} }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// target is what a link leads to: a shared link, and an item inside it.
type target struct {
	share  string // shared link, without fragment
	item   string // ID of an item inside the share, "" for the shared item itself
	folder bool   // may be a folder
}

func parse(u *url.URL) (target, bool) {
	var folder bool
	switch q := u.Query(); {
	case plugin.MatchDomain(u.Hostname(), "1drv.ms"):
		m := shortRe.FindStringSubmatch(u.Path)
		if m == nil {
			return target{}, false
		}
		folder = m[1] == "f"
	case plugin.MatchDomain(u.Hostname(), "onedrive.live.com"):
		if !longRe.MatchString(u.Path) && !q.Has("resid") && !q.Has("id") && !q.Has("redeem") {
			return target{}, false
		}
		folder = true // the link does not tell
	default:
		return target{}, false
	}
	share := *u
	share.Scheme, share.Fragment, share.RawFragment = "https", "", ""
	t := target{share: share.String(), folder: folder}
	if kind, id, ok := strings.Cut(u.Fragment, "="); ok && id != "" && (kind == "file" || kind == "folder") {
		t.item, t.folder = id, kind == "folder"
	} else if u.Fragment == "file" {
		t.folder = false
	}
	return t, true
}

func open(link string) (target, error) {
	if u, err := url.Parse(link); err == nil {
		if t, ok := parse(u); ok {
			return t, nil
		}
	}
	return target{}, plugin.Errorf(plugin.ErrPermanent, "invalid OneDrive link")
}

// Match recognises 1drv.ms links and shared onedrive.live.com links.
func (h *Hoster) Match(u *url.URL) bool { _, ok := parse(u); return ok }

// IsFolder reports the links that may lead to a folder.
func (h *Hoster) IsFolder(u *url.URL) bool { t, ok := parse(u); return ok && t.folder }

// badger returns the anonymous token, shared by every parcel; refused is the one to replace.
func (h *Hoster) badger(ctx context.Context, refused string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.token != "" && h.token != refused && time.Now().Before(h.expires) {
		return h.token, nil
	}
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.TokenURL, JSON: map[string]string{"appId": appID}})
	if err != nil {
		return "", err
	}
	var r struct {
		Token string `json:"token"`
	}
	if resp.Status >= 400 || resp.DecodeJSON(&r) != nil || r.Token == "" {
		return "", plugin.Errorf(plugin.ErrTemporary, "OneDrive did not open an anonymous session (HTTP %d)", resp.Status)
	}
	h.token, h.expires = r.Token, time.Now().Add(tokenLife)
	return h.token, nil
}

func (h *Hoster) call(ctx context.Context, address string, out any) error {
	refused := ""
	for {
		token, err := h.badger(ctx, refused)
		if err != nil {
			return err
		}
		resp, err := h.Web.Do(ctx, plugin.Request{URL: address, Header: http.Header{
			"Authorization": {"Badger " + token}, "Prefer": {"autoredeem"},
		}})
		switch {
		case err != nil:
			return err
		case resp.Status == http.StatusUnauthorized && refused == "":
			refused = token // expired early: once more with a new one
			continue
		case resp.Status == http.StatusUnauthorized || resp.Status == http.StatusForbidden:
			return plugin.Errorf(plugin.ErrUnsupported, "OneDrive: this link is not open to everyone")
		case resp.Status == http.StatusNotFound || resp.Status == http.StatusGone:
			return plugin.Errorf(plugin.ErrOffline, "OneDrive: file not found or no longer shared")
		case resp.Status >= 400:
			return plugin.HTTPStatusError(resp.Status, "OneDrive")
		}
		return resp.DecodeJSON(out)
	}
}

type item struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Folder   *struct{} `json:"folder"`
	Download string    `json:"@content.downloadUrl"`
	Parent   struct {
		Drive string `json:"driveId"`
	} `json:"parentReference"`
}

// find returns the item of a link and its address in the API. Reading the share first is what
// opens the items inside it to the anonymous session.
func (h *Hoster) find(ctx context.Context, t target) (item, string, error) {
	address := h.Base + "/_api/v2.0/shares/u!" + base64.RawURLEncoding.EncodeToString([]byte(t.share)) + "/driveItem"
	var it item
	if err := h.call(ctx, address, &it); err != nil || t.item == "" {
		return it, address, err
	}
	address = h.Base + "/personal/" + strings.ToLower(it.Parent.Drive) + "/_api/v2.0/drive/items/" + url.PathEscape(t.item)
	it = item{}
	err := h.call(ctx, address, &it)
	return it, address, err
}

func (h *Hoster) file(ctx context.Context, link string) (item, error) {
	t, err := open(link)
	if err != nil {
		return item{}, err
	}
	it, _, err := h.find(ctx, t)
	if err == nil && it.Folder != nil {
		err = plugin.Errorf(plugin.ErrUnsupported, "OneDrive: this link is not a file")
	}
	return it, err
}

// Check reads the name and weight of the file.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	it, err := h.file(ctx, link)
	return plugin.OfflineInfo(plugin.FileInfo{Name: it.Name, Size: it.Size, Online: plugin.Online}, err)
}

// Resolve returns the temporary link of the file.
func (h *Hoster) Resolve(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	it, err := h.file(ctx, link)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if it.Download == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "OneDrive: the owner does not allow this file to be downloaded")
	}
	return plugin.Delivery{URL: it.Download, Filename: it.Name, Size: it.Size}, nil
}

// List returns the files of a folder, its subfolders being opened in turn, or the file itself.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	t, err := open(link)
	if err != nil {
		return plugin.Listing{}, err
	}
	it, address, err := h.find(ctx, t)
	if err != nil {
		return plugin.Listing{}, err
	}
	if it.Folder == nil {
		return plugin.Listing{
			Name:  strings.TrimSuffix(it.Name, path.Ext(it.Name)),
			Files: []plugin.Entry{{URL: t.share + "#file", Name: it.Name, Size: it.Size}},
		}, nil
	}
	out := plugin.Listing{Name: it.Name}
	next := address + "/children?%24top=200"
	for range maxPages {
		var r struct {
			Value []item `json:"value"`
			Next  string `json:"@odata.nextLink"`
		}
		if err := h.call(ctx, next, &r); err != nil {
			return plugin.Listing{}, err
		}
		for _, c := range r.Value {
			if c.Folder != nil {
				out.Files = append(out.Files, plugin.Entry{URL: t.share + "#folder=" + c.ID, Name: c.Name, Size: -1, Folder: true})
				continue
			}
			out.Files = append(out.Files, plugin.Entry{URL: t.share + "#file=" + c.ID, Name: c.Name, Size: c.Size})
		}
		if next = r.Next; !strings.HasPrefix(next, h.Base+"/") { // the token goes to this server only
			break
		}
	}
	return out, nil
}

// AccountInfo: OneDrive works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "OneDrive works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
