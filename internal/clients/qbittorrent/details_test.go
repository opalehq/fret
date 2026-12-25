package qbittorrent

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/opalehq/fret/internal/clients"
)

func TestHoldUntilTheFilesAreKnown(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		it            clients.Item
		stopped, stop string
	}{
		{clients.Item{Link: magnet}, "false", "None"},
		{clients.Item{Link: magnet, Hold: true}, "false", "MetadataReceived"}, // stopped, it would never find them
	} {
		f := newFake(t, false)
		if _, err := f.open("admin", password).Add(ctx, tc.it); err != nil {
			t.Fatal(err)
		}
		if f.last["stopped"] != tc.stopped || f.last["stopCondition"] != tc.stop {
			t.Errorf("%+v: %v", tc.it, f.last)
		}
	}
}

func TestFiles(t *testing.T) {
	ctx := context.Background()
	both(t, func(t *testing.T, f *fake) {
		f.torrents[hash] = map[string]any{"infohash_v1": hash}
		for i, p := range []int{0, 1, 6, 7} {
			f.files = append(f.files, map[string]any{"name": strings.Repeat("a", i+1), "size": 5, "priority": p, "progress": 0.5})
		}
		c := f.open("admin", password).(*client)
		l, err := c.Files(ctx, hash)
		if err != nil || len(l) != 4 {
			t.Fatalf("%+v, %v", l, err)
		}
		for i, want := range []clients.FilePriority{clients.FileSkip, clients.FileNormal, clients.FileHigh, clients.FileMax} {
			if l[i].Priority != want || l[i].Index != i || l[i].Wanted != (i > 0) {
				t.Errorf("%+v, want %s", l[i], want)
			}
		}
		if err := c.SetFiles(ctx, hash, []int{0, 2}, clients.FileHigh); err != nil || f.form.Get("id") != "0|2" || f.form.Get("priority") != "6" || f.form.Get("hash") != hash {
			t.Fatalf("%v, %v", f.form, err)
		}
		if _, err := c.Files(ctx, v2hash[:40]); !errors.Is(err, clients.ErrNoDownload) {
			t.Fatalf("unknown torrent: %v", err)
		}
	})
}

func TestTrackers(t *testing.T) {
	ctx := context.Background()
	both(t, func(t *testing.T, f *fake) {
		f.torrents[hash] = map[string]any{"infohash_v1": hash}
		f.trackers = []map[string]any{
			{"url": "** [DHT] **", "tier": -1, "status": 2, "num_seeds": 3},
			{"url": "https://t.example/k", "tier": 0, "status": 4, "msg": "down", "num_seeds": -1},
			{"url": "udp://t.example:1", "tier": 1, "status": 6},
			{"url": "udp://t.example:2", "tier": 1, "status": 2, "updating": true},
		}
		c := f.open("admin", password).(*client)
		l, err := c.Trackers(ctx, hash)
		if err != nil || len(l) != 4 || l[0].URL != "DHT" || !l[0].BuiltIn || l[0].State != clients.TrackerWorking {
			t.Fatalf("%+v, %v", l, err)
		}
		if l[1].State != clients.TrackerFailing || l[1].Message != "down" || l[2].State != clients.TrackerFailing || l[3].State != clients.TrackerUpdating {
			t.Fatalf("%+v", l)
		}

		// 5.0 reads origUrl, later versions url.
		if err := c.EditTracker(ctx, hash, "udp://a:1", "udp://b:1"); err != nil || f.form.Get("origUrl") != "udp://a:1" || f.form.Get("url") != "udp://a:1" || f.form.Get("newUrl") != "udp://b:1" {
			t.Fatalf("%v, %v", f.form, err)
		}
		// 5.0.0 splits and compares, later versions decode each part: both must find the address.
		for _, address := range []string{"https://t.example/a%2Fb?k=1", "https://t.example/a|b"} {
			if err := c.RemoveTracker(ctx, hash, address); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, part := range strings.Split(f.form.Get("urls"), "|") {
				if d, err := url.PathUnescape(part); err == nil && d == address {
					found = true
				}
			}
			if !found {
				t.Errorf("%s is not in %s", address, f.form.Get("urls"))
			}
		}
		f.reject = true
		if err := c.EditTracker(ctx, hash, "udp://a:1", "udp://b:1"); !errors.Is(err, clients.ErrRejected) || !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("%v", err)
		}
	})
}

func TestPeers(t *testing.T) {
	ctx := context.Background()
	both(t, func(t *testing.T, f *fake) {
		f.torrents[hash] = map[string]any{"infohash_v1": hash}
		f.peers = map[string]any{
			"1.2.3.4:5":       map[string]any{"ip": "1.2.3.4", "port": 5, "client": "x", "up_speed": 1},
			"[2001:db8::1]:6": map[string]any{"ip": "2001:db8::1", "port": 6, "dl_speed": 9},
			"abc.i2p":         map[string]any{"i2p_dest": "abc.i2p"},
		}
		c := f.open("admin", password).(*client)
		l, err := c.Peers(ctx, hash)
		if err != nil || len(l) != 3 || l[0].Address != "[2001:db8::1]:6" || l[2].Address != "abc.i2p" || l[2].IP != "" {
			t.Fatalf("%+v, %v", l, err)
		}
		if n, err := c.AddPeers(ctx, hash, []string{"1.1.1.1:1", "2.2.2.2:2"}); err != nil || n != 1 || f.form.Get("peers") != "1.1.1.1:1|2.2.2.2:2" {
			t.Fatalf("%d, %v, %v", n, f.form, err)
		}
		if err := c.BanPeer(ctx, "2001:db8::1"); err != nil || f.form.Get("peers") != "[2001:db8::1]:1" {
			t.Fatalf("%v, %v", f.form, err)
		}
	})
}
