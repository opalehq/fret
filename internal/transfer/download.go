package transfer

import (
	"context"
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

const (
	chunkSize = 64 << 10 // read size, and unit taken from the gauge
	// LimiterBurst is the minimum burst of a limiter passed to Download (at least one read chunk).
	LimiterBurst = 4 * chunkSize

	retryMax   = 30 * time.Second // longest wait between two tries of a segment
	maxStrikes = 4                // failures in a row, with no other connection left, before giving up
	minSplit   = 256 << 10        // smallest range given to an idle connection
)

// Client downloads over HTTP.
type Client struct {
	http      *http.Client
	userAgent string
	// StallTimeout interrupts a segment that receives nothing for this long.
	StallTimeout time.Duration
	// RetryBase is the delay before a failed segment is tried again, doubled while nothing comes.
	RetryBase time.Duration
	// WidenAfter is the delay before a download whose extra connections were refused tries one more,
	// doubled each time it is refused again.
	WidenAfter time.Duration
}

// NewClient creates a client with timeouts suited to large files: no global limit,
// but limits on establishing the connection and on receiving the headers.
func NewClient(userAgent string) *Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 30 * time.Second
	tr.MaxIdleConnsPerHost = 16
	tr.DialContext = (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return &Client{
		http:         &http.Client{Transport: tr},
		userAgent:    userAgent,
		StallTimeout: 60 * time.Second,
		RetryBase:    time.Second,
		WidenAfter:   10 * time.Second,
	}
}

func (c *Client) newRequest(ctx context.Context, rawURL string, header http.Header) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, permanent(fmt.Errorf("invalid link: %w", err))
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if c.userAgent != "" && req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	// No compression: sizes and ranges must refer to the bytes of the file.
	req.Header.Set("Accept-Encoding", "identity")
	return req, nil
}

// Job describes a download into path.
type Job struct {
	URL      string
	Path     string // working file (.fret), created or resumed
	Size     int64  // -1 if unknown
	Segments []Segment
	// Connections is how many connections may fetch the file at once (see Connections). 0 is one per
	// segment to fetch.
	Connections int
	// MinSplit is the smallest range given to a connection that has nothing left to do (default 256 KiB).
	MinSplit int64
	// NoRanges tells that the server only sends whole files: a failure cannot be resumed.
	NoRanges bool
	Limiter  *rate.Limiter // shared gauge, burst ≥ LimiterBurst; nil = no limit
	Header   http.Header   // headers expected by the server (cookie, authorisation…), or nil
	// IfRange, when set, is sent as If-Range with every range request (Info.Validator): a server
	// whose file changed since the probe answers 200, and the transfer fails with KindRange.
	IfRange string
	// Decrypt, when set, returns the keystream for the bytes served from an offset onwards:
	// what is written is the decrypted file.
	Decrypt func(offset int64) cipher.Stream

	mu      sync.Mutex
	file    *os.File // working file while Download runs, nil otherwise
	syncErr error    // the last download could not flush the file to disk

	once    sync.Once
	tab     *table
	learned atomic.Int64
}

// table is made from Segments the first time it is needed.
func (j *Job) table() *table {
	j.once.Do(func() { j.tab = newTable(j.Segments) })
	return j.tab
}

// Snapshot returns the segments as they are now, in the order they were made. Their number grows
// during the download.
func (j *Job) Snapshot() []Segment { return j.table().snapshot() }

// Received returns the total number of bytes written.
func (j *Job) Received() int64 {
	var n int64
	for _, s := range j.Snapshot() {
		n += s.Received
	}
	return n
}

// Limit returns the number of connections the server accepted when it kept refusing more of them,
// 0 if it did not.
func (j *Job) Limit() int { return int(j.learned.Load()) }

// Checkpoint returns the segments with the progress that is safely on disk, to be saved together:
// a split changes two of them.
// It reads the segments first, then flushes the working file: every byte counted was written
// before the flush, so the saved state never gets ahead of the data after a power cut.
// Outside Download the file was flushed when the download ended, and the segments are returned
// as they are, unless that flush failed.
func (j *Job) Checkpoint() ([]Segment, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	segs := j.Snapshot()
	switch {
	case j.file != nil:
		if err := j.file.Sync(); err != nil {
			return nil, fmt.Errorf("writing to disk: %w", err)
		}
	case j.syncErr != nil:
		return nil, j.syncErr
	}
	return segs, nil
}

// attach makes f the working file that Checkpoint flushes.
func (j *Job) attach(f *os.File) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.file, j.syncErr = f, nil
}

