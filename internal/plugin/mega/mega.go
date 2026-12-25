// Package mega is the MEGA carrier, for public file and folder links.
//
// MEGA encrypts everything on the client side: the key is in the link (#fragment), never sent
// to MEGA. The API (g.api.mega.co.nz/cs) gives the size, the encrypted attributes (name) and a
// temporary download link; the bytes received are AES-128-CTR encrypted and are decrypted while
// written (Delivery.Decrypt), which keeps resume and segments possible.
// Folders: the public listing gives every node with its key encrypted by the folder key.
//
// Free downloads are subject to a transfer quota per IP address: past it, MEGA refuses for a while.
package mega

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/opalehq/fret/internal/plugin"
)

const DefaultAPIURL = "https://g.api.mega.co.nz/cs"

var domains = []string{"mega.nz", "mega.co.nz", "mega.io", "mega.app"}

var (
	handleRe = regexp.MustCompile(`^[\w-]{8}$`)
	keyRe    = regexp.MustCompile(`^[\w-]{22,43}$`)
)

// Hoster is the MEGA carrier.
type Hoster struct {
	API string // https://g.api.mega.co.nz/cs
	Web *plugin.Web
	seq atomic.Int64
}

// New creates the carrier.
func New(web *plugin.Web) *Hoster {
	h := &Hoster{API: DefaultAPIURL, Web: web}
	h.seq.Store(time.Now().UnixNano() % 1e9)
	return h
}

func (h *Hoster) Name() string                    { return "mega" }
func (h *Hoster) Title() string                   { return "MEGA" }
func (h *Hoster) Domains() []string               { return domains }
func (h *Hoster) FreeSlots() int                  { return 1 } // transfer quota per IP: one file at a time
func (h *Hoster) Credentials() plugin.Credentials { return plugin.CredNone }

// link is a parsed MEGA link.
type link struct {
	folder bool   // folder link (possibly pointing at one of its files)
	handle string // public handle of the file or folder
	key    []byte // file key (32 bytes) or folder key (16 bytes)
	node   string // file inside a folder: its node handle
}

// parse reads the link forms:
//
//	https://mega.nz/file/H#K                https://mega.nz/#!H!K
//	https://mega.nz/folder/F#K              https://mega.nz/#F!F!K
//	https://mega.nz/folder/F#K/file/N       https://mega.nz/#F!F!K!N
func parse(raw string) (link, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return link{}, false
	}
	ok := false
	for _, d := range domains {
		ok = ok || plugin.MatchDomain(u.Hostname(), d)
	}
	if !ok {
		return link{}, false
	}
	var l link
	var key string
	path := strings.Trim(u.Path, "/")
	switch {
	case strings.HasPrefix(path, "file/"):
		l.handle, key = strings.TrimPrefix(path, "file/"), u.Fragment
	case strings.HasPrefix(path, "folder/"):
		l.folder, l.handle = true, strings.TrimPrefix(path, "folder/")
		key = u.Fragment
		if k, rest, found := strings.Cut(key, "/"); found {
			key = k
			rest = strings.TrimPrefix(rest, "folder/") // a subfolder link opens the whole folder
			if n, ok := strings.CutPrefix(rest, "file/"); ok {
				l.node = n
			}
		}
	case path == "" && strings.HasPrefix(u.Fragment, "!"):
		parts := strings.Split(u.Fragment[1:], "!")
		if len(parts) < 2 {
			return link{}, false
		}
		l.handle, key = parts[0], parts[1]
	case path == "" && strings.HasPrefix(u.Fragment, "F!"):
		parts := strings.Split(u.Fragment[2:], "!")
		if len(parts) < 2 {
			return link{}, false
		}
		l.folder, l.handle, key = true, parts[0], parts[1]
		if len(parts) > 2 {
			l.node = parts[2]
		}
	default:
		return link{}, false
	}
	if !handleRe.MatchString(l.handle) || !keyRe.MatchString(key) || l.node != "" && !handleRe.MatchString(l.node) {
		return link{}, false
	}
	k, err := b64(key)
	want := 32
	if l.folder {
		want = 16
	}
	if err != nil || len(k) != want {
		return link{}, false
	}
	l.key = k
	return l, true
}

// Match recognises file and folder links carrying their key.
func (h *Hoster) Match(u *url.URL) bool {
	_, ok := parse(u.String())
	return ok
}

