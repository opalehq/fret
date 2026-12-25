package clients

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// What some clients let be read and changed inside a download. A client that can do it implements the
// interfaces below on top of Client.

// FilePriority is the turn of a file in its download.
type FilePriority string

const (
	FileSkip   FilePriority = "skip" // not downloaded
	FileNormal FilePriority = "normal"
	FileHigh   FilePriority = "high"
	FileMax    FilePriority = "max"
)

// filePriorities lists the priorities in the order they are sent: the files to leave out come last, so
// that a download never finds itself without any file on the way.
var filePriorities = []FilePriority{FileMax, FileHigh, FileNormal, FileSkip}

// FileChooser is a client whose downloads can be taken in part.
type FileChooser interface {
	// Files lists the files of a download, none while the client does not know them.
	Files(ctx context.Context, id string) ([]File, error)
	SetFiles(ctx context.Context, id string, files []int, p FilePriority) error
}

// prioritizer is a FileChooser that does not know every priority: it returns those a wanted file can have.
type prioritizer interface{ Priorities() []FilePriority }

// Swarm is a torrent client that shows who it shares with.
type Swarm interface {
	Trackers(ctx context.Context, id string) ([]Tracker, error)
	AddTrackers(ctx context.Context, id string, urls []string) error
	EditTracker(ctx context.Context, id, from, to string) error
	RemoveTracker(ctx context.Context, id, url string) error
	Reannounce(ctx context.Context, id string) error
	Peers(ctx context.Context, id string) ([]Peer, error)
}

// PeerEditor is a torrent client that also lets the peers be chosen.
type PeerEditor interface {
	// AddPeers returns how many of the peers the client accepted to try.
	AddPeers(ctx context.Context, id string, peers []string) (int, error)
	// BanPeer bans an IP address from every torrent of the client.
	BanPeer(ctx context.Context, ip string) error
}

// TrackerState is how a tracker answers.
type TrackerState string

const (
	TrackerOff      TrackerState = "off"
	TrackerWaiting  TrackerState = "waiting" // not contacted yet
	TrackerWorking  TrackerState = "working"
	TrackerUpdating TrackerState = "updating"
	TrackerFailing  TrackerState = "failing"
)

// Tracker is a tracker of a torrent, or one of the ways to find peers without any.
type Tracker struct {
	URL     string       `json:"url"`     // the name of the way (DHT, PeX, LSD) when BuiltIn
	BuiltIn bool         `json:"builtIn"` // cannot be edited nor removed
	Tier    int          `json:"tier"`
	State   TrackerState `json:"state"`
	Message string       `json:"message"`
	Seeds   int          `json:"seeds"` // -1 when the tracker does not say
	Peers   int          `json:"peers"` // same
}

// Peer is someone a torrent is shared with.
type Peer struct {
	Address  string  `json:"address"` // with its port
	IP       string  `json:"ip"`      // "" for one that has none (I2P) and cannot be banned
	Client   string  `json:"client"`
	Country  string  `json:"country"`  // two letters, "" when the client does not look it up
	Progress float64 `json:"progress"` // from 0 to 1
	Speed    int64   `json:"speed"`    // bytes/s, incoming
	UpSpeed  int64   `json:"upSpeed"`  // bytes/s, outgoing
	Received int64   `json:"received"`
	Uploaded int64   `json:"uploaded"`
}

// FileChoice gives a priority to a file.
type FileChoice struct {
	Index    int          `json:"index"`
	Priority FilePriority `json:"priority"`
}

// able returns the client if it can do T.
func able[T any](s *Service, id int64) (T, error) {
	var none T
	s.mu.Lock()
	l, ok := s.links[id]
	s.mu.Unlock()
	if !ok {
		return none, ErrNotFound
	}
	c, ok := l.client.(T)
	if !ok {
		return none, fmt.Errorf("%w: it does not offer this", ErrUnsupported)
	}
	return c, nil
}

// ask reads something inside a download. A failure says nothing of the client: its regular reading does.
func ask[T, R any](ctx context.Context, s *Service, id int64, fn func(context.Context, T) (R, error)) (R, error) {
	var none R
	c, err := able[T](s, id)
	if err != nil {
		return none, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.o.Timeout)
	defer cancel()
	return fn(ctx, c)
}

// Files lists the files of a download, none while its client does not know them.
func (s *Service) Files(ctx context.Context, id int64, remoteID string) ([]File, error) {
	return ask(ctx, s, id, func(ctx context.Context, c FileChooser) ([]File, error) { return c.Files(ctx, remoteID) })
}

