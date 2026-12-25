// Package webshare is the Webshare.cz carrier (https://webshare.cz/apidoc/).
//
// The API answers XML. Files download without an account, slowly and in one piece: the free file
// servers refuse partial requests. A VIP account opens a session with a digest of its password.
package webshare

import (
	"context"
	"crypto/sha1" //nolint:gosec // digest imposed by the API
	"encoding/hex"
	"encoding/xml"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

// DefaultBaseURL is the site address, with the API under /api.
const DefaultBaseURL = "https://webshare.cz"

const pageSize = 100

// linkRe reads /file/ID and /folder/ID, in the path or after the site's "#".
var linkRe = regexp.MustCompile(`^/(file|folder)/(\w+)`)

// Hoster is the Webshare carrier.
type Hoster struct {
	Base string
	Web  *plugin.Web

	mu       sync.Mutex
	sessions map[string]string // user name and password → session token
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster {
	return &Hoster{Base: DefaultBaseURL, Web: web, sessions: map[string]string{}}
}

func (h *Hoster) Name() string                    { return "webshare" }
func (h *Hoster) Title() string                   { return "Webshare" }
func (h *Hoster) Domains() []string               { return []string{"webshare.cz"} }
func (h *Hoster) FreeSlots() int                  { return 2 }
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredLoginPassword }

// parse returns what the link leads to ("file" or "folder") and its identifier.
func parse(u *url.URL) (kind, id string) {
	if !plugin.MatchDomain(u.Hostname(), "webshare.cz") {
		return "", ""
	}
	for _, p := range []string{u.Fragment, u.Path} {
		if m := linkRe.FindStringSubmatch(p); m != nil {
			return m[1], m[2]
		}
	}
	return "", ""
}

func ident(link, want string) (string, error) {
	if u, err := url.Parse(link); err == nil {
		if kind, id := parse(u); kind == want {
			return id, nil
		}
	}
	return "", plugin.Errorf(plugin.ErrPermanent, "invalid Webshare link")
}

// Match recognises file and folder links.
func (h *Hoster) Match(u *url.URL) bool { kind, _ := parse(u); return kind != "" }

// IsFolder recognises folder links.
func (h *Hoster) IsFolder(u *url.URL) bool { kind, _ := parse(u); return kind == "folder" }

// errSession says nothing about the account: signing in tells whether it is accepted.
var errSession = plugin.Errorf(plugin.ErrTemporary, "Webshare: session expired")

// call runs an API method and classifies its documented errors.
func (h *Hoster) call(ctx context.Context, method string, form url.Values, out any) error {
	resp, err := h.Web.Do(ctx, plugin.Request{URL: h.Base + "/api/" + method + "/", Form: form})
	if err != nil {
		return err
	}
	var r struct {
		Status  string `xml:"status"`
		Code    string `xml:"code"`
		Message string `xml:"message"`
	}
	if xml.Unmarshal(resp.Body, &r) != nil || r.Status == "" {
		if resp.Status >= 400 {
			return plugin.HTTPStatusError(resp.Status, "Webshare")
		}
		return plugin.Errorf(plugin.ErrTemporary, "unreadable answer from Webshare (HTTP %d)", resp.Status)
	}
	if r.Status == "OK" {
		if err := xml.Unmarshal(resp.Body, out); err != nil {
			return plugin.Errorf(plugin.ErrTemporary, "unexpected answer from Webshare")
		}
		return nil
	}
	e := &plugin.Error{Msg: "Webshare: " + r.Message}
	switch r.Code {
	case "FILE_INFO_FATAL_1", "FILE_LINK_FATAL_1", "FILE_PASSWORD_SALT_FATAL_1", "FOLDER_FATAL_1",
		"FILE_INFO_FATAL_3", "FILE_LINK_FATAL_6": // not found, or withdrawn from the public
		e.Kind = plugin.ErrOffline
	case "FILE_INFO_FATAL_2", "FILE_LINK_FATAL_3":
		e.Kind = plugin.ErrPassword
	case "FILE_LINK_FATAL_5": // too many running downloads
		e.Kind, e.Wait = plugin.ErrWait, 5*time.Minute
	case "SALT_FATAL_1", "LOGIN_FATAL_1", "LOGIN_FATAL_2", "LOGIN_FATAL_3": // unknown, refused or banned
		e.Kind = plugin.ErrAuth
	case "GET_USER_DATA_1":
		return errSession
	default: // FILE_LINK_FATAL_4: temporarily unavailable
		e.Kind = plugin.ErrTemporary
	}
	return e
}

// digest is the form of a password the API asks for: SHA1(MD5_CRYPT(password)).
func digest(password, salt string) string {
	sum := sha1.Sum([]byte(md5Crypt([]byte(password), []byte(salt)))) //nolint:gosec // imposed by the API
	return hex.EncodeToString(sum[:])
}

func (h *Hoster) login(ctx context.Context, acc plugin.Account, fresh bool) (string, error) {
	k := acc.Login + "\n" + acc.APIKey
	h.mu.Lock()
	tok := h.sessions[k]
	h.mu.Unlock()
	if tok != "" && !fresh {
		return tok, nil
	}
	var s struct {
		Salt string `xml:"salt"`
	}
	if err := h.call(ctx, "salt", url.Values{"username_or_email": {acc.Login}}, &s); err != nil {
		return "", err
	}
	var l struct {
		Token string `xml:"token"`
	}
	form := url.Values{"username_or_email": {acc.Login}, "password": {digest(acc.APIKey, s.Salt)}, "keep_logged_in": {"1"}}
	if err := h.call(ctx, "login", form, &l); err != nil {
		return "", err
	}
	if l.Token == "" {
		return "", plugin.Errorf(plugin.ErrTemporary, "Webshare did not open a session")
	}
	h.mu.Lock()
	h.sessions[k] = l.Token
	h.mu.Unlock()
	return l.Token, nil
}

type userData struct {
	Username string `xml:"username"`
	VIP      string `xml:"vip"`
	Until    string `xml:"vip_until"`
}

// user reads the account, signing in again once if the session was forgotten.
func (h *Hoster) user(ctx context.Context, acc plugin.Account) (string, userData, error) {
	var u userData
	tok, err := h.login(ctx, acc, false)
	if err != nil {
		return "", u, err
	}
	if err = h.call(ctx, "user_data", url.Values{"wst": {tok}}, &u); !errors.Is(err, errSession) {
		return tok, u, err
	}
	if tok, err = h.login(ctx, acc, true); err != nil {
		return "", u, err
	}
	err = h.call(ctx, "user_data", url.Values{"wst": {tok}}, &u)
	return tok, u, err
}

type file struct {
	Ident    string `xml:"ident"`
	Name     string `xml:"name"`
	Size     string `xml:"size"`
	Password string `xml:"password"`
	Removed  string `xml:"removed"`
}

func (f file) size() int64 {
	if n, err := strconv.ParseInt(f.Size, 10, 64); err == nil && n > 0 {
		return n
	}
	return -1
}

// Check reads the file information.
func (h *Hoster) Check(ctx context.Context, link string) (plugin.FileInfo, error) {
	id, err := ident(link, "file")
	if err != nil {
		return plugin.FileInfo{}, err
	}
	var f file
	if err := h.call(ctx, "file_info", url.Values{"ident": {id}}, &f); err != nil {
		switch plugin.KindOf(err) {
		case plugin.ErrOffline:
			return plugin.FileInfo{Size: -1, Online: plugin.Offline}, nil
		case plugin.ErrPassword:
			return plugin.FileInfo{Size: -1, Online: plugin.Online}, nil // it exists, its name is hidden
		}
		return plugin.FileInfo{}, err
	}
	if f.Removed == "1" {
		return plugin.FileInfo{Size: -1, Online: plugin.Offline}, nil
	}
	return plugin.FileInfo{Name: f.Name, Size: f.size(), Online: plugin.Online}, nil
}

// Resolve asks for the direct link, with the session of a VIP account or without.
func (h *Hoster) Resolve(ctx context.Context, link, password string, acc *plugin.Account) (plugin.Delivery, error) {
	id, err := ident(link, "file")
	if err != nil {
		return plugin.Delivery{}, err
	}
	form := url.Values{"ident": {id}}
	if acc != nil {
		tok, u, err := h.user(ctx, *acc)
		if err != nil {
			return plugin.Delivery{}, err
		}
		if u.VIP != "1" {
			return plugin.Delivery{}, plugin.Errorf(plugin.ErrQuota, "Webshare: this account is not VIP")
		}
		form.Set("wst", tok)
	}
	var f file
	err = h.call(ctx, "file_info", form, &f)
	if password != "" && (f.Password == "1" || err != nil && plugin.KindOf(err) == plugin.ErrPassword) {
		var s struct {
			Salt string `xml:"salt"`
		}
		if err := h.call(ctx, "file_password_salt", url.Values{"ident": {id}}, &s); err != nil {
			return plugin.Delivery{}, err
		}
		form.Set("password", digest(password, s.Salt))
		err = h.call(ctx, "file_info", form, &f)
	}
	if err != nil {
		return plugin.Delivery{}, err
	}
	form.Set("force_https", "1")
	var l struct {
		Link string `xml:"link"`
	}
	if err := h.call(ctx, "file_link", form, &l); err != nil {
		return plugin.Delivery{}, err
	}
	if l.Link == "" {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrTemporary, "Webshare did not return a link")
	}
	d := plugin.Delivery{URL: l.Link, Filename: f.Name, Size: f.size()}
	if acc == nil {
		d.MaxSegments, d.NoRanges = 1, true
	}
	return d, nil
}

