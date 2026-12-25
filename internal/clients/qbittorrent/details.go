package qbittorrent

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/opalehq/fret/internal/clients"
)

var (
	_ clients.FileChooser = (*client)(nil)
	_ clients.Swarm       = (*client)(nil)
	_ clients.PeerEditor  = (*client)(nil)
)

// priorities are those of qBittorrent.
var priorities = map[clients.FilePriority]int{
	clients.FileSkip: 0, clients.FileNormal: 1, clients.FileHigh: 6, clients.FileMax: 7,
}

func priority(n int) clients.FilePriority {
	for p, v := range priorities {
		if v == n {
			return p
		}
	}
	return clients.FileNormal
}

// byID finds a torrent from its id for Fret: most often its hash, so only this one is asked for first.
func (c *client) byID(ctx context.Context, id string) (string, *torrent, error) {
	same := func(h string, t *torrent) bool { return t.id(h) == id }
	hash, t, err := c.find(ctx, "?hashes="+url.QueryEscape(id), same)
	if err == nil && hash == "" {
		hash, t, err = c.find(ctx, "", same)
	}
	if err == nil && hash == "" {
		err = clients.ErrNoDownload
	}
	return hash, t, err
}

// read decodes what qBittorrent says of a torrent.
func (c *client) read(ctx context.Context, path string, out any) error {
	r, err := c.get(ctx, path)
	switch {
	case err != nil:
		return err
	case r.status == http.StatusNotFound:
		return clients.ErrNoDownload
	case r.status != http.StatusOK || json.Unmarshal(r.body, out) != nil:
		return fmt.Errorf("%w: unreadable answer", clients.ErrUnreachable)
	}
	return nil
}

// change posts a form about one torrent.
func (c *client) change(ctx context.Context, path, id string, form url.Values) (reply, error) {
	hash, _, err := c.byID(ctx, id)
	if err != nil {
		return reply{}, err
	}
	form.Set("hash", hash)
	form.Set("hashes", hash) // the name depends on the action
	r, err := c.post(ctx, path, form)
	if err == nil && r.status >= 400 {
		reason := "HTTP " + strconv.Itoa(r.status)
		if text := strings.TrimSpace(string(r.body)); text != "" && len(text) < 200 {
			reason = text
		}
		err = fmt.Errorf("%w: %s", clients.ErrRejected, reason)
	}
	return r, err
}

func (c *client) Files(ctx context.Context, id string) ([]clients.File, error) {
	hash, _, err := c.byID(ctx, id)
	if err != nil {
		return nil, err
	}
	return c.files(ctx, hash)
}

func (c *client) files(ctx context.Context, hash string) ([]clients.File, error) {
	var list []struct {
		Name     string  `json:"name"`
		Size     int64   `json:"size"`
		Progress float64 `json:"progress"`
		Priority int     `json:"priority"`
	}
	if err := c.read(ctx, "torrents/files?hash="+hash, &list); err != nil {
		return nil, err
	}
	out := make([]clients.File, 0, len(list))
	for i, f := range list { // listed in the order of their index
		out = append(out, clients.File{
			Index: i, Path: f.Name, Size: f.Size, Progress: f.Progress, Priority: priority(f.Priority), Wanted: f.Priority != 0,
		})
	}
	return out, nil
}

func (c *client) SetFiles(ctx context.Context, id string, files []int, p clients.FilePriority) error {
	ids := make([]string, 0, len(files))
	for _, i := range files {
		ids = append(ids, strconv.Itoa(i))
	}
	_, err := c.change(ctx, "torrents/filePrio", id, url.Values{
		"id": {strings.Join(ids, "|")}, "priority": {strconv.Itoa(priorities[p])},
	})
	return err
}

