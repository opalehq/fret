package queue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/store/db"
)

// Storing what a client delivers. A torrent keeps its files: the warehouse gets hard links, so that
// sharing goes on without using the disk twice, or copies when the disks differ. Only the files of the
// download are taken, one by one: the folder they are in may hold those of other downloads. A usenet client
// is done with its files: they move.

// How the files of a client got into the warehouse (files.placed).
const (
	placedLink = "link"
	placedCopy = "copy"
	placedMove = "move"
	placedHere = "here" // the client downloads straight into the warehouse
)

// ErrShared reports files that are those of the client: deleting them would break its download.
var ErrShared = errors.New("the client still uses these files")

// errNotVisible reports files Fret does not find where the client says they are.
var errNotVisible = errors.New("fret does not see the files of the client")

// storing is a parcel on its way from its client to the warehouse.
type storing struct {
	cancel context.CancelCauseFunc
	done   chan struct{}
}

// startStoring stores a complete download, apart: a copy may take long. Called with clientMu held.
func (m *Manager) startStoring(ctx context.Context, f db.File) error {
	sctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	s := &storing{cancel: cancel, done: make(chan struct{})}
	m.mu.Lock()
	if m.stopping {
		m.mu.Unlock()
		cancel(nil)
		return nil
	}
	m.storings[f.ID] = s
	m.wg.Add(1) // under the lock: shutdown waits for it
	m.mu.Unlock()
	end := func() {
		cancel(nil)
		m.mu.Lock()
		delete(m.storings, f.ID)
		m.mu.Unlock()
		close(s.done)
		m.wg.Done()
	}
	if err := m.transition(ctx, f.ID, core.StatusVerifying, msg("storing", "Being stored in the warehouse"), update{}); err != nil {
		end()
		return err
	}
	go func() {
		defer end()
		select {
		case m.storeTurn <- struct{}{}: // one at a time: two copies would fight for the disk
			defer func() { <-m.storeTurn }()
		case <-sctx.Done():
			return
		}
		m.storeEntrusted(sctx, f)
	}()
	return nil
}

// storeEntrusted stores a parcel and says how it went.
func (m *Manager) storeEntrusted(ctx context.Context, f db.File) {
	to, ev, u := core.StatusFinished, msg("delivered", "Delivered to the warehouse"), update{Delivered: true}
	err := m.placeEntrusted(ctx, &f)
	var dup *duplicateError
	switch {
	case err != nil && context.Cause(ctx) != nil:
		return // deleted, or Fret is stopping: it starts over at the next start
	case errors.As(err, &dup):
		to, ev, u = core.StatusDuplicate, dup.ev, update{Error: dup.ev.Text}
	case errors.Is(err, clients.ErrUnreachable), errors.Is(err, clients.ErrAuth):
		to, ev, u = core.StatusQueued, msg("client_away", "The client does not answer, back at the dock"), update{}
	case errors.Is(err, errNotVisible):
		to, ev, u = core.StatusPaused, msg("client_files_unseen", "Held: Fret does not see the files of the client"), update{Error: err.Error()}
	case err != nil:
		to, ev, u = core.StatusPaused, msg("storing_failed", "Held: storing failed"), update{Error: err.Error()}
	}
	bg := context.WithoutCancel(ctx)
	m.hold(f.PackageID) // nothing is reported before the unpacker knows
	defer m.release(f.PackageID)
	if err := m.transition(bg, f.ID, to, ev, u); err != nil {
		if !errors.Is(err, ErrNotFound) {
			m.log.Error("storing a parcel of a client", "file", f.ID, "err", err)
		}
		return
	}
	if to == core.StatusFinished {
		_ = m.st.DeleteClientPayload(bg, f.ID)
		m.log.Info("parcel of a client stored", "file", core.ParcelNumber(f.ID), "name", f.Name, "size", f.Size)
		m.signalUnpack(f.PackageID)
	}
}

type duplicateError struct{ ev Msg }

func (e *duplicateError) Error() string { return e.ev.Text }

