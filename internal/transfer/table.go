package transfer

import (
	"slices"
	"sync"
	"time"
)

// Segment is a byte range [Start, End] (End inclusive) of which Received bytes are already written.
// End is -1 for a stream of unknown size, downloaded in one piece.
type Segment struct {
	Start, End, Received int64
	Active               bool // a connection is fetching it now
}

// NewSegment creates a segment with its initial progress.
func NewSegment(start, end, received int64) Segment {
	return Segment{Start: start, End: end, Received: received}
}

// Len returns the segment size, or -1 if it is unknown.
func (s Segment) Len() int64 {
	if s.End < 0 {
		return -1
	}
	return s.End - s.Start + 1
}

// Left returns the number of bytes still to fetch, or -1 if it is unknown.
func (s Segment) Left() int64 {
	if s.End < 0 {
		return -1
	}
	return max(s.Len()-s.Received, 0)
}

// Done reports whether the segment is complete.
func (s Segment) Done() bool { return s.Left() == 0 }

// Connections returns how many connections a file deserves: one per minSegment bytes, at most
// maxConns, and a single one without range support or without a size.
func Connections(size int64, acceptRanges bool, maxConns int, minSegment int64) int {
	if size <= 0 || !acceptRanges || maxConns <= 1 || minSegment <= 0 {
		return 1
	}
	return int(max(min(int64(maxConns), size/minSegment), 1))
}

// Plan splits a file into one segment per connection (see Connections). The segments are split
// again during the download, when a connection has nothing left to do.
func Plan(size int64, acceptRanges bool, maxConns int, minSegment int64) []Segment {
	if size <= 0 {
		return []Segment{NewSegment(0, -1, 0)}
	}
	n := int64(Connections(size, acceptRanges, maxConns, minSegment))
	segs := make([]Segment, 0, n)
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

// splitAlign is the boundary a split falls on.
const splitAlign = 64 << 10

// table is the list of segments of a running download. It always covers the whole file, without
// a hole or an overlap: a split shortens a segment and adds the rest of it in the same step.
type table struct {
	mu   sync.Mutex
	segs []Segment
	next []retry // same indexes as segs
	peak int     // most connections receiving at the same time
	flow int     // connections receiving now
}

// retry says when a segment that failed may be tried again.
type retry struct {
	fails int
	at    time.Time
}

func newTable(segs []Segment) *table {
	t := &table{segs: slices.Clone(segs), next: make([]retry, len(segs))}
	for i := range t.segs {
		t.segs[i].Active = false
	}
	return t
}

func (t *table) snapshot() []Segment {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.segs)
}

// claim gives a connection something to fetch: a segment nobody fetches, otherwise the second half
// of the largest remaining range, as long as both halves keep at least minSplit bytes.
func (t *table) claim(now time.Time, minSplit int64) (int, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	largest := -1
	for i, s := range t.segs {
		switch {
		case s.Done():
		case !s.Active:
			if !now.Before(t.next[i].at) {
				t.segs[i].Active = true
				return i, true
			}
		case s.End >= 0 && (largest < 0 || s.Left() > t.segs[largest].Left()):
			largest = i
		}
	}
	if largest < 0 || minSplit <= 0 || t.segs[largest].Left() < 2*minSplit {
		return 0, false
	}
	s := &t.segs[largest]
	from := s.Start + s.Received
	mid := from + s.Left()/2
	if aligned := mid - mid%splitAlign; aligned-from >= minSplit {
		mid = aligned
	}
	t.segs = append(t.segs, Segment{Start: mid, End: s.End, Active: true})
	t.next = append(t.next, retry{})
	t.segs[largest].End = mid - 1
	return len(t.segs) - 1, true
}

func (t *table) get(i int) Segment {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.segs[i]
}

// add counts n more bytes written for a segment. The segment may have been split since they were
// read: the bytes beyond its new end belong to another one, which fetches them itself.
func (t *table) add(i int, n int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := &t.segs[i]
	if s.End >= 0 {
		n = min(n, s.Left())
	}
	s.Received += n
}

// receiving counts the connections that receive something.
func (t *table) receiving(delta int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.flow += delta
	t.peak = max(t.peak, t.flow)
}

func (t *table) mostReceiving() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.peak
}

// release frees a segment its connection has left.
func (t *table) release(i int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.segs[i].Active = false
}

// postpone frees a segment that failed. It waits base before the next try, doubled each time
// nothing came through.
func (t *table) postpone(i int, now time.Time, base time.Duration, progressed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.segs[i].Active = false
	if progressed {
		t.next[i].fails = 0
	}
	t.next[i].at = now.Add(min(base<<min(t.next[i].fails, 10), retryMax))
	t.next[i].fails++
}

// reset starts a stream without ranges over.
func (t *table) reset(i int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.segs[i].Received = 0
}

// wait returns the delay before the first postponed segment can be tried again.
func (t *table) wait(now time.Time) (time.Duration, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var first time.Time
	for i, s := range t.segs {
		if at := t.next[i].at; !s.Done() && !s.Active && (first.IsZero() || at.Before(first)) {
			first = at
		}
	}
	return max(first.Sub(now), 0), !first.IsZero()
}

func (t *table) done() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !slices.ContainsFunc(t.segs, func(s Segment) bool { return !s.Done() })
}
