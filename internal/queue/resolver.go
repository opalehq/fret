package queue

import (
	"context"
	"crypto/cipher"
	"net/http"
	"net/url"
	"strings"
)

// Resolution is the direct link obtained for a file, with its constraints.
type Resolution struct {
	URL         string
	Filename    string // name suggested by the carrier or forwarder, "" if unknown
	Size        int64  // -1 if unknown
	MaxSegments int    // 0: no limit
	NoRanges    bool   // the server refuses partial requests: ask for the whole file only
	Via         string // forwarder used, "" otherwise
	Direct      bool   // direct link without plugin: a web page is then not a file
	Header      http.Header
	Decrypt     func(offset int64) cipher.Stream // files encrypted by the carrier (MEGA)
	// Folder, when set, means the link is a folder: its files replace it in the shipment.
	Folder *Folder
}

// Folder is the content of a folder link.
type Folder struct {
	Name  string
	Files []FolderFile
}

// FolderFile is an entry of a folder: a file, or a subfolder opened in turn.
type FolderFile struct {
	URL    string
	Name   string
	Size   int64  // -1 if unknown
	Dir    string // subfolder inside the folder ("a/b"), "" at its root
	Folder bool   // the entry is a subfolder: its files go into Dir/Name
}

// Resolver turns a file's original link into a downloadable link (plugins, accounts).
// Its errors are classified by the plugin package (imposed wait, dead link, password…).
type Resolver interface {
	Resolve(ctx context.Context, link, password string) (Resolution, error)
	// HosterOf returns the carrier (plugin) name of a link, or its domain.
	HosterOf(link string) string
	// SlotLimit returns the number of doors usable at once for this carrier (0: no limit).
	SlotLimit(ctx context.Context, hoster string) int
}

// directResolver downloads links as they are: used when no plugin is plugged in.
type directResolver struct{}

func (directResolver) Resolve(_ context.Context, link, _ string) (Resolution, error) {
	return Resolution{URL: link, Size: -1, Direct: true}, nil
}

func (directResolver) HosterOf(link string) string           { return hostOf(link) }
func (directResolver) SlotLimit(context.Context, string) int { return 0 }

func hostOf(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}
