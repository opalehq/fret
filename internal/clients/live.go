package clients

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// refusedRetry is the delay before trying refused credentials again; editing or checking the client does it
// at once.
const refusedRetry = time.Hour

// Run reads the clients until ctx is cancelled.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(s.o.Tick)
	defer t.Stop()
	defer s.wg.Wait()
	for {
		now := time.Now()
		s.mu.Lock()
		for _, l := range s.links {
			if l.client != nil && l.row.Enabled == 1 && !l.reading && !now.Before(l.due(s.o)) {
				l.reading = true
				s.wg.Go(func() { s.read(ctx, l) })
			}
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.poke:
		}
	}
}

// due returns the time of the next reading, brought forward when someone needs the downloads.
func (l *link) due(o Options) time.Time {
	if l.status == StatusOK && time.Since(l.wanted) < needed {
		if soon := l.readAt.Add(o.Busy); soon.Before(l.next) {
			return soon
		}
	}
	return l.next
}

// read asks a client for its downloads and keeps the answer.
func (s *Service) read(ctx context.Context, l *link) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, s.o.Timeout)
	defer cancel()

	s.mu.Lock()
	version, known := l.version, l.status == StatusOK
	s.mu.Unlock()
	var (
		list []Download
		err  error
	)
	if !known { // first contact, or back after a failure: it may have been updated meanwhile
		version, err = l.client.Version(ctx)
	}
	if err == nil {
		list, err = l.client.List(ctx)
	}

	s.mu.Lock()
	l.reading = false
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			s.mu.Unlock()
			return // Fret is stopping, or the request was dropped: says nothing about the client
		}
		changed := s.failed(l, err)
		s.publish(l, changed)
		return
	}
	l.downloads = make(map[string]Download, len(list))
	for _, d := range list {
		l.downloads[d.ID] = d
		delete(l.missing, d.ID)
	}
	l.readAt, l.checked = start, time.Now()
	l.next = start.Add(s.o.Idle)
	for id := range l.touched {
		if t := l.touched[id]; t.After(start) {
			if t.Before(l.next) {
				l.next = t // read again as soon as the change shows
			}
		} else {
			delete(l.touched, id)
		}
	}
	changed := l.status != StatusOK || l.version != version
	l.status, l.version, l.err = StatusOK, version, ""
	s.publish(l, changed)
}

// failed records why a client gave no answer, and returns whether its status changed. A client that
// was away starts afresh: it may be loading its downloads again. Called with s.mu held.
func (s *Service) failed(l *link, err error) bool {
	st := StatusUnreachable
	switch {
	case errors.Is(err, ErrAuth):
		st = StatusRefused
	case errors.Is(err, ErrUnsupported):
		st = StatusUnsupported
	}
	changed := l.status != st || l.err != err.Error()
	if l.status != st {
		s.o.Log.Warn("client not usable", "client", l.row.ID, "driver", l.row.Driver, "status", st, "err", err)
	}
	l.status, l.err = st, err.Error()
	l.checked = time.Now()
	l.next = l.checked.Add(s.o.Retry)
	if st == StatusRefused {
		// The same credentials would be refused again, and a client blocks who insists.
		l.next = l.checked.Add(refusedRetry)
	}
	clear(l.missing)
	return changed
}

// publish releases s.mu and announces a client that changed, unless it was edited or deleted since.
func (s *Service) publish(l *link, changed bool) {
	current := s.links[l.row.ID] == l
	v := l.view()
	s.mu.Unlock()
	if changed && current {
		s.o.Bus.Publish(EventUpdated, v)
	}
}

// Check tries a client now and returns its view. A client that does not answer is not an error.
func (s *Service) Check(ctx context.Context, id int64) (View, error) {
	s.mu.Lock()
	l, ok := s.links[id]
	if !ok {
		s.mu.Unlock()
		return View{}, ErrNotFound
	}
	if l.client != nil {
		l.status = StatusUnknown // asks for the version again
		s.mu.Unlock()
		s.read(ctx, l)
	} else {
		s.mu.Unlock()
	}
	return s.Get(id)
}

// Downloads returns what a client holds, the most recent first, and the time of that reading: zero
// when the client was never read. The list stays when the client goes away; the view says so.
func (s *Service) Downloads(id int64) (View, []Download, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.links[id]
	if !ok {
		return View{}, nil, time.Time{}, ErrNotFound
	}
	s.want(l)
	out := make([]Download, 0, len(l.downloads))
	for _, d := range l.downloads {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Download) int {
		return cmp.Or(b.AddedAt.Compare(a.AddedAt), strings.Compare(a.ID, b.ID))
	})
	return l.view(), out, l.readAt, nil
}

// want keeps a client read often for a while. Called with s.mu held.
func (s *Service) want(l *link) {
	first := time.Since(l.wanted) >= needed
	l.wanted = time.Now()
	if first {
		s.hurry()
	}
}

func (s *Service) hurry() {
	select {
	case s.poke <- struct{}{}:
	default:
	}
}

// Presence says whether a client still holds a download.
type Presence int

const (
	Unknown Presence = iota // the client is away, or its last reading is too old to tell
	Present
	Gone
)

