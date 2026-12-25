// Package qbittorrent drives qBittorrent 5.0 and later through its Web API (2.11 and later).
package qbittorrent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/clients"
)

const maxAnswer = 128 << 20 // thousands of torrents make a few MiB

// Driver opens connections to qBittorrent.
type Driver struct{ userAgent string }

// New returns the driver.
func New(userAgent string) *Driver { return &Driver{userAgent: userAgent} }

func (*Driver) Name() string       { return "qbittorrent" }
func (*Driver) Title() string      { return "qBittorrent" }
func (*Driver) Kind() clients.Kind { return clients.KindTorrent }

// Open returns a connection. A secret without a login is an API key; without both, qBittorrent must let
// the address of Fret in without a password.
func (d *Driver) Open(c clients.Conn) clients.Client {
	jar, _ := cookiejar.New(nil) // never fails without options
	return &client{
		conn: c, userAgent: d.userAgent,
		http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse // the credentials stay at the address they were typed for
		}},
	}
}

type client struct {
	conn      clients.Conn
	userAgent string
	http      *http.Client

	loginMu sync.Mutex

	mu       sync.Mutex // one reading of the changes at a time
	rid      int64
	torrents map[string]*torrent // by hash
}

// torrent holds the fields Fret reads. An update only gives those that changed.
type torrent struct {
	V1        string  `json:"infohash_v1"`
	V2        string  `json:"infohash_v2"`
	Name      string  `json:"name"`
	State     string  `json:"state"`
	Error     string  `json:"error"` // since Web API 2.17
	Size      int64   `json:"size"`  // of the chosen files
	Completed int64   `json:"completed"`
	Uploaded  int64   `json:"uploaded"`
	Down      int64   `json:"dlspeed"`
	Up        int64   `json:"upspeed"`
	Ratio     float64 `json:"ratio"`
	Path      string  `json:"content_path"`
	AddedOn   int64   `json:"added_on"`
	Magnet    string  `json:"magnet_uri"`
}

// id names a torrent for Fret. qBittorrent calls a hybrid torrent by its v2 hash, and one added from a v1
// magnet turns out to be hybrid later: the v1 hash does not change.
func (t *torrent) id(hash string) string {
	if t.V1 != "" {
		return t.V1
	}
	return hash
}

// reply is an answer of qBittorrent.
type reply struct {
	status int
	body   []byte
}

// call sends a request, signing in first when the session is missing or over. body is sent as is.
func (c *client) call(ctx context.Context, method, path, contentType string, body []byte) (reply, error) {
	r, err := c.send(ctx, method, path, contentType, body)
	if err == nil && r.status == http.StatusUnauthorized && (c.conn.Login != "" || c.conn.Secret == "") {
		// Without a session, qBittorrent answers 403. This 401 comes before: common in Docker, when the
		// port is not the same outside.
		return r, fmt.Errorf("%w: its Host header validation expects another name or port in the address", clients.ErrAuth)
	}
	if err != nil || r.status != http.StatusForbidden || c.conn.Login == "" {
		return r, refused(r, err)
	}
	if err := c.login(ctx); err != nil {
		return reply{}, err
	}
	r, err = c.send(ctx, method, path, contentType, body)
	return r, refused(r, err)
}

func refused(r reply, err error) error {
	switch {
	case err != nil:
		return err
	case r.status == http.StatusUnauthorized, r.status == http.StatusForbidden:
		return clients.ErrAuth
	case r.status >= 500:
		return fmt.Errorf("%w: HTTP %d", clients.ErrUnreachable, r.status)
	case r.status >= 300 && r.status < 400:
		return fmt.Errorf("%w: the address redirects elsewhere", clients.ErrUnsupported)
	}
	return nil
}

func (c *client) send(ctx context.Context, method, path, contentType string, body []byte) (reply, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.conn.URL+"/api/v2/"+path, bytes.NewReader(body))
	if err != nil {
		return reply{}, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.conn.Login == "" && c.conn.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.conn.Secret)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return reply{}, fmt.Errorf("%w: %w", clients.ErrUnreachable, bare(err))
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return reply{}, fmt.Errorf("%w: %w", clients.ErrUnreachable, bare(err))
	}
	return reply{resp.StatusCode, data}, nil
}

