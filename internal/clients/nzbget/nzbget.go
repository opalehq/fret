// Package nzbget drives NZBGet 24.3 and later through its JSON-RPC API.
package nzbget

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/clients"
)

const (
	maxAnswer = 128 << 20
	pastFor   = 15 * time.Second // NZBGet does not say when its history changes

	// Parameters kept with a job, from the queue to the history.
	paramKey  = "Fret"      // the parcel it is
	paramName = "Fret-Name" // its name, when NZBGet knows it under another
	password  = "*Unpack:Password"
)

// Driver opens connections to NZBGet.
type Driver struct{ userAgent string }

// New returns the driver.
func New(userAgent string) *Driver { return &Driver{userAgent: userAgent} }

func (*Driver) Name() string       { return "nzbget" }
func (*Driver) Title() string      { return "NZBGet" }
func (*Driver) Kind() clients.Kind { return clients.KindUsenet }

// Open returns a connection.
func (d *Driver) Open(c clients.Conn) clients.Client {
	return &client{conn: c, url: strings.TrimSuffix(c.URL, "/jsonrpc") + "/jsonrpc", userAgent: d.userAgent, http: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse // the password stays at the address it was typed for
		},
	}}
}

type client struct {
	conn      clients.Conn
	url       string
	userAgent string
	http      *http.Client

	mu      sync.Mutex
	history []job
	readAt  time.Time    // of this history, zero to read it again
	queued  map[int]bool // jobs last seen in the queue
	changes int          // made by Fret, so that a history read meanwhile is not kept
}

var (
	_ clients.Client      = (*client)(nil)
	_ clients.FileChooser = (*client)(nil)
)

// call runs a method of NZBGet and decodes its result.
func (c *client) call(ctx context.Context, out any, method string, params ...any) error {
	if params == nil {
		params = []any{}
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false) // NZBGet does not decode every text it is given
	if err := enc.Encode(map[string]any{"method": method, "params": params}); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, &body)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Content-Type", "application/json")
	if c.conn.Login != "" || c.conn.Secret != "" {
		req.SetBasicAuth(c.conn.Login, c.conn.Secret)
	}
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
		return clients.ErrAuth
	case s >= 500:
		return fmt.Errorf("%w: HTTP %d", clients.ErrUnreachable, s)
	case s >= 300 && s < 400:
		return fmt.Errorf("%w: the address redirects elsewhere", clients.ErrUnsupported)
	case s != http.StatusOK:
		return errNotNZBGet
	}
	var answer struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &answer) != nil {
		return errNotNZBGet
	}
	if e := answer.Error; e != nil {
		if e.Code == http.StatusUnauthorized || strings.Contains(e.Message, "Access denied") {
			return fmt.Errorf("%w: this user of NZBGet cannot do everything Fret needs, use its ControlUsername", clients.ErrAuth)
		}
		return fmt.Errorf("%w: %s", clients.ErrRejected, e.Message)
	}
	if json.Unmarshal(answer.Result, out) != nil {
		return errNotNZBGet
	}
	return nil
}

var errNotNZBGet = fmt.Errorf("%w: this address is not a NZBGet", clients.ErrUnsupported)

