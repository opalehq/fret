package clients

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

// NZB is what Fret reads of a .nzb.
type NZB struct {
	Name string // "" when the file does not say
	Size int64  // of what its segments hold, as posted
}

// ErrNotNZB reports a file that names nothing to download.
var ErrNotNZB = errors.New("not a valid nzb")

// ParseNZB reads a .nzb.
func ParseNZB(data []byte) (NZB, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	// The charset only matters for names: an old one is read as it comes.
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	d.Strict = false
	var (
		out      NZB
		root     bool
		segments int
	)
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return NZB{}, ErrNotNZB
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if !root {
			if !strings.EqualFold(el.Name.Local, "nzb") {
				return NZB{}, ErrNotNZB
			}
			root = true
		}
		switch strings.ToLower(el.Name.Local) {
		case "meta":
			if attr(el, "type") == "name" && out.Name == "" {
				var text string
				if err := d.DecodeElement(&text, &el); err != nil {
					return NZB{}, ErrNotNZB
				}
				out.Name = strings.TrimSpace(text)
			}
		case "segment":
			segments++
			if n := digits(attr(el, "bytes")); n > 0 {
				out.Size += n
			}
		}
	}
	if segments == 0 {
		return NZB{}, ErrNotNZB
	}
	return out, nil
}

func attr(el xml.StartElement, name string) string {
	for _, a := range el.Attr {
		if strings.EqualFold(a.Name.Local, name) {
			return a.Value
		}
	}
	return ""
}

// digits reads the size of a segment, 0 when it makes no sense.
func digits(s string) int64 {
	if s == "" || len(s) > 12 {
		return 0
	}
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int64(c-'0')
	}
	return n
}
