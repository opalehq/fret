package clients

import (
	"strings"
	"testing"
)

const (
	v1 = "0123456789abcdef0123456789abcdef01234567"
	v2 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func TestParseMagnet(t *testing.T) {
	for link, want := range map[string]Torrent{
		"magnet:?xt=urn:btih:" + v1 + "&dn=Debian+13&tr=udp%3A%2F%2Ft": {Name: "Debian 13", V1: v1},
		"MAGNET:?xt=urn:btih:" + strings.ToUpper(v1):                   {V1: v1},
		"magnet:?xt=urn:btih:AERUKZ4JVPG66AJDIVTYTK6N54ASGRLH":         {V1: v1},
		"magnet:?xt=urn:btmh:1220" + v2:                                {V2: v2},
		"magnet:?xt=urn:btih:" + v1 + "&xt=urn:btmh:1220" + v2:         {V1: v1, V2: v2},
	} {
		if got, err := ParseMagnet(link); err != nil || got != want {
			t.Errorf("%s: %+v, %v", link, got, err)
		}
	}
	for _, link := range []string{
		"", "http://x/?xt=urn:btih:" + v1, "magnet:", "magnet:?dn=x", "magnet:?xt=urn:btih:123",
		"magnet:?xt=urn:btih:" + strings.Repeat("z", 40), "magnet:?xt=urn:btih:" + strings.Repeat("1", 32), "magnet:?xt=urn:btmh:1220" + v1,
	} {
		if got, err := ParseMagnet(link); err == nil {
			t.Errorf("%q accepted: %+v", link, got)
		}
	}
}

func TestParseTorrent(t *testing.T) {
	// Hashes computed apart, with sha1sum and sha256sum on the "info" dictionary.
	const one = "d6:lengthi1e4:name1:a12:piece lengthi1e6:pieces0:e"
	got, err := ParseTorrent([]byte("d8:announce3:udp4:info" + one + "e\n"))
	if err != nil || got != (Torrent{Name: "a", V1: "cfeccd0345067a0b89dc46ea72186a2cae439ae5"}) {
		t.Errorf("v1: %+v, %v", got, err)
	}
	const two = "d9:file treed1:ad0:d6:lengthi1eeee12:meta versioni2e4:name1:a12:piece lengthi1ee"
	got, err = ParseTorrent([]byte("d4:info" + two + "e"))
	if err != nil || got != (Torrent{Name: "a", V2: "bdad4e506fd1511774bd1f32dc6c0b9055ae3773b5d3a96fa7aefbd16081204b"}) {
		t.Errorf("v2: %+v, %v", got, err)
	}
	for _, bad := range []string{
		"", "<html>", "d", "de", "d4:info", "d4:infode", "d4:info" + one, "d4:info" + one + "exx", "d4:info99999999999:ae",
		"d4:info4:abcde", "d4:infod4:name", "d4:info" + strings.Repeat("l", 100000), "d4:infod1:ai1", "d-1:ae",
	} {
		if got, err := ParseTorrent([]byte(bad)); err == nil {
			t.Errorf("%.20q accepted: %+v", bad, got)
		}
	}
}

func FuzzParseTorrent(f *testing.F) {
	f.Add([]byte("d4:infod6:lengthi1e4:name1:a12:piece lengthi1e6:pieces0:ee"))
	f.Fuzz(func(_ *testing.T, b []byte) { _, _ = ParseTorrent(b) })
}
