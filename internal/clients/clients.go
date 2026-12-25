package clients

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/opalehq/fret/internal/events"
	"github.com/opalehq/fret/internal/secret"
	"github.com/opalehq/fret/internal/store"
	"github.com/opalehq/fret/internal/store/db"
)

// Event types published on the bus.
const (
	EventUpdated = "client.updated" // View: settings or status changed
	EventRemoved = "client.removed" // {id}
)

var (
	ErrNotFound      = errors.New("client not found")
	ErrUnknownDriver = errors.New("unknown client program")
	ErrInUse         = errors.New("the client still carries parcels")
)

// InputError reports invalid settings.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func badInput(msg string) error { return &InputError{msg} }

// Status is the state of the connection to a client. It is not stored: only the present one matters.
type Status string

const (
	StatusUnknown     Status = "unknown" // not reached yet
	StatusOK          Status = "ok"
	StatusUnreachable Status = "unreachable"
	StatusRefused     Status = "refused"     // wrong credentials
	StatusUnsupported Status = "unsupported" // too old, or another program
)

// View is a client as the API shows it: never its password or key.
type View struct {
	ID        int64      `json:"id"`
	Driver    string     `json:"driver"`
	Kind      Kind       `json:"kind"`
	Title     string     `json:"title"` // name of the program
	Label     string     `json:"label"`
	URL       string     `json:"url"`
	Login     string     `json:"login"`
	HasSecret bool       `json:"hasSecret"`
	Mappings  []Mapping  `json:"mappings"`
	Enabled   bool       `json:"enabled"`
	Status    Status     `json:"status"`
	Version   string     `json:"version"`
	Error     string     `json:"error"`
	CheckedAt *time.Time `json:"checkedAt"`

	// What the program offers inside a download.
	Priorities []FilePriority `json:"priorities"` // those a wanted file can have
	EditPeers  bool           `json:"editPeers"`  // peers can be added and banned
}

// Input creates or edits a client; nil fields are left unchanged.
type Input struct {
	Driver   string     `json:"driver"` // on creation only
	Label    *string    `json:"label"`
	URL      *string    `json:"url"`
	Login    *string    `json:"login"`
	Secret   *string    `json:"secret"`
	Mappings *[]Mapping `json:"mappings"`
	Enabled  *bool      `json:"enabled"`
}

type credentials struct {
	Login  string `json:"login,omitempty"`
	Secret string `json:"secret,omitempty"`
}

// Options configures the service. Zero delays take their default.
type Options struct {
	Store   *store.Store
	Box     *secret.Box
	Bus     *events.Bus
	Log     *slog.Logger
	Drivers []Driver

	Tick      time.Duration // how often to look for a client to read (default 500 ms)
	Busy      time.Duration // between two readings while someone needs them (default 2 s)
	Idle      time.Duration // between two readings otherwise (default 30 s)
	Retry     time.Duration // before trying a failing client again (default 10 s)
	GoneAfter time.Duration // how long a download must be missing to be gone (default 1 min)
	Settle    time.Duration // before a reading shows a change made by Fret (default 3 s)
	Timeout   time.Duration // of a request (default 15 s)
}

// Service manages the clients. It reads each one regularly and answers from its last reading.
type Service struct {
	o    Options
	poke chan struct{}
	wg   sync.WaitGroup

	mu    sync.Mutex
	links map[int64]*link
}

// link is the live side of a client. Editing the client replaces it, so that a reading under way with
// the old settings is dropped.
type link struct {
	row    db.Client
	creds  credentials
	maps   []Mapping
	driver Driver
	client Client // nil: unknown program or unreadable credentials

	status  Status
	version string
	err     string
	checked time.Time

	reading   bool
	next      time.Time // next reading
	wanted    time.Time // last time someone needed the downloads
	downloads map[string]Download
	readAt    time.Time            // start of the reading that gave downloads, zero when there is none
	touched   map[string]time.Time // changed by Fret: readings say nothing about it before this time
	missing   map[string]time.Time // first reading without a download that was looked up
}

