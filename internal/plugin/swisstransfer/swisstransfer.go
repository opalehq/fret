// Package swisstransfer is the SwissTransfer carrier, Infomaniak's service for sending files.
//
// The API of the site describes a transfer and names the server that delivers it, without an
// account. A transfer opens as a folder; its files are linked as /d/TRANSFER#FILE.
//
// The sender limits how many times a transfer is downloaded, and every request for a file counts:
// a file is asked for once, whole, and never just to look at it.
package swisstransfer

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the address of the site.
const DefaultBaseURL = "https://www.swisstransfer.com"

const uuid = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`

var (
	pathRe  = regexp.MustCompile(`^/(?:[a-z]{2}/)?dl?/(` + uuid + `)/?$`)
	fileRe  = regexp.MustCompile(`^` + uuid + `$`)
	hostRe  = regexp.MustCompile(`^[a-z0-9.-]+$`)
	tokenRe = regexp.MustCompile(`^"([0-9a-f-]+)"$`)
)

// Hoster is the SwissTransfer carrier.
type Hoster struct {
	Base   string
	Scheme string // of the delivery servers
	Web    *plugin.Web
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster {
	return &Hoster{Base: DefaultBaseURL, Scheme: "https://", Web: web}
}

func (h *Hoster) Name() string                    { return "swisstransfer" }
func (h *Hoster) Title() string                   { return "SwissTransfer" }
func (h *Hoster) Domains() []string               { return []string{"swisstransfer.com"} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// parse returns the transfer, and the file inside it if the link names one.
func parse(u *url.URL) (id, file string) {
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || !plugin.MatchDomain(u.Hostname(), "swisstransfer.com") {
		return "", ""
	}
	if fileRe.MatchString(u.Fragment) {
		file = u.Fragment
	}
	return m[1], file
}

// Match recognises /d/ID links.
func (h *Hoster) Match(u *url.URL) bool { id, _ := parse(u); return id != "" }

// IsFolder reports links to a whole transfer.
func (h *Hoster) IsFolder(u *url.URL) bool { id, file := parse(u); return id != "" && file == "" }

type file struct {
	ID      string  `json:"UUID"`
	Name    string  `json:"fileName"`
	Size    int64   `json:"fileSizeInBytes"`
	Deleted *string `json:"deletedDate"`
}

type transfer struct {
	Type      string `json:"type"` // set instead of the rest: "expired", "need_password", "wrong_password"…
	Message   string `json:"message"`
	Credit    int    `json:"downloadCounterCredit"`
	Host      string `json:"downloadHost"`
	Container struct {
		ID    string `json:"UUID"`
		Files []file `json:"files"`
	} `json:"container"`
}

func open(link string) (id, fileID string, err error) {
	if u, perr := url.Parse(link); perr == nil {
		id, fileID = parse(u)
	}
	if id == "" {
		return "", "", plugin.Errorf(plugin.ErrPermanent, "invalid SwissTransfer link")
	}
	return id, fileID, nil
}

func (h *Hoster) transfer(ctx context.Context, id, password string) (transfer, error) {
	var r struct {
		Data transfer `json:"data"`
	}
	req := plugin.Request{URL: h.Base + "/api/links/" + id}
	if password != "" {
		req.Header = http.Header{"Authorization": {base64.StdEncoding.EncodeToString([]byte(password))}}
	}
	resp, err := h.Web.Do(ctx, req)
	switch {
	case err != nil:
		return transfer{}, err
	case resp.Status == http.StatusNotFound:
		return transfer{}, plugin.Errorf(plugin.ErrOffline, "SwissTransfer: transfer not found")
	case resp.Status >= 400:
		return transfer{}, plugin.HTTPStatusError(resp.Status, "SwissTransfer")
	}
	if err := resp.DecodeJSON(&r); err != nil {
		return transfer{}, err
	}
	switch t := r.Data; {
	case t.Type == "expired":
		return t, plugin.Errorf(plugin.ErrOffline, "SwissTransfer: transfer expired")
	case t.Type == "need_password":
		return t, plugin.Errorf(plugin.ErrPassword, "SwissTransfer: this transfer needs its password")
	case t.Type == "wrong_password":
		return t, plugin.Errorf(plugin.ErrPassword, "SwissTransfer: wrong password")
	case t.Type != "":
		return t, plugin.Errorf(plugin.ErrTemporary, "SwissTransfer: %s", t.Message)
	case !hostRe.MatchString(t.Host) && h.Base == DefaultBaseURL:
		return t, plugin.Errorf(plugin.ErrTemporary, "SwissTransfer did not name a server")
	}
	return r.Data, nil
}

func (h *Hoster) file(ctx context.Context, link, password string) (string, transfer, file, error) {
	id, fileID, err := open(link)
	if err != nil {
		return "", transfer{}, file{}, err
	}
	t, err := h.transfer(ctx, id, password)
	if err != nil {
		return "", t, file{}, err
	}
	for _, f := range t.Container.Files {
		if f.ID == fileID && f.Deleted == nil {
			return id, t, f, nil
		}
	}
	return "", t, file{}, plugin.Errorf(plugin.ErrOffline, "SwissTransfer: this file is no longer in the transfer")
}

// Check reads the name and weight of the file; those of a protected transfer stay unknown.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, _, f, err := h.file(ctx, link, "")
	if err != nil && plugin.KindOf(err) == plugin.ErrPassword {
		return plugin.FileInfo{Size: -1, Online: plugin.Online}, nil
	}
	return plugin.OfflineInfo(plugin.FileInfo{Name: f.Name, Size: f.Size, Online: plugin.Online}, err)
}

// Resolve builds the address of the file on the server that delivers the transfer.
func (h *Hoster) Resolve(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Delivery, error) {
	id, t, f, err := h.file(ctx, link, password)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if t.Credit <= 0 {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrPermanent, "SwissTransfer: this transfer has reached its download limit")
	}
	direct := h.Scheme + t.Host + "/api/download/" + id + "/" + f.ID
	if password != "" {
		resp, err := h.Web.Do(ctx, plugin.Request{
			URL:  h.Base + "/api/generateDownloadToken",
			JSON: map[string]string{"password": password, "containerUUID": t.Container.ID, "fileUUID": f.ID},
		})
		if err != nil {
			return plugin.Delivery{}, err
		}
		m := tokenRe.FindStringSubmatch(strings.TrimSpace(string(resp.Body)))
		if m == nil {
			return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "SwissTransfer did not give the token of this file")
		}
		direct += "?token=" + m[1]
	}
	return plugin.Delivery{URL: direct, Filename: f.Name, Size: f.Size, NoRanges: true}, nil
}

// List returns the files of the transfer.
func (h *Hoster) List(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Listing, error) {
	id, _, err := open(link)
	if err != nil {
		return plugin.Listing{}, err
	}
	t, err := h.transfer(ctx, id, password)
	if err != nil {
		return plugin.Listing{}, err
	}
	var out plugin.Listing
	for _, f := range t.Container.Files {
		if f.Deleted == nil {
			out.Files = append(out.Files, plugin.Entry{URL: DefaultBaseURL + "/d/" + id + "#" + f.ID, Name: f.Name, Size: f.Size})
		}
	}
	return out, nil
}

// AccountInfo: SwissTransfer works without an account.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "SwissTransfer works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