// placeEntrusted puts the files of a download in the warehouse, all at once: they are gathered next to
// their final place, then renamed.
func (m *Manager) placeEntrusted(ctx context.Context, f *db.File) error {
	content, err := m.opts.Clients.Content(ctx, f.ClientID, f.RemoteID)
	if err != nil {
		return err
	}
	lay := layOut
	if content.Whole {
		lay = layOutWhole
	}
	name, items, size, err := lay(content, f.Name)
	if err != nil {
		return err
	}
	if name == "" {
		name = core.ParcelNumber(f.ID)
	}
	for _, it := range items {
		if st, err := os.Lstat(it.from); err != nil {
			return fmt.Errorf("%w: %s. Check the folder mapping of the client", errNotVisible, it.from)
		} else if !st.Mode().IsRegular() {
			return fmt.Errorf("not an ordinary file: %s", it.from)
		}
	}

	f.Name, f.Size = name, size
	inside := make([]string, 0, len(items))
	for _, it := range items {
		inside = append(inside, path.Base(filepath.ToSlash(it.from)))
	}
	if err := m.sortPackage(ctx, *f, inside...); err != nil {
		return err
	}
	if err := m.st.SetFileInfo(ctx, db.SetFileInfoParams{Name: name, Size: size, Hoster: f.Hoster, UpdatedAt: m.now().Unix(), ID: f.ID}); err != nil {
		return err
	}
	if err := m.st.SetFileReceived(ctx, db.SetFileReceivedParams{Received: size, UpdatedAt: m.now().Unix(), ID: f.ID}); err != nil {
		return err
	}
	if err := m.noteArchives(ctx, f.ID, archivesIn(content, name, items)); err != nil {
		return err
	}
	final, err := m.finalPath(ctx, *f)
	if err != nil {
		return err
	}
	if other := m.reserve(final, f.ID); other != 0 {
		n := core.ParcelNumber(other)
		return &duplicateError{msg("duplicate_link", "Already at the dock as "+n, "number", n)}
	}
	defer m.unreserve(final, f.ID)

	if fileExists(final) {
		if how := alreadyThere(items, final); how != "" {
			if content.Whole {
				how = placedMove // the client does nothing more with them
			}
			return m.st.SetFilePlaced(ctx, db.SetFilePlacedParams{Placed: how, ID: f.ID})
		}
		return &duplicateError{msg("duplicate_disk", "Already in the warehouse: "+name, "name", name)}
	}
	work := final + workSuffix
	if err := os.RemoveAll(work); err != nil { // left by an interruption
		return err
	}
	// Noted before the files show: at the next start, what is at this place is known to be the parcel.
	note := func(how string) error {
		return m.st.SetFilePlaced(ctx, db.SetFilePlacedParams{Placed: how, ID: f.ID})
	}
	if content.Whole {
		if err = note(placedMove); err == nil {
			err = m.moveIn(ctx, content, items, work, final)
		}
	} else {
		var how string
		if how, err = gather(ctx, items, work); err == nil {
			err = note(how)
		}
		if err == nil {
			err = os.Rename(work, final)
		}
	}
	if err != nil {
		_ = os.RemoveAll(work)
		_ = m.st.SetFilePlaced(context.WithoutCancel(ctx), db.SetFilePlacedParams{ID: f.ID})
	}
	return err
}

func (m *Manager) unreserve(path string, id int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reserved[path] == id {
		delete(m.reserved, path)
	}
}

// item is a file to store: where the client has it, and its place inside the parcel ("" when the parcel is
// this very file).
type item struct{ from, to string }

// layOut names the parcel and lists its files. A single file is the parcel; several come in a folder,
// theirs when they share one, otherwise one named after the download.
func layOut(c clients.Content, download string) (name string, items []item, size int64, err error) {
	var files []clients.File
	for _, f := range c.Files {
		if !f.Wanted {
			continue
		}
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) {
			return "", nil, 0, errors.New("the client gave a path outside the download: " + f.Path)
		}
		f.Path = path.Clean(f.Path)
		files = append(files, f)
		size += f.Size
	}
	if len(files) == 0 {
		return "", nil, 0, errors.New("no file was chosen in this download")
	}
	from := func(p string) string { return filepath.Join(c.Dir, filepath.FromSlash(p)) }
	if len(c.Files) == 1 {
		return SafeName(path.Base(files[0].Path)), []item{{from: from(files[0].Path)}}, size, nil
	}
	root, _, nested := strings.Cut(files[0].Path, "/")
	for _, f := range files {
		nested = nested && strings.HasPrefix(f.Path, root+"/")
	}
	for _, f := range files {
		to := f.Path
		if nested {
			to = strings.TrimPrefix(to, root+"/")
		}
		items = append(items, item{from(f.Path), to})
	}
	if nested {
		download = root
	}
	return SafeName(download), items, size, nil
}

