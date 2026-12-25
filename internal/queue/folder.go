package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/store/db"
)

// unfold breaks up a consignment: the files of a folder link take its place in the shipment,
// then the folder link itself leaves the dock. A shipment named after the link takes the folder's name.
func (m *Manager) unfold(ctx context.Context, j *job, f db.File, pkg db.Package, folder *Folder) {
	status := core.StatusResolving
	label := folder.Name
	if label == "" {
		label = hostOf(f.Url)
	}
	if len(folder.Files) == 0 {
		m.finish(ctx, j, status, core.StatusOffline, msg("empty_folder", "Empty consignment: nothing to carry"), "the folder holds no file")
		return
	}
	if len(folder.Files) > MaxLinks {
		n := fmt.Sprint(MaxLinks)
		m.finish(ctx, j, status, core.StatusPaused, msg("blocked", "Held: action needed"),
			"the folder holds more than "+n+" files: add its subfolders separately")
		return
	}

	bg := context.WithoutCancel(ctx)
	now := m.now().Unix()
	m.statusMu.Lock()
	err := m.st.Tx(bg, func(q *db.Queries) error {
		for _, c := range folder.Files {
			if _, err := m.createFile(bg, q, newFile{
				pkgID: f.PackageID, link: c.URL, name: c.Name, size: c.Size, position: f.Position, now: now,
				subdir: entryDir(f.Subdir, c),
				ev:     msg("unfolded", "Split from consignment "+label, "name", label),
			}); err != nil {
				return err
			}
		}
		if folder.Name != "" && pkg.Name == (newFile{link: f.Url}).defaultPackageName() {
			if err := q.UpdatePackage(bg, db.UpdatePackageParams{Name: packageName(folder.Name), Priority: pkg.Priority, ID: pkg.ID}); err != nil {
				return err
			}
		}
		return q.DeleteFile(bg, f.ID)
	})
	m.statusMu.Unlock()
	if err != nil {
		m.handleFailure(ctx, j, status, err)
		return
	}
	m.log.Info("consignment split", "file", core.ParcelNumber(f.ID), "folder", label, "files", len(folder.Files))
	m.bus.Publish(EventFileRemoved, map[string]int64{"id": f.ID, "packageId": f.PackageID})
	if v, err := m.packageWithFiles(bg, f.PackageID); err == nil {
		m.bus.Publish(EventPackageUpdated, v)
	}
}

// entryDir is the subfolder of a consignment entry: a subfolder entry carries its own name, so
// that its files land inside it once it is opened in turn.
func entryDir(base string, c FolderFile) string {
	if c.Folder {
		return consignmentDir(base, c.Dir, c.Name)
	}
	return consignmentDir(base, c.Dir, "")
}

// packageName bounds a folder name to what a shipment name allows.
func packageName(s string) string {
	r := []rune(strings.TrimSpace(strings.ToValidUTF8(s, "")))
	if len(r) > 120 {
		r = r[:120]
	}
	return string(r)
}