// needed is how long a request keeps a client read often.
const needed = 15 * time.Second

// New loads the clients.
func New(ctx context.Context, o Options) (*Service, error) {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&o.Tick, 500*time.Millisecond)
	def(&o.Busy, 2*time.Second)
	def(&o.Idle, 30*time.Second)
	def(&o.Retry, 10*time.Second)
	def(&o.GoneAfter, time.Minute)
	def(&o.Settle, 3*time.Second)
	def(&o.Timeout, 15*time.Second)
	s := &Service{o: o, poke: make(chan struct{}, 1), links: map[int64]*link{}}
	rows, err := o.Store.ListClients(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		s.links[r.ID] = s.open(r)
	}
	return s, nil
}

// Drivers returns the programs Fret can drive.
func (s *Service) Drivers() []Driver { return s.o.Drivers }

func (s *Service) driver(name string) Driver {
	for _, d := range s.o.Drivers {
		if d.Name() == name {
			return d
		}
	}
	return nil
}

func (s *Service) open(r db.Client) *link {
	l := &link{
		row: r, status: StatusUnknown, driver: s.driver(r.Driver),
		touched: map[string]time.Time{}, missing: map[string]time.Time{},
	}
	if err := json.Unmarshal([]byte(r.Mappings), &l.maps); err != nil {
		s.o.Log.Error("unreadable folder mappings", "client", r.ID, "err", err)
	}
	raw, err := s.o.Box.Open(r.Credentials)
	if err == nil {
		err = json.Unmarshal(raw, &l.creds)
	}
	switch {
	case err != nil:
		l.status, l.err = StatusRefused, "unreadable credentials: the encryption key data/secret.key has changed"
	case l.driver == nil:
		l.status, l.err = StatusUnsupported, "this version of Fret does not know "+r.Driver
	default:
		l.client = l.driver.Open(Conn{URL: r.Url, Login: l.creds.Login, Secret: l.creds.Secret})
	}
	return l
}

func (l *link) view() View {
	v := View{
		ID: l.row.ID, Driver: l.row.Driver, Title: l.row.Driver, Label: l.row.Label, URL: l.row.Url,
		Login: l.creds.Login, HasSecret: l.creds.Secret != "", Mappings: l.maps, Enabled: l.row.Enabled == 1,
		Status: l.status, Version: l.version, Error: l.err,
	}
	if l.driver != nil {
		v.Kind, v.Title = l.driver.Kind(), l.driver.Title()
	}
	v.Priorities = []FilePriority{}
	if p, ok := l.client.(prioritizer); ok {
		v.Priorities = p.Priorities()
	} else if _, ok := l.client.(FileChooser); ok {
		v.Priorities = []FilePriority{FileNormal, FileHigh, FileMax}
	}
	_, v.EditPeers = l.client.(PeerEditor)
	if v.Mappings == nil {
		v.Mappings = []Mapping{}
	}
	if !l.checked.IsZero() {
		t := l.checked.UTC()
		v.CheckedAt = &t
	}
	return v
}

// List returns every client, the oldest first.
func (s *Service) List() []View {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]View, 0, len(s.links))
	for _, l := range s.links {
		out = append(out, l.view())
	}
	slices.SortFunc(out, func(a, b View) int { return int(a.ID - b.ID) })
	return out
}

// Get returns a client.
func (s *Service) Get(id int64) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.links[id]
	if !ok {
		return View{}, ErrNotFound
	}
	return l.view(), nil
}