// IsFolder recognises folder links that do not point at one of their files.
func (h *Hoster) IsFolder(u *url.URL) bool {
	l, ok := parse(u.String())
	return ok && l.folder && l.node == ""
}

func b64(s string) ([]byte, error) {
	s = strings.NewReplacer("-", "+", "_", "/", ",", "").Replace(s)
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
}

// ---------- Cryptography ----------

// fileKey folds a 32-byte node key into the AES key, the CTR nonce and the meta-MAC.
func fileKey(k []byte) (aesKey, nonce []byte) {
	aesKey = make([]byte, 16)
	for i := range aesKey {
		aesKey[i] = k[i] ^ k[i+16]
	}
	return aesKey, k[16:24]
}

// keystream returns the content decryption positioned at a byte offset.
func keystream(aesKey, nonce []byte) func(int64) cipher.Stream {
	block, _ := aes.NewCipher(aesKey) // 16 bytes: no error
	return func(off int64) cipher.Stream {
		iv := make([]byte, aes.BlockSize)
		copy(iv, nonce)
		binary.BigEndian.PutUint64(iv[8:], uint64(off/aes.BlockSize)) //nolint:gosec // offset ≥ 0
		s := cipher.NewCTR(block, iv)
		if skip := off % aes.BlockSize; skip > 0 {
			junk := make([]byte, skip)
			s.XORKeyStream(junk, junk)
		}
		return s
	}
}

// attrs decrypts node attributes: AES-CBC, zero IV, "MEGA{json}" padded with zeros.
func attrs(at string, aesKey []byte) (name string, err error) {
	raw, err := b64(at)
	if err != nil || len(raw) == 0 || len(raw)%aes.BlockSize != 0 {
		return "", errors.New("unreadable attributes")
	}
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return "", err
	}
	out := make([]byte, len(raw))
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(out, raw)
	out = bytes.TrimRight(out, "\x00")
	j, ok := bytes.CutPrefix(out, []byte("MEGA"))
	if !ok {
		return "", errors.New("wrong key")
	}
	var a struct {
		N string `json:"n"`
	}
	if err := json.Unmarshal(j, &a); err != nil {
		return "", errors.New("wrong key")
	}
	return a.N, nil
}

// NodeName reads the name of a node from its attributes and its own key, both as the API gives
// them. transfer.it, which runs on MEGA's API, gives the keys of its nodes in clear.
func NodeName(at, key string) (string, error) {
	k, err := b64(key)
	if err != nil {
		return "", err
	}
	if len(k) == 32 {
		k, _ = fileKey(k)
	}
	return attrs(at, k)
}

// decryptKey decrypts a node key with the folder key (AES-ECB, block by block).
func decryptKey(enc, folderKey []byte) ([]byte, error) {
	if len(enc) == 0 || len(enc)%aes.BlockSize != 0 {
		return nil, errors.New("unreadable node key")
	}
	block, err := aes.NewCipher(folderKey)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(enc))
	for i := 0; i < len(enc); i += aes.BlockSize {
		block.Decrypt(out[i:i+aes.BlockSize], enc[i:i+aes.BlockSize])
	}
	return out, nil
}

// ---------- API ----------

// apiError classifies a MEGA error code.
func apiError(code int) error {
	switch code {
	case -9, -11, -16: // not found, access refused, blocked (takedown)
		return plugin.Errorf(plugin.ErrOffline, "MEGA: the file or folder no longer exists or was taken down (%d)", code)
	case -17:
		return plugin.WaitFor(time.Hour, "MEGA: transfer quota exceeded")
	case -3, -4, -18:
		return &plugin.Error{Kind: plugin.ErrTemporary, Wait: time.Minute, Msg: fmt.Sprintf("MEGA is busy, try again later (%d)", code)}
	case -2:
		return plugin.Errorf(plugin.ErrPermanent, "MEGA: invalid link")
	case -6:
		return &plugin.Error{Kind: plugin.ErrTemporary, Wait: 15 * time.Minute, Msg: "MEGA refuses for now: too many accesses to this file (-6)"}
	}
	return plugin.Errorf(plugin.ErrTemporary, "MEGA: error %d", code)
}

