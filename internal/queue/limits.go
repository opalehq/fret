package queue

import (
	"sync"
	"time"
)

// limitFor is how long a learned limit is trusted: the service may have changed since.
const limitFor = 24 * time.Hour

// hostLimits remembers how many connections each carrier or forwarder accepts for one parcel, once it
// has refused more. It is only kept in memory: after a restart, the first refusal teaches it again.
type hostLimits struct {
	mu sync.Mutex
	by map[string]hostLimit
}

type hostLimit struct {
	conns int
	until time.Time
}

func (l *hostLimits) learn(service string, conns int, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.by == nil {
		l.by = map[string]hostLimit{}
	}
	l.by[service] = hostLimit{conns, now.Add(limitFor)}
}

// get returns the limit of a service, 0 if none is known.
func (l *hostLimits) get(service string, now time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	h, ok := l.by[service]
	if !ok || !now.Before(h.until) {
		delete(l.by, service)
		return 0
	}
	return h.conns
}