// bare drops the address http puts in its errors: it is on the same screen already.
func bare(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// Version also checks that finished downloads stay in the history: Fret would not find them otherwise.
func (c *client) Version(ctx context.Context) (string, error) {
	var v string
	if err := c.call(ctx, &v, "version"); err != nil {
		return "", err
	}
	var major, minor int
	if n, _ := fmt.Sscanf(v, "%d.%d", &major, &minor); n != 2 {
		return "", errNotNZBGet
	}
	// 24.0 says it has repaired files that are still damaged, and 32-bit systems damaged them until 24.3.
	if major < 24 || major == 24 && minor < 3 {
		return v, fmt.Errorf("%w: NZBGet %s, Fret needs 24.3 or later", clients.ErrUnsupported, v)
	}
	var options []struct{ Name, Value string }
	if err := c.call(ctx, &options, "config"); err != nil {
		return v, err
	}
	for _, o := range options {
		if o.Name == "KeepHistory" && o.Value == "0" {
			return v, fmt.Errorf("%w: NZBGet forgets a download as soon as it is over. Set its option KeepHistory to 1 day at least", clients.ErrUnsupported)
		}
	}
	return v, nil
}

// job is a download in the queue or in the history. Sizes come in two halves.
type job struct {
	ID          int    `json:"NZBID"`
	Kind        string `json:"Kind"`
	Name        string `json:"NZBName"`
	Status      string `json:"Status"`
	DestDir     string `json:"DestDir"`
	FinalDir    string `json:"FinalDir"`
	SizeLo      uint32 `json:"FileSizeLo"`
	SizeHi      uint32 `json:"FileSizeHi"`
	LeftLo      uint32 `json:"RemainingSizeLo"`
	LeftHi      uint32 `json:"RemainingSizeHi"`
	HistoryTime int64  `json:"HistoryTime"`
	Parameters  []struct {
		Name  string `json:"Name"`
		Value string `json:"Value"`
	} `json:"Parameters"`

	over bool // from the history
}

func whole(hi, lo uint32) int64 { return int64(hi)<<32 | int64(lo) }

func (j *job) parameter(name string) string {
	for _, p := range j.Parameters {
		if p.Name == name {
			return p.Value
		}
	}
	return ""
}

func (j *job) name() string {
	if n := j.parameter(paramName); n != "" {
		return n
	}
	return j.Name
}

// dir is where the files of a job are in the end.
func (j *job) dir() string {
	if j.FinalDir != "" {
		return j.FinalDir
	}
	return j.DestDir
}

func (j *job) done() bool {
	return j.over && (strings.HasPrefix(j.Status, "SUCCESS/") || j.Status == "WARNING/SCRIPT")
}

func (j *job) failed() bool { return j.over && !j.done() }

// handled reports whether NZBGet has everything and repairs, unpacks or moves it.
func (j *job) handled() bool {
	switch j.Status {
	case "QUEUED", "PAUSED", "DOWNLOADING", "FETCHING":
		return false
	}
	return !j.over
}

var reasons = map[string]string{
	"FAILURE/PAR":        "too damaged to be repaired",
	"FAILURE/UNPACK":     "its archives cannot be unpacked",
	"FAILURE/MOVE":       "its files cannot be moved to their folder",
	"FAILURE/SCAN":       "this .nzb is unreadable",
	"FAILURE/BAD":        "marked as bad",
	"FAILURE/HEALTH":     "too many articles are missing",
	"FAILURE/FETCH":      "its .nzb cannot be fetched",
	"WARNING/SPACE":      "not enough space to unpack it",
	"WARNING/PASSWORD":   "its archives need a password, or another one",
	"WARNING/DAMAGED":    "damaged, and NZBGet does not repair by itself (ParCheck)",
	"WARNING/REPAIRABLE": "damaged, and NZBGet does not repair by itself (ParRepair)",
	"WARNING/HEALTH":     "articles are missing, and it has nothing to be repaired with",
	"DELETED/DUPE":       "NZBGet had it before",
	"DELETED/COPY":       "NZBGet had it before",
	"DELETED/GOOD":       "NZBGet had it before",
}

func (j *job) download() clients.Download {
	size, left := whole(j.SizeHi, j.SizeLo), whole(j.LeftHi, j.LeftLo)
	d := clients.Download{ID: strconv.Itoa(j.ID), Name: j.name(), Size: size, Received: max(size-left, 0)}
	if j.over {
		d.Received = size
	}
	if size <= 0 {
		d.Size, d.Received = -1, 0
	}
	switch {
	case j.done():
		d.State, d.Complete, d.Path = clients.StateDone, true, j.dir()
	case j.over:
		d.State, d.Error = clients.StateError, reasons[j.Status]
		if d.Error == "" {
			d.Error = j.Status
		}
	case j.handled():
		d.State = clients.StateProcessing
	case j.Kind == "URL":
		d.State = clients.StateMetadata
	case j.Status == "PAUSED":
		d.State = clients.StatePaused
	case j.Status == "DOWNLOADING":
		d.State = clients.StateDownloading
	default:
		d.State = clients.StateQueued
	}
	if j.HistoryTime > 0 {
		d.AddedAt = time.Unix(j.HistoryTime, 0).UTC()
	}
	return d
}

func (c *client) queue(ctx context.Context) ([]job, error) {
	var out []job
	err := c.call(ctx, &out, "listgroups", 0)
	return out, err
}

// past reads the history, without what someone deleted by hand.
func (c *client) past(ctx context.Context) ([]job, error) {
	var out []job
	if err := c.call(ctx, &out, "history", false); err != nil {
		return nil, err
	}
	out = slices.DeleteFunc(out, func(j job) bool { return j.Status == "DELETED/MANUAL" })
	for i := range out {
		out[i].over = true
	}
	return out, nil
}

// all reads both. The queue comes first: a job on its way to the history is then seen there at least.
func (c *client) all(ctx context.Context) ([]job, error) {
	queue, err := c.queue(ctx)
	if err != nil {
		return nil, err
	}
	past, err := c.past(ctx)
	if err != nil {
		return nil, err
	}
	return merge(past, queue), nil
}

func merge(past, queue []job) []job {
	seen := map[int]bool{}
	for _, j := range past {
		seen[j.ID] = true
	}
	out := slices.Clone(past)
	for _, j := range queue {
		if !seen[j.ID] {
			out = append(out, j)
		}
	}
	return out
}

func (c *client) forget() {
	c.mu.Lock()
	c.readAt = time.Time{}
	c.changes++
	c.mu.Unlock()
}

// List reads the history again when a job has left the queue, after a change by Fret, or from time to time.
func (c *client) List(ctx context.Context) ([]clients.Download, error) {
	queue, err := c.queue(ctx)
	if err != nil {
		return nil, err
	}
	ids := make(map[int]bool, len(queue))
	busy := false
	for _, j := range queue {
		ids[j.ID] = true
		busy = busy || j.Status == "DOWNLOADING"
	}

	c.mu.Lock()
	past, fresh, changes := c.history, time.Since(c.readAt) < pastFor, c.changes
	for id := range c.queued {
		fresh = fresh && ids[id]
	}
	for _, j := range past {
		fresh = fresh && !ids[j.ID] // back in the queue
	}
	c.mu.Unlock()
	if !fresh {
		if past, err = c.past(ctx); err != nil {
			return nil, err
		}
	}
	c.mu.Lock()
	c.queued = ids
	if !fresh {
		c.history, c.readAt = past, time.Now()
		if c.changes != changes {
			c.readAt = time.Time{}
		}
	}
	c.mu.Unlock()

	var status struct {
		RateLo uint32 `json:"DownloadRateLo"`
		RateHi uint32 `json:"DownloadRateHi"`
	}
	if busy {
		if err := c.call(ctx, &status, "status"); err != nil {
			return nil, err
		}
	}
	jobs := merge(past, queue)
	out := make([]clients.Download, 0, len(jobs))
	speed := whole(status.RateHi, status.RateLo)
	for i := range jobs {
		d := jobs[i].download()
		if d.State == clients.StateDownloading {
			d.Speed, speed = speed, 0 // one speed for all: jobs leave one after the other
		}
		out = append(out, d)
	}
	return out, nil
}

// jobName is a name NZBGet reads no password in, and that needs no escaping.
func jobName(it clients.Item) string {
	name := it.Name
	if name == "" {
		name = it.FileName
		if strings.HasSuffix(strings.ToLower(name), ".nzb") {
			name = name[:len(name)-len(".nzb")]
		}
	}
	name = strings.NewReplacer("/", " ", "\\", " ", "{{", "{", "}}", "}", `"`, "'").Replace(name)
	name = strings.Map(func(r rune) rune {
		if r < ' ' {
			return ' '
		}
		return r
	}, name)
	if name = strings.TrimSpace(name); name == "" {
		return "download"
	}
	return name
}

// free is a name no other job has: NZBGet would put both in the same folder.
func free(name string, jobs []job) string {
	taken := func(n string) bool {
		return slices.ContainsFunc(jobs, func(j job) bool { return strings.EqualFold(j.Name, n) })
	}
	out := name
	for i := 2; taken(out); i++ {
		out = fmt.Sprintf("%s (%d)", name, i)
	}
	return out
}

type parameter struct {
	Name  string `json:"Name"`
	Value string `json:"Value"`
}

// Add gives a .nzb. The job keeps the key of its parcel: if the answer is lost, the next attempt finds it.
func (c *client) Add(ctx context.Context, it clients.Item) (string, error) {
	if len(it.File) == 0 {
		return "", fmt.Errorf("%w: NZBGet takes .nzb files only", clients.ErrRejected)
	}
	jobs, err := c.all(ctx)
	if err != nil {
		return "", err
	}
	defer c.forget()
	// NZBGet keeps the escapes of a password given with the file. Such a one is set afterwards, before the
	// job starts.
	late := strings.ContainsFunc(it.Password, func(r rune) bool { return r < ' ' || r == '"' || r == '\\' || r == '\u2028' || r == '\u2029' })
	var id int
	for i := range jobs {
		if j := &jobs[i]; it.Key != "" && j.parameter(paramKey) == it.Key && !j.failed() {
			if j.over || j.handled() {
				return strconv.Itoa(j.ID), nil
			}
			id = j.ID
		}
	}
	if id == 0 {
		name := jobName(it)
		job := free(name, jobs)
		params := []parameter{{paramKey, it.Key}}
		if job != name {
			params = append(params, parameter{paramName, name})
		}
		if it.Password != "" && !late {
			params = append(params, parameter{password, it.Password})
		}
		// Fret was asked for this one: NZBGet does not judge whether it is a duplicate.
		err := c.call(ctx, &id, "append", job+".nzb", base64.StdEncoding.EncodeToString(it.File), "", 0, false, late, "", 0, "FORCE", params)
		if err != nil {
			return "", err
		}
		if id <= 0 {
			return "", fmt.Errorf("%w: NZBGet cannot read this .nzb", clients.ErrRejected)
		}
	}
	if late {
		if err := c.edit(ctx, "GroupSetParameter", password+"="+it.Password, id); err != nil {
			return "", err
		}
		if err := c.edit(ctx, "GroupResume", "", id); err != nil {
			return "", err
		}
	}
	return strconv.Itoa(id), nil
}

// edit runs a command on items of the queue or of the history.
func (c *client) edit(ctx context.Context, command, arg string, ids ...int) error {
	defer c.forget()
	var ok bool
	if err := c.call(ctx, &ok, "editqueue", command, arg, ids); err != nil {
		return err
	}
	if !ok {
		return clients.ErrNoDownload
	}
	return nil
}

func (c *client) find(ctx context.Context, id string) (job, []job, error) {
	jobs, err := c.all(ctx)
	if err != nil {
		return job{}, nil, err
	}
	for _, j := range jobs {
		if strconv.Itoa(j.ID) == id {
			return j, jobs, nil
		}
	}
	return job{}, nil, clients.ErrNoDownload
}

func (c *client) Pause(ctx context.Context, id string) error {
	j, _, err := c.find(ctx, id)
	switch {
	case err != nil:
		return err
	case j.over:
		return nil
	case j.handled():
		return fmt.Errorf("%w: NZBGet is unpacking it, this cannot be paused", clients.ErrRejected)
	}
	return c.edit(ctx, "GroupPause", "", j.ID)
}

// Resume also starts a failed job over. It keeps its id.
func (c *client) Resume(ctx context.Context, id string) (string, error) {
	j, _, err := c.find(ctx, id)
	if err != nil {
		return id, err
	}
	if !j.over {
		if j.handled() {
			return id, nil
		}
		return id, c.edit(ctx, "GroupResume", "", j.ID)
	}
	if j.done() {
		return id, nil
	}
	if err := c.edit(ctx, "HistoryRedownload", "", j.ID); err != nil {
		return id, err
	}
	// It says yes even when it no longer has the .nzb: the job then stays where it was.
	if j, _, err = c.find(ctx, id); err == nil && j.failed() {
		return id, clients.ErrNoDownload // it has to be given again
	}
	return id, err
}

// Remove takes a job out of the queue or the history. NZBGet deletes the files of an unfinished job, never
// those of a completed one: Fret does it.
func (c *client) Remove(ctx context.Context, id string, _ bool) error {
	j, _, err := c.find(ctx, id)
	if err != nil {
		return err
	}
	if j.over {
		return c.edit(ctx, "HistoryFinalDelete", "", j.ID)
	}
	// GroupFinalDelete is not written to the disk at once: the job would be back after a crash of NZBGet. This
	// one leaves a line in the history, "deleted by hand", that Fret does not show.
	if err := c.edit(ctx, "GroupDelete", "", j.ID); err != nil || !j.handled() {
		return err
	}
	// Stopped while it repairs or unpacks, the job ends in the history as a failure, with its files.
	for range 20 {
		switch j, _, err = c.find(ctx, id); {
		case errors.Is(err, clients.ErrNoDownload):
			return nil
		case err != nil:
			return err
		case j.over:
			return c.edit(ctx, "HistoryFinalDelete", "", j.ID)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(stopping):
		}
	}
	return fmt.Errorf("%w: NZBGet is still stopping it, delete it again in a moment", clients.ErrRejected)
}

var stopping = 250 * time.Millisecond // shorter in tests

// Content names the folder of a completed job. NZBGet does not list what is inside.
func (c *client) Content(ctx context.Context, id string) (clients.Content, error) {
	j, jobs, err := c.find(ctx, id)
	if err != nil {
		return clients.Content{}, err
	}
	if !j.done() || j.dir() == "" {
		return clients.Content{}, fmt.Errorf("%w: NZBGet has not finished it", clients.ErrRejected)
	}
	// Jobs of the same name share a folder, and a script can gather several.
	own := clients.JobFolder(j.dir(), j.Name) != "" && !slices.ContainsFunc(jobs, func(o job) bool {
		return o.ID != j.ID && o.dir() == j.dir()
	})
	return clients.Content{Dir: j.dir(), Name: j.Name, Whole: true, Own: own}, nil
}

type file struct {
	ID     int    `json:"ID"`
	Name   string `json:"Filename"`
	SizeLo uint32 `json:"FileSizeLo"`
	SizeHi uint32 `json:"FileSizeHi"`
	LeftLo uint32 `json:"RemainingSizeLo"`
	LeftHi uint32 `json:"RemainingSizeHi"`
}

func (c *client) files(ctx context.Context, id string) ([]file, error) {
	n, err := strconv.Atoi(id)
	if err != nil || n <= 0 { // zero means every job
		return nil, clients.ErrNoDownload
	}
	var out []file
	err = c.call(ctx, &out, "listfiles", 0, 0, n)
	return out, err
}

// Files lists what a job still has to receive: NZBGet does not say what it has.
func (c *client) Files(ctx context.Context, id string) ([]clients.File, error) {
	files, err := c.files(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		_, _, err := c.find(ctx, id)
		return nil, err
	}
	out := make([]clients.File, 0, len(files))
	for _, f := range files {
		if n := strings.ToLower(f.Name); strings.HasSuffix(n, ".par2") && strings.Contains(n, ".vol") {
			continue // repair files, fetched only if something is missing
		}
		x := clients.File{Index: f.ID, Path: f.Name, Size: whole(f.SizeHi, f.SizeLo), Priority: clients.FileNormal, Wanted: true}
		if x.Size > 0 {
			x.Progress = min(max(1-float64(whole(f.LeftHi, f.LeftLo))/float64(x.Size), 0), 1)
		}
		out = append(out, x)
	}
	return out, nil
}

// SetFiles takes files out of a job, for good, or moves them to its top.
func (c *client) SetFiles(ctx context.Context, id string, files []int, p clients.FilePriority) error {
	have, err := c.files(ctx, id)
	if err != nil {
		return err
	}
	var ids []int
	for _, f := range have {
		if slices.Contains(files, f.ID) {
			ids = append(ids, f.ID)
		}
	}
	if len(ids) == 0 {
		return clients.ErrNoDownload
	}
	switch p {
	case clients.FileSkip:
		return c.edit(ctx, "FileDelete", "", ids...)
	case clients.FileHigh, clients.FileMax:
		return c.edit(ctx, "FileMoveTop", "", ids...)
	}
	return nil
}