// Create stores a client, then tries it. One that does not answer is stored all the same: its view
// says why.
func (s *Service) Create(ctx context.Context, in Input) (View, error) {
	if s.driver(in.Driver) == nil {
		return View{}, ErrUnknownDriver
	}
	r, c := db.Client{Driver: in.Driver, Mappings: "[]"}, credentials{}
	if in.URL == nil {
		return View{}, badInput("the address of the client is missing")
	}
	if err := in.apply(&r, &c); err != nil {
		return View{}, err
	}
	sealed, err := s.seal(c)
	if err != nil {
		return View{}, err
	}
	row, err := s.o.Store.CreateClient(ctx, db.CreateClientParams{
		Driver: r.Driver, Label: r.Label, Url: r.Url, Credentials: sealed, Mappings: r.Mappings,
		CreatedAt: time.Now().Unix(),
	})
	if err != nil {
		return View{}, err
	}
	s.mu.Lock()
	s.links[row.ID] = s.open(row)
	s.mu.Unlock()
	return s.Check(ctx, row.ID)
}

// Update edits a client, then tries it.
func (s *Service) Update(ctx context.Context, id int64, in Input) (View, error) {
	s.mu.Lock()
	old, ok := s.links[id]
	s.mu.Unlock()
	if !ok {
		return View{}, ErrNotFound
	}
	r, c := old.row, old.creds
	if err := in.apply(&r, &c); err != nil {
		return View{}, err
	}
	// The stored secret never goes to an address it was not typed for.
	if r.Url != old.row.Url && old.creds.Secret != "" && in.Secret == nil {
		return View{}, badInput("a new address comes with the password or key of the client")
	}
	var err error
	if in.Login != nil || in.Secret != nil {
		if r.Credentials, err = s.seal(c); err != nil {
			return View{}, err
		}
	}
	if err := s.o.Store.UpdateClient(ctx, db.UpdateClientParams{
		Label: r.Label, Url: r.Url, Credentials: r.Credentials, Mappings: r.Mappings, Enabled: r.Enabled, ID: id,
	}); err != nil {
		return View{}, err
	}
	s.mu.Lock()
	if _, ok := s.links[id]; !ok {
		s.mu.Unlock()
		return View{}, ErrNotFound // deleted meanwhile
	}
	l := s.open(r)
	s.links[id] = l
	if r.Enabled == 1 {
		s.mu.Unlock()
		return s.Check(ctx, id)
	}
	v := l.view()
	s.publish(l, true)
	return v, nil
}

func (in Input) apply(r *db.Client, c *credentials) error {
	if in.Label != nil {
		if r.Label = strings.TrimSpace(*in.Label); utf8.RuneCountInString(r.Label) > 60 {
			return badInput("the client name is limited to 60 characters")
		}
	}
	if in.URL != nil {
		u, err := url.Parse(strings.TrimSpace(*in.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return badInput("the address must look like http://host:port")
		}
		if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return badInput("the address holds no user name, parameter or fragment")
		}
		r.Url = strings.TrimRight(u.String(), "/")
	}
	if in.Login != nil {
		c.Login = strings.TrimSpace(*in.Login)
	}
	if in.Secret != nil {
		c.Secret = *in.Secret
	}
	if len(c.Login) > 256 || len(c.Secret) > 512 {
		return badInput("the user name, password or key is too long")
	}
	if in.Mappings != nil {
		maps, err := cleanMappings(*in.Mappings)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(maps)
		if err != nil {
			return err
		}
		r.Mappings = string(raw)
	}
	if in.Enabled != nil {
		r.Enabled = 0
		if *in.Enabled {
			r.Enabled = 1
		}
	}
	return nil
}

func (s *Service) seal(c credentials) ([]byte, error) {
	raw, err := json.Marshal(c) //nolint:gosec // serialised to be encrypted right after, never stored in clear
	if err != nil {
		return nil, err
	}
	return s.o.Box.Seal(raw)
}

// Delete forgets a client, unless it still carries parcels. What the client holds does not change.
func (s *Service) Delete(ctx context.Context, id int64) error {
	n, err := s.o.Store.DeleteUnusedClient(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		if _, err := s.o.Store.GetClient(ctx, id); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return ErrInUse
	}
	s.mu.Lock()
	delete(s.links, id)
	s.mu.Unlock()
	s.o.Bus.Publish(EventRemoved, map[string]int64{"id": id})
	return nil
}
