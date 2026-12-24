// Package testserver is a file server that misbehaves on demand: slow connections, a maximum number
// of connections, dropped connections, no range support, redirects. The tests and the benchmark of
// the transfer engine run against it.
//
// The idea comes from Prism (https://github.com/FortoGraphy/prism-download-manager, MIT).
package testserver

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const chunk = 16 << 10 // bytes written between two looks at the clock

// Config says how the server behaves. The zero value serves the file at full speed, with ranges.
// A connection here is a request being answered.
type Config struct {
	// Rates is the speed of each connection in bytes per second, 0 for full speed. A new connection
	// takes the first free place: with {slow, fast}, the first of two connections is slow.
	// Connections beyond the list start over at its beginning.
	Rates []int64
	// MaxConns refuses the connections beyond this number, 0 for no limit, -1 for nobody.
	MaxConns int
	// RefuseStatus answers a refused connection, 0 to cut it before any byte.
	RefuseStatus int
	// DropEvery cuts connections after a random number of bytes, this many on average; 0 for never.
	DropEvery int64
	Seed      uint64 // makes the drops the same from one run to the next
	NoRanges  bool   // always answers the whole file
	Redirect  bool   // the address given leads to another one
	ETag      string // with its quotes, "" for none
}

// Server is a running test server.
type Server struct {
	URL string // address of the file

	data []byte

	mu       sync.Mutex
	cfg      Config
	rng      *rand.Rand
	places   []bool // connections being answered
	requests int
	refused  int
	dropped  int
	peak     int
	sent     int64
}

// Stats is what the server has seen since it started.
type Stats struct {
	Requests int   // requests for the file, the refused ones included
	Refused  int   // connections beyond MaxConns
	Dropped  int   // connections cut on purpose
	Peak     int   // most connections answered at the same time
	Sent     int64 // bytes of the file sent
}

// New serves data until the end of the test.
func New(tb testing.TB, data []byte, cfg Config) *Server {
	tb.Helper()
	s := &Server{data: data, cfg: cfg, rng: rand.New(rand.NewPCG(cfg.Seed, 1))} //nolint:gosec // reproducible, not secret
	mux := http.NewServeMux()
	mux.HandleFunc("/file.bin", s.serve)
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/file.bin", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	tb.Cleanup(srv.Close)
	s.URL = srv.URL + "/file.bin"
	if cfg.Redirect {
		s.URL = srv.URL + "/redirect"
	}
	return s
}

// Set changes the behaviour for the next connections.
func (s *Server) Set(edit func(*Config)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	edit(&s.cfg)
}

// Stats returns the counters.
func (s *Server) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Stats{Requests: s.requests, Refused: s.refused, Dropped: s.dropped, Peak: s.peak, Sent: s.sent}
}

// enter gives a connection its place, its speed and the bytes it may send before being cut (-1: all).
func (s *Server) enter() (cfg Config, place int, speed, cut int64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests++
	busy := 0
	place = -1
	for i, b := range s.places {
		if b {
			busy++
		} else if place < 0 {
			place = i
		}
	}
	if s.cfg.MaxConns != 0 && busy >= s.cfg.MaxConns {
		s.refused++
		return s.cfg, -1, 0, 0, false
	}
	if place < 0 {
		place = len(s.places)
		s.places = append(s.places, false)
	}
	s.places[place] = true
	s.peak = max(s.peak, busy+1)
	if len(s.cfg.Rates) > 0 {
		speed = s.cfg.Rates[place%len(s.cfg.Rates)]
	}
	cut = -1
	if s.cfg.DropEvery > 0 {
		cut = s.rng.Int64N(2*s.cfg.DropEvery) + 1
	}
	return s.cfg, place, speed, cut, true
}

func (s *Server) leave(place int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.places[place] = false
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	cfg, place, speed, cut, ok := s.enter()
	if !ok {
		if cfg.RefuseStatus == 0 {
			panic(http.ErrAbortHandler)
		}
		http.Error(w, "too many connections", cfg.RefuseStatus)
		return
	}
	defer s.leave(place)

	size := int64(len(s.data))
	start, end, status := int64(0), size-1, http.StatusOK
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	if cfg.ETag != "" {
		h.Set("ETag", cfg.ETag)
	}
	ifRange := r.Header.Get("If-Range")
	if rng := r.Header.Get("Range"); rng != "" && !cfg.NoRanges && (ifRange == "" || ifRange == cfg.ETag) {
		if start, end, ok = parseRange(rng, size); !ok {
			http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		status = http.StatusPartialContent
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	}
	h.Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	w.WriteHeader(status)

	began, sent := time.Now(), int64(0)
	for off := start; off <= end; {
		n := min(chunk, end-off+1)
		if cut >= 0 {
			n = min(n, cut-sent)
		}
		if n <= 0 {
			s.mu.Lock()
			s.dropped++
			s.mu.Unlock()
			panic(http.ErrAbortHandler)
		}
		if _, err := w.Write(s.data[off : off+n]); err != nil {
			return
		}
		off += n
		sent += n
		s.mu.Lock()
		s.sent += n
		s.mu.Unlock()
		if speed > 0 {
			_ = http.NewResponseController(w).Flush()
			due := began.Add(time.Duration(float64(sent) / float64(speed) * float64(time.Second)))
			select {
			case <-r.Context().Done():
				return
			case <-time.After(time.Until(due)):
			}
		}
	}
}

// parseRange reads "bytes=start-end" and "bytes=start-".
func parseRange(h string, size int64) (start, end int64, ok bool) {
	a, b, found := strings.Cut(strings.TrimPrefix(h, "bytes="), "-")
	if !found {
		return 0, 0, false
	}
	start, err := strconv.ParseInt(a, 10, 64)
	if err != nil || start >= size {
		return 0, 0, false
	}
	if b == "" {
		return start, size - 1, true
	}
	end, err = strconv.ParseInt(b, 10, 64)
	if err != nil || end < start {
		return 0, 0, false
	}
	return start, min(end, size-1), true
}
