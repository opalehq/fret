package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/store/db"
	"github.com/opalehq/fret/internal/unpack"
)

// archive is an archive inside a stored download: its folder, relative to the one the parcel is in, and
// its volumes.
type archive struct {
	dir     string
	volumes []string
}

// archivesIn finds the archives of a download laid out as items under name. One with a volume left out
// of the download on purpose is ignored: it cannot be unpacked.
func archivesIn(c clients.Content, name string, items []item) []archive {
	if len(items) == 1 && items[0].to == "" {
		var out []archive
		for _, set := range unpack.Detect([]string{name}) {
			out = append(out, archive{dir: ".", volumes: set.Volumes})
		}
		return out
	}
	stored := make(map[string]string, len(items)) // where the client has a file, its place in the parcel
	names := map[string][]string{}                // folder of the client, what it holds
	var dirs []string
	add := func(from string) {
		dir := filepath.Dir(from)
		if names[dir] == nil {
			dirs = append(dirs, dir)
		}
		names[dir] = append(names[dir], filepath.Base(from))
	}
	for _, it := range items {
		stored[it.from] = it.to
		add(it.from)
	}
	for _, f := range c.Files {
		if !f.Wanted {
			add(filepath.Join(c.Dir, filepath.FromSlash(f.Path)))
		}
	}
	var out []archive
	for _, dir := range dirs {
	sets:
		for _, set := range unpack.Detect(names[dir]) {
			for _, v := range set.Volumes {
				if _, ok := stored[filepath.Join(dir, v)]; !ok {
					continue sets
				}
			}
			to := stored[filepath.Join(dir, set.First)]
			out = append(out, archive{dir: path.Join(name, path.Dir(to)), volumes: set.Volumes})
		}
	}
	return out
}

// noteArchives records the archives of a parcel about to be stored.
func (m *Manager) noteArchives(ctx context.Context, id int64, found []archive) error {
	return m.st.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteClientArchives(ctx, id); err != nil {
			return err
		}
		for _, a := range found {
			volumes, err := json.Marshal(a.volumes)
			if err != nil {
				return err
			}
			if err := q.AddClientArchive(ctx, db.AddClientArchiveParams{FileID: id, Dir: a.dir, Volumes: string(volumes)}); err != nil {
				return err
			}
		}
		return q.SetFileArchives(ctx, db.SetFileArchivesParams{Archives: int64(len(found)), ID: id})
	})
}

// unpackEntrusted unpacks the archives inside a parcel that came from a client, each in its own folder.
// The archives stay, for the torrent to be shared, unless the boxes are discarded: then only the names
// the warehouse has for them go, never the files of the client.
func (m *Manager) unpackEntrusted(ctx context.Context, pkg db.Package, f db.File) {
	bg := context.WithoutCancel(ctx)
	fail := func(what string, err error) { m.log.Error("unpacking: "+what, "file", f.ID, "err", err) }
	todo, err := m.st.ListClientArchives(ctx, f.ID)
	if err != nil {
		fail("reading the archives", err)
		return
	}
	final, err := m.finalPath(ctx, f)
	if err != nil {
		fail("finding the parcel", err)
		return
	}
	if len(todo) == 0 {
		return
	}
	if err := m.transition(bg, f.ID, core.StatusExtracting, msg("unpacking", "Unpacking "+f.Name, "name", f.Name), update{}); err != nil {
		fail("status change", err)
		return
	}

	var (
		count  int
		reason string
		boxes  []string
	)
	for _, a := range todo {
		var volumes []string
		if err := json.Unmarshal([]byte(a.Volumes), &volumes); err != nil {
			fail("reading an archive", err)
			continue
		}
		dir := filepath.Join(filepath.Dir(final), filepath.FromSlash(a.Dir))
		for _, set := range unpack.Detect(volumes) {
			res, err := m.extract(ctx, pkg, set, dir)
			if err == nil {
				err = m.noteUnpacked(bg, pkg, a.ID, dir, res.Items)
			}
			if ctx.Err() != nil {
				return // startup recovery sets the parcel back to delivered and examines it again
			}
			if err != nil {
				m.log.Warn("unpacking failed", "archive", set.First, "err", err)
				if reason == "" {
					reason = set.First + ": " + unpackReason(err)
				}
				continue
			}
			m.log.Info("archive unpacked", "archive", set.First, "files", res.Files, "bytes", res.Bytes)
			count += res.Files
			for _, v := range set.Volumes {
				boxes = append(boxes, filepath.Join(dir, v))
			}
		}
	}

	// The client checked what it downloaded: an archive that does not open is no damaged parcel.
	ev, u, done := msg("unpacked", fmt.Sprintf("Unpacked: %d file%s", count, plural(count)), "count", fmt.Sprint(count)), update{}, int64(1)
	if reason != "" {
		ev, u, done = msg("unpack_failed", "Unpacking failed"), update{Error: reason}, 0
	}
	now := m.now().Unix()
	if err := m.st.SetFileUnpack(bg, db.SetFileUnpackParams{Unpacked: done, UnpackError: reason, UpdatedAt: now, ID: f.ID}); err != nil {
		fail("recording the result", err)
	}
	if err := m.transition(bg, f.ID, core.StatusFinished, ev, u); err != nil {
		fail("status change", err)
		return
	}
	if !m.UnpackSettings().DeleteArchives || len(boxes) == 0 || m.shared(f) {
		return
	}
	for _, box := range boxes {
		if err := os.Remove(box); err != nil && !errors.Is(err, os.ErrNotExist) {
			m.log.Warn("unpacking: discarding a box", "path", box, "err", err)
		}
	}
	gone := msg("cartons", "Boxes discarded")
	_ = m.st.AddFileEvent(bg, db.AddFileEventParams{FileID: f.ID, Status: string(core.StatusFinished), Message: gone.Text, Code: gone.Code, CreatedAt: now})
}

// noteUnpacked records that an archive is unpacked, with what came out of it.
func (m *Manager) noteUnpacked(ctx context.Context, pkg db.Package, id int64, dir string, items []string) error {
	return m.st.Tx(ctx, func(q *db.Queries) error {
		for _, it := range items {
			rel, err := filepath.Rel(m.root, filepath.Join(dir, it))
			if err != nil {
				return err
			}
			if err := q.AddUnpackedItem(ctx, db.AddUnpackedItemParams{PackageID: pkg.ID, Path: filepath.ToSlash(rel)}); err != nil {
				return err
			}
		}
		return q.SetClientArchiveUnpacked(ctx, id)
	})
}
