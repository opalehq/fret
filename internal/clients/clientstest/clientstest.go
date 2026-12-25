// Package clientstest is a fake client for tests: everything stays in memory.
package clientstest

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/clients"
)

// Name is the name of the fake driver.
const Name = "fake"

// Client is the fake client and its driver. It survives Fret, as a real one does.
type Client struct {
	mu        sync.Mutex
	err       error // answer to every request while set
	loseAdd   bool
	addErr    error
	hidden    bool
	same      string
	lag       time.Duration
	before    map[string]past
	downloads map[string]clients.Download
	keys      map[string]string // item key -> id
	adds      int               // downloads really added
	deleted   []string          // ids removed with their files
	conn      clients.Conn
	contents  map[string]clients.Content
	deaf      bool
	kind      clients.Kind
	retries   int
}

// past is a download as it was before its last change.
type past struct {
	d  clients.Download
	at time.Time
}

var (
	_ clients.Driver = (*Client)(nil)
	_ clients.Client = (*Client)(nil)
)

// New returns an empty client.
func New() *Client {
	return &Client{kind: clients.KindTorrent, downloads: map[string]clients.Download{}, keys: map[string]string{}, before: map[string]past{}, contents: map[string]clients.Content{}}
}

// NewUsenet returns an empty usenet client: a failed download gets another id when tried again.
func NewUsenet() *Client {
	c := New()
	c.kind = clients.KindUsenet
	return c
}

func (c *Client) Name() string       { return Name }
func (c *Client) Title() string      { return "Fake" }
func (c *Client) Kind() clients.Kind { return c.kind }

// Open keeps the connection asked for, see Conn.
func (c *Client) Open(conn clients.Conn) clients.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conn = conn
	return c
}

// Conn returns the last connection opened.
func (c *Client) Conn() clients.Conn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn
}

// Fail makes every request fail with err; nil brings the client back.
func (c *Client) Fail(err error) { c.set(func() { c.err = err }) }

// FailAdd makes only the hand-overs fail.
func (c *Client) FailAdd(err error) { c.set(func() { c.addErr = err }) }

// LoseNextAdd makes the next hand-over work while its answer is lost.
func (c *Client) LoseNextAdd() { c.set(func() { c.loseAdd = true }) }

// SameAs makes the next hand-overs designate a download the client has already.
func (c *Client) SameAs(id string) { c.set(func() { c.same = id }) }

// Lag shows the pauses and resumes in the list only after a delay, as real clients do.
func (c *Client) Lag(d time.Duration) { c.set(func() { c.lag = d }) }

// IgnoreHold makes the hand-overs leave at once even when asked to wait for a choice.
func (c *Client) IgnoreHold() { c.set(func() { c.deaf = true }) }

// SetContent gives its files to a download still on its way.
func (c *Client) SetContent(id string, content clients.Content) {
	c.set(func() { c.contents[id] = content })
}

// Hide answers with an empty list, as a client that is still loading.
func (c *Client) Hide(hidden bool) { c.set(func() { c.hidden = hidden }) }

// Put adds or replaces a download, as if someone used the client itself.
func (c *Client) Put(d clients.Download) { c.set(func() { c.downloads[d.ID] = d }) }

// Drop removes a download behind Fret's back.
func (c *Client) Drop(id string) { c.set(func() { delete(c.downloads, id) }) }

func (c *Client) set(fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn()
}

// Deliver completes a download with these files.
func (c *Client) Deliver(id string, content clients.Content) {
	c.set(func() {
		d := c.downloads[id]
		d.ID, d.State, d.Complete, d.Received = id, clients.StateSeeding, true, d.Size
		if c.kind == clients.KindUsenet {
			d.State = clients.StateDone
		}
		c.downloads[id], c.contents[id] = d, content
	})
}

func (c *Client) Content(_ context.Context, id string) (clients.Content, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return clients.Content{}, c.err
	}
	if _, ok := c.downloads[id]; !ok {
		return clients.Content{}, clients.ErrNoDownload
	}
	return c.contents[id], nil
}

// Get returns a download.
func (c *Client) Get(id string) (clients.Download, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d, ok := c.downloads[id]
	return d, ok
}

// Adds returns how many downloads were really added.
func (c *Client) Adds() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.adds
}

// Deleted returns the downloads removed with their files.
func (c *Client) Deleted() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.deleted...)
}

func (c *Client) Version(context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return "1.0", c.err
}

func (c *Client) List(context.Context) ([]clients.Download, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return nil, c.err
	}
	out := []clients.Download{}
	if c.hidden {
		return out, nil
	}
	for id, d := range c.downloads {
		if p, ok := c.before[id]; ok && time.Since(p.at) < c.lag {
			d = p.d
		}
		out = append(out, d)
	}
	return out, nil
}

func (c *Client) Add(_ context.Context, it clients.Item) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return "", c.err
	}
	if c.addErr != nil {
		return "", c.addErr
	}
	if c.same != "" {
		return c.same, nil
	}
	id, ok := c.keys[it.Key]
	if _, held := c.downloads[id]; !ok || !held {
		c.adds++
		id = fmt.Sprintf("id%d", c.adds)
		c.keys[it.Key] = id
		state := clients.StateDownloading
		if it.Hold && !c.deaf {
			state = clients.StatePaused
		}
		c.downloads[id] = clients.Download{
			ID: id, Name: it.Name, Link: it.Link, Size: 1000, State: state, AddedAt: time.Now(),
		}
	}
	if c.loseAdd {
		c.loseAdd = false
		return "", clients.ErrUnreachable
	}
	return id, nil
}

func (c *Client) Pause(_ context.Context, id string) error {
	return c.change(id, func(d *clients.Download) { d.State = clients.StatePaused })
}

func (c *Client) Resume(_ context.Context, id string) (string, error) {
	now := id
	err := c.change(id, func(d *clients.Download) {
		if d.State == clients.StateError && c.kind == clients.KindUsenet {
			c.retries++
			now = fmt.Sprintf("%s-retry%d", id, c.retries)
			c.downloads[now] = clients.Download{ID: now, Name: d.Name, Size: d.Size, State: clients.StateDownloading}
		} else if d.State == clients.StatePaused {
			d.State = clients.StateDownloading
		}
	})
	if now != id {
		c.Drop(id)
	}
	return now, err
}

// Files returns the files given with SetContent or Deliver.
func (c *Client) Files(ctx context.Context, id string) ([]clients.File, error) {
	content, err := c.Content(ctx, id)
	return append([]clients.File(nil), content.Files...), err
}

// SetFiles changes the priority of files.
func (c *Client) SetFiles(_ context.Context, id string, files []int, p clients.FilePriority) error {
	return c.change(id, func(*clients.Download) {
		list := append([]clients.File(nil), c.contents[id].Files...)
		for _, i := range files {
			list[i].Priority, list[i].Wanted = p, p != clients.FileSkip
		}
		c.contents[id] = clients.Content{Dir: c.contents[id].Dir, Files: list}
	})
}

func (c *Client) change(id string, fn func(*clients.Download)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	d, ok := c.downloads[id]
	if !ok {
		return clients.ErrNoDownload
	}
	c.before[id] = past{d, time.Now()}
	fn(&d)
	c.downloads[id] = d
	return nil
}

func (c *Client) Remove(_ context.Context, id string, deleteFiles bool) error {
	if err := c.change(id, func(*clients.Download) {}); err != nil {
		return err
	}
	c.set(func() {
		delete(c.downloads, id)
		if deleteFiles {
			c.deleted = append(c.deleted, id)
		}
	})
	return nil
}