// detach flushes and closes the working file, whatever the outcome of the download, so the
// progress saved after it is on disk too.
func (j *Job) detach() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	err := j.file.Sync()
	if cerr := j.file.Close(); err == nil {
		err = cerr
	}
	j.file = nil
	if err != nil {
		j.syncErr = fmt.Errorf("writing to disk: %w", err)
	}
	return j.syncErr
}

// Download fetches the unfinished segments in parallel and writes each at its place in Path.
//
// Every connection stays busy until the last byte: one that has nothing left takes half of the
// largest remaining range. A segment that fails is tried again on its own while the others go on.
// When the server refuses an extra connection, the download goes on with the ones that work.
// It fails when no connection makes progress any more.
//
// On error, segments keep their progress: a new call resumes where they were
// (except streams of unknown size, which start over).
func (c *Client) Download(ctx context.Context, job *Job) (err error) {
	f, err := os.OpenFile(job.Path, os.O_RDWR|os.O_CREATE, 0o640) //nolint:gosec // path built by the queue inside the warehouse
	if err != nil {
		return permanent(fmt.Errorf("opening the file: %w", err))
	}
	job.attach(f)
	defer func() {
		if derr := job.detach(); derr != nil && err == nil {
			err = permanent(derr)
		}
	}()

	if job.Size > 0 {
		// Preallocation: space is reserved up front and each segment writes at its own place.
		if info, err := f.Stat(); err == nil && info.Size() != job.Size {
			if err := f.Truncate(job.Size); err != nil {
				return permanent(fmt.Errorf("reserving disk space: %w", err))
			}
		}
	}
	tab := job.table()
	for i, seg := range tab.snapshot() {
		if seg.End < 0 {
			// Stream without ranges: cannot resume, start over.
			tab.reset(i)
			if err := f.Truncate(0); err != nil {
				return permanent(fmt.Errorf("resetting the file: %w", err))
			}
			return c.fetchSegment(ctx, job, f, i).err
		}
	}
	return c.fetchAll(ctx, job, f)
}

// outcome is how a connection ended.
type outcome struct {
	seg      int
	received int64
	err      error
}

// fetchAll shares the segments between the connections until the file is complete.
func (c *Client) fetchAll(ctx context.Context, job *Job, f *os.File) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	tab := job.table()
	conns := job.Connections
	if conns <= 0 {
		for _, s := range tab.snapshot() {
			if !s.Done() {
				conns++
			}
		}
	}
	conns = max(conns, 1)
	if job.NoRanges {
		conns = 1
	}
	split := job.MinSplit
	if split <= 0 {
		split = minSplit
	}

	var (
		results = make(chan outcome)
		active  int
		allowed = conns // lowered when the server refuses connections
		refused bool    // the server itself turned a connection away
		widened bool    // the last connection added was one more than what worked
		strikes int
		widenIn = c.WidenAfter
		widenAt time.Time
	)
	defer func() {
		// Fewer connections than asked ever received something: that is what the server accepts.
		if n := tab.mostReceiving(); refused && n > 0 && n < conns {
			job.learned.Store(int64(n))
		}
	}()
	stop := func(err error) error {
		cancel(err)
		for ; active > 0; active-- {
			tab.release((<-results).seg)
		}
		return err
	}

	for {
		now := time.Now()
		if allowed < conns && !now.Before(widenAt) {
			allowed++
			widened = true
			widenAt = now.Add(widenIn)
		}
		for active < allowed {
			i, ok := tab.claim(now, split)
			if !ok {
				break
			}
			active++
			go func() { results <- c.fetchSegment(ctx, job, f, i) }()
		}
		if active == 0 && tab.done() {
			return nil
		}

		// Wake up for the next retry if a connection is free for it, or to try one more connection.
		var timer <-chan time.Time
		if active < allowed {
			if d, ok := tab.wait(now); ok {
				timer = time.After(d)
			}
		} else if allowed < conns {
			timer = time.After(widenAt.Sub(now))
		}

		select {
		case <-ctx.Done():
			return stop(context.Cause(ctx))
		case <-timer:
			continue
		case r := <-results:
			active--
			if r.received > 0 {
				strikes = 0
			}
			if r.err == nil {
				tab.release(r.seg)
				continue
			}
			if ctx.Err() != nil {
				tab.release(r.seg)
				return stop(context.Cause(ctx))
			}
			if k := KindOf(r.err); k == KindRange || k == KindPermanent || job.NoRanges {
				tab.release(r.seg)
				return stop(r.err)
			}
			tab.postpone(r.seg, time.Now(), c.RetryBase, r.received > 0)
			if active == 0 {
				if strikes++; strikes >= maxStrikes {
					return r.err
				}
			}
			if r.received == 0 && conns > 1 {
				// Refused while others may work: go on with those, and try one more later.
				if widened {
					widenIn = min(2*widenIn, 30*c.WidenAfter)
				}
				widened = false
				// A network that is down says nothing about the server.
				var op *net.OpError
				if !errors.As(r.err, &op) || op.Op != "dial" {
					refused = true
				}
				allowed = max(active, 1)
				widenAt = time.Now().Add(widenIn)
			}
		}
	}
}

