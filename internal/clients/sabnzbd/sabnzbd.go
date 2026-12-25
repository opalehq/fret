// Package sabnzbd drives SABnzbd 4.0 and later through its API.
package sabnzbd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/clients"
)

const (
	maxAnswer  = 128 << 20
	maxHistory = 1000 // most recent entries read; without a limit, SABnzbd gives ten
	mebi       = 1 << 20
)

// Driver opens connections to SABnzbd.
type Driver struct{ userAgent string }

// New returns the driver.
func New(userAgent string) *Driver { return &Driver{userAgent: userAgent} }

func (*Driver) Name() string       { return "sabnzbd" }
func (*Driver) Title() string      { return "SABnzbd" }
func (*Driver) Kind() clients.Kind { return clients.KindUsenet }

// Open returns a connection. The secret is the API key; the login is not used.
func (d *Driver) Open(c clients.Conn) clients.Client {
	return &client{conn: c, userAgent: d.userAgent, http: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse // the key stays at the address it was typed for
		},
	}}
}

type client struct {
	conn      clients.Conn
	userAgent string
	http      *http.Client

	mu      sync.Mutex // one reading at a time
	history []entry
	stamp   int64 // of this history, 0 to ask for all of it
}

var (
	_ clients.Client      = (*client)(nil)
	_ clients.FileChooser = (*client)(nil)
)

// call asks for a mode and decodes the answer. The key travels in the body: addresses end up in logs.
func (c *client) call(ctx context.Context, form url.Values, out any) error {
	form.Set("output", "json")
	form.Set("apikey", c.conn.Secret)
	return c.send(ctx, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), out)
}

func (c *client) send(ctx context.Context, contentType string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.conn.URL+"/api", body)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Content-Type", contentType)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", clients.ErrUnreachable, bare(err))
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return fmt.Errorf("%w: %w", clients.ErrUnreachable, bare(err))
	}
	switch s := resp.StatusCode; {
	case s == http.StatusUnauthorized, s == http.StatusForbidden:
		return refusal(string(data))
	case s >= 500:
		return fmt.Errorf("%w: HTTP %d", clients.ErrUnreachable, s)
	case s >= 300 && s < 400:
		return fmt.Errorf("%w: the address redirects elsewhere", clients.ErrUnsupported)
	case s != http.StatusOK:
		return fmt.Errorf("%w: this address is not a SABnzbd", clients.ErrUnsupported)
	}
	var failure struct {
		Status *bool  `json:"status"`
		Error  string `json:"error"`
	}
	if json.Unmarshal(data, &failure) == nil && failure.Error != "" && failure.Status != nil && !*failure.Status {
		if strings.Contains(failure.Error, "API Key") {
			return refusal(failure.Error)
		}
		return fmt.Errorf("%w: %s", clients.ErrRejected, failure.Error)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%w: this address is not a SABnzbd", clients.ErrUnsupported)
	}
	return nil
}

// refusal says why SABnzbd lets nobody in: not only the key may be wrong.
func refusal(answer string) error {
	switch {
	case strings.Contains(answer, "Hostname"):
		return fmt.Errorf("%w: SABnzbd does not know this host name, add it to its host_whitelist", clients.ErrAuth)
	case strings.Contains(answer, "External"):
		return fmt.Errorf("%w: SABnzbd refuses the address of Fret, see its external access setting", clients.ErrAuth)
	}
	return clients.ErrAuth
}

// bare drops the address http puts in its errors: it is on the same screen already.
func bare(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// Version also tries the key: SABnzbd gives its version without one.
func (c *client) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	if err := c.call(ctx, url.Values{"mode": {"version"}}, &v); err != nil {
		return "", err
	}
	if v.Version == "" {
		return "", fmt.Errorf("%w: this address is not a SABnzbd", clients.ErrUnsupported)
	}
	head, _, _ := strings.Cut(v.Version, ".")
	if major, err := strconv.Atoi(head); err == nil && major < 4 { // a development build has no number
		return v.Version, fmt.Errorf("%w: SABnzbd %s, Fret needs 4.0 or later", clients.ErrUnsupported, v.Version)
	}
	_, err := c.queue(ctx, "")
	return v.Version, err
}

