// Package carriers chooses, for each link, who carries it: an approved forwarder, the carrier's premium
// account, its free mode, or a plain direct link. It implements queue.Resolver.
package carriers

import (
	"context"
	"log/slog"
	"net/url"
	"strings"

	"github.com/opalehq/fret/internal/accounts"
	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/queue"
	"github.com/opalehq/fret/internal/transfer"
)

// Resolver is the link resolution chain.
type Resolver struct {
	reg    *plugin.Registry
	acc    *accounts.Service
	client *transfer.Client
	log    *slog.Logger
}

// New creates the resolution chain.
func New(reg *plugin.Registry, acc *accounts.Service, client *transfer.Client, log *slog.Logger) *Resolver {
	return &Resolver{reg: reg, acc: acc, client: client, log: log}
}

var _ queue.Resolver = (*Resolver)(nil)

func hostname(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// HosterOf returns the carrier (plugin) name of a link, or its domain.
func (r *Resolver) HosterOf(link string) string {
	if h := r.reg.HosterFor(link); h != nil {
		return h.Name()
	}
	return hostname(link)
}

// SlotLimit applies the free-account limit, unless a forwarder or a premium account covers the carrier.
func (r *Resolver) SlotLimit(ctx context.Context, hoster string) int {
	h := r.reg.Hoster(hoster)
	if h == nil || h.FreeSlots() == 0 {
		return 0
	}
	if r.acc.Covered(ctx, h) {
		return 0
	}
	return h.FreeSlots()
}

// Resolve tries, in order: approved forwarders that support the hoster, the carrier's premium
// account, free mode, direct link. A refused or out-of-quota account is reported and skipped.
func (r *Resolver) Resolve(ctx context.Context, link, password string) (queue.Resolution, error) {
	host := hostname(link)
	h := r.reg.HosterFor(link)

	// A folder is opened by its carrier: its files then travel one by one, each by the best route.
	if f, ok := folderOf(h, link); ok {
		l, err := r.list(ctx, h, f, link, password)
		if err != nil {
			return queue.Resolution{}, err
		}
		out := &queue.Folder{Name: l.Name, Files: make([]queue.FolderFile, 0, len(l.Files))}
		for _, e := range l.Files {
			out.Files = append(out.Files, queue.FolderFile{URL: e.URL, Name: e.Name, Size: e.Size, Dir: e.Dir, Folder: e.Folder})
		}
		return queue.Resolution{Folder: out}, nil
	}

	var lastErr, waitErr error
	for _, u := range r.acc.DebridsFor(ctx, host) {
		d, err := u.Debrid.Unrestrict(ctx, link, password, u.Account)
		if err == nil {
			return toResolution(d, false), nil
		}
		if ctx.Err() != nil {
			return queue.Resolution{}, ctx.Err()
		}
		switch plugin.KindOf(err) {
		case plugin.ErrOffline, plugin.ErrPassword:
			return queue.Resolution{}, err // the forwarder saw the file: no point insisting elsewhere
		case plugin.ErrAuth, plugin.ErrQuota:
			r.acc.Report(ctx, u.ID, err)
		case plugin.ErrWait:
			if waitErr == nil {
				waitErr = err
			}
		}
		r.log.Info("forwarder skipped for this file", "debrid", u.Debrid.Name(), "err", err)
		lastErr = err
	}
	if h != nil {
		if u := r.acc.HosterAccount(ctx, h.Name()); u != nil {
			d, err := h.Resolve(ctx, link, password, &u.Account)
			if err == nil {
				return toResolution(d, false), nil
			}
			k := plugin.KindOf(err)
			if k != plugin.ErrAuth && k != plugin.ErrQuota {
				return queue.Resolution{}, err
			}
			r.acc.Report(ctx, u.ID, err)
			r.log.Info("premium account skipped", "hoster", h.Name(), "err", err)
		}
	}
	if waitErr != nil {
		// A forwarder is preparing the file and nothing else delivers it now: wait for it, rather
		// than fall back to a free mode that may be slow or refused.
		return queue.Resolution{}, waitErr
	}
	if h != nil {
		d, err := h.Resolve(ctx, link, password, nil)
		if err != nil {
			return queue.Resolution{}, err
		}
		return toResolution(d, false), nil
	}

	// No plugin for this link: a forwarder may have refused it for a transient reason.
	if lastErr != nil && plugin.KindOf(lastErr) == plugin.ErrTemporary {
		return queue.Resolution{}, lastErr
	}
	return queue.Resolution{URL: link, Size: -1, Direct: true}, nil
}

func toResolution(d plugin.Delivery, direct bool) queue.Resolution {
	return queue.Resolution{
		URL: d.URL, Filename: d.Filename, Size: d.Size, MaxSegments: d.MaxSegments, NoRanges: d.NoRanges, Via: d.Via,
		Direct: direct, Header: d.Header, Decrypt: d.Decrypt,
	}
}

// folderOf reports whether the link is a folder of a carrier that knows how to open it.
func folderOf(h plugin.Hoster, link string) (plugin.Folder, bool) {
	f, ok := h.(plugin.Folder)
	if !ok {
		return nil, false
	}
	u, err := url.Parse(link)
	if err != nil || !f.IsFolder(u) {
		return nil, false
	}
	return f, true
}

// list opens a folder with the carrier's premium account if there is one, otherwise without.
func (r *Resolver) list(ctx context.Context, h plugin.Hoster, f plugin.Folder, link, password string) (plugin.Listing, error) {
	if u := r.acc.HosterAccount(ctx, h.Name()); u != nil {
		l, err := f.List(ctx, link, password, &u.Account)
		k := plugin.KindOf(err)
		if err == nil || k != plugin.ErrAuth && k != plugin.ErrQuota {
			return l, err
		}
		r.acc.Report(ctx, u.ID, err)
	}
	return f.List(ctx, link, password, nil)
}

// CheckResult is the availability of a link before departure (waybill).
type CheckResult struct {
	URL    string              `json:"url"`
	Hoster string              `json:"hoster"`
	Name   string              `json:"name"`
	Size   int64               `json:"size"`
	Online plugin.Availability `json:"online"`
	Note   string              `json:"note"`
	Folder int                 `json:"folder,omitempty"` // folder link: number of files inside
}

// Check checks a link: carrier page if it has a plugin, otherwise an HTTP probe.
func (r *Resolver) Check(ctx context.Context, link string) CheckResult {
	res := CheckResult{URL: link, Hoster: r.HosterOf(link), Size: -1, Online: plugin.Unknown}
	if h := r.reg.HosterFor(link); h != nil {
		if f, ok := folderOf(h, link); ok {
			l, err := r.list(ctx, h, f, link, "")
			switch {
			case plugin.KindOf(err) == plugin.ErrOffline:
				res.Online, res.Note = plugin.Offline, err.Error()
			case err != nil:
				res.Note = err.Error()
			default:
				res.Name, res.Online, res.Folder = l.Name, plugin.Online, len(l.Files)
				if len(l.Files) == 0 {
					res.Online = plugin.Offline
				}
				res.Size = 0
				for _, e := range l.Files {
					if e.Size < 0 {
						res.Size = -1
						break
					}
					res.Size += e.Size
				}
			}
			return res
		}
		info, err := h.Check(ctx, link)
		if err != nil {
			res.Note = err.Error()
			return res
		}
		res.Name, res.Size, res.Online = info.Name, info.Size, info.Online
		return res
	}
	info, err := r.client.Probe(ctx, link, nil)
	switch {
	case err == nil && strings.HasPrefix(strings.ToLower(info.ContentType), "text/html"):
		if len(r.acc.DebridsFor(ctx, hostname(link))) == 0 {
			res.Note = "web page: no carrier or forwarder for this link"
		}
	case err == nil:
		res.Name, res.Size, res.Online = info.Filename, info.Size, plugin.Online
	case transfer.KindOf(err) == transfer.KindOffline:
		res.Online, res.Note = plugin.Offline, err.Error()
	default:
		res.Note = err.Error()
	}
	return res
}
