package queue

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/store/db"
)

// The aisles: named folders of the warehouse, with rules. A shipment sent without a folder goes to the
// first aisle with a rule matching one of its parcels. The choice is made once, for the whole shipment,
// when its first parcel leaves: a real name is known by then, and the volumes of an archive stay together.

const aislesKey = "aisles.settings"

// Aisle is a named destination in the warehouse. One matching rule is enough.
type Aisle struct {
	Name       string   `json:"name"`
	Dir        string   `json:"dir"`        // warehouse subfolder
	Extensions []string `json:"extensions"` // "mkv", without the dot
	Carriers   []string `json:"carriers"`   // carrier name (plugin), or domain of a direct link
	Words      []string `json:"words"`      // searched in the parcel and shipment names, any case
}

// AisleSettings are the aisles, in the order they are tried.
type AisleSettings struct {
	Aisles []Aisle `json:"aisles"`
}

const (
	maxAisles     = 50
	maxAisleRules = 50 // of each kind
	maxAisleName  = 60
	maxAisleRule  = 100
)

// clean normalises the aisles and checks them.
func (s AisleSettings) clean() (AisleSettings, error) {
	if len(s.Aisles) > maxAisles {
		return AisleSettings{}, &SettingsError{"50 aisles at most"}
	}
	out := AisleSettings{Aisles: make([]Aisle, 0, len(s.Aisles))}
	for _, a := range s.Aisles {
		a.Name = strings.TrimSpace(a.Name)
		if a.Name == "" || utf8.RuneCountInString(a.Name) > maxAisleName {
			return AisleSettings{}, &SettingsError{"the name of an aisle must be 1 to 60 characters long"}
		}
		if out.find(a.Name) != nil {
			return AisleSettings{}, &SettingsError{"two aisles have the same name: " + a.Name}
		}
		dir, err := SafeSubdir(a.Dir)
		if err != nil || dir == "" {
			return AisleSettings{}, &SettingsError{"the aisle " + a.Name + " needs a warehouse folder, without \"..\" nor absolute path"}
		}
		a.Dir = dir
		a.Extensions = cleanRules(a.Extensions, func(v string) string { return strings.TrimLeft(v, "*.") })
		a.Carriers = cleanRules(a.Carriers, func(v string) string { return strings.TrimPrefix(v, "www.") })
		a.Words = cleanRules(a.Words, func(v string) string { return v })
		for _, rules := range [][]string{a.Extensions, a.Carriers, a.Words} {
			if len(rules) > maxAisleRules {
				return AisleSettings{}, &SettingsError{"an aisle is limited to 50 rules of each kind"}
			}
			for _, r := range rules {
				if utf8.RuneCountInString(r) > maxAisleRule {
					return AisleSettings{}, &SettingsError{"a rule is limited to 100 characters"}
				}
			}
		}
		out.Aisles = append(out.Aisles, a)
	}
	return out, nil
}

// cleanRules lowers the rules and drops the empty and repeated ones.
func cleanRules(in []string, norm func(string) string) []string {
	out := []string{}
	for _, v := range in {
		v = strings.TrimSpace(norm(strings.ToLower(strings.TrimSpace(v))))
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// find returns the aisle of that name, any case.
func (s AisleSettings) find(name string) *Aisle {
	for i := range s.Aisles {
		if strings.EqualFold(s.Aisles[i].Name, strings.TrimSpace(name)) {
			return &s.Aisles[i]
		}
	}
	return nil
}

// choose returns the first aisle with a rule matching one of the parcels, nil if there is none.
func (s AisleSettings) choose(shipment string, files []db.File) *Aisle {
	shipment = strings.ToLower(shipment)
	for i, a := range s.Aisles {
		if slices.ContainsFunc(a.Words, func(w string) bool { return strings.Contains(shipment, w) }) ||
			slices.ContainsFunc(files, a.matches) {
			return &s.Aisles[i]
		}
	}
	return nil
}

// matches reports whether a rule of the aisle matches the parcel.
func (a Aisle) matches(f db.File) bool {
	name := strings.ToLower(f.Name)
	archive := archiveName(name)
	return slices.Contains(a.Carriers, strings.ToLower(f.Hoster)) ||
		slices.ContainsFunc(a.Extensions, func(e string) bool { return strings.HasSuffix(archive, "."+e) }) ||
		slices.ContainsFunc(a.Words, func(w string) bool { return strings.Contains(name, w) })
}

var (
	numberedVolume = regexp.MustCompile(`(\.[a-z0-9]+)\.\d{3}$`) // film.7z.001
	oldRarVolume   = regexp.MustCompile(`\.r\d{2}$`)             // film.r00
	oldZipVolume   = regexp.MustCompile(`\.z\d{2}$`)             // film.z01
)

// archiveName gives a volume the name of its archive: "film.7z.001" is film.7z, "film.r00" film.rar.
// The name is in lower case.
func archiveName(name string) string {
	name = numberedVolume.ReplaceAllString(name, "$1")
	name = oldRarVolume.ReplaceAllString(name, ".rar")
	return oldZipVolume.ReplaceAllString(name, ".zip")
}

// Aisles returns the aisles.
func (m *Manager) Aisles() AisleSettings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.aisles
}

// UpdateAisles replaces the aisles. Nothing already delivered or on its way moves.
func (m *Manager) UpdateAisles(ctx context.Context, s AisleSettings) (AisleSettings, error) {
	s, err := s.clean()
	if err != nil {
		return AisleSettings{}, err
	}
	if err := m.st.SaveJSON(ctx, aislesKey, s); err != nil {
		return AisleSettings{}, err
	}
	m.mu.Lock()
	m.aisles = s
	m.mu.Unlock()
	return s, nil
}

// sortPackage lets the rules choose the folder of a package, if they have not yet. f is its first file
// to leave, with its final name. inside names the files of a parcel that is a folder.
func (m *Manager) sortPackage(ctx context.Context, f db.File, inside ...string) error {
	aisles := m.Aisles()
	var chosen *Aisle
	sorted := false
	err := m.st.Tx(ctx, func(q *db.Queries) error {
		// Read again in the transaction: another parcel may have left at the same time.
		p, err := q.GetPackage(ctx, f.PackageID)
		if err != nil || p.AutoAisle == 0 {
			return err
		}
		sorted = true
		files, err := q.ListPackageFiles(ctx, p.ID)
		if err != nil {
			return err
		}
		for i := range files {
			if files[i].ID == f.ID {
				files[i].Name = f.Name // the final name, not saved yet
			}
		}
		for _, name := range inside {
			files = append(files, db.File{Name: name, Hoster: f.Hoster})
		}
		dir := ""
		if chosen = aisles.choose(p.Name, files); chosen != nil {
			dir = chosen.Dir
		}
		if err := q.SetPackageDir(ctx, db.SetPackageDirParams{DestDir: dir, ID: p.ID}); err != nil {
			return err
		}
		if chosen == nil {
			return nil
		}
		ev := msg("aisle", "Sorted into the aisle "+chosen.Name, "name", chosen.Name)
		return q.AddFileEvent(ctx, db.AddFileEventParams{
			FileID: f.ID, Status: string(core.StatusResolving), Message: ev.Text, Code: ev.Code, Args: ev.argsJSON(), CreatedAt: m.now().Unix(),
		})
	})
	if err != nil || !sorted {
		return err
	}
	if v, err := m.packageWithFiles(ctx, f.PackageID); err == nil {
		m.bus.Publish(EventPackageUpdated, v)
	}
	return nil
}
