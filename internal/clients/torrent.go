package clients

import (
	"crypto/sha1" //nolint:gosec // the BitTorrent protocol names torrents by their SHA-1
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// Torrent is what identifies a torrent, read from a magnet link or a .torrent.
type Torrent struct {
	Name string // "" when a magnet does not say
	V1   string // SHA-1 infohash, hexadecimal, "" for a v2-only torrent
	V2   string // SHA-256 infohash, hexadecimal, "" for a v1-only torrent
}

// ErrNotTorrent reports a magnet or a file that names no torrent.
var ErrNotTorrent = errors.New("not a valid torrent")

// IsMagnet reports whether a link is a magnet, valid or not.
func IsMagnet(link string) bool {
	return len(link) >= 7 && strings.EqualFold(link[:7], "magnet:")
}

// ParseMagnet reads a magnet link of a torrent.
func ParseMagnet(link string) (Torrent, error) {
	u, err := url.Parse(link)
	if err != nil || !strings.EqualFold(u.Scheme, "magnet") {
		return Torrent{}, ErrNotTorrent
	}
	q := u.Query()
	t := Torrent{Name: strings.TrimSpace(q.Get("dn"))}
	for _, xt := range q["xt"] {
		low := strings.ToLower(xt)
		switch {
		case strings.HasPrefix(low, "urn:btih:"):
			h := low[len("urn:btih:"):]
			if len(h) == 32 {
				raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(h))
				if err != nil {
					return Torrent{}, ErrNotTorrent
				}
				h = hex.EncodeToString(raw)
			}
			if !isHex(h, 40) {
				return Torrent{}, ErrNotTorrent
			}
			t.V1 = h
		case strings.HasPrefix(low, "urn:btmh:1220"): // multihash: SHA-256, 32 bytes
			h := low[len("urn:btmh:1220"):]
			if !isHex(h, 64) {
				return Torrent{}, ErrNotTorrent
			}
			t.V2 = h
		}
	}
	if t.V1 == "" && t.V2 == "" {
		return Torrent{}, ErrNotTorrent
	}
	return t, nil
}

func isHex(s string, n int) bool {
	_, err := hex.DecodeString(s)
	return err == nil && len(s) == n
}

// ParseTorrent reads the content of a .torrent.
func ParseTorrent(data []byte) (Torrent, error) {
	root, end, err := dictionary(data, 0)
	if err != nil || end != len(strings.TrimRight(string(data), "\r\n")) {
		return Torrent{}, ErrNotTorrent
	}
	raw := root["info"]
	info, _, err := dictionary(raw, 0)
	if err != nil {
		return Torrent{}, ErrNotTorrent
	}
	var t Torrent
	if _, ok := info["pieces"]; ok {
		sum := sha1.Sum(raw) //nolint:gosec // see the import
		t.V1 = hex.EncodeToString(sum[:])
	}
	if string(info["meta version"]) == "i2e" {
		sum := sha256.Sum256(raw)
		t.V2 = hex.EncodeToString(sum[:])
	}
	if t.V1 == "" && t.V2 == "" {
		return Torrent{}, ErrNotTorrent
	}
	if name, _, err := bytesAt(info["name"], 0); err == nil {
		t.Name = string(name)
	}
	return t, nil
}

var errBencode = errors.New("invalid bencode")

// dictionary reads the bencoded dictionary at pos: its values as they are written, and where it ends.
func dictionary(b []byte, pos int) (map[string][]byte, int, error) {
	if pos >= len(b) || b[pos] != 'd' {
		return nil, 0, errBencode
	}
	out := map[string][]byte{}
	pos++
	for pos < len(b) && b[pos] != 'e' {
		key, next, err := bytesAt(b, pos)
		if err != nil {
			return nil, 0, err
		}
		end, err := skip(b, next, 0)
		if err != nil {
			return nil, 0, err
		}
		out[string(key)] = b[next:end]
		pos = end
	}
	if pos >= len(b) {
		return nil, 0, errBencode
	}
	return out, pos + 1, nil
}

// maxDepth bounds nesting: the folders of a v2 torrent are nested dictionaries.
const maxDepth = 200

// skip returns the end of the value at pos.
func skip(b []byte, pos, depth int) (int, error) {
	if pos >= len(b) || depth > maxDepth {
		return 0, errBencode
	}
	switch b[pos] {
	case 'i':
		for i := pos + 1; i < len(b) && i < pos+24; i++ {
			if b[i] == 'e' {
				return i + 1, nil
			}
		}
		return 0, errBencode
	case 'l', 'd':
		for pos++; pos < len(b) && b[pos] != 'e'; {
			var err error
			if pos, err = skip(b, pos, depth+1); err != nil {
				return 0, err
			}
		}
		if pos >= len(b) {
			return 0, errBencode
		}
		return pos + 1, nil
	}
	_, end, err := bytesAt(b, pos)
	return end, err
}

// bytesAt reads the byte string at pos ("4:info") and returns where it ends.
func bytesAt(b []byte, pos int) ([]byte, int, error) {
	i := pos
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		i++
	}
	if i == pos || i-pos > 10 || i >= len(b) || b[i] != ':' {
		return nil, 0, errBencode
	}
	n, err := strconv.Atoi(string(b[pos:i]))
	if err != nil || n > len(b)-i-1 {
		return nil, 0, errBencode
	}
	return b[i+1 : i+1+n], i + 1 + n, nil
}
