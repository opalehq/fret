package transfer

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func payload(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// rangeServer serves data with range support (http.ServeContent).
func rangeServer(t *testing.T, data []byte, hits *atomic.Int64) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			hits.Add(1)
		}
		w.Header().Set("Content-Disposition", `attachment; filename="film.mkv"`)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// plainServer serves data without ranges or announced size.
func plainServer(t *testing.T, data []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestProbe(t *testing.T) {
	data := payload(t, 1000)
	c := NewClient("fret-test")

	info, err := c.Probe(context.Background(), rangeServer(t, data, nil).URL+"/path/archive.part1.rar", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !info.AcceptRanges || info.Size != 1000 || info.Filename != "film.mkv" {
		t.Errorf("probe with ranges = %+v", info)
	}

	info, err = c.Probe(context.Background(), plainServer(t, data).URL+"/folder/video.mp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	if info.AcceptRanges || info.Filename != "video.mp4" {
		t.Errorf("probe without ranges = %+v", info)
	}
}

func TestProbeValidators(t *testing.T) {
	cases := []struct{ etag, lastModified, wantETag string }{
		{`"v1"`, "Mon, 21 Dec 2026 10:00:00 GMT", `"v1"`},
		{`W/"v1"`, "", ""}, // weak: not usable in If-Range
		{`1.0`, "", ""},    // malformed: servers then ignore the range
		{"", "", ""},
	}
	for _, c := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c.etag != "" {
				w.Header().Set("ETag", c.etag)
			}
			if c.lastModified != "" {
				w.Header().Set("Last-Modified", c.lastModified)
			}
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader([]byte("0123456789")))
		}))
		info, err := NewClient("").Probe(context.Background(), srv.URL, nil)
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		if info.ETag != c.wantETag || info.LastModified != c.lastModified {
			t.Errorf("ETag %q, Last-Modified %q: got %q, %q", c.etag, c.lastModified, info.ETag, info.LastModified)
		}
	}
}

func TestProbeErrors(t *testing.T) {
	codes := map[int]ErrorKind{
		http.StatusNotFound:           KindOffline,
		http.StatusGone:               KindOffline,
		http.StatusForbidden:          KindOffline,
		http.StatusServiceUnavailable: KindTemporary,
		http.StatusTooManyRequests:    KindTemporary,
	}
	for code, want := range codes {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
		}))
		_, err := NewClient("").Probe(context.Background(), srv.URL, nil)
		srv.Close()
		if err == nil || KindOf(err) != want {
			t.Errorf("HTTP %d: error %v, kind %d, want %d", code, err, KindOf(err), want)
		}
	}

	_, err := NewClient("").Probe(context.Background(), "http://127.0.0.1:1/unreachable", nil)
	if KindOf(err) != KindTemporary {
		t.Errorf("server unreachable: %v", err)
	}
}

func TestPlan(t *testing.T) {
	segs := Plan(100, true, 4, 10)
	if len(segs) != 4 || segs[0].Start != 0 || segs[3].End != 99 {
		t.Fatalf("Plan(100) = %d segments", len(segs))
	}
	for i := 1; i < len(segs); i++ {
		if segs[i].Start != segs[i-1].End+1 {
			t.Errorf("gap or overlap between segments %d and %d", i-1, i)
		}
	}
	if n := len(Plan(100, true, 4, 60)); n != 1 {
		t.Errorf("small file split into %d segments", n)
	}
	if n := len(Plan(100, false, 4, 10)); n != 1 {
		t.Errorf("file without ranges split into %d segments", n)
	}
	if s := Plan(-1, true, 4, 10); len(s) != 1 || s[0].End != -1 {
		t.Errorf("unknown size: %+v", s)
	}
}

func TestDownloadSegmented(t *testing.T) {
	data := payload(t, 300_000)
	var hits atomic.Int64
	srv := rangeServer(t, data, &hits)
	path := filepath.Join(t.TempDir(), "film.mkv.fret")

	job := &Job{URL: srv.URL, Path: path, Size: int64(len(data)), Segments: Plan(int64(len(data)), true, 4, 50_000)}
	if err := NewClient("").Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), data) {
		t.Fatal("content differs")
	}
	if hits.Load() != 4 {
		t.Errorf("%d requests, want 4 segments", hits.Load())
	}
	if job.Received() != int64(len(data)) {
		t.Errorf("Received = %d", job.Received())
	}
}

