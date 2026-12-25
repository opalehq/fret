package clients

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Folders of the clients that hand their files over and forget them (Content.Whole).

// JobFolder returns the deepest folder of p a client made for the download name, p included, or "". A
// client adds a number to a name that is taken: name.1.
func JobFolder(p, name string) string {
	if name == "" {
		return ""
	}
	for end := len(p); end > 0; {
		start := strings.LastIndexAny(p[:end], `/\`) + 1
		if base := p[start:end]; base == name || numbered(base, name) {
			return p[:end]
		}
		end = start - 1
	}
	return ""
}

func numbered(base, name string) bool {
	n, ok := strings.CutPrefix(base, name+".")
	return ok && n != "" && strings.Trim(n, "0123456789") == ""
}

// Tidy removes the folders a download leaves empty, up to the one made for it.
func (c Content) Tidy() {
	top := JobFolder(filepath.Dir(c.Dir), c.Name)
	if top == "" {
		return
	}
	for dir := filepath.Dir(c.Dir); len(dir) >= len(top); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil { // never one that holds something
			return
		}
	}
}

// discard deletes the files of a whole download. Those that left for the warehouse are not here any more.
func (c Content) discard() error {
	st, err := os.Lstat(c.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		above := filepath.Dir(c.Dir)
		if top := JobFolder(c.Dir, c.Name); top != "" {
			above = filepath.Dir(top)
		}
		if _, err := os.Stat(above); err == nil {
			return nil
		}
		return fmt.Errorf("%w: Fret does not see its files, check the folder mapping", ErrRejected)
	}
	if err != nil {
		return err
	}
	if st.IsDir() && !c.Own {
		return fmt.Errorf("%w: its folder holds other downloads", ErrRejected)
	}
	if err := os.RemoveAll(c.Dir); err != nil {
		return fmt.Errorf("%w: its files cannot be deleted", ErrRejected)
	}
	c.Tidy()
	return nil
}