// bare drops the address http puts in its errors: it is on the same screen already.
func bare(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func (c *client) login(ctx context.Context) error {
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	form := url.Values{"username": {c.conn.Login}, "password": {c.conn.Secret}}
	r, err := c.send(ctx, http.MethodPost, "auth/login", "application/x-www-form-urlencoded", []byte(form.Encode()))
	if err != nil {
		return err
	}
	if r.status == http.StatusForbidden {
		return fmt.Errorf("%w: too many attempts, qBittorrent blocks this address for a while", clients.ErrAuth)
	}
	// Before Web API 2.14, a wrong password answers 200 "Fails.".
	if r.status == http.StatusOK && strings.HasPrefix(string(r.body), "Fails") {
		return clients.ErrAuth
	}
	return refused(r, nil)
}

func (c *client) get(ctx context.Context, path string) (reply, error) {
	return c.call(ctx, http.MethodGet, path, "", nil)
}

func (c *client) post(ctx context.Context, path string, form url.Values) (reply, error) {
	return c.call(ctx, http.MethodPost, path, "application/x-www-form-urlencoded", []byte(form.Encode()))
}

// Version refuses qBittorrent 4: it names its actions otherwise.
func (c *client) Version(ctx context.Context) (string, error) {
	r, err := c.get(ctx, "app/webapiVersion")
	if err != nil {
		return "", err
	}
	parts := strings.Split(strings.TrimSpace(string(r.body)), ".")
	major, err := strconv.Atoi(parts[0])
	if r.status != http.StatusOK || err != nil || len(parts) < 2 {
		return "", fmt.Errorf("%w: this address is not a qBittorrent", clients.ErrUnsupported)
	}
	minor, _ := strconv.Atoi(parts[1])
	v, err := c.get(ctx, "app/version")
	if err != nil {
		return "", err
	}
	version := strings.TrimPrefix(strings.TrimSpace(string(v.body)), "v")
	if major != 2 || minor < 11 {
		return version, fmt.Errorf("%w: qBittorrent %s, Fret needs 5.0 or later", clients.ErrUnsupported, version)
	}
	return version, nil
}

// List asks for what changed since the last answer.
func (c *client) List(ctx context.Context) ([]clients.Download, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, err := c.get(ctx, "sync/maindata?rid="+strconv.FormatInt(c.rid, 10))
	if err == nil && r.status != http.StatusOK {
		err = fmt.Errorf("%w: HTTP %d", clients.ErrUnreachable, r.status)
	}
	var data struct {
		RID      int64                      `json:"rid"`
		Full     bool                       `json:"full_update"`
		Torrents map[string]json.RawMessage `json:"torrents"`
		Removed  []string                   `json:"torrents_removed"`
	}
	if err == nil {
		if jerr := json.Unmarshal(r.body, &data); jerr != nil {
			err = fmt.Errorf("%w: unreadable answer", clients.ErrUnreachable)
		}
	}
	if err != nil {
		c.rid = 0 // the next answer starts from scratch
		return nil, err
	}
	if data.Full || c.torrents == nil {
		c.torrents = map[string]*torrent{}
	}
	for hash, raw := range data.Torrents {
		t := c.torrents[hash]
		if t == nil {
			t = &torrent{}
			c.torrents[hash] = t
		}
		if err := json.Unmarshal(raw, t); err != nil {
			c.rid = 0
			return nil, fmt.Errorf("%w: unreadable torrent", clients.ErrUnreachable)
		}
	}
	for _, hash := range data.Removed {
		delete(c.torrents, hash)
	}
	c.rid = data.RID
	out := make([]clients.Download, 0, len(c.torrents))
	for hash, t := range c.torrents {
		out = append(out, t.download(hash))
	}
	return out, nil
}

func (t *torrent) download(hash string) clients.Download {
	d := clients.Download{
		ID: t.id(hash), Name: t.Name, Size: t.Size, Received: t.Completed, Uploaded: t.Uploaded,
		Speed: t.Down, UpSpeed: t.Up, Ratio: t.Ratio, Path: t.Path, AddedAt: time.Unix(t.AddedOn, 0).UTC(), Link: t.Magnet,
	}
	if t.Name == hash || t.Name == t.V1 {
		d.Name = "" // a magnet without a name
	}
	if t.Size <= 0 {
		d.Size = -1
	}
	switch t.State {
	case "error":
		d.State, d.Error = clients.StateError, t.Error
	case "missingFiles":
		d.State, d.Error = clients.StateError, "its files are missing from the disk of the client"
	case "metaDL", "forcedMetaDL":
		d.State = clients.StateMetadata
	case "stoppedDL":
		d.State = clients.StatePaused
	case "queuedDL":
		d.State = clients.StateQueued
	case "downloading", "stalledDL", "forcedDL":
		d.State = clients.StateDownloading
	case "uploading", "stalledUP", "forcedUP", "queuedUP":
		d.State, d.Complete = clients.StateSeeding, true
	case "stoppedUP":
		d.State, d.Complete = clients.StateDone, true
	default: // checkingDL, checkingUP, checkingResumeData, moving, unknown
		d.State = clients.StateProcessing
	}
	return d
}

// find returns the hash qBittorrent gives to a torrent, "" when it does not have it.
func (c *client) find(ctx context.Context, match func(hash string, t *torrent) bool) (string, *torrent, error) {
	r, err := c.get(ctx, "torrents/info")
	if err != nil {
		return "", nil, err
	}
	var list []struct {
		Hash string `json:"hash"`
		torrent
	}
	if r.status != http.StatusOK || json.Unmarshal(r.body, &list) != nil {
		return "", nil, fmt.Errorf("%w: unreadable answer", clients.ErrUnreachable)
	}
	for i := range list {
		if match(list[i].Hash, &list[i].torrent) {
			return list[i].Hash, &list[i].torrent, nil
		}
	}
	return "", nil, nil
}

// Add gives a magnet or a .torrent, unless qBittorrent has it already.
func (c *client) Add(ctx context.Context, it clients.Item) (string, error) {
	var (
		want clients.Torrent
		err  error
	)
	if len(it.File) > 0 {
		want, err = clients.ParseTorrent(it.File)
	} else {
		want, err = clients.ParseMagnet(it.Link)
	}
	if err != nil {
		return "", fmt.Errorf("%w: %w", clients.ErrRejected, err)
	}
	same := func(hash string, t *torrent) bool {
		return want.V1 != "" && (hash == want.V1 || t.V1 == want.V1) ||
			want.V2 != "" && (hash == want.V2[:40] || t.V2 == want.V2)
	}
	if hash, t, err := c.find(ctx, same); err != nil || hash != "" {
		if err != nil {
			return "", err
		}
		return t.id(hash), nil
	}

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if len(it.File) > 0 {
		part, err := w.CreateFormFile("torrents", "fret.torrent")
		if err != nil {
			return "", err
		}
		_, _ = part.Write(it.File)
	} else {
		_ = w.WriteField("urls", it.Link)
	}
	_ = w.WriteField("stopped", "false") // it leaves now, whatever the default of qBittorrent
	if err := w.Close(); err != nil {
		return "", err
	}
	r, err := c.call(ctx, http.MethodPost, "torrents/add", w.FormDataContentType(), body.Bytes())
	if err != nil {
		return "", err
	}
	refused := r.status >= 400 || strings.HasPrefix(string(r.body), "Fails")

	// qBittorrent adds it a moment later.
	for try := 0; ; try++ {
		hash, t, err := c.find(ctx, same)
		if err != nil {
			return "", err
		}
		if hash != "" {
			return t.id(hash), nil
		}
		if refused {
			return "", clients.ErrRejected
		}
		if try == 20 {
			return "", fmt.Errorf("%w: the torrent was accepted but does not show", clients.ErrUnreachable)
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("%w: %w", clients.ErrUnreachable, ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// act runs an action on one torrent. qBittorrent says nothing about one it does not have, so its hash is
// looked up first.
func (c *client) act(ctx context.Context, action, id string, form url.Values) error {
	hash, _, err := c.find(ctx, func(h string, t *torrent) bool { return t.id(h) == id })
	if err != nil {
		return err
	}
	if hash == "" {
		return clients.ErrNoDownload
	}
	form.Set("hashes", hash)
	r, err := c.post(ctx, "torrents/"+action, form)
	if err == nil && r.status >= 400 {
		err = fmt.Errorf("%w: HTTP %d", clients.ErrRejected, r.status)
	}
	return err
}

// Content places the files from content_path, which is the file, the folder they share, or the folder of
// every download when they share none.
func (c *client) Content(ctx context.Context, id string) (clients.Content, error) {
	hash, t, err := c.find(ctx, func(h string, t *torrent) bool { return t.id(h) == id })
	if err != nil {
		return clients.Content{}, err
	}
	if hash == "" {
		return clients.Content{}, clients.ErrNoDownload
	}
	r, err := c.get(ctx, "torrents/files?hash="+hash)
	if err != nil {
		return clients.Content{}, err
	}
	var files []struct {
		Name     string  `json:"name"`
		Size     int64   `json:"size"`
		Progress float64 `json:"progress"`
		Priority int     `json:"priority"`
	}
	if r.status != http.StatusOK || json.Unmarshal(r.body, &files) != nil {
		return clients.Content{}, fmt.Errorf("%w: unreadable list of files", clients.ErrUnreachable)
	}
	out := clients.Content{Files: make([]clients.File, 0, len(files))}
	for _, f := range files {
		out.Files = append(out.Files, clients.File{Path: f.Name, Size: f.Size, Progress: f.Progress, Wanted: f.Priority > 0})
	}
	common := ""
	if len(files) == 1 {
		common = files[0].Name
	} else if len(files) > 1 {
		root, _, nested := strings.Cut(files[0].Name, "/")
		for _, f := range files {
			nested = nested && strings.HasPrefix(f.Name, root+"/")
		}
		if nested {
			common = root
		}
	}
	// On Windows, the separators of content_path may differ, not its length.
	out.Dir = t.Path
	if n := len(t.Path) - len(common); common != "" && n > 0 && strings.ReplaceAll(t.Path[n:], `\`, "/") == strings.ReplaceAll(common, `\`, "/") {
		out.Dir = t.Path[:n]
	} else if common != "" {
		return clients.Content{}, fmt.Errorf("%w: unexpected content path %s", clients.ErrUnreachable, t.Path)
	}
	return out, nil
}

func (c *client) Pause(ctx context.Context, id string) error {
	return c.act(ctx, "stop", id, url.Values{})
}

func (c *client) Resume(ctx context.Context, id string) error {
	return c.act(ctx, "start", id, url.Values{})
}

func (c *client) Remove(ctx context.Context, id string, deleteFiles bool) error {
	return c.act(ctx, "delete", id, url.Values{"deleteFiles": {strconv.FormatBool(deleteFiles)}})
}