// List returns the files of a folder; its subfolders are opened in turn.
func (h *Hoster) List(ctx context.Context, link, _ string, _ *plugin.Account) (plugin.Listing, error) {
	id, err := ident(link, "folder")
	if err != nil {
		return plugin.Listing{}, err
	}
	var out plugin.Listing
	seen := map[string]bool{}
	for offset := 0; ; offset += pageSize {
		var p struct {
			Name    string `xml:"name"`
			Total   int    `xml:"total"`
			Folders []file `xml:"folder"`
			Files   []file `xml:"file"`
		}
		form := url.Values{
			"ident": {id}, "offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(pageSize)}, "subfolders": {"1"},
		}
		if err := h.call(ctx, "folder", form, &p); err != nil {
			return plugin.Listing{}, err
		}
		out.Name = p.Name
		fresh := false
		add := func(f file, kind string) {
			if f.Ident == "" || seen[kind+f.Ident] {
				return
			}
			seen[kind+f.Ident], fresh = true, true
			out.Files = append(out.Files, plugin.Entry{
				URL: h.Base + "/#/" + kind + "/" + f.Ident, Name: f.Name, Size: f.size(), Folder: kind == "folder",
			})
		}
		for _, f := range p.Folders {
			add(f, "folder")
		}
		for _, f := range p.Files {
			add(f, "file")
		}
		if !fresh || offset+pageSize >= p.Total {
			return out, nil
		}
	}
}

// AccountInfo signs in and reads the VIP status.
func (h *Hoster) AccountInfo(ctx context.Context, acc plugin.Account) (plugin.AccountStatus, error) {
	if _, err := h.login(ctx, acc, true); err != nil {
		return plugin.AccountStatus{}, err
	}
	_, u, err := h.user(ctx, acc)
	if err != nil {
		return plugin.AccountStatus{}, err
	}
	st := plugin.AccountStatus{Premium: u.VIP == "1", Username: u.Username}
	if t, err := time.Parse("2006-01-02 15:04:05", u.Until); err == nil {
		st.ExpiresAt = t
	}
	return st, nil
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