// fetchSegment runs one connection, until the end of its segment. The end may come closer meanwhile.
func (c *Client) fetchSegment(ctx context.Context, job *Job, f *os.File, i int) outcome {
	before := job.table().get(i).Received
	err := c.receive(ctx, job, f, i)
	return outcome{seg: i, received: job.table().get(i).Received - before, err: err}
}

func (c *Client) receive(ctx context.Context, job *Job, f *os.File, i int) error {
	tab := job.table()
	seg := tab.get(i)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	req, err := c.newRequest(ctx, job.URL, job.Header)
	if err != nil {
		return err
	}
	from := seg.Start + seg.Received
	ranged := seg.End >= 0 && (from > 0 || seg.End < job.Size-1)
	if ranged {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, seg.End))
		if job.IfRange != "" {
			req.Header.Set("If-Range", job.IfRange)
		}
	}

	resp, err := c.http.Do(req)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		return temporary(fmt.Errorf("connection: %w", err))
	}
	// Not drained: a silent server would block the wait, and a segment read to its end leaves
	// the connection reusable anyway.
	defer func() { _ = resp.Body.Close() }()
	if err := statusError(resp); err != nil {
		if KindOf(err) == KindOffline {
			// The file was there a moment ago: this connection is one too many, or the link has
			// expired. The next attempt asks for a new link, and its probe tells a dead one.
			return temporary(err)
		}
		return err
	}

	switch {
	case ranged && resp.StatusCode == http.StatusPartialContent:
		start, end, _, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || start != from || end != seg.End {
			return &Error{Kind: KindRange, Err: errors.New("the server returned another range than the one requested")}
		}
	case ranged:
		// The server ignores the range, or the file changed (If-Range): writing this stream here
		// would corrupt the file.
		return &Error{Kind: KindRange, Err: errors.New("the server no longer allows resuming, or the file changed")}
	case resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent:
		return permanent(fmt.Errorf("unexpected server response: %s", resp.Status))
	}

	// Watchdog: a segment silent for too long is interrupted so it can be restarted.
	stall := time.AfterFunc(c.StallTimeout, func() {
		cancel(temporary(errors.New("stalled transfer: nothing is coming through")))
	})
	defer stall.Stop()

	var stream cipher.Stream
	if job.Decrypt != nil {
		stream = job.Decrypt(from)
	}
	buf := make([]byte, chunkSize)
	off := from
	for {
		want := len(buf)
		if seg = tab.get(i); seg.End >= 0 {
			left := seg.End - off + 1
			if left <= 0 {
				return nil
			}
			want = int(min(int64(want), left))
		}
		if job.Limiter != nil {
			if err := job.Limiter.WaitN(ctx, want); err != nil {
				if cause := context.Cause(ctx); cause != nil {
					return cause
				}
				return err
			}
		}
		n, rerr := resp.Body.Read(buf[:want])
		if n > 0 {
			stall.Reset(c.StallTimeout)
			if stream != nil {
				stream.XORKeyStream(buf[:n], buf[:n])
			}
			if _, err := f.WriteAt(buf[:n], off); err != nil {
				return permanent(fmt.Errorf("writing to disk: %w", err))
			}
			if off == from {
				tab.receiving(1)
				defer tab.receiving(-1)
			}
			off += int64(n)
			tab.add(i, int64(n))
		}
		if errors.Is(rerr, io.EOF) {
			if seg = tab.get(i); seg.End >= 0 && off <= seg.End {
				return temporary(errors.New("connection cut before the end of the segment"))
			}
			return nil
		}
		if rerr != nil {
			if cause := context.Cause(ctx); cause != nil {
				return cause
			}
			return temporary(fmt.Errorf("reading: %w", rerr))
		}
	}
}

// drainClose drains a little of the body to reuse the connection, then closes it.
func drainClose(resp *http.Response) {
	_, _ = io.CopyN(io.Discard, resp.Body, 4<<10)
	_ = resp.Body.Close()
}