// layOutWhole does the same for a client that only gives a folder, or a file.
func layOutWhole(c clients.Content, download string) (name string, items []item, size int64, err error) {
	st, err := os.Lstat(c.Dir)
	if err != nil {
		return "", nil, 0, fmt.Errorf("%w: %s. Check the folder mapping of the client", errNotVisible, c.Dir)
	}
	if !st.IsDir() {
		return SafeName(filepath.Base(c.Dir)), []item{{from: c.Dir}}, st.Size(), nil
	}
	if !c.Own {
		return "", nil, 0, fmt.Errorf("the client put this download in a folder it shares with others: %s. Have it make a folder for each download", c.Dir)
	}
	err = filepath.WalkDir(c.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		to, err := filepath.Rel(c.Dir, p)
		if err != nil {
			return err
		}
		items = append(items, item{p, filepath.ToSlash(to)})
		size += info.Size()
		return nil
	})
	if err == nil && len(items) == 0 {
		err = errors.New("the folder of this download is empty")
	}
	return SafeName(download), items, size, err
}

var renameWhole = os.Rename // replaced in tests

// moveIn moves a whole download to its place, in one go. To another disk, it is copied next to its place
// first, and leaves the client once it is safe.
func (m *Manager) moveIn(ctx context.Context, c clients.Content, items []item, work, final string) error {
	if err := renameWhole(c.Dir, final); err != nil {
		for _, it := range items {
			to := it.in(work)
			if err := os.MkdirAll(filepath.Dir(to), 0o750); err != nil {
				return err
			}
			if err := copyFile(ctx, it.from, to); err != nil {
				return err
			}
		}
		if err := os.Rename(work, final); err != nil {
			return err
		}
		if err := os.RemoveAll(c.Dir); err != nil {
			m.log.Warn("a download was copied to the warehouse, its first copy cannot be deleted", "path", c.Dir, "err", err)
			return nil
		}
	}
	c.Tidy()
	return nil
}

func (it item) in(parcel string) string { return filepath.Join(parcel, filepath.FromSlash(it.to)) }

// alreadyThere recognises a parcel whose files are at their place: the client downloads into the
// warehouse, or Fret stopped right after linking them. It returns "" for other files.
func alreadyThere(items []item, final string) string {
	how := placedHere
	for _, it := range items {
		if !sameFile(it.from, it.in(final)) {
			return ""
		}
		if !sameFile(filepath.Dir(it.from), filepath.Dir(it.in(final))) {
			how = placedLink
		}
	}
	return how
}

func sameFile(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	return err == nil && os.SameFile(sa, sb)
}

var linkFile = os.Link // replaced in tests

// gather links the files at work, or copies those that cannot be (another disk, a file system or rights
// that do not allow it).
func gather(ctx context.Context, items []item, work string) (string, error) {
	how := placedLink
	for _, it := range items {
		to := it.in(work)
		if err := os.MkdirAll(filepath.Dir(to), 0o750); err != nil {
			return "", err
		}
		if how == placedLink {
			err := linkFile(it.from, to)
			if err == nil {
				continue
			}
			if errors.Is(err, fs.ErrExist) {
				return "", err
			}
			how = placedCopy
		}
		if err := copyFile(ctx, it.from, to); err != nil {
			return "", err
		}
	}
	return how, nil
}

func copyFile(ctx context.Context, from, to string) (err error) {
	src, err := os.Open(from) //nolint:gosec // a file of a client the user connected
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	st, err := src.Stat()
	if err != nil {
		return err
	}
	dst, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // same rights as the parcels of the doors
	if err != nil {
		return err
	}
	defer func() {
		if cerr := dst.Close(); err == nil {
			err = cerr
		}
	}()
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := io.CopyN(dst, src, 16<<20); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}
	}
	if err := dst.Sync(); err != nil {
		return err
	}
	_ = os.Chtimes(to, st.ModTime(), st.ModTime())
	return nil
}

// stopStoring interrupts the storing of a parcel and waits for its end.
func (m *Manager) stopStoring(id int64, cause error) {
	m.mu.Lock()
	s, ok := m.storings[id]
	m.mu.Unlock()
	if ok {
		s.cancel(cause)
		<-s.done
	}
}

// SharesFiles reports whether the warehouse holds a parcel as the very files of its client.
func (m *Manager) SharesFiles(ctx context.Context, id int64) (bool, error) {
	f, err := m.getFile(ctx, id)
	if err != nil {
		return false, err
	}
	return m.shared(f), nil
}

func (m *Manager) shared(f db.File) bool {
	stored := core.Status(f.Status) == core.StatusFinished || core.Status(f.Status) == core.StatusExtracting
	if f.Placed != placedHere || !stored || m.opts.Clients == nil {
		return false
	}
	_, presence := m.opts.Clients.Lookup(f.ClientID, f.RemoteID)
	return presence != clients.Gone && m.opts.Clients.Exists(f.ClientID)
}
