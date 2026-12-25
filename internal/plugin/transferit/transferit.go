// Package transferit is the transfer.it carrier, MEGA's service for sending files.
//
// It runs on MEGA's API, but a transfer is not encrypted end to end: its nodes come with their
// keys, which only hide the names, and the server delivers the files in clear ("pt").
// A transfer opens as a folder; its files are linked as /t/ID#NODE.
package transferit

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/mega"
)

// DefaultBaseURL is the address of the API.
const DefaultBaseURL = "https://bt7.api.mega.co.nz/cs"

var (
	pathRe = regexp.MustCompile(`^/t/([\w-]{12,})/?$`)
	nodeRe = regexp.MustCompile(`^[\w-]{8}$`)
)

// Hoster is the transfer.it carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web
	seq  atomic.Int64
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster {
	h := &Hoster{Base: DefaultBaseURL, Web: web}
	h.seq.Store(time.Now().UnixNano() % 1e9)
	return h
}

func (h *Hoster) Name() string                    { return "transferit" }
func (h *Hoster) Title() string                   { return "transfer.it" }
func (h *Hoster) Domains() []string               { return []string{"transfer.it"} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// parse returns the transfer, and the file inside it if the link names one.
func parse(u *url.URL) (id, node string) {
	m := pathRe.FindStringSubmatch(u.Path)
	if m == nil || !plugin.MatchDomain(u.Hostname(), "transfer.it") {
		return "", ""
	}
	if nodeRe.MatchString(u.Fragment) {
		node = u.Fragment
	}
	return m[1], node
}

// Match recognises /t/ID links.
func (h *Hoster) Match(u *url.URL) bool { id, _ := parse(u); return id != "" }

// IsFolder reports links to a whole transfer.
func (h *Hoster) IsFolder(u *url.URL) bool { id, node := parse(u); return id != "" && node == "" }

func apiError(code int) error {
	switch code {
	case -8, -9, -11, -16: // expired, not found, access refused, taken down
		return plugin.Errorf(plugin.ErrOffline, "transfer.it: transfer not found or expired")
	case -14:
		return plugin.Errorf(plugin.ErrPassword, "transfer.it: this transfer needs its password")
	case -17:
		return plugin.WaitFor(time.Hour, "transfer.it: transfer quota exceeded")
	}
	return &plugin.Error{Kind: plugin.ErrTemporary, Wait: time.Minute, Msg: fmt.Sprintf("transfer.it: error %d", code)}
}

// call sends one command about a transfer ("" for the commands that name it themselves).
func (h *Hoster) call(ctx context.Context, id, password string, cmd map[string]any, out any) error {
	q := url.Values{"id": {fmt.Sprint(h.seq.Add(1))}, "v": {"3"}, "domain": {"transferit"}}
	if id != "" {
		q.Set("x", id)
		if password != "" {
			q.Set("pw", passwordHash(id, password))
		}
	}
	resp, err := h.Web.Do(ctx, plugin.Request{Method: http.MethodPost, URL: h.Base + "?" + q.Encode(), JSON: []any{cmd}})
	if err != nil {
		return err
	}
	if resp.Status >= 400 {
		return plugin.HTTPStatusError(resp.Status, "transfer.it")
	}
	// An error is a bare number, alone or in the list of results.
	body := bytes.TrimSpace(resp.Body)
	var code int
	var results []json.RawMessage
	if json.Unmarshal(body, &code) == nil {
		return apiError(code)
	}
	if json.Unmarshal(body, &results) != nil || len(results) == 0 {
		return plugin.Errorf(plugin.ErrTemporary, "transfer.it: unreadable answer")
	}
	if json.Unmarshal(results[0], &code) == nil {
		return apiError(code)
	}
	if json.Unmarshal(results[0], out) != nil {
		return plugin.Errorf(plugin.ErrTemporary, "transfer.it: unreadable answer")
	}
	return nil
}

// passwordHash is what the API takes instead of the password: PBKDF2, salted by the transfer.
func passwordHash(id, password string) string {
	raw, _ := base64.RawURLEncoding.DecodeString(id)
	salt := raw
	if len(id) == 12 {
		salt = raw[len(raw)-6:]
	} else if inner, err := base64.RawURLEncoding.DecodeString(string(raw)); err == nil && len(inner) >= 7 {
		salt = inner[len(inner)-7 : len(inner)-1] // longer IDs are encoded twice
	}
	key, err := pbkdf2.Key(sha256.New, strings.TrimSpace(password), bytes.Repeat(salt, 3), 100_000, 32)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(key)
}

type node struct {
	ID     string `json:"h"`
	Parent string `json:"p"`
	Type   int    `json:"t"` // 0 file, 1 folder
	Attrs  string `json:"a"`
	Key    string `json:"k"`
	Size   int64  `json:"s"`
}

func (n node) name() string {
	if name, err := mega.NodeName(n.Attrs, n.Key); err == nil && name != "" {
		return name
	}
	return n.ID
}

func (h *Hoster) nodes(ctx context.Context, id, password string) (map[string]node, []node, error) {
	var r struct {
		F []node `json:"f"`
	}
	if err := h.call(ctx, id, password, map[string]any{"a": "f", "c": 1, "r": 1}, &r); err != nil {
		return nil, nil, err
	}
	byID := map[string]node{}
	for _, n := range r.F {
		byID[n.ID] = n
	}
	return byID, r.F, nil
}

func open(link string) (id, nodeID string, err error) {
	if u, perr := url.Parse(link); perr == nil {
		id, nodeID = parse(u)
	}
	if id == "" {
		return "", "", plugin.Errorf(plugin.ErrPermanent, "invalid transfer.it link")
	}
	return id, nodeID, nil
}

func (h *Hoster) file(ctx context.Context, link, password string) (id string, n node, err error) {
	id, nodeID, err := open(link)
	if err != nil {
		return "", node{}, err
	}
	byID, _, err := h.nodes(ctx, id, password)
	if err != nil {
		return "", node{}, err
	}
	n, ok := byID[nodeID]
	if !ok || n.Type != 0 {
		return "", node{}, plugin.Errorf(plugin.ErrOffline, "transfer.it: this file is no longer in the transfer")
	}
	return id, n, nil
}

// Check reads the name and weight of the file; those of a protected transfer stay unknown.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	_, n, err := h.file(ctx, link, "")
	if err != nil && plugin.KindOf(err) == plugin.ErrPassword {
		return plugin.FileInfo{Size: -1, Online: plugin.Online}, nil
	}
	if err != nil {
		return plugin.OfflineInfo(plugin.FileInfo{}, err)
	}
	return plugin.FileInfo{Name: n.name(), Size: n.Size, Online: plugin.Online}, nil
}