// call sends one command; folder is the public folder handle for folder commands, "" otherwise.
func (h *Hoster) call(ctx context.Context, folder string, cmd map[string]any, out any) error {
	q := url.Values{"id": {fmt.Sprint(h.seq.Add(1))}}
	if folder != "" {
		q.Set("n", folder)
	}
	resp, err := h.Web.Do(ctx, plugin.Request{Method: http.MethodPost, URL: h.API + "?" + q.Encode(), JSON: []any{cmd}})
	if err != nil {
		return err
	}
	if resp.Status >= 400 {
		return plugin.HTTPStatusError(resp.Status, "MEGA")
	}
	body := bytes.TrimSpace(resp.Body)
	var code int
	if json.Unmarshal(body, &code) == nil { // whole request refused: a bare number
		return apiError(code)
	}
	var results []json.RawMessage
	if err := json.Unmarshal(body, &results); err != nil || len(results) == 0 {
		return plugin.Errorf(plugin.ErrTemporary, "MEGA: unreadable answer")
	}
	if json.Unmarshal(results[0], &code) == nil {
		return apiError(code)
	}
	var e struct {
		E int `json:"e"`
	}
	if json.Unmarshal(results[0], &e) == nil && e.E < 0 {
		return apiError(e.E)
	}
	return json.Unmarshal(results[0], out)
}

type download struct {
	Size int64  `json:"s"`
	At   string `json:"at"`
	URL  string `json:"g"`
}

// node is an entry of a folder listing.
type node struct {
	Handle string `json:"h"`
	Parent string `json:"p"`
	Type   int    `json:"t"` // 0 file, 1 folder
	Attrs  string `json:"a"`
	Key    string `json:"k"`
	Size   int64  `json:"s"`
}

// keys returns the candidate keys of a node: "owner:key/owner:key" holds one key per share it
// belongs to, and decrypting with the folder key never fails by itself (the attributes tell).
func (n node) keys(folderKey []byte) [][]byte {
	var out [][]byte
	for _, part := range strings.Split(n.Key, "/") {
		_, enc, found := strings.Cut(part, ":")
		if !found {
			continue
		}
		raw, err := b64(enc)
		if err != nil {
			continue
		}
		if k, err := decryptKey(raw, folderKey); err == nil {
			out = append(out, k)
		}
	}
	return out
}

// open finds the node key that decrypts its attributes, and its name.
func (n node) open(folderKey []byte) (key []byte, name string, ok bool) {
	for _, k := range n.keys(folderKey) {
		ak := k
		if n.Type == 0 {
			if len(k) != 32 {
				continue
			}
			ak, _ = fileKey(k)
		} else if len(k) != 16 {
			continue
		}
		if name, err := attrs(n.Attrs, ak); err == nil {
			return k, name, true
		}
	}
	return nil, "", false
}

// folderNodes lists a public folder: its nodes, decrypted keys and names.
type entry struct {
	node
	key  []byte
	name string
	dir  string // subfolder inside the shared folder ("a/b"), "" at its root
}

func (h *Hoster) folder(ctx context.Context, l link) (root string, files []entry, err error) {
	var res struct {
		F []node `json:"f"`
	}
	if err := h.call(ctx, l.handle, map[string]any{"a": "f", "c": 1, "r": 1, "ca": 1}, &res); err != nil {
		return "", nil, err
	}
	known := map[string]bool{}
	for _, n := range res.F {
		known[n.Handle] = true
	}
	type dirNode struct{ name, parent string }
	dirs := map[string]dirNode{} // subfolders (the shared root excluded)
	for _, n := range res.F {
		k, name, ok := n.open(l.key)
		if !ok {
			continue
		}
		switch {
		case n.Type == 1 && !known[n.Parent] && root == "":
			root = name
		case n.Type == 1 && known[n.Parent]:
			dirs[n.Handle] = dirNode{name: strings.ReplaceAll(name, "/", "_"), parent: n.Parent}
		case n.Type == 0:
			files = append(files, entry{node: n, key: k, name: name})
		}
	}
	// Each file's path from the shared root, by walking up its subfolders (bounded against cycles).
	for i := range files {
		var parts []string
		for p, depth := files[i].Parent, 0; depth < 64; depth++ {
			d, ok := dirs[p]
			if !ok {
				break
			}
			parts = append([]string{d.name}, parts...)
			p = d.parent
		}
		files[i].dir = strings.Join(parts, "/")
	}
	if len(res.F) > 0 && root == "" && len(files) == 0 {
		return "", nil, plugin.Errorf(plugin.ErrPermanent, "MEGA: the key of this folder link is wrong")
	}
	return root, files, nil
}

