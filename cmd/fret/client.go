package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/queue"
)

// apiClient talks to a running Fret: FRET_URL (default http://localhost:8080) and FRET_TOKEN (API token).
type apiClient struct {
	base  string
	token string
	http  *http.Client
}

func newAPIClient() *apiClient {
	base := strings.TrimRight(os.Getenv("FRET_URL"), "/")
	if base == "" {
		base = "http://localhost:8080"
	}
	return &apiClient{base: base, token: os.Getenv("FRET_TOKEN"), http: &http.Client{Timeout: 15 * time.Second}}
}

func (c *apiClient) do(method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, c.base+"/api/v1"+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("no answer from Fret at %s (FRET_URL): %w", c.base, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e struct {
			Error struct{ Message string } `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if resp.StatusCode == http.StatusUnauthorized {
			return errors.New("access denied: create a token in Settings › API tokens, then export FRET_TOKEN")
		}
		if e.Error.Message != "" {
			return errors.New(e.Error.Message)
		}
		return fmt.Errorf("error %s", resp.Status)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// isDownloadFile tells a .torrent or a .nzb of this machine from a link to one.
func isDownloadFile(arg string) bool {
	ext := strings.ToLower(filepath.Ext(arg))
	return (ext == ".torrent" || ext == ".nzb") && !strings.Contains(arg, "://") && !strings.HasPrefix(arg, "magnet:")
}

// cmdAdd: fret add [options] <link or file>… (or "-" to read links from standard input).
func cmdAdd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "shipment name")
	dir := fs.String("dir", "", "warehouse subfolder (\".\" for the root)")
	aisle := fs.String("aisle", "", "aisle, by its name")
	priority := fs.String("priority", "standard", "priority: express | standard | night")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: fret add [options] <link or file>…   (\"-\" reads links from standard input)")
		fmt.Fprintln(stderr, "A link may be a magnet, a file a .torrent or a .nzb.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	links := fs.Args()
	if len(links) == 1 && links[0] == "-" {
		links = nil
		sc := bufio.NewScanner(stdin)
		for sc.Scan() {
			links = append(links, sc.Text())
		}
	}
	var files []queue.NewFile
	rest := links[:0:0]
	for _, l := range links {
		if !isDownloadFile(l) {
			rest = append(rest, l)
			continue
		}
		data, err := os.ReadFile(l) //nolint:gosec // a file the user names
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		files = append(files, queue.NewFile{Name: filepath.Base(l), Data: data})
	}
	links = rest
	if len(links)+len(files) == 0 {
		fs.Usage()
		return 2
	}

	var pkg queue.PackageView
	err := newAPIClient().do(http.MethodPost, "/packages", queue.NewPackage{
		Name: *name, Links: links, Files: files, Dir: *dir, Aisle: *aisle, Priority: core.Priority(*priority),
	}, &pkg)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	fmt.Fprintf(stdout, "Shipment \"%s\": %s\n", shipmentName(pkg), parcels(len(pkg.Files)))
	for _, f := range pkg.Files {
		note := "at the dock"
		if f.Status == core.StatusDuplicate {
			note = lowerFirst(f.Error)
		}
		name := f.Name
		if name == "" {
			name = "unnamed torrent" // a magnet may not say its name
		}
		fmt.Fprintf(stdout, "  %s  %s  (%s)\n", f.Number, name, note)
	}
	return 0
}

// statusLabels uses the English wording of docs/reference/statuses.md.
var statusLabels = map[core.Status]string{
	core.StatusQueued:      "At the dock",
	core.StatusResolving:   "Picked up",
	core.StatusWaiting:     "Held at customs",
	core.StatusDownloading: "In transit",
	core.StatusRetrying:    "Missed delivery",
	core.StatusPaused:      "Held at the dock",
	core.StatusVerifying:   "Inspection on arrival",
	core.StatusExtracting:  "Unpacking",
	core.StatusFinished:    "Delivered",
	core.StatusOffline:     "Return to sender",
	core.StatusCorrupted:   "Damaged parcel",
	core.StatusDuplicate:   "Already in the warehouse",
}

// cmdStatus: fret status, state of the dock and its parcels.
func cmdStatus(stdout, stderr io.Writer) int {
	var snap queue.Snapshot
	if err := newAPIClient().do(http.MethodGet, "/queue", nil, &snap); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	st := snap.State
	open := "OPEN"
	if !st.Effective.Open {
		open = "CLOSED"
	}
	limit := "unlimited"
	if st.Effective.SpeedLimit > 0 {
		limit = humanBytes(st.Effective.SpeedLimit) + "/s"
	}
	fmt.Fprintf(stdout, "DOCK %s · doors %d/%d · %s/s · gauge %s\n\n",
		open, st.Active, st.Settings.Slots, humanBytes(st.Speed), limit)

	if len(snap.Packages) == 0 {
		fmt.Fprintln(stdout, "Empty dock.")
		return 0
	}
	// Widths computed in characters (not bytes) so accents do not shift them.
	type row struct{ number, status, progress, size, name string }
	var rows [][]row
	w := row{}
	for _, p := range snap.Packages {
		var rs []row
		for _, f := range p.Files {
			progress := "-"
			if f.Size > 0 {
				progress = fmt.Sprintf("%.0f%%", float64(f.Received)*100/float64(f.Size))
			}
			r := row{f.Number, statusLabels[f.Status], progress, sizeLabel(f.Size), f.Name}
			w.number = longest(w.number, r.number)
			w.status = longest(w.status, r.status)
			w.progress = longest(w.progress, r.progress)
			w.size = longest(w.size, r.size)
			rs = append(rs, r)
		}
		rows = append(rows, rs)
	}
	for i, p := range snap.Packages {
		fmt.Fprintln(stdout, shipmentName(p))
		for _, r := range rows[i] {
			fmt.Fprintf(stdout, "  %s  %s  %s  %s  %s\n",
				pad(r.number, w.number), pad(r.status, w.status), padLeft(r.progress, w.progress), padLeft(r.size, w.size), r.name)
		}
	}
	return 0
}

func longest(a, b string) string {
	if utf8.RuneCountInString(b) > utf8.RuneCountInString(a) {
		return b
	}
	return a
}

func pad(s, width string) string {
	return s + strings.Repeat(" ", utf8.RuneCountInString(width)-utf8.RuneCountInString(s))
}

func padLeft(s, width string) string {
	return strings.Repeat(" ", utf8.RuneCountInString(width)-utf8.RuneCountInString(s)) + s
}

func sizeLabel(n int64) string {
	if n < 0 {
		return "?"
	}
	return humanBytes(n)
}

// humanBytes formats a size in decimal units: "1.4 GB".
func humanBytes(n int64) string {
	units := []string{"B", "kB", "MB", "GB", "TB"}
	v := float64(n)
	i := 0
	for v >= 1000 && i < len(units)-1 {
		v /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d %s", n, units[0])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

// shipmentName is the name of a shipment as the command line shows it: an unnamed shipment of
// several parcels is "Shipment of N parcels".
func shipmentName(p queue.PackageView) string {
	if p.Name != "" {
		return p.Name
	}
	return "Shipment of " + parcels(len(p.Files))
}

// lowerFirst lowers only the first letter of a server message, so that it reads inside parentheses
// while parcel numbers keep their form ("already at the dock as FR-0007").
func lowerFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToLower(r)) + s[size:]
}

// parcels counts parcels in English: "1 parcel", "0 parcels", "3 parcels".
func parcels(n int) string {
	if n == 1 {
		return "1 parcel"
	}
	return fmt.Sprintf("%d parcels", n)
}
