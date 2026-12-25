// Package transmission drives Transmission 4.0.1 and later through its RPC interface. It speaks the first
// dialect of that interface, which 4.1 still understands next to its JSON-RPC one.
package transmission

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/clients"
)

const (
	maxAnswer     = 128 << 20 // thousands of torrents make a few MiB
	minRPC        = 17        // Transmission 4.0
	sessionHeader = "X-Transmission-Session-Id"
)

// Driver opens connections to Transmission.
type Driver struct{ userAgent string }

// New returns the driver.
func New(userAgent string) *Driver { return &Driver{userAgent: userAgent} }

func (*Driver) Name() string       { return "transmission" }
func (*Driver) Title() string      { return "Transmission" }
func (*Driver) Kind() clients.Kind { return clients.KindTorrent }

// Open returns a connection.
func (d *Driver) Open(c clients.Conn) clients.Client {
	return &client{
		conn: c, userAgent: d.userAgent, endpoint: endpoint(c.URL),
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse // the credentials stay at the address they were typed for
		}},
	}
}

// endpoint finds the RPC address from the one typed: often that of the web interface, or only the host.
func endpoint(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return address
	}
	p := strings.TrimRight(u.Path, "/")
	p = strings.TrimSuffix(strings.TrimSuffix(p, "/rpc"), "/web")
	if p == "" {
		p = "/transmission"
	}
	u.Path, u.RawQuery, u.Fragment = p+"/rpc", "", ""
	return u.String()
}

type client struct {
	conn      clients.Conn
	userAgent string
	endpoint  string
	http      *http.Client

	mu      sync.Mutex
	session string // token against cross-site requests, renewed by Transmission when it likes
}

