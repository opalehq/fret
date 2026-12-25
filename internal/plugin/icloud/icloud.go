// Package icloud is the iCloud Drive carrier, for files shared with anyone who has the link.
//
// Apple's CloudKit service describes a shared file and gives its address without an account.
// Shared folders only open to an Apple account, which Fret does not use.
package icloud

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

const domain = "icloud.com"

var pathRe = regexp.MustCompile(`^/iclouddrive/([A-Za-z0-9_-]{20,})/?$`)

// Hoster is the iCloud Drive carrier.
type Hoster struct {
	Base string // address of CloudKit
	Web  *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster {
	return &Hoster{Base: "https://ckdatabasews.icloud.com", Web: web}
}

func (h *Hoster) Name() string                    { return "icloud" }
func (h *Hoster) Title() string                   { return "iCloud Drive" }
func (h *Hoster) Domains() []string               { return []string{domain} }
func (h *Hoster) FreeSlots() int                  { return 0 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

func parse(u *url.URL) string {
	if m := pathRe.FindStringSubmatch(u.Path); m != nil && plugin.MatchDomain(u.Hostname(), domain) {
		return m[1]
	}
	return ""
}

// Match recognises icloud.com/iclouddrive/ID links.
func (h *Hoster) Match(u *url.URL) bool { return parse(u) != "" }

// answer is what CloudKit says of a shared link.
type answer struct {
	Results []struct {
		Error string `json:"serverErrorCode"`
		Share struct {
			Permission string `json:"publicPermission"`
		} `json:"share"`
		Record *struct {
			Type   string `json:"recordType"`
			Fields struct {
				Name struct {
					Value []byte `json:"value"`
				} `json:"encryptedBasename"` // base64, not encrypted for a shared file
				Extension struct {
					Value string `json:"value"`
				} `json:"extension"`
				Content struct {
					Value struct {
						Size int64  `json:"size"`
						URL  string `json:"downloadURL"`
					} `json:"value"`
				} `json:"fileContent"`
			} `json:"fields"`
		} `json:"rootRecord"`
	} `json:"results"`
}

func (h *Hoster) deliver(ctx context.Context, link string) (plugin.Delivery, error) {
	id := ""
	if u, err := url.Parse(link); err == nil {
		id = parse(u)
	}
	if id == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrPermanent, "invalid iCloud Drive link")
	}
	resp, err := h.Web.Do(ctx, plugin.Request{
		URL:  h.Base + "/database/1/com.apple.cloudkit/production/public/records/resolve",
		JSON: map[string]any{"shortGUIDs": []map[string]string{{"value": id}}},
	})
	if err != nil {
		return plugin.Delivery{}, err
	}
	if resp.Status >= 400 {
		return plugin.Delivery{}, plugin.HTTPStatusError(resp.Status, "iCloud Drive")
	}
	var a answer
	if err := resp.DecodeJSON(&a); err != nil {
		return plugin.Delivery{}, err
	}
	if len(a.Results) == 0 {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "iCloud Drive did not describe the file")
	}
	r := a.Results[0]
	switch {
	case r.Error == "NOT_FOUND":
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrOffline, "iCloud Drive: link not found or no longer shared")
	case r.Error != "":
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "iCloud Drive answered %s", r.Error)
	case r.Share.Permission == "NONE" || r.Record == nil:
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "iCloud Drive: this link is only open to the people invited to it")
	case r.Record.Type == "structure":
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "iCloud Drive: shared folders only open with an Apple account")
	case r.Record.Fields.Content.Value.URL == "":
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrUnsupported, "iCloud Drive: this item cannot be downloaded as a file")
	}
	f := r.Record.Fields
	name := string(f.Name.Value)
	if ext := f.Extension.Value; ext != "" {
		name += "." + ext
	}
	// The address names the file through a placeholder.
	direct := strings.ReplaceAll(f.Content.Value.URL, "${f}", url.PathEscape(name))
	return plugin.Delivery{URL: direct, Filename: name, Size: f.Content.Value.Size}, nil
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

// AccountInfo: iCloud Drive works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "iCloud Drive works without an account")
}

var _ plugin.Hoster = (*Hoster)(nil)