// Resolve asks for the temporary link of the file, delivered in clear.
func (h *Hoster) Resolve(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Delivery, error) {
	id, n, err := h.file(ctx, link, password)
	if err != nil {
		return plugin.Delivery{}, err
	}
	var d struct {
		URL  string `json:"g"`
		Size int64  `json:"s"`
	}
	if err := h.call(ctx, id, password, map[string]any{"a": "g", "n": n.ID, "pt": 1, "g": 1, "ssl": 1}, &d); err != nil {
		return plugin.Delivery{}, err
	}
	if d.URL == "" {
		return plugin.Delivery{}, plugin.WaitFor(time.Hour, "transfer.it gives no download link for now")
	}
	return plugin.Delivery{URL: d.URL, Filename: n.name(), Size: d.Size}, nil
}

// List returns every file of the transfer, subfolders included.
func (h *Hoster) List(ctx context.Context, link, password string, _ *plugin.Account) (plugin.Listing, error) {
	id, _, err := open(link)
	if err != nil {
		return plugin.Listing{}, err
	}
	byID, nodes, err := h.nodes(ctx, id, password)
	if err != nil {
		return plugin.Listing{}, err
	}
	var info struct {
		Title string `json:"t"`
	}
	if err := h.call(ctx, "", "", map[string]any{"a": "xi", "xh": id}, &info); err != nil {
		return plugin.Listing{}, err
	}
	title, _ := base64.RawURLEncoding.DecodeString(strings.TrimRight(info.Title, "="))
	out := plugin.Listing{Name: strings.TrimSpace(string(title))}
	for _, n := range nodes {
		if n.Type != 0 {
			continue
		}
		var dirs []string
		for p, depth := byID[n.Parent], 0; p.ID != "" && byID[p.Parent].ID != "" && depth < 64; p, depth = byID[p.Parent], depth+1 {
			dirs = append([]string{strings.ReplaceAll(p.name(), "/", "_")}, dirs...)
		}
		out.Files = append(out.Files, plugin.Entry{
			URL: "https://transfer.it/t/" + id + "#" + n.ID, Name: n.name(), Size: n.Size, Dir: strings.Join(dirs, "/"),
		})
	}
	return out, nil
}

// AccountInfo: transfer.it works without an account.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "transfer.it works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
