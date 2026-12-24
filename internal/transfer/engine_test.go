package transfer

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"github.com/opalehq/fret/internal/transfer/testserver"
)

// quickClient retries at once, so that the tests do not wait.
func quickClient() *Client {
	c := NewClient("")
	c.RetryBase = time.Millisecond
	c.WidenAfter = 20 * time.Millisecond
	return c
}

func engineJob(t *testing.T, srv *testserver.Server, size int64, conns int) *Job {
	t.Helper()
	return &Job{
		URL: srv.URL, Path: filepath.Join(t.TempDir(), "e.fret"), Size: size,
		Segments: Plan(size, true, conns, 1), Connections: conns, MinSplit: 16 << 10,
	}
}

// checkCover fails if the segments leave a hole, overlap, or count more than their size.
func checkCover(t *testing.T, segs []Segment, size int64) {
	t.Helper()
	segs = slices.SortedFunc(slices.Values(segs), func(a, b Segment) int { return int(a.Start - b.Start) })
	next := int64(0)
	for _, s := range segs {
		if s.Start != next || s.Received < 0 || s.Received > s.Len() {
			t.Fatalf("segment %+v, expected to start at %d", s, next)
		}
		next = s.End + 1
	}
	if next != size {
		t.Fatalf("the segments cover %d bytes out of %d", next, size)
	}
}

func TestEngine(t *testing.T) {
	const size = 2 << 20
	const mb = 1 << 20
	for _, tc := range []struct {
		name  string
		cfg   testserver.Config
		conns int
		limit int
	}{
		{"plain", testserver.Config{}, 4, 0},
		{"redirect", testserver.Config{Redirect: true}, 4, 0},
		{"slow connection", testserver.Config{Rates: []int64{mb / 4, 8 * mb}}, 4, 0},
		{"drops", testserver.Config{DropEvery: 150_000, Seed: 7}, 4, 0},
		{"many connections and drops", testserver.Config{Rates: []int64{2 * mb, 8 * mb}, DropEvery: 100_000, Seed: 3}, 16, 0},
		{"one connection and drops", testserver.Config{DropEvery: 300_000, Seed: 2}, 1, 0},
		{"429 beyond two", testserver.Config{Rates: []int64{4 * mb}, MaxConns: 2, RefuseStatus: http.StatusTooManyRequests}, 6, 2},
		{"403 beyond two", testserver.Config{Rates: []int64{4 * mb}, MaxConns: 2, RefuseStatus: http.StatusForbidden}, 6, 2},
		{"cut beyond one", testserver.Config{Rates: []int64{4 * mb}, MaxConns: 1}, 4, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := payload(t, size)
			srv := testserver.New(t, data, tc.cfg)
			job := engineJob(t, srv, size, tc.conns)
			if err := quickClient().Download(context.Background(), job); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(readFile(t, job.Path), data) {
				t.Fatal("content differs")
			}
			checkCover(t, job.Snapshot(), size)
			if job.Received() != size {
				t.Errorf("Received = %d", job.Received())
			}
			if job.Limit() != tc.limit {
				t.Errorf("limit learned = %d, want %d", job.Limit(), tc.limit)
			}
		})
	}
}

// The progress saved while segments are being split covers the file and is really in it.
func TestCheckpointWhileSplitting(t *testing.T) {
	const size = 2 << 20
	data := payload(t, size)
	srv := testserver.New(t, data, testserver.Config{Rates: []int64{300_000, 2 << 20}, DropEvery: 200_000, Seed: 5})
	job := engineJob(t, srv, size, 4)
	done := make(chan error, 1)
	go func() { done <- quickClient().Download(context.Background(), job) }()
	var saved []Segment
	most := 0
	for running := true; running; {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			running = false
		case <-time.After(5 * time.Millisecond):
		}
		segs, err := job.Checkpoint()
		if err != nil {
			t.Fatal(err)
		}
		checkCover(t, segs, size)
		file := readFile(t, job.Path)
		for _, s := range segs {
			if !bytes.Equal(file[s.Start:s.Start+s.Received], data[s.Start:s.Start+s.Received]) {
				t.Fatalf("segment %+v: counted but not written", s)
			}
		}
		if running {
			saved = segs
		}
		most = max(most, len(segs))
		active := 0
		for _, s := range segs {
			if s.Active {
				active++
			}
		}
		if active > 4 {
			t.Fatalf("%d connections at once, want at most 4", active)
		}
	}
	if most <= 4 {
		t.Fatalf("no segment was split")
	}

	// A crash: another process resumes from the last saved state, with other settings.
	again := &Job{URL: srv.URL, Path: job.Path, Size: size, Segments: saved, Connections: 2, MinSplit: 16 << 10}
	if err := quickClient().Download(context.Background(), again); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, job.Path), data) {
		t.Fatal("content differs after the resume")
	}
}

