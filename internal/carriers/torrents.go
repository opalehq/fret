package carriers

import (
	"context"

	"github.com/opalehq/fret/internal/accounts"
	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/queue"
)

// Torrents gives torrents to the forwarders that download them. It implements queue.Forwarders.
type Torrents struct{ r *Resolver }

// Torrents returns the forwarders as the dock needs them for torrents.
func (r *Resolver) Torrents() Torrents { return Torrents{r} }

var _ queue.Forwarders = Torrents{}

// Default returns the account given the torrents when none is chosen, 0 if there is none.
func (t Torrents) Default(ctx context.Context) int64 {
	for _, u := range t.r.acc.Debrids(ctx) {
		if _, ok := u.Debrid.(plugin.Torrents); ok {
			return u.ID
		}
	}
	return 0
}

// Forwarder returns the service of an account, "" when it is gone, turned off or unable to take torrents.
func (t Torrents) Forwarder(ctx context.Context, id int64) (name, title string) {
	u, d := t.open(ctx, id)
	if u == nil {
		return "", ""
	}
	return d.Name(), d.Title()
}

func (t Torrents) open(ctx context.Context, id int64) (*accounts.Usable, plugin.Torrents) {
	u := t.r.acc.DebridAccount(ctx, id)
	if u == nil {
		return nil, nil
	}
	d, ok := u.Debrid.(plugin.Torrents)
	if !ok {
		return nil, nil
	}
	return u, d
}

func (t Torrents) with(ctx context.Context, id int64, fn func(plugin.Torrents, plugin.Account) error) error {
	u, d := t.open(ctx, id)
	if u == nil {
		return plugin.Errorf(plugin.ErrPermanent, "the account of this torrent was removed or turned off")
	}
	err := fn(d, u.Account)
	if err != nil && plugin.KindOf(err) == plugin.ErrAuth {
		t.r.acc.Report(ctx, id, err)
	}
	return err
}

// Add hands a torrent over and returns its id.
func (t Torrents) Add(ctx context.Context, id int64, src plugin.TorrentSource) (remote string, err error) {
	err = t.with(ctx, id, func(d plugin.Torrents, acc plugin.Account) error {
		remote, err = d.AddTorrent(ctx, src, acc)
		return err
	})
	return remote, err
}

// Torrent reads a torrent.
func (t Torrents) Torrent(ctx context.Context, id int64, remote string) (out plugin.Torrent, err error) {
	err = t.with(ctx, id, func(d plugin.Torrents, acc plugin.Account) error {
		out, err = d.Torrent(ctx, remote, acc)
		return err
	})
	return out, err
}

// Select starts a torrent with these files, all of them when refs is empty.
func (t Torrents) Select(ctx context.Context, id int64, remote string, refs []string) error {
	return t.with(ctx, id, func(d plugin.Torrents, acc plugin.Account) error { return d.SelectFiles(ctx, remote, refs, acc) })
}

// Remove deletes a torrent.
func (t Torrents) Remove(ctx context.Context, id int64, remote string) error {
	return t.with(ctx, id, func(d plugin.Torrents, acc plugin.Account) error { return d.RemoveTorrent(ctx, remote, acc) })
}

// ownerOf returns the forwarder whose torrents have their links on this host, nil if there is none.
func (r *Resolver) ownerOf(host string) plugin.Torrents {
	for _, d := range r.reg.Debrids() {
		if t, ok := d.(plugin.Torrents); ok && plugin.MatchDomain(host, t.Domain()) {
			return t
		}
	}
	return nil
}

// unlockOwn unlocks the link of a forwarder to a file it holds: no one else can.
func (r *Resolver) unlockOwn(ctx context.Context, d plugin.Torrents, link, password string) (queue.Resolution, error) {
	var last error = plugin.Errorf(plugin.ErrPermanent, "only a %s account unlocks this link: none is usable now", d.Title())
	for _, u := range r.acc.Debrids(ctx) {
		if u.Debrid.Name() != d.Name() {
			continue
		}
		got, err := d.Unrestrict(ctx, link, password, u.Account)
		if err == nil {
			return toResolution(got, false), nil
		}
		if ctx.Err() != nil {
			return queue.Resolution{}, ctx.Err()
		}
		if k := plugin.KindOf(err); k == plugin.ErrAuth || k == plugin.ErrQuota {
			r.acc.Report(ctx, u.ID, err)
		}
		last = err
	}
	return queue.Resolution{}, last
}