func TestDownloadResume(t *testing.T) {
	data := payload(t, 200_000)
	srv := rangeServer(t, data, nil)
	path := filepath.Join(t.TempDir(), "a.fret")

	// First half of the first segment already received during an earlier session.
	if err := os.WriteFile(path, append(append([]byte{}, data[:50_000]...), make([]byte, 150_000)...), 0o600); err != nil {
		t.Fatal(err)
	}
	segs := []Segment{NewSegment(0, 99_999, 50_000), NewSegment(100_000, 199_999, 0)}
	job := &Job{URL: srv.URL, Path: path, Size: 200_000, Segments: segs}
	if err := NewClient("").Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), data) {
		t.Fatal("content differs after resume")
	}
}

func TestDownloadStream(t *testing.T) {
	data := payload(t, 70_000)
	path := filepath.Join(t.TempDir(), "s.fret")
	job := &Job{URL: plainServer(t, data).URL, Path: path, Size: -1, Segments: Plan(-1, false, 4, 1)}
	if err := NewClient("").Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), data) {
		t.Fatal("content differs")
	}
}

func TestDownloadCutThenResume(t *testing.T) {
	data := payload(t, 200_000)
	var cut atomic.Bool
	cut.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cut.Load() {
			if r.Header.Get("Range") != "" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			// Announces the whole file but cuts the connection after 80,000 bytes.
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data[:80_000])
			panic(http.ErrAbortHandler)
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "c.fret")
	job := &Job{URL: srv.URL, Path: path, Size: 200_000, Segments: Plan(200_000, true, 1, 1)}
	c := NewClient("")
	c.RetryBase = time.Millisecond
	err := c.Download(context.Background(), job)
	if err == nil || KindOf(err) != KindTemporary {
		t.Fatalf("cut: error %v", err)
	}
	if got := job.Received(); got != 80_000 {
		t.Fatalf("progress after cut = %d", got)
	}

	cut.Store(false)
	if err := c.Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), data) {
		t.Fatal("content differs after resume")
	}
}

func TestDownloadRangeIgnored(t *testing.T) {
	data := payload(t, 100_000)
	path := filepath.Join(t.TempDir(), "r.fret")
	job := &Job{URL: plainServer(t, data).URL, Path: path, Size: 100_000, Segments: []Segment{NewSegment(0, 99_999, 10_000)}}
	err := NewClient("").Download(context.Background(), job)
	if KindOf(err) != KindRange {
		t.Fatalf("server without ranges during a resume: %v", err)
	}
}

func TestDownloadStall(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("start"))
		w.(http.Flusher).Flush()
		<-block
	}))
	defer srv.Close()
	defer close(block)

	c := NewClient("")
	c.StallTimeout = 200 * time.Millisecond
	job := &Job{URL: srv.URL, Path: filepath.Join(t.TempDir(), "x.fret"), Size: 1000, Segments: Plan(1000, true, 1, 1), NoRanges: true}
	start := time.Now()
	err := c.Download(context.Background(), job)
	if KindOf(err) != KindTemporary || time.Since(start) > 5*time.Second {
		t.Fatalf("stalled transfer: %v after %s", err, time.Since(start))
	}
}

func TestDownloadCancel(t *testing.T) {
	data := payload(t, 500_000)
	srv := rangeServer(t, data, nil)
	ctx, cancel := context.WithCancel(context.Background())
	// Very low gauge: the transfer lasts, cancelling must stop it at once.
	lim := rate.NewLimiter(rate.Limit(100_000), LimiterBurst)
	job := &Job{URL: srv.URL, Path: filepath.Join(t.TempDir(), "k.fret"), Size: 500_000, Segments: Plan(500_000, true, 2, 1), Limiter: lim}
	time.AfterFunc(300*time.Millisecond, cancel)
	err := NewClient("").Download(ctx, job)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("annulation: %v", err)
	}
	if r := job.Received(); r == 0 || r >= 500_000 {
		t.Errorf("progress after cancel = %d", r)
	}
}

func TestDownloadRateLimit(t *testing.T) {
	data := payload(t, 600_000)
	srv := rangeServer(t, data, nil)
	lim := rate.NewLimiter(rate.Limit(1_000_000), LimiterBurst) // 1 Mo/s
	job := &Job{URL: srv.URL, Path: filepath.Join(t.TempDir(), "l.fret"), Size: 600_000, Segments: Plan(600_000, true, 3, 1), Limiter: lim}
	start := time.Now()
	if err := NewClient("").Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	// 600 kB at 1 MB/s with a 256 KiB initial burst: at least ~0.3 s.
	if d := time.Since(start); d < 250*time.Millisecond {
		t.Errorf("gauge not respected: %s", d)
	}
}