// ChooseFiles gives their priority to some files of a download. One file at least stays wanted: a client
// calls a download without any complete.
func (s *Service) ChooseFiles(ctx context.Context, id int64, remoteID string, choices []FileChoice) error {
	files, err := s.Files(ctx, id, remoteID)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return badInput("the client does not know the files of this download yet")
	}
	now := map[int]FilePriority{}
	for _, f := range files {
		now[f.Index] = f.Priority
	}
	groups := map[FilePriority][]int{}
	for _, c := range choices {
		if !slices.Contains(filePriorities, c.Priority) {
			return badInput("a file priority is skip, normal, high or max")
		}
		was, ok := now[c.Index]
		if !ok {
			return badInput("this download has no such file")
		}
		if was != c.Priority {
			now[c.Index] = c.Priority
		}
	}
	wanted := false
	for _, f := range files {
		p := now[f.Index]
		wanted = wanted || p != FileSkip
		if p != f.Priority {
			groups[p] = append(groups[p], f.Index)
		}
	}
	if !wanted {
		return badInput("keep at least one file")
	}
	if len(groups) == 0 {
		return nil
	}
	return s.act(ctx, id, func(ctx context.Context, c Client) (string, error) {
		for _, p := range filePriorities {
			if len(groups[p]) == 0 {
				continue
			}
			if err := c.(FileChooser).SetFiles(ctx, remoteID, groups[p], p); err != nil {
				return remoteID, err
			}
		}
		return remoteID, nil
	})
}

// Trackers lists the trackers of a torrent.
func (s *Service) Trackers(ctx context.Context, id int64, remoteID string) ([]Tracker, error) {
	return ask(ctx, s, id, func(ctx context.Context, c Swarm) ([]Tracker, error) { return c.Trackers(ctx, remoteID) })
}

func (s *Service) swarm(ctx context.Context, id int64, fn func(context.Context, Swarm) error) error {
	_, err := ask(ctx, s, id, func(ctx context.Context, c Swarm) (struct{}, error) { return struct{}{}, fn(ctx, c) })
	return err
}

// AddTrackers gives more trackers to a torrent.
func (s *Service) AddTrackers(ctx context.Context, id int64, remoteID string, urls []string) error {
	var clean []string
	for _, u := range urls {
		if u = strings.TrimSpace(u); u == "" {
			continue
		}
		if err := checkTracker(u); err != nil {
			return err
		}
		clean = append(clean, u)
	}
	if len(clean) == 0 {
		return badInput("no tracker to add")
	}
	return s.swarm(ctx, id, func(ctx context.Context, c Swarm) error { return c.AddTrackers(ctx, remoteID, clean) })
}

// EditTracker replaces the address of a tracker.
func (s *Service) EditTracker(ctx context.Context, id int64, remoteID, from, to string) error {
	to = strings.TrimSpace(to)
	if err := checkTracker(to); err != nil {
		return err
	}
	return s.swarm(ctx, id, func(ctx context.Context, c Swarm) error { return c.EditTracker(ctx, remoteID, from, to) })
}

// RemoveTracker takes a tracker out of a torrent.
func (s *Service) RemoveTracker(ctx context.Context, id int64, remoteID, address string) error {
	if err := checkTracker(address); err != nil {
		return err
	}
	return s.swarm(ctx, id, func(ctx context.Context, c Swarm) error { return c.RemoveTracker(ctx, remoteID, address) })
}

// checkTracker does not repeat the address in its error: it often holds the key of the user.
func checkTracker(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || strings.ContainsAny(address, " \t\r\n") ||
		!slices.Contains([]string{"http", "https", "udp", "ws", "wss"}, u.Scheme) {
		return badInput("the address of a tracker starts with http, https, udp, ws or wss")
	}
	return nil
}

// Reannounce asks the trackers of a torrent for peers now.
func (s *Service) Reannounce(ctx context.Context, id int64, remoteID string) error {
	return s.swarm(ctx, id, func(ctx context.Context, c Swarm) error { return c.Reannounce(ctx, remoteID) })
}

// Peers lists who a torrent is shared with now.
func (s *Service) Peers(ctx context.Context, id int64, remoteID string) ([]Peer, error) {
	return ask(ctx, s, id, func(ctx context.Context, c Swarm) ([]Peer, error) { return c.Peers(ctx, remoteID) })
}

// AddPeers has a torrent try these addresses, and returns how many the client accepted.
func (s *Service) AddPeers(ctx context.Context, id int64, remoteID string, peers []string) (int, error) {
	var clean []string
	for _, p := range peers {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		a, err := netip.ParseAddrPort(p)
		if err != nil || a.Port() == 0 || a.Addr().Zone() != "" {
			return 0, badInput("a peer looks like 203.0.113.5:51413 or [2001:db8::5]:51413")
		}
		clean = append(clean, a.String())
	}
	if len(clean) == 0 {
		return 0, badInput("no peer to add")
	}
	return ask(ctx, s, id, func(ctx context.Context, c PeerEditor) (int, error) { return c.AddPeers(ctx, remoteID, clean) })
}

// BanPeer bans an IP address from every torrent of a client.
func (s *Service) BanPeer(ctx context.Context, id int64, ip string) error {
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Zone() != "" {
		return badInput("this is not an IP address")
	}
	_, err = ask(ctx, s, id, func(ctx context.Context, c PeerEditor) (struct{}, error) {
		return struct{}{}, c.BanPeer(ctx, a.String())
	})
	return err
}
