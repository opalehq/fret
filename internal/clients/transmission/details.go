package transmission

import (
	"cmp"
	"context"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/opalehq/fret/internal/clients"
)

var (
	_ clients.FileChooser = (*client)(nil)
	_ clients.Swarm       = (*client)(nil)
)

type content struct {
	Dir   string `json:"downloadDir"`
	Files []struct {
		Name string `json:"name"`
		Size int64  `json:"length"`
		Done int64  `json:"bytesCompleted"`
	} `json:"files"`
	Stats []struct {
		Wanted   bool `json:"wanted"`
		Priority int  `json:"priority"`
	} `json:"fileStats"`
}

func (t content) list() []clients.File {
	out := make([]clients.File, 0, len(t.Files))
	for i, f := range t.Files {
		one := clients.File{Index: i, Path: f.Name, Size: f.Size, Progress: 1, Priority: clients.FileNormal, Wanted: true}
		if f.Size > 0 {
			one.Progress = float64(f.Done) / float64(f.Size)
		}
		if i < len(t.Stats) {
			one.Wanted = t.Stats[i].Wanted
			if t.Stats[i].Priority > 0 {
				one.Priority = clients.FileHigh
			}
		}
		if !one.Wanted {
			one.Priority = clients.FileSkip
		}
		out = append(out, one)
	}
	return out
}

// Files lists none while a magnet looks for them.
func (c *client) Files(ctx context.Context, id string) ([]clients.File, error) {
	t, err := one[content](ctx, c, id, "files", "fileStats")
	return t.list(), err
}

// Priorities are those Transmission knows, its low one aside.
func (*client) Priorities() []clients.FilePriority {
	return []clients.FilePriority{clients.FileNormal, clients.FileHigh}
}

func (c *client) SetFiles(ctx context.Context, id string, files []int, p clients.FilePriority) error {
	if len(files) == 0 {
		return nil // for Transmission, an empty list is every file
	}
	args := map[string]any{"files-wanted": files}
	switch p {
	case clients.FileSkip:
		args = map[string]any{"files-unwanted": files}
	case clients.FileNormal:
		args["priority-normal"] = files
	default:
		args["priority-high"] = files
	}
	return c.act(ctx, "torrent-set", id, args)
}

// How far a tracker is from its next announce.
const (
	announceOff     = 0 // none planned
	announceRunning = 3
)

func (c *client) Trackers(ctx context.Context, id string) ([]clients.Tracker, error) {
	t, err := one[struct {
		Trackers []struct {
			URL      string `json:"announce"`
			Tier     int    `json:"tier"`
			State    int    `json:"announceState"`
			Backup   bool   `json:"isBackup"`
			Asked    bool   `json:"hasAnnounced"`
			OK       bool   `json:"lastAnnounceSucceeded"`
			Result   string `json:"lastAnnounceResult"`
			Seeds    int    `json:"seederCount"`
			Leechers int    `json:"leecherCount"`
		} `json:"trackerStats"`
	}](ctx, c, id, "trackerStats")
	if err != nil {
		return nil, err
	}
	out := make([]clients.Tracker, 0, len(t.Trackers))
	for _, tr := range t.Trackers {
		one := clients.Tracker{URL: tr.URL, Tier: tr.Tier, State: clients.TrackerWorking, Seeds: tr.Seeds, Peers: tr.Leechers}
		switch {
		case tr.State == announceRunning:
			one.State = clients.TrackerUpdating
		case tr.Backup: // another one of its tier answers
			one.State = clients.TrackerWaiting
		case tr.State == announceOff:
			one.State = clients.TrackerOff
		case !tr.Asked:
			one.State = clients.TrackerWaiting
		case !tr.OK:
			one.State, one.Message = clients.TrackerFailing, tr.Result
		}
		out = append(out, one)
	}
	return out, nil
}

// editTrackers rewrites the list of trackers: one address per line, a blank line between the tiers.
func (c *client) editTrackers(ctx context.Context, id string, edit func(lines []string) []string) error {
	t, err := one[struct {
		List string `json:"trackerList"`
	}](ctx, c, id, "trackerList")
	if err != nil {
		return err
	}
	lines := edit(strings.Split(strings.TrimSpace(t.List), "\n"))
	return c.act(ctx, "torrent-set", id, map[string]any{"trackerList": strings.TrimSpace(strings.Join(lines, "\n"))})
}

func (c *client) AddTrackers(ctx context.Context, id string, urls []string) error {
	return c.editTrackers(ctx, id, func(lines []string) []string {
		for _, u := range urls {
			if !slices.Contains(lines, u) {
				lines = append(lines, "", u)
			}
		}
		return lines
	})
}

func (c *client) EditTracker(ctx context.Context, id, from, to string) error {
	return c.editTrackers(ctx, id, func(lines []string) []string {
		for i := range lines {
			if lines[i] == from {
				lines[i] = to
			}
		}
		return lines
	})
}

func (c *client) RemoveTracker(ctx context.Context, id, address string) error {
	return c.editTrackers(ctx, id, func(lines []string) []string {
		return slices.DeleteFunc(lines, func(l string) bool { return l == address })
	})
}

func (c *client) Reannounce(ctx context.Context, id string) error {
	return c.act(ctx, "torrent-reannounce", id, nil)
}

func (c *client) Peers(ctx context.Context, id string) ([]clients.Peer, error) {
	t, err := one[struct {
		Peers []struct {
			IP       string  `json:"address"`
			Port     int     `json:"port"`
			Client   string  `json:"clientName"`
			Progress float64 `json:"progress"`
			Down     int64   `json:"rateToClient"`
			Up       int64   `json:"rateToPeer"`
			Received int64   `json:"bytes_to_client"` // since 4.1, with this name in both dialects
			Uploaded int64   `json:"bytes_to_peer"`
		} `json:"peers"`
	}](ctx, c, id, "peers")
	if err != nil {
		return nil, err
	}
	out := make([]clients.Peer, 0, len(t.Peers))
	for _, p := range t.Peers {
		out = append(out, clients.Peer{
			Address: net.JoinHostPort(p.IP, strconv.Itoa(p.Port)), IP: p.IP, Client: p.Client, Progress: p.Progress,
			Speed: p.Down, UpSpeed: p.Up, Received: p.Received, Uploaded: p.Uploaded,
		})
	}
	slices.SortFunc(out, func(a, b clients.Peer) int {
		return cmp.Or(cmp.Compare(b.Speed+b.UpSpeed, a.Speed+a.UpSpeed), strings.Compare(a.Address, b.Address))
	})
	return out, nil
}