func (c *client) Trackers(ctx context.Context, id string) ([]clients.Tracker, error) {
	hash, _, err := c.byID(ctx, id)
	if err != nil {
		return nil, err
	}
	var list []struct {
		URL      string `json:"url"`
		Tier     int    `json:"tier"`
		Status   int    `json:"status"`
		Updating bool   `json:"updating"` // since Web API 2.13, a status before
		Message  string `json:"msg"`
		Seeds    int    `json:"num_seeds"`
		Leeches  int    `json:"num_leeches"`
	}
	if err := c.read(ctx, "torrents/trackers?hash="+hash, &list); err != nil {
		return nil, err
	}
	states := []clients.TrackerState{clients.TrackerOff, clients.TrackerWaiting, clients.TrackerWorking, clients.TrackerUpdating}
	out := make([]clients.Tracker, 0, len(list))
	for _, t := range list {
		one := clients.Tracker{
			URL: t.URL, Tier: t.Tier, State: clients.TrackerFailing, Message: t.Message, Seeds: t.Seeds, Peers: t.Leeches,
		}
		if t.Status >= 0 && t.Status < len(states) {
			one.State = states[t.Status]
		}
		if t.Updating {
			one.State = clients.TrackerUpdating
		}
		if name, ok := strings.CutPrefix(t.URL, "** ["); ok { // ** [DHT] **
			one.URL, one.BuiltIn, one.Tier = strings.TrimSuffix(name, "] **"), true, 0
		}
		out = append(out, one)
	}
	return out, nil
}

func (c *client) AddTrackers(ctx context.Context, id string, urls []string) error {
	_, err := c.change(ctx, "torrents/addTrackers", id, url.Values{"urls": {strings.Join(urls, "\n")}})
	return err
}

func (c *client) EditTracker(ctx context.Context, id, from, to string) error {
	// origUrl became url in Web API 2.13.
	_, err := c.change(ctx, "torrents/editTracker", id, url.Values{"origUrl": {from}, "url": {from}, "newUrl": {to}})
	return err
}

// RemoveTracker gives the address twice: qBittorrent 5.0.0 takes it as it is, later versions decode it
// first. The one that matches nothing is ignored.
func (c *client) RemoveTracker(ctx context.Context, id, address string) error {
	urls := url.PathEscape(address)
	if !strings.Contains(address, "|") { // the separator
		urls = address + "|" + urls
	}
	_, err := c.change(ctx, "torrents/removeTrackers", id, url.Values{"urls": {urls}})
	return err
}

func (c *client) Reannounce(ctx context.Context, id string) error {
	_, err := c.change(ctx, "torrents/reannounce", id, url.Values{})
	return err
}

func (c *client) Peers(ctx context.Context, id string) ([]clients.Peer, error) {
	hash, _, err := c.byID(ctx, id)
	if err != nil {
		return nil, err
	}
	var data struct {
		Peers map[string]struct {
			IP       string  `json:"ip"`
			Port     int     `json:"port"`
			Client   string  `json:"client"`
			Country  string  `json:"country_code"`
			Progress float64 `json:"progress"`
			Down     int64   `json:"dl_speed"`
			Up       int64   `json:"up_speed"`
			Received int64   `json:"downloaded"`
			Uploaded int64   `json:"uploaded"`
		} `json:"peers"`
	}
	if err := c.read(ctx, "sync/torrentPeers?rid=0&hash="+hash, &data); err != nil { // rid 0: everything
		return nil, err
	}
	out := make([]clients.Peer, 0, len(data.Peers))
	for address, p := range data.Peers {
		if p.IP != "" {
			address = net.JoinHostPort(p.IP, strconv.Itoa(p.Port))
		}
		out = append(out, clients.Peer{
			Address: address, IP: p.IP, Client: p.Client, Country: p.Country, Progress: p.Progress,
			Speed: p.Down, UpSpeed: p.Up, Received: p.Received, Uploaded: p.Uploaded,
		})
	}
	slices.SortFunc(out, func(a, b clients.Peer) int {
		return cmp.Or(cmp.Compare(b.Speed+b.UpSpeed, a.Speed+a.UpSpeed), strings.Compare(a.Address, b.Address))
	})
	return out, nil
}

func (c *client) AddPeers(ctx context.Context, id string, peers []string) (int, error) {
	r, err := c.change(ctx, "torrents/addPeers", id, url.Values{"peers": {strings.Join(peers, "|")}})
	if err != nil {
		return 0, err
	}
	var data map[string]struct {
		Added int `json:"added"`
	}
	if json.Unmarshal(r.body, &data) != nil {
		return 0, fmt.Errorf("%w: unreadable answer", clients.ErrUnreachable)
	}
	n := 0
	for _, one := range data {
		n += one.Added
	}
	return n, nil
}

// BanPeer writes an address with a port, which qBittorrent asks for and ignores.
func (c *client) BanPeer(ctx context.Context, ip string) error {
	r, err := c.post(ctx, "transfer/banPeers", url.Values{"peers": {net.JoinHostPort(ip, "1")}})
	if err == nil && r.status >= 400 {
		err = fmt.Errorf("%w: HTTP %d", clients.ErrRejected, r.status)
	}
	return err
}