func TestParseContentRange(t *testing.T) {
	cases := map[string][4]int64{
		"bytes 0-0/1234":    {0, 0, 1234, 1},
		"bytes 10-19/*":     {10, 19, -1, 1},
		"bytes 5-4/10":      {0, 0, 0, 0},
		"bytes 0-10/10":     {0, 0, 0, 0},
		"items 0-1/2":       {0, 0, 0, 0}, // wrong unit
		"bytes abc-def/100": {0, 0, 0, 0},
	}
	for in, want := range cases {
		s, e, tot, ok := parseContentRange(in)
		got := [4]int64{s, e, tot, 0}
		if ok {
			got[3] = 1
		}
		if got != want {
			t.Errorf("parseContentRange(%q) = %v, want %v", in, got, want)
		}
	}
}

// ctrAt returns an AES-CTR keystream positioned at offset (big-endian 128-bit counter).
func ctrAt(t *testing.T, key, iv []byte) func(int64) cipher.Stream {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	return func(off int64) cipher.Stream {
		ctr := new(big.Int).SetBytes(iv)
		ctr.Add(ctr, big.NewInt(off/aes.BlockSize))
		b := ctr.FillBytes(make([]byte, aes.BlockSize))
		s := cipher.NewCTR(block, b)
		skip := make([]byte, off%aes.BlockSize)
		s.XORKeyStream(skip, skip)
		return s
	}
}

func TestDownloadDecryptsSegmentsWithHeaders(t *testing.T) {
	plain := payload(t, 300_001) // segment boundaries fall inside AES blocks
	key, iv := payload(t, 16), payload(t, 16)
	sealed := make([]byte, len(plain))
	ctrAt(t, key, iv)(0).XORKeyStream(sealed, plain)

	var refused atomic.Int64
	inner := rangeServer(t, sealed, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("accountToken"); err != nil || c.Value != "tok" {
			refused.Add(1)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		r.URL.Host, r.URL.Scheme, r.RequestURI = inner.Listener.Addr().String(), "http", ""
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)

	header := http.Header{"Cookie": {"accountToken=tok"}}
	c := NewClient("")
	info, err := c.Probe(context.Background(), srv.URL, header)
	if err != nil || !info.AcceptRanges || info.Size != int64(len(plain)) {
		t.Fatalf("Probe = %+v, %v", info, err)
	}
	path := filepath.Join(t.TempDir(), "secret.bin.fret")
	// A first segment half received: decryption must resume in the middle of a block.
	if err := os.WriteFile(path, plain[:33_333], 0o600); err != nil {
		t.Fatal(err)
	}
	segs := Plan(int64(len(plain)), true, 4, 50_000)
	segs[0] = NewSegment(segs[0].Start, segs[0].End, 33_333)
	job := &Job{URL: srv.URL, Path: path, Size: int64(len(plain)), Segments: segs, Header: header, Decrypt: ctrAt(t, key, iv)}
	if err := c.Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(readFile(t, path), plain) {
		t.Fatal("decrypted content differs")
	}
	if refused.Load() != 0 {
		t.Errorf("%d requests sent without the expected cookie", refused.Load())
	}
}

// An empty file answers 416 to "bytes=0-0" (Google Drive, http.ServeContent): it is a valid,
// empty file, not a refused range.
func TestProbeAndDownloadEmptyFile(t *testing.T) {
	srv := rangeServer(t, nil, nil)
	c := NewClient("")
	info, err := c.Probe(context.Background(), srv.URL, nil)
	if err != nil {
		t.Fatalf("probe of an empty file: %v", err)
	}
	if info.Size != 0 {
		t.Fatalf("size = %d, want 0", info.Size)
	}
	path := filepath.Join(t.TempDir(), "empty.fret")
	job := &Job{URL: srv.URL, Path: path, Size: 0, Segments: Plan(0, info.AcceptRanges, 4, 1)}
	if err := c.Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if b := readFile(t, path); len(b) != 0 {
		t.Fatalf("%d bytes written, want 0", len(b))
	}
}

func TestCheckpointBeforeDownload(t *testing.T) {
	job := &Job{Segments: []Segment{NewSegment(0, 99, 40), NewSegment(100, 199, 0)}}
	got, err := job.Checkpoint()
	if err != nil || len(got) != 2 || got[0].Received != 40 || got[1].Received != 0 {
		t.Fatalf("checkpoint = %v, %v", got, err)
	}
}

func TestCheckpointDuringDownload(t *testing.T) {
	data := payload(t, 400_000)
	srv := rangeServer(t, data, nil)
	path := filepath.Join(t.TempDir(), "p.fret")
	// Low gauge: the transfer lasts long enough to take several checkpoints.
	lim := rate.NewLimiter(rate.Limit(400_000), LimiterBurst)
	job := &Job{URL: srv.URL, Path: path, Size: 400_000, Segments: Plan(400_000, true, 2, 1), Limiter: lim}
	done := make(chan error, 1)
	go func() { done <- NewClient("").Download(context.Background(), job) }()

	taken := 0
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			if taken == 0 {
				t.Fatal("no checkpoint taken during the download")
			}
			got, err := job.Checkpoint()
			if err != nil || got[0].Received+got[1].Received != 400_000 {
				t.Fatalf("checkpoint after the end = %v, %v", got, err)
			}
			return
		case <-time.After(50 * time.Millisecond):
		}
		got, err := job.Checkpoint()
		if err != nil {
			t.Fatal(err)
		}
		taken++
		// Every byte counted is already in the file, at its place.
		file := readFile(t, path)
		for i, s := range got {
			if !bytes.Equal(file[s.Start:s.Start+s.Received], data[s.Start:s.Start+s.Received]) {
				t.Fatalf("segment %d: %d bytes counted but not all written", i, s.Received)
			}
		}
	}
}

