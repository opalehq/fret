package queue

import (
	"context"
	"database/sql"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/notify"
	"github.com/opalehq/fret/internal/store/db"
)

// Notifier stores the message of a settled shipment, then sends it.
type Notifier interface {
	Enqueue(ctx context.Context, q *db.Queries, r notify.Report) error
	Wake()
}

// notifySettled reports the shipments where nothing moves any more, once each: a parcel sent back to
// the dock, or an unpacking asked again, makes a shipment owe a new message.
func (m *Manager) notifySettled(ctx context.Context) {
	if m.opts.Notifier == nil {
		return
	}
	ids, err := m.st.ListSettledPackages(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.log.Error("looking for settled shipments", "err", err)
		}
		return
	}
	queued := false
	for _, id := range ids {
		ok, err := m.settle(ctx, id)
		if err != nil {
			m.log.Error("reporting a shipment", "package", id, "err", err)
		}
		queued = queued || ok
	}
	if queued {
		m.opts.Notifier.Wake()
	}
}

// settle reports a package, unless something is still under way: a worker about to signal the
// unpacker, or an unpacking waiting for its turn. It returns true if a message was stored.
func (m *Manager) settle(ctx context.Context, id int64) (bool, error) {
	m.statusMu.Lock() // no status changes meanwhile
	defer m.statusMu.Unlock()
	p, err := m.st.GetPackage(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil // deleted meanwhile
	}
	if err != nil {
		return false, err
	}
	files, err := m.st.ListPackageFiles(ctx, id)
	if err != nil {
		return false, err
	}
	m.mu.Lock()
	moving := m.busy[id] > 0
	for _, f := range files {
		_, working := m.jobs[f.ID]
		moving = moving || working || !settled(f)
	}
	m.mu.Unlock()
	if moving {
		return false, nil
	}
	r := reportOf(p, files)
	unpacked, err := m.st.ListUnpackedItems(ctx, id)
	if err != nil {
		return false, err
	}
	r.Items = placed(p, files, unpacked)
	// Links that were all in the warehouse already are no news.
	news := r.Delivered+r.Failed > 0
	err = m.st.Tx(ctx, func(q *db.Queries) error {
		if err := q.SetPackageNotify(ctx, db.SetPackageNotifyParams{Notify: 0, ID: id}); err != nil || !news {
			return err
		}
		return m.opts.Notifier.Enqueue(ctx, q, r)
	})
	return news && err == nil, err
}

// settled reports whether a parcel will not move by itself. One held by the user is not: it is
// neither delivered nor failed, and the message waits for it.
func settled(f db.File) bool {
	s := core.Status(f.Status)
	return s.Terminal() || s == core.StatusPaused && f.Error != ""
}

// placed returns the files and folders a package has put in its warehouse folder, first level only:
// delivered parcels, and what came out of the archives instead of the archives themselves.
func placed(p db.Package, files []db.File, unpacked []string) []string {
	var out []string
	add := func(rel string) {
		if top, _, _ := strings.Cut(rel, "/"); top != "" && !slices.Contains(out, top) {
			out = append(out, top)
		}
	}
	for _, f := range files {
		if core.Status(f.Status) == core.StatusFinished && f.Unpacked == 0 {
			add(path.Join(f.Subdir, f.Name))
		}
	}
	for _, it := range unpacked {
		if p.DestDir != "" {
			it = strings.TrimPrefix(it, p.DestDir+"/")
		}
		add(it)
	}
	return out
}

func reportOf(p db.Package, files []db.File) notify.Report {
	r := notify.Report{ID: p.ID, Name: p.Name, Dir: p.DestDir, Source: p.Source, Parcels: len(files), Problems: []notify.Problem{}}
	problem := func(f db.File, reason string) {
		if len(r.Problems) < notify.MaxProblems {
			r.Problems = append(r.Problems, notify.Problem{Number: core.ParcelNumber(f.ID), Name: f.Name, Reason: reason})
		}
	}
	for _, f := range files {
		switch core.Status(f.Status) {
		case core.StatusFinished:
			r.Delivered++
			r.Bytes += max(f.Size, 0)
			if f.UnpackError != "" {
				r.NotUnpacked++
				problem(f, "unpack")
			}
		case core.StatusDuplicate:
			r.Duplicates++
		case core.StatusPaused:
			r.Failed++
			problem(f, "held")
		default:
			r.Failed++
			problem(f, f.Status) // offline, corrupted
		}
	}
	return r
}