// call runs a method and decodes its answer in out, if any.
func (c *client) call(ctx context.Context, method string, args map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"method": method, "arguments": args})
	if err != nil {
		return err
	}
	status, data, err := c.send(ctx, body)
	if err == nil && status == http.StatusConflict {
		status, data, err = c.send(ctx, body) // with the token it just gave
	}
	switch {
	case err != nil:
		return err
	case status == http.StatusUnauthorized:
		return clients.ErrAuth
	case status == http.StatusForbidden:
		return fmt.Errorf("%w: Transmission does not let the address of Fret in (its whitelist, or too many wrong passwords)", clients.ErrAuth)
	case status == http.StatusMisdirectedRequest:
		return fmt.Errorf("%w: Transmission does not accept this host name. Use its IP address, or add the name to rpc-host-whitelist", clients.ErrAuth)
	case status >= 500:
		return fmt.Errorf("%w: HTTP %d", clients.ErrUnreachable, status)
	case status >= 300 && status < 400:
		return fmt.Errorf("%w: the address redirects elsewhere", clients.ErrUnsupported)
	}
	var answer struct {
		Result    string          `json:"result"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if status != http.StatusOK || json.Unmarshal(data, &answer) != nil || answer.Result == "" {
		return fmt.Errorf("%w: this address is not a Transmission", clients.ErrUnsupported)
	}
	if answer.Result != "success" {
		return fmt.Errorf("%w: %s", clients.ErrRejected, answer.Result)
	}
	if out != nil && json.Unmarshal(answer.Arguments, out) != nil {
		return fmt.Errorf("%w: unreadable answer", clients.ErrUnreachable)
	}
	return nil
}

func (c *client) send(ctx context.Context, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Content-Type", "application/json")
	if c.conn.Login != "" || c.conn.Secret != "" {
		req.SetBasicAuth(c.conn.Login, c.conn.Secret)
	}
	c.mu.Lock()
	if c.session != "" {
		req.Header.Set(sessionHeader, c.session)
	}
	c.mu.Unlock()
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, unreachable(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if s := resp.Header.Get(sessionHeader); s != "" {
		c.mu.Lock()
		c.session = s
		c.mu.Unlock()
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return 0, nil, unreachable(err)
	}
	return resp.StatusCode, data, nil
}

// unreachable drops the address http puts in its errors: it is on the same screen already.
func unreachable(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return fmt.Errorf("%w: %w", clients.ErrUnreachable, err)
}

func (c *client) Version(ctx context.Context) (string, error) {
	var s struct {
		Version string `json:"version"`
		RPC     int    `json:"rpc-version"`
	}
	if err := c.call(ctx, "session-get", map[string]any{"fields": []string{"version", "rpc-version"}}, &s); err != nil {
		return "", err
	}
	version, _, _ := strings.Cut(s.Version, " ") // 4.0.6 (38c164933e)
	// 4.0.0 stops the magnets once it has found their files, whatever it was asked.
	if s.RPC < minRPC || version == "4.0.0" {
		return version, fmt.Errorf("%w: Transmission %s, Fret needs 4.0.1 or later", clients.ErrUnsupported, version)
	}
	return version, nil
}

// torrent holds the fields Fret reads.
type torrent struct {
	Hash     string  `json:"hashString"`
	Name     string  `json:"name"`
	Status   int     `json:"status"`
	Error    int     `json:"error"`
	Reason   string  `json:"errorString"`
	Metadata float64 `json:"metadataPercentComplete"`
	Size     int64   `json:"sizeWhenDone"` // of the chosen files
	Left     int64   `json:"leftUntilDone"`
	Uploaded int64   `json:"uploadedEver"`
	Down     int64   `json:"rateDownload"`
	Up       int64   `json:"rateUpload"`
	Ratio    float64 `json:"uploadRatio"`
	Dir      string  `json:"downloadDir"`
	AddedOn  int64   `json:"addedDate"`
	Magnet   string  `json:"magnetLink"`
}

var torrentFields = []string{
	"hashString", "name", "status", "error", "errorString", "metadataPercentComplete", "sizeWhenDone", "leftUntilDone",
	"uploadedEver", "rateDownload", "rateUpload", "uploadRatio", "downloadDir", "addedDate", "magnetLink",
}

// What a torrent does.
const (
	statusStopped = iota
	statusCheckWait
	statusCheck
	statusDownloadWait
	statusDownload
	statusSeedWait
	statusSeed
)

// errorLocal is a trouble on the side of Transmission. The other ones come from a tracker, and stop nothing.
const errorLocal = 3

func (t *torrent) download() clients.Download {
	d := clients.Download{
		ID: t.Hash, Name: t.Name, Size: t.Size, Received: t.Size - t.Left, Uploaded: t.Uploaded, Speed: t.Down, UpSpeed: t.Up,
		Ratio: max(t.Ratio, 0), Path: path.Join(t.Dir, t.Name), AddedAt: time.Unix(t.AddedOn, 0).UTC(), Link: t.Magnet,
	}
	if strings.Contains(t.Dir, `\`) {
		d.Path = strings.TrimRight(t.Dir, `\/`) + `\` + t.Name
	}
	known := t.Metadata >= 1
	if !known || t.Size <= 0 {
		d.Size, d.Received = -1, 0
	}
	if !known && strings.EqualFold(t.Name, t.Hash) {
		d.Name = "" // a magnet without a name
	}
	whole := known && t.Size > 0 && t.Left == 0
	switch {
	case t.Error == errorLocal:
		d.State, d.Error = clients.StateError, t.Reason
	case t.Status == statusStopped && whole:
		d.State, d.Complete = clients.StateDone, true
	case t.Status == statusStopped:
		d.State = clients.StatePaused
	case t.Status == statusCheckWait, t.Status == statusCheck:
		d.State = clients.StateProcessing
	case t.Status == statusSeedWait, t.Status == statusSeed:
		d.State, d.Complete = clients.StateSeeding, whole
	case !known:
		d.State = clients.StateMetadata
	case t.Status == statusDownloadWait:
		d.State = clients.StateQueued
	default:
		d.State = clients.StateDownloading
	}
	return d
}

func (c *client) List(ctx context.Context) ([]clients.Download, error) {
	var got struct {
		Torrents []torrent `json:"torrents"`
	}
	if err := c.call(ctx, "torrent-get", map[string]any{"fields": torrentFields}, &got); err != nil {
		return nil, err
	}
	out := make([]clients.Download, 0, len(got.Torrents))
	for i := range got.Torrents {
		out = append(out, got.Torrents[i].download())
	}
	return out, nil
}

// one reads some fields of a torrent.
func one[T any](ctx context.Context, c *client, id string, fields ...string) (T, error) {
	var got struct {
		Torrents []T `json:"torrents"`
	}
	err := c.call(ctx, "torrent-get", map[string]any{"ids": []string{id}, "fields": fields}, &got)
	if err == nil && len(got.Torrents) == 0 {
		err = clients.ErrNoDownload
	}
	if err != nil {
		var none T
		return none, err
	}
	return got.Torrents[0], nil
}

// Add gives a magnet or a .torrent. Transmission says itself when it has it already.
func (c *client) Add(ctx context.Context, it clients.Item) (string, error) {
	var (
		want clients.Torrent
		err  error
	)
	// It leaves now, whatever the defaults of Transmission. A stopped magnet would never look for its files:
	// to choose them, it is stopped by Fret once they are known.
	args := map[string]any{"paused": it.Hold && len(it.File) > 0}
	if len(it.File) > 0 {
		want, err = clients.ParseTorrent(it.File)
		args["metainfo"] = it.File // base64 in JSON
	} else {
		want, err = clients.ParseMagnet(it.Link)
		args["filename"] = it.Link
	}
	if err != nil {
		return "", fmt.Errorf("%w: %w", clients.ErrRejected, err)
	}
	if want.V1 == "" {
		return "", fmt.Errorf("%w: Transmission does not support torrents that are v2 only", clients.ErrRejected)
	}
	var got struct {
		Added *torrent `json:"torrent-added"`
		Twice *torrent `json:"torrent-duplicate"`
	}
	if err := c.call(ctx, "torrent-add", args, &got); err != nil {
		return "", err
	}
	for _, t := range []*torrent{got.Added, got.Twice} {
		if t != nil && t.Hash != "" {
			return t.Hash, nil
		}
	}
	return "", fmt.Errorf("%w: unreadable answer", clients.ErrUnreachable)
}

// act runs a method on one torrent. Transmission says nothing about one it does not have, so it is looked
// up first.
func (c *client) act(ctx context.Context, method, id string, args map[string]any) error {
	if _, err := one[torrent](ctx, c, id, "hashString"); err != nil {
		return err
	}
	if args == nil {
		args = map[string]any{}
	}
	args["ids"] = []string{id}
	return c.call(ctx, method, args, nil)
}

// Content gives the folder the files are in. Those of an unfinished torrent may be elsewhere.
func (c *client) Content(ctx context.Context, id string) (clients.Content, error) {
	t, err := one[content](ctx, c, id, "downloadDir", "files", "fileStats")
	if err != nil {
		return clients.Content{}, err
	}
	return clients.Content{Dir: t.Dir, Files: t.list()}, nil
}

func (c *client) Pause(ctx context.Context, id string) error {
	return c.act(ctx, "torrent-stop", id, nil)
}

func (c *client) Resume(ctx context.Context, id string) (string, error) {
	return id, c.act(ctx, "torrent-start", id, nil)
}

func (c *client) Remove(ctx context.Context, id string, deleteFiles bool) error {
	return c.act(ctx, "torrent-remove", id, map[string]any{"delete-local-data": deleteFiles})
}