func TestEngineGivesUp(t *testing.T) {
	const size = 1 << 20
	data := payload(t, size)
	for _, status := range []int{http.StatusForbidden, http.StatusServiceUnavailable, 0} {
		srv := testserver.New(t, data, testserver.Config{Rates: []int64{1 << 20}, DropEvery: 100_000})
		job := engineJob(t, srv, size, 4)
		time.AfterFunc(50*time.Millisecond, func() {
			// Nobody gets in any more: a link that expired, a server going down.
			srv.Set(func(c *testserver.Config) { c.MaxConns, c.RefuseStatus = -1, status })
		})
		err := quickClient().Download(context.Background(), job)
		if err == nil || KindOf(err) != KindTemporary {
			t.Fatalf("status %d: %v, want a temporary error", status, err)
		}
		checkCover(t, job.Snapshot(), size)
	}
}

// A file replaced during the download stops everything at once.
func TestEngineFileChanged(t *testing.T) {
	const size = 1 << 20
	srv := testserver.New(t, payload(t, size), testserver.Config{Rates: []int64{200_000, 4 << 20}, ETag: `"v1"`})
	job := engineJob(t, srv, size, 4)
	job.IfRange = `"v1"`
	time.AfterFunc(20*time.Millisecond, func() { srv.Set(func(c *testserver.Config) { c.ETag = `"v2"` }) })
	if err := quickClient().Download(context.Background(), job); KindOf(err) != KindRange {
		t.Fatalf("error %v, want KindRange", err)
	}
}

// A connection refused at first is tried again: a passing refusal is not learned.
func TestEngineWidens(t *testing.T) {
	const size = 2 << 20
	data := payload(t, size)
	srv := testserver.New(t, data, testserver.Config{Rates: []int64{1 << 20}, MaxConns: 1, RefuseStatus: http.StatusServiceUnavailable})
	job := engineJob(t, srv, size, 3)
	time.AfterFunc(50*time.Millisecond, func() { srv.Set(func(c *testserver.Config) { c.MaxConns = 0 }) })
	if err := quickClient().Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if st := srv.Stats(); st.Peak != 3 || job.Limit() != 0 {
		t.Errorf("%d connections at once, limit %d; want 3 and 0", st.Peak, job.Limit())
	}
}

// Nothing is split for a service that takes one connection, and cancelling stops at once.
func TestEngineSingleAndCancel(t *testing.T) {
	const size = 1 << 20
	data := payload(t, size)
	srv := testserver.New(t, data, testserver.Config{})
	job := engineJob(t, srv, size, 1)
	if err := quickClient().Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if st := srv.Stats(); st.Requests != 1 || len(job.Snapshot()) != 1 {
		t.Errorf("%d requests, %d segments; want 1 and 1", st.Requests, len(job.Snapshot()))
	}

	job = engineJob(t, srv, size, 4)
	job.Limiter = rate.NewLimiter(100_000, LimiterBurst)
	ctx, cancel := context.WithCancelCause(context.Background())
	cause := context.DeadlineExceeded
	time.AfterFunc(50*time.Millisecond, func() { cancel(cause) })
	start := time.Now()
	if err := quickClient().Download(ctx, job); !errors.Is(err, cause) || time.Since(start) > time.Second {
		t.Errorf("cancelled: %v after %s", err, time.Since(start))
	}
	for _, s := range job.Snapshot() {
		if s.Active {
			t.Errorf("segment still active: %+v", s)
		}
	}
}
