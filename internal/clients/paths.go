package clients

import (
	"errors"
	"path"
	"path/filepath"
	"strings"
)

// Mapping says where Fret sees a folder of the client: in Docker, both often name it differently.
type Mapping struct {
	Client string `json:"client"` // folder as the client names it
	Local  string `json:"local"`  // same folder as Fret sees it
}

const maxMappings = 20

func cleanMappings(in []Mapping) ([]Mapping, error) {
	if len(in) > maxMappings {
		return nil, badInput("a client is limited to 20 folder mappings")
	}
	out := make([]Mapping, 0, len(in))
	seen := map[string]bool{}
	for _, m := range in {
		c, l := strings.TrimSpace(m.Client), strings.TrimSpace(m.Local)
		if c == "" && l == "" {
			continue
		}
		if !isAbsolute(c) || !filepath.IsAbs(l) {
			return nil, badInput("both folders of a mapping must be absolute paths")
		}
		c = slashed(c)
		if seen[c] {
			return nil, badInput("the client folder " + c + " is mapped twice")
		}
		seen[c] = true
		out = append(out, Mapping{Client: c, Local: filepath.Clean(l)})
	}
	return out, nil
}

// localPath translates a path of the client into the one Fret uses. The deepest mapping wins; a path
// under none is taken as is.
func localPath(mappings []Mapping, p string) (string, error) {
	if !isAbsolute(p) {
		return "", errors.New("the client gave no absolute path")
	}
	windows := isWindows(p)
	p = slashed(p)
	best, rest := -1, ""
	for i, m := range mappings {
		if best >= 0 && len(m.Client) <= len(mappings[best].Client) {
			continue
		}
		if r, ok := under(m.Client, p); ok {
			best, rest = i, r
		}
	}
	if best >= 0 {
		return filepath.Join(mappings[best].Local, filepath.FromSlash(rest)), nil
	}
	if windows != (filepath.Separator == '\\') {
		return "", errors.New("no mapping for this folder of the client: " + p)
	}
	return filepath.FromSlash(p), nil
}

// under returns what follows dir in p, on a folder boundary: /data does not hold /database.
func under(dir, p string) (string, bool) {
	if isWindows(dir) && len(p) >= len(dir) && strings.EqualFold(p[:len(dir)], dir) {
		dir = p[:len(dir)]
	}
	if p == dir {
		return "", true
	}
	return strings.CutPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// slashed cleans a path of the client, which may run on another system than Fret. A backslash is an
// ordinary character outside Windows.
func slashed(p string) string {
	if isWindows(p) {
		p = strings.ReplaceAll(p, `\`, "/")
		if strings.HasPrefix(p, "//") {
			return "/" + path.Clean(p)
		}
	}
	return path.Clean(p)
}

func isAbsolute(p string) bool { return strings.HasPrefix(p, "/") || isWindows(p) }

// isWindows recognises C:\folder, C:/folder and \\server\share.
func isWindows(p string) bool {
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return true
	}
	return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') &&
		(p[0] >= 'A' && p[0] <= 'Z' || p[0] >= 'a' && p[0] <= 'z')
}
