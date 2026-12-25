package webshare

import "crypto/md5" //nolint:gosec // digest imposed by the API

// md5Crypt is the MD5-based crypt(3) of FreeBSD ("$1$salt$hash"), which Webshare applies to
// passwords before SHA-1.
func md5Crypt(password, salt []byte) string {
	const magic, alphabet = "$1$", "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	if len(salt) > 8 {
		salt = salt[:8]
	}
	sum := func(parts ...[]byte) []byte {
		h := md5.New() //nolint:gosec // imposed by the API
		for _, p := range parts {
			h.Write(p)
		}
		return h.Sum(nil)
	}

	inner := sum(password, salt, password)
	first := [][]byte{password, []byte(magic), salt}
	for n := len(password); n > 0; n -= md5.Size {
		first = append(first, inner[:min(n, md5.Size)])
	}
	for n := len(password); n > 0; n >>= 1 {
		if n&1 == 1 {
			first = append(first, []byte{0})
		} else {
			first = append(first, password[:1])
		}
	}
	d := sum(first...)

	for i := range 1000 {
		var parts [][]byte
		a, b := d, password
		if i&1 == 1 {
			a, b = password, d
		}
		parts = append(parts, a)
		if i%3 != 0 {
			parts = append(parts, salt)
		}
		if i%7 != 0 {
			parts = append(parts, password)
		}
		d = sum(append(parts, b)...)
	}

	out := append([]byte(magic), salt...)
	out = append(out, '$')
	encode := func(v uint, n int) {
		for range n {
			out = append(out, alphabet[v&0x3f])
			v >>= 6
		}
	}
	for _, t := range [][3]int{{0, 6, 12}, {1, 7, 13}, {2, 8, 14}, {3, 9, 15}, {4, 10, 5}} {
		encode(uint(d[t[0]])<<16|uint(d[t[1]])<<8|uint(d[t[2]]), 4)
	}
	encode(uint(d[11]), 2)
	return string(out)
}