// Lookup returns a download from the last reading of its client. A download is Gone only once a client
// that answers has been without it for a while: at startup, a client loads its list little by little.
func (s *Service) Lookup(id int64, remoteID string) (Download, Presence) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.links[id]
	if !ok || l.row.Enabled != 1 {
		return Download{}, Unknown
	}
	s.want(l)
	if l.status != StatusOK || l.readAt.IsZero() {
		return Download{}, Unknown
	}
	if t, ok := l.touched[remoteID]; ok && !l.readAt.After(t) {
		return Download{}, Unknown
	}
	if d, ok := l.downloads[remoteID]; ok {
		return d, Present
	}
	since, ok := l.missing[remoteID]
	if !ok {
		l.missing[remoteID] = l.readAt
		return Download{}, Unknown
	}
	if l.readAt.Sub(since) < s.o.GoneAfter {
		return Download{}, Unknown
	}
	return Download{}, Gone
}

// Default returns the client given the downloads of a kind when none is chosen: the oldest enabled one,
// 0 if there is none.
func (s *Service) Default(kind Kind) int64 {
	for _, v := range s.List() {
		if v.Enabled && v.Kind == kind {
			return v.ID
		}
	}
	return 0
}

// KindOf returns what a client downloads, "" when there is no such client.
func (s *Service) KindOf(id int64) Kind {
	v, err := s.Get(id)
	if err != nil {
		return ""
	}
	return v.Kind
}

// Ready reports whether a client can be given downloads now.
func (s *Service) Ready(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.links[id]
	return ok && l.row.Enabled == 1 && l.status == StatusOK
}

// Exists reports whether Fret still knows a client.
func (s *Service) Exists(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.links[id]
	return ok
}

// Content lists the files of a download; its folder is translated into the one Fret sees.
func (s *Service) Content(ctx context.Context, id int64, remoteID string) (Content, error) {
	s.mu.Lock()
	l, ok := s.links[id]
	s.mu.Unlock()
	if !ok {
		return Content{}, ErrNotFound
	}
	if l.client == nil {
		return Content{}, ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, s.o.Timeout)
	defer cancel()
	c, err := l.client.Content(ctx, remoteID)
	if err != nil {
		return Content{}, err
	}
	c.Dir, err = localPath(l.maps, c.Dir)
	return c, err
}

// Add hands a download over and returns its id in the client.
func (s *Service) Add(ctx context.Context, id int64, it Item) (string, error) {
	var remote string
	err := s.act(ctx, id, func(ctx context.Context, c Client) (string, error) {
		var err error
		remote, err = c.Add(ctx, it)
		return remote, err
	})
	return remote, err
}

// Pause pauses a download in its client.
func (s *Service) Pause(ctx context.Context, id int64, remoteID string) error {
	return s.act(ctx, id, func(ctx context.Context, c Client) (string, error) {
		return remoteID, c.Pause(ctx, remoteID)
	})
}

// Resume resumes a download in its client, and returns its id there: a failed one may get another.
func (s *Service) Resume(ctx context.Context, id int64, remoteID string) (string, error) {
	now := remoteID
	err := s.act(ctx, id, func(ctx context.Context, c Client) (string, error) {
		var err error
		now, err = c.Resume(ctx, remoteID)
		return now, err
	})
	return now, err
}

// Remove takes a download out of its client. One the client no longer has is removed already. The files a
// client is done with are deleted here: it does not do it itself.
func (s *Service) Remove(ctx context.Context, id int64, remoteID string, deleteFiles bool) error {
	if deleteFiles && s.KindOf(id) == KindUsenet {
		switch c, err := s.Content(ctx, id, remoteID); {
		case errors.Is(err, ErrNoDownload), errors.Is(err, ErrRejected): // not finished: the client deletes its own
		case err != nil:
			return err
		case c.Whole:
			if err := c.discard(); err != nil {
				return err
			}
		}
	}
	err := s.act(ctx, id, func(ctx context.Context, c Client) (string, error) {
		return remoteID, c.Remove(ctx, remoteID, deleteFiles)
	})
	if errors.Is(err, ErrNoDownload) {
		return nil
	}
	return err
}

// act runs a request that changes a download, then has the client read again. fn returns the id of the
// download it changed.
func (s *Service) act(ctx context.Context, id int64, fn func(context.Context, Client) (string, error)) error {
	s.mu.Lock()
	l, ok := s.links[id]
	s.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	if l.client == nil {
		return ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, s.o.Timeout)
	defer cancel()
	remote, err := fn(ctx, l.client)

	s.mu.Lock()
	if remote != "" {
		// A client publishes its state with a delay: read too early, a pause would look undone.
		l.touched[remote] = time.Now().Add(s.o.Settle)
		delete(l.missing, remote)
	}
	if t := time.Now().Add(s.o.Settle); t.Before(l.next) {
		l.next = t
	}
	changed := false
	if err != nil && !errors.Is(ctx.Err(), context.Canceled) &&
		(errors.Is(err, ErrUnreachable) || errors.Is(err, ErrAuth)) {
		changed = s.failed(l, err)
	}
	s.publish(l, changed)
	return err
}