// slot is a job in the queue.
type slot struct {
	ID        string `json:"nzo_id"`
	Name      string `json:"filename"`
	Status    string `json:"status"`
	Size      string `json:"mb"`
	Left      string `json:"mbleft"`
	TimeAdded int64  `json:"time_added"` // since 4.4
}

type queue struct {
	Speed string `json:"kbpersec"`
	Slots []slot `json:"slots"`
}

// queue reads the jobs still to download, or only one.
func (c *client) queue(ctx context.Context, id string) (queue, error) {
	form := url.Values{"mode": {"queue"}}
	if id != "" {
		form.Set("nzo_ids", id)
	}
	var out struct {
		Queue *queue `json:"queue"`
	}
	if err := c.call(ctx, form, &out); err != nil {
		return queue{}, err
	}
	if out.Queue == nil {
		return queue{}, fmt.Errorf("%w: unreadable answer", clients.ErrUnreachable)
	}
	return *out.Queue, nil
}

// entry is a job in the history: being repaired and unpacked, over, or failed.
type entry struct {
	ID        string `json:"nzo_id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Failure   string `json:"fail_message"`
	Category  string `json:"category"`
	Storage   string `json:"storage"`
	Bytes     int64  `json:"bytes"`
	Completed int64  `json:"completed"`
	TimeAdded int64  `json:"time_added"`
}

func (e *entry) over() bool { return e.Status == "Completed" || e.Status == "Failed" }

// past reads the history, or only one job.
func (c *client) past(ctx context.Context, id string, since int64) (list []entry, stamp int64, same bool, err error) {
	form := url.Values{"mode": {"history"}, "limit": {strconv.Itoa(maxHistory)}}
	if id != "" {
		form.Set("nzo_ids", id)
	}
	if since > 0 {
		form.Set("last_history_update", strconv.FormatInt(since, 10))
	}
	var out struct {
		History json.RawMessage `json:"history"`
	}
	if err := c.call(ctx, form, &out); err != nil {
		return nil, 0, false, err
	}
	if string(out.History) == "false" {
		return nil, since, true, nil // nothing new
	}
	var h struct {
		Slots []entry `json:"slots"`
		Stamp int64   `json:"last_history_update"`
	}
	if json.Unmarshal(out.History, &h) != nil {
		return nil, 0, false, fmt.Errorf("%w: unreadable answer", clients.ErrUnreachable)
	}
	return h.Slots, h.Stamp, false, nil
}

// List reads the queue first: a job on its way to the history is then seen there at least.
func (c *client) List(ctx context.Context) ([]clients.Download, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	q, err := c.queue(ctx, "")
	if err != nil {
		return nil, err
	}
	list, stamp, same, err := c.past(ctx, "", c.stamp)
	if err != nil {
		c.stamp = 0
		return nil, err
	}
	if !same {
		c.history, c.stamp = list, stamp
	}
	out := make([]clients.Download, 0, len(q.Slots)+len(c.history))
	seen := map[string]bool{}
	for i := range c.history {
		e := &c.history[i]
		if !e.over() {
			c.stamp = 0 // SABnzbd does not announce the steps of its processing
		}
		seen[e.ID] = true
		out = append(out, e.download())
	}
	speed := int64(number(q.Speed) * 1024)
	for _, s := range q.Slots {
		if seen[s.ID] {
			continue
		}
		d := s.download()
		// SABnzbd says "Downloading" of every job that may leave, and carries them one after the other.
		if d.State == clients.StateDownloading {
			d.Speed, speed = speed, -1
			if d.Speed < 0 {
				d.Speed, d.State = 0, clients.StateQueued
			}
		}
		out = append(out, d)
	}
	return out, nil
}

func (s *slot) download() clients.Download {
	size, left := int64(number(s.Size)*mebi), int64(number(s.Left)*mebi)
	d := clients.Download{ID: s.ID, Name: plain(s.Name), Size: size, Received: max(size-left, 0), AddedAt: when(s.TimeAdded)}
	if size <= 0 {
		d.Size, d.Received = -1, 0
	}
	switch s.Status {
	case "Paused":
		d.State = clients.StatePaused
	case "Downloading", "Fetching":
		d.State = clients.StateDownloading
	case "Grabbing":
		d.State = clients.StateMetadata
	case "Checking":
		d.State = clients.StateProcessing
	default: // Queued, Propagating
		d.State = clients.StateQueued
	}
	return d
}

func (e *entry) download() clients.Download {
	d := clients.Download{ID: e.ID, Name: plain(e.Name), Size: e.Bytes, Received: e.Bytes, Path: e.Storage, AddedAt: when(e.TimeAdded)}
	if d.AddedAt.IsZero() {
		d.AddedAt = when(e.Completed)
	}
	if e.Bytes <= 0 {
		d.Size, d.Received = -1, 0
	}
	switch e.Status {
	case "Completed":
		d.State, d.Complete = clients.StateDone, true
	case "Failed":
		d.State, d.Error, d.Path = clients.StateError, words(e.Failure), ""
	default: // Queued, QuickCheck, Verifying, Repairing, Extracting, Moving, Running
		d.State, d.Path = clients.StateProcessing, ""
	}
	return d
}

func when(unix int64) time.Time {
	if unix <= 0 {
		return time.Time{}
	}
	return time.Unix(unix, 0).UTC()
}

func number(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return f
}

var (
	tags = regexp.MustCompile(`<[^>]*>`)
	mark = regexp.MustCompile(`^fret-[a-z0-9-]+[ ._]+`)
)

// words drops the links SABnzbd writes in its messages.
func words(s string) string { return strings.TrimSpace(tags.ReplaceAllString(s, "")) }

// plain is the name of a job without the mark of Add.
func plain(name string) string { return mark.ReplaceAllString(name, "") }

// marked is how a job starts its life: SABnzbd keeps nothing else that tells which parcel it is.
func marked(key string) string {
	return "fret-" + strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, strings.ToLower(key))
}

// jobName is a name SABnzbd reads no password in.
func jobName(it clients.Item) string {
	name := it.Name
	if name == "" {
		name = it.FileName
		if strings.HasSuffix(strings.ToLower(name), ".nzb") {
			name = name[:len(name)-len(".nzb")]
		}
	}
	name = strings.NewReplacer("/", " ", "\\", " ", "{{", "{", "}}", "}", "password=", "password ").Replace(name)
	if name = strings.TrimSpace(name); name == "" {
		return "download"
	}
	return name
}

// Add gives a .nzb. The job is named after its parcel until its id is known: if the answer is lost, the
// next attempt finds it by that name.
func (c *client) Add(ctx context.Context, it clients.Item) (string, error) {
	if len(it.File) == 0 {
		return "", fmt.Errorf("%w: SABnzbd takes .nzb files only", clients.ErrRejected)
	}
	id, err := c.find(ctx, marked(it.Key))
	if err != nil {
		return "", err
	}
	if id == "" {
		if id, err = c.addFile(ctx, it); err != nil {
			return "", err
		}
	}
	// A job that left the queue already keeps the mark: plain hides it.
	return id, c.rename(ctx, id, jobName(it), it.Password)
}

// find returns the job that bears a mark, "" if there is none.
func (c *client) find(ctx context.Context, m string) (string, error) {
	q, err := c.queue(ctx, "")
	if err != nil {
		return "", err
	}
	bears := func(name string) bool {
		rest, ok := strings.CutPrefix(name, m)
		return ok && rest != "" && strings.ContainsAny(rest[:1], " ._")
	}
	for _, s := range q.Slots {
		if bears(s.Name) {
			return s.ID, nil
		}
	}
	past, _, _, err := c.past(ctx, "", 0)
	if err != nil {
		return "", err
	}
	for _, e := range past {
		if e.Status != "Failed" && bears(e.Name) {
			return e.ID, nil
		}
	}
	return "", nil
}

type answer struct {
	Status bool     `json:"status"`
	IDs    []string `json:"nzo_ids"`
}

func (c *client) addFile(ctx context.Context, it clients.Item) (string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	m := marked(it.Key)
	fields := [][2]string{
		{"mode", "addfile"}, {"output", "json"}, {"apikey", c.conn.Secret}, {"nzbname", m + " " + jobName(it)},
	}
	if it.Password != "" {
		fields = append(fields, [2]string{"password", it.Password})
	}
	for _, f := range fields {
		if err := form.WriteField(f[0], f[1]); err != nil {
			return "", err
		}
	}
	w, err := form.CreateFormFile("nzbfile", m+".nzb")
	if err != nil {
		return "", err
	}
	if _, err := w.Write(it.File); err != nil {
		return "", err
	}
	if err := form.Close(); err != nil {
		return "", err
	}
	var out answer
	if err := c.send(ctx, form.FormDataContentType(), &body, &out); err != nil {
		return "", err
	}
	if !out.Status || len(out.IDs) == 0 || out.IDs[0] == "" {
		return "", fmt.Errorf("%w: nothing to download in it, or SABnzbd had it before", clients.ErrRejected)
	}
	return out.IDs[0], nil
}

func (c *client) rename(ctx context.Context, id, name, password string) error {
	form := url.Values{"mode": {"queue"}, "name": {"rename"}, "value": {id}, "value2": {name}}
	if password != "" {
		form.Set("value3", password)
	}
	var out answer
	return c.call(ctx, form, &out)
}

// where finds a job: in the queue, or in the history with its entry.
func (c *client) where(ctx context.Context, id string) (queued bool, e entry, err error) {
	q, err := c.queue(ctx, id)
	if err != nil {
		return false, entry{}, err
	}
	for _, s := range q.Slots {
		if s.ID == id {
			return true, entry{}, nil
		}
	}
	list, _, _, err := c.past(ctx, id, 0)
	if err != nil {
		return false, entry{}, err
	}
	for _, e := range list {
		if e.ID == id {
			return false, e, nil
		}
	}
	return false, entry{}, clients.ErrNoDownload
}

func (c *client) act(ctx context.Context, form url.Values) error {
	var out answer
	if err := c.call(ctx, form, &out); err != nil {
		return err
	}
	if !out.Status {
		return clients.ErrNoDownload
	}
	return nil
}

func (c *client) Pause(ctx context.Context, id string) error {
	queued, e, err := c.where(ctx, id)
	if err != nil {
		return err
	}
	if !queued {
		if e.over() {
			return nil
		}
		return fmt.Errorf("%w: SABnzbd is unpacking it, this cannot be paused", clients.ErrRejected)
	}
	return c.act(ctx, url.Values{"mode": {"queue"}, "name": {"pause"}, "value": {id}})
}

// Resume also tries a failed job again: SABnzbd keeps what it received and gives it another id.
func (c *client) Resume(ctx context.Context, id string) (string, error) {
	queued, e, err := c.where(ctx, id)
	if err != nil {
		return id, err
	}
	if queued {
		return id, c.act(ctx, url.Values{"mode": {"queue"}, "name": {"resume"}, "value": {id}})
	}
	if e.Status != "Failed" {
		return id, nil
	}
	var out struct {
		ID string `json:"nzo_id"`
	}
	err = c.call(ctx, url.Values{"mode": {"retry"}, "value": {id}}, &out)
	if errors.Is(err, clients.ErrRejected) || err == nil && out.ID == "" {
		return id, clients.ErrNoDownload // nothing is left of it: it has to be given again
	}
	if err != nil {
		return id, err
	}
	// The job takes the name of its folder again, mark included.
	return out.ID, c.rename(ctx, out.ID, plain(e.Name), "")
}

// Remove takes a job out of the queue or the history. SABnzbd never deletes the files of a completed job:
// Fret does it.
func (c *client) Remove(ctx context.Context, id string, deleteFiles bool) error {
	queued, _, err := c.where(ctx, id)
	if err != nil {
		return err
	}
	form := url.Values{"mode": {"history"}, "name": {"delete"}, "value": {id}}
	if queued {
		form.Set("mode", "queue")
	}
	if queued || deleteFiles {
		form.Set("del_files", "1") // half a job in the queue is of no use to anyone
	}
	return c.act(ctx, form)
}

// Content names the folder or the only file of a completed job. SABnzbd does not list what is inside.
func (c *client) Content(ctx context.Context, id string) (clients.Content, error) {
	queued, e, err := c.where(ctx, id)
	if err != nil {
		return clients.Content{}, err
	}
	if queued || e.Status != "Completed" || e.Storage == "" {
		return clients.Content{}, fmt.Errorf("%w: SABnzbd has not finished it", clients.ErrRejected)
	}
	own, err := c.ownFolder(ctx, e)
	return clients.Content{Dir: e.Storage, Name: e.Name, Whole: true, Own: own}, err
}

// ownFolder reports whether the folder of a job holds nothing else. A category can do without a folder per
// job, and sorting can gather several jobs.
func (c *client) ownFolder(ctx context.Context, e entry) (bool, error) {
	if clients.JobFolder(e.Storage, e.Name) == "" {
		return false, nil
	}
	var out struct {
		Config struct {
			Categories []struct {
				Name string `json:"name"`
				Dir  string `json:"dir"`
			} `json:"categories"`
		} `json:"config"`
	}
	if err := c.call(ctx, url.Values{"mode": {"get_config"}, "section": {"categories"}}, &out); err != nil {
		return false, err
	}
	var dir, usual string
	for _, cat := range out.Config.Categories {
		if strings.EqualFold(cat.Name, e.Category) {
			dir = cat.Dir
		}
		if cat.Name == "*" {
			usual = cat.Dir
		}
	}
	if dir == "" {
		dir = usual
	}
	return !strings.HasSuffix(dir, "*"), nil
}

type part struct {
	ID    string `json:"nzf_id"`
	Name  string `json:"filename"`
	Bytes string `json:"bytes"`
	Left  string `json:"mbleft"`
	State string `json:"status"`
}

func (c *client) parts(ctx context.Context, id string) ([]part, error) {
	var out struct {
		Files []part `json:"files"`
	}
	err := c.call(ctx, url.Values{"mode": {"get_files"}, "value": {id}}, &out)
	return out.Files, err
}

// index gives a file a number that does not change as its download advances.
func (p *part) index() int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(p.ID))
	return int(h.Sum32() >> 1)
}

// Files lists what is left in the queue of a job, and what it received.
func (c *client) Files(ctx context.Context, id string) ([]clients.File, error) {
	parts, err := c.parts(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		_, _, err := c.where(ctx, id)
		return nil, err
	}
	out := make([]clients.File, 0, len(parts))
	for _, p := range parts {
		if p.State == "queued" {
			continue // repair files, fetched only if something is missing
		}
		f := clients.File{Index: p.index(), Path: p.Name, Size: int64(number(p.Bytes)), Priority: clients.FileNormal, Wanted: true}
		if p.State == "finished" {
			f.Progress = 1
		} else if f.Size > 0 {
			f.Progress = min(max(1-number(p.Left)*mebi/float64(f.Size), 0), 1)
		}
		out = append(out, f)
	}
	return out, nil
}

// SetFiles takes files out of a job, for good, or moves them to its top.
func (c *client) SetFiles(ctx context.Context, id string, files []int, p clients.FilePriority) error {
	parts, err := c.parts(ctx, id)
	if err != nil {
		return err
	}
	wanted := map[int]bool{}
	for _, i := range files {
		wanted[i] = true
	}
	var ids []string
	for _, x := range parts {
		if wanted[x.index()] {
			ids = append(ids, x.ID)
		}
	}
	if len(ids) == 0 {
		return clients.ErrNoDownload
	}
	list := strings.Join(ids, ",")
	switch p {
	case clients.FileSkip:
		return c.act(ctx, url.Values{"mode": {"queue"}, "name": {"delete_nzf"}, "value": {id}, "value2": {list}})
	case clients.FileHigh, clients.FileMax:
		return c.act(ctx, url.Values{"mode": {"move_nzf_bulk"}, "name": {"top"}, "value": {id}, "nzf_ids": {list}})
	}
	return nil
}
