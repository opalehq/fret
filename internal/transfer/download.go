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
)

// Client downloads over HTTP.
type Client struct {
	http      *http.Client
	userAgent string
	// StallTimeout interrupts a segment that receives nothing for this long.
	StallTimeout time.Duration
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

// Segment is a byte range [Start, End] (End inclusive) of which Received bytes are already written.
// End is -1 for a stream of unknown size, downloaded in one piece.
type Segment struct {
	Start, End int64
	received   atomic.Int64
}

// NewSegment creates a segment with its initial progress.
func NewSegment(start, end, received int64) *Segment {
	s := &Segment{Start: start, End: end}
	s.received.Store(received)
	return s
}

// Received returns the number of bytes written for this segment.
func (s *Segment) Received() int64 { return s.received.Load() }

// Len returns the segment size, or -1 if it is unknown.
func (s *Segment) Len() int64 {
	if s.End < 0 {
		return -1
	}
	return s.End - s.Start + 1
}

// Done reports whether the segment is complete.
func (s *Segment) Done() bool {
	return s.End >= 0 && s.Received() >= s.Len()
}

// Plan splits a file into segments. Without range support or without a size, a single stream.
// Small files are not split: below minSegment bytes per segment it does not help.
func Plan(size int64, acceptRanges bool, maxSegments int, minSegment int64) []*Segment {
	if size < 0 {
		return []*Segment{NewSegment(0, -1, 0)}
	}
	if size == 0 {
		return []*Segment{NewSegment(0, -1, 0)}
	}
	n := int64(1)
	if acceptRanges && maxSegments > 1 && minSegment > 0 {
		n = min(int64(maxSegments), size/minSegment)
		n = max(n, 1)
	}
	segs := make([]*Segment, 0, n)
	part := size / n
	for i := range n {
		start := i * part
		end := start + part - 1
		if i == n-1 {
			end = size - 1
		}
		segs = append(segs, NewSegment(start, end, 0))
	}
	return segs
}

// Job describes a download into path.
type Job struct {
	URL      string
	Path     string // working file (.fret), created or resumed
	Size     int64  // -1 if unknown
	Segments []*Segment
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
}

// Received returns the total number of bytes written.
func (j *Job) Received() int64 {
	var n int64
	for _, s := range j.Segments {
		n += s.Received()
	}
	return n
}

// Checkpoint returns the progress of each segment that is safely on disk, to be saved.
// It reads the counts first, then flushes the working file: every byte counted was written
// before the flush, so the saved state never gets ahead of the data after a power cut.
// Outside Download the file was flushed when the download ended, and the counts are returned
// as they are, unless that flush failed.
func (j *Job) Checkpoint() ([]int64, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	counts := make([]int64, len(j.Segments))
	for i, s := range j.Segments {
		counts[i] = s.Received()
	}
	switch {
	case j.file != nil:
		if err := j.file.Sync(); err != nil {
			return nil, fmt.Errorf("writing to disk: %w", err)
		}
	case j.syncErr != nil:
		return nil, j.syncErr
	}
	return counts, nil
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

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	var wg sync.WaitGroup
	for _, seg := range job.Segments {
		if seg.Done() {
			continue
		}
		if seg.End < 0 {
			// Stream without ranges: cannot resume, start over.
			seg.received.Store(0)
			if err := f.Truncate(0); err != nil {
				return permanent(fmt.Errorf("resetting the file: %w", err))
			}
		}
		wg.Go(func() {
			if err := c.fetchSegment(ctx, job, f, seg); err != nil {
				cancel(err) // a failing segment stops the others
			}
		})
	}
	wg.Wait()

	if err := context.Cause(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, s := range job.Segments {
		if s.End >= 0 && !s.Done() {
			return temporary(errors.New("incomplete transfer"))
		}
	}
	return nil
}

func (c *Client) fetchSegment(ctx context.Context, job *Job, f *os.File, seg *Segment) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	req, err := c.newRequest(ctx, job.URL, job.Header)
	if err != nil {
		return err
	}
	from := seg.Start + seg.Received()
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
	defer drainClose(resp)
	if err := statusError(resp); err != nil {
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
		if seg.End >= 0 {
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
			off += int64(n)
			seg.received.Add(int64(n))
		}
		if errors.Is(rerr, io.EOF) {
			if seg.End >= 0 && off <= seg.End {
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