func TestCheckpointAfterFailedDownload(t *testing.T) {
	data := payload(t, 100_000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data[:30_000])
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "f.fret")
	job := &Job{URL: srv.URL, Path: path, Size: 100_000, Segments: Plan(100_000, true, 1, 1), NoRanges: true}
	if err := NewClient("").Download(context.Background(), job); KindOf(err) != KindTemporary {
		t.Fatalf("cut: error %v", err)
	}
	// The file was flushed and closed when the download stopped: the progress can be saved.
	got, err := job.Checkpoint()
	if err != nil || got[0].Received != 30_000 {
		t.Fatalf("checkpoint after the cut = %v, %v", got, err)
	}
	if !bytes.Equal(readFile(t, path)[:30_000], data[:30_000]) {
		t.Fatal("received bytes missing from the file")
	}
}

func TestDownloadIfRange(t *testing.T) {
	data := payload(t, 100_000)
	var etag atomic.Value
	etag.Store(`"v1"`)
	var sent atomic.Value
	sent.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent.Store(r.Header.Get("If-Range"))
		w.Header().Set("ETag", etag.Load().(string))
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data)) // answers 200 when If-Range no longer matches
	}))
	defer srv.Close()

	info, err := NewClient("").Probe(context.Background(), srv.URL, nil)
	if err != nil || info.Validator() != `"v1"` {
		t.Fatalf("probe: validator %q, %v", info.Validator(), err)
	}

	// Same version: the resume goes on, with If-Range.
	path := filepath.Join(t.TempDir(), "i.fret")
	if err := os.WriteFile(path, data[:40_000], 0o600); err != nil {
		t.Fatal(err)
	}
	job := &Job{URL: srv.URL, Path: path, Size: 100_000, Segments: []Segment{NewSegment(0, 99_999, 40_000)}, IfRange: info.Validator()}
	if err := NewClient("").Download(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if sent.Load() != `"v1"` || !bytes.Equal(readFile(t, path), data) {
		t.Fatalf("resume with the same version: If-Range %q", sent.Load())
	}

	// The file changed since the probe: the server sends the whole file, the resume stops.
	etag.Store(`"v2"`)
	job = &Job{URL: srv.URL, Path: path, Size: 100_000, Segments: []Segment{NewSegment(0, 99_999, 40_000)}, IfRange: info.Validator()}
	if err := NewClient("").Download(context.Background(), job); KindOf(err) != KindRange {
		t.Fatalf("file changed: error %v, want KindRange", err)
	}
}

func TestInfoValidator(t *testing.T) {
	const lm = "Mon, 21 Dec 2026 10:00:00 GMT"
	if v := (Info{ETag: `"a"`, LastModified: lm}).Validator(); v != `"a"` {
		t.Errorf("ETag first: %q", v)
	}
	if v := (Info{LastModified: lm}).Validator(); v != lm {
		t.Errorf("Last-Modified otherwise: %q", v)
	}
	if v := (Info{}).Validator(); v != "" {
		t.Errorf("nothing: %q", v)
	}
}

// Some servers send a page instead of the file as soon as a range is asked for.
func TestProbeWhole(t *testing.T) {
	data := payload(t, 1000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>error</html>"))
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	info, err := NewClient("fret-test").ProbeWhole(context.Background(), srv.URL+"/a.iso", nil)
	if err != nil || info.Size != 1000 || info.AcceptRanges || info.ContentType != "application/octet-stream" {
		t.Errorf("whole probe = %+v, %v", info, err)
	}
}