// fileLink resolves a file: its key, name and download answer.
func (h *Hoster) file(ctx context.Context, l link) (dl download, key []byte, name string, err error) {
	switch {
	case !l.folder:
		key = l.key
		err = h.call(ctx, "", map[string]any{"a": "g", "g": 1, "ssl": 2, "p": l.handle}, &dl)
	case l.node != "":
		_, files, ferr := h.folder(ctx, l)
		if ferr != nil {
			return dl, nil, "", ferr
		}
		for _, f := range files {
			if f.Handle == l.node {
				key = f.key
			}
		}
		if key == nil {
			return dl, nil, "", plugin.Errorf(plugin.ErrOffline, "MEGA: this file is no longer in the folder")
		}
		err = h.call(ctx, l.handle, map[string]any{"a": "g", "g": 1, "ssl": 2, "n": l.node}, &dl)
	default:
		return dl, nil, "", plugin.Errorf(plugin.ErrPermanent, "MEGA: a folder is not a file")
	}
	if err != nil {
		return dl, nil, "", err
	}
	aesKey, _ := fileKey(key)
	if name, err = attrs(dl.At, aesKey); err != nil {
		return dl, nil, "", plugin.Errorf(plugin.ErrPermanent, "MEGA: the key of this link is wrong")
	}
	return dl, key, name, nil
}

// Check reads the name and size; a file without a download link is reported as such.
func (h *Hoster) Check(ctx context.Context, raw string) (plugin.FileInfo, error) {
	l, ok := parse(raw)
	if !ok {
		return plugin.FileInfo{}, plugin.Errorf(plugin.ErrPermanent, "invalid MEGA link")
	}
	dl, _, name, err := h.file(ctx, l)
	if plugin.KindOf(err) == plugin.ErrOffline {
		return plugin.FileInfo{Size: -1, Online: plugin.Offline}, nil
	}
	if err != nil {
		return plugin.FileInfo{}, err
	}
	return plugin.FileInfo{Name: name, Size: dl.Size, Online: plugin.Online}, nil
}

// Resolve returns the temporary download link and the decryption of its content.
func (h *Hoster) Resolve(ctx context.Context, raw, _ string, _ *plugin.Account) (plugin.Delivery, error) {
	l, ok := parse(raw)
	if !ok {
		return plugin.Delivery{}, plugin.Errorf(plugin.ErrPermanent, "invalid MEGA link (the key after # is required)")
	}
	dl, key, name, err := h.file(ctx, l)
	if err != nil {
		return plugin.Delivery{}, err
	}
	if dl.URL == "" {
		return plugin.Delivery{}, plugin.WaitFor(time.Hour, "MEGA gives no download link for now (transfer quota?)")
	}
	aesKey, nonce := fileKey(key)
	return plugin.Delivery{URL: dl.URL, Filename: name, Size: dl.Size, Decrypt: keystream(aesKey, nonce)}, nil
}

// List returns every file of the folder, subfolders included, as links to the file in the folder.
func (h *Hoster) List(ctx context.Context, raw, _ string, _ *plugin.Account) (plugin.Listing, error) {
	l, ok := parse(raw)
	if !ok || !l.folder {
		return plugin.Listing{}, plugin.Errorf(plugin.ErrPermanent, "invalid MEGA folder link")
	}
	root, files, err := h.folder(ctx, l)
	if err != nil {
		return plugin.Listing{}, err
	}
	key := base64.RawURLEncoding.EncodeToString(l.key)
	out := plugin.Listing{Name: root}
	for _, f := range files {
		out.Files = append(out.Files, plugin.Entry{
			URL:  "https://mega.nz/folder/" + l.handle + "#" + key + "/file/" + f.Handle,
			Name: f.name, Size: f.Size, Dir: f.dir,
		})
	}
	return out, nil
}

// AccountInfo: MEGA works without an account in Fret.
func (h *Hoster) AccountInfo(context.Context, plugin.Account) (plugin.AccountStatus, error) {
	return plugin.AccountStatus{}, plugin.Errorf(plugin.ErrUnsupported, "MEGA works without an account")
}

var (
	_ plugin.Hoster = (*Hoster)(nil)
	_ plugin.Folder = (*Hoster)(nil)
)
