// Package queue is the dock: it sends files through the dock doors, follows their transport,
// sends them back to the queue when something goes wrong and publishes their progress.
//
// The database holds the reference state. The manager keeps running transfers (jobs) in memory
// and serialises every status change to follow core's state machine.
package queue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/events"
	"github.com/opalehq/fret/internal/store"
	"github.com/opalehq/fret/internal/store/db"
	"github.com/opalehq/fret/internal/transfer"
)

// Event types published on the bus.
const (
	EventPackageUpdated = "package.updated"   // PackageView
	EventPackageRemoved = "package.removed"   // {id}
	EventFileUpdated    = "file.updated"      // FileView
	EventFileRemoved    = "file.removed"      // {id, packageId}
	EventState          = "queue.state"       // State
	EventProgress       = "progress"          // ProgressEvent
	EventReordered      = "queue.reordered"   // {}: package order changed, reload the queue
	EventPackageStored  = "package.stored"    // {id}: the package left the dock for the warehouse
	EventCleaned        = "warehouse.cleaned" // {count}: old packages left the register, reload it
)

// Reasons a transfer stops, passed through context.Cause.
var (
	errPaused   = errors.New("put aside")
	errClosed   = errors.New("dock closed")
	errShutdown = errors.New("shutting down")
	errDeleted  = errors.New("file deleted")
)

// Errors returned to the API.
var (
	ErrNotFound      = errors.New("not found")
	ErrInvalidAction = errors.New("action not possible in this state")
	ErrNotStorable   = errors.New("the shipment still has parcels that are not delivered")
)

// Options configures the manager.
type Options struct {
	Store       *store.Store
	Bus         *events.Bus
	Log         *slog.Logger
	Client      *transfer.Client
	Resolver    Resolver   // plugins and accounts; direct links if nil
	DownloadDir string     // warehouse root
	Notifier    Notifier   // told when a shipment is over; nobody if nil
	Clients     Clients    // torrent and usenet clients; none if nil
	Forwarders  Forwarders // forwarders that download torrents; none if nil

	MinSegmentSize   int64         // minimum segment size (default 8 MiB)
	MaxAttempts      int64         // attempts before giving up (default 5)
	ClientInterval   time.Duration // how often the parcels entrusted to clients are looked at (default 1 s)
	ForwardInterval  time.Duration // how often a torrent is looked at in its forwarder (default 5 s)
	RetryBase        time.Duration // first delay before a retry, then doubled (default 10 s)
	RetryMax         time.Duration // maximum delay (default 10 min)
	MinWait          time.Duration // customs: minimum wait before presenting again (default 30 s)
	ProgressInterval time.Duration // progress event frequency (default 250 ms)
	PersistInterval  time.Duration // progress save frequency (default 3 s)
	Now              func() time.Time
}

// Manager is the dock.
type Manager struct {
	opts     Options
	resolver Resolver
	st       *store.Store
	bus      *events.Bus
	log      *slog.Logger
	root     string

	limiter *rate.Limiter
	wake    chan struct{}
	wg      sync.WaitGroup

	statusMu sync.Mutex // serialises status read-check-write

	// clientMu keeps a parcel from being handed to its client, followed and deleted at the same time.
	// Held during requests to the clients; taken before statusMu, never while holding it.
	clientMu  sync.Mutex
	forwardMu sync.Mutex    // the same for the torrents given to forwarders; never held with clientMu
	storeTurn chan struct{} // held while storing the files of a client

	unpackQueue chan unpackRequest

	mu             sync.Mutex
	settings       Settings
	effective      Effective // settings once the dock hours are applied
	unpackSettings UnpackSettings
	aisles         AisleSettings
	jobs           map[int64]*job
	reserved       map[string]int64 // final paths reserved by a running transfer
	busy           map[int64]int    // packages with an unpacking or a deletion under way: not to be forgotten
	stopping       bool
	speed          int64
	entrusted      map[int64]*entrusted // parcels carried by a client
	storings       map[int64]*storing   // parcels going from a client to the warehouse

	limits hostLimits
}

// job is a file occupying a dock door.
type job struct {
	fileID int64
	hoster string
	cancel context.CancelCauseFunc
	done   chan struct{}
	dl     atomic.Pointer[transfer.Job]

	saveMu sync.Mutex // one save of the segments at a time
	saved  bool       // the transfer is over and saved: the segments in the database are the worker's

	// progress, updated by the main loop only
	lastReceived int64
	speed        float64
}

// New creates the dock and loads its settings.
func New(ctx context.Context, o Options) (*Manager, error) {
	if o.MinSegmentSize <= 0 {
		o.MinSegmentSize = 8 << 20
	}
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = 5
	}
	if o.RetryBase <= 0 {
		o.RetryBase = 10 * time.Second
	}
	if o.RetryMax <= 0 {
		o.RetryMax = 10 * time.Minute
	}
	if o.MinWait <= 0 {
		o.MinWait = 30 * time.Second
	}
	if o.ProgressInterval <= 0 {
		o.ProgressInterval = 250 * time.Millisecond
	}
	if o.PersistInterval <= 0 {
		o.PersistInterval = 3 * time.Second
	}
	if o.ClientInterval <= 0 {
		o.ClientInterval = time.Second
	}
	if o.ForwardInterval <= 0 {
		o.ForwardInterval = 5 * time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	root, err := filepath.Abs(o.DownloadDir)
	if err != nil {
		return nil, err
	}
	s, err := loadSettings(ctx, o.Store.Queries)
	if err != nil {
		return nil, err
	}
	us := DefaultUnpackSettings
	if _, err := o.Store.LoadJSON(ctx, unpackSettingsKey, &us); err != nil {
		return nil, err
	}
	if us.Passwords == nil {
		us.Passwords = []string{}
	}
	aisles := AisleSettings{Aisles: []Aisle{}}
	if _, err := o.Store.LoadJSON(ctx, aislesKey, &aisles); err != nil {
		return nil, err
	}
	m := &Manager{
		opts: o, st: o.Store, bus: o.Bus, log: o.Log, root: root, resolver: o.Resolver,
		unpackQueue: make(chan unpackRequest, 256), unpackSettings: us, aisles: aisles,
		limiter:  rate.NewLimiter(rate.Inf, transfer.LimiterBurst),
		wake:     make(chan struct{}, 1),
		settings: s,
		jobs:     make(map[int64]*job),
		reserved: make(map[string]int64),
		busy:     make(map[int64]int),

		entrusted: make(map[int64]*entrusted),
		storings:  make(map[int64]*storing),
		storeTurn: make(chan struct{}, 1),
	}
	if m.resolver == nil {
		m.resolver = directResolver{}
	}
	m.effective = s.Evaluate(m.now())
	m.applyLimit(m.effective.SpeedLimit)
	return m, nil
}

func (m *Manager) now() time.Time { return m.opts.Now() }

func (m *Manager) applyLimit(limit int64) {
	if limit <= 0 {
		m.limiter.SetLimit(rate.Inf)
		return
	}
	m.limiter.SetLimit(rate.Limit(limit))
	m.limiter.SetBurst(int(max(limit/4, transfer.LimiterBurst)))
}

// Wake asks the scheduler to check whether files can leave.
func (m *Manager) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Run runs the dock until ctx is cancelled, then stops the transfers cleanly.
func (m *Manager) Run(ctx context.Context) error {
	if err := m.recoverState(ctx); err != nil {
		if ctx.Err() != nil {
			return nil // stop requested during startup
		}
		return fmt.Errorf("recovering the queue state: %w", err)
	}

	// Unpacker: one archive at a time, next to the transfers. It stops with the dock.
	unpackCtx, stopUnpack := context.WithCancel(ctx)
	unpackDone := make(chan struct{})
	go func() {
		m.runUnpacker(unpackCtx)
		close(unpackDone)
	}()
	defer func() {
		stopUnpack()
		<-unpackDone
	}()
	m.scanUnpack(ctx)

	// Parcels entrusted to clients: apart from the doors, a slow client must not hold the dock up.
	clientsDone := make(chan struct{})
	go func() {
		m.runClients(ctx)
		close(clientsDone)
	}()
	defer func() { <-clientsDone }()
	forwardersDone := make(chan struct{})
	go func() {
		m.runForwarders(ctx)
		close(forwardersDone)
	}()
	defer func() { <-forwardersDone }()

	tick := time.NewTicker(time.Second)
	progress := time.NewTicker(m.opts.ProgressInterval)
	persist := time.NewTicker(m.opts.PersistInterval)
	storing := time.NewTicker(time.Minute)
	defer tick.Stop()
	defer progress.Stop()
	defer persist.Stop()
	defer storing.Stop()

	m.storeDue(ctx)
	m.forgetDue(ctx)
	m.schedule(ctx)
	for {
		select {
		case <-ctx.Done():
			m.shutdown()
			return nil
		case <-m.wake:
			m.schedule(ctx)
		case <-tick.C:
			m.applySchedule()
			m.releaseRetries(ctx)
			m.schedule(ctx)
			m.notifySettled(ctx)
		case <-progress.C:
			m.publishProgress()
		case <-persist.C:
			m.persistAll(ctx)
		case <-storing.C:
			m.storeDue(ctx)
			m.forgetDue(ctx)
		}
	}
}

// recoverState sends back to the queue what was running when Fret stopped or crashed.
func (m *Manager) recoverState(ctx context.Context) error {
	files, err := m.st.ListFilesByStatus(ctx, []string{
		string(core.StatusResolving), string(core.StatusWaiting), string(core.StatusDownloading),
		string(core.StatusVerifying), string(core.StatusExtracting),
	})
	if err != nil {
		return err
	}
	for _, f := range files {
		if (f.ClientID > 0 || f.AccountID > 0) && core.Status(f.Status) == core.StatusDownloading {
			continue // its client, or its forwarder, went on without Fret
		}
		switch core.Status(f.Status) {
		case core.StatusVerifying, core.StatusExtracting:
			stored := f.ClientID == 0 || f.Placed != "" // otherwise, what is there is not this parcel
			if final, err := m.finalPath(ctx, f); err == nil && stored && fileExists(final) {
				saved := m.forceStatus(ctx, f, core.StatusFinished, msg("recovered_delivered", "Delivered (inspection completed after restart)"))
				// A parcel being unpacked was already logged when it was delivered.
				if saved && core.Status(f.Status) == core.StatusVerifying {
					if err := logDelivery(ctx, m.st.Queries, f, m.now().Unix()); err != nil {
						m.log.Error("logging a delivery", "file", f.ID, "err", err)
					}
				}
				continue
			}
		}
		m.forceStatus(ctx, f, core.StatusQueued, msg("requeued_restart", "Back at the dock after Fret stopped"))
	}
	if len(files) > 0 {
		m.log.Info("files sent back to the queue after restart", "count", len(files))
	}
	return nil
}

// forceStatus writes a status without checking the transition: reserved for startup recovery.
// It returns false if the status could not be saved.
func (m *Manager) forceStatus(ctx context.Context, f db.File, to core.Status, ev Msg) bool {
	now := m.now().Unix()
	if err := m.st.SetFileStatus(ctx, db.SetFileStatusParams{
		Status: string(to), Error: "", Attempts: f.Attempts, WaitUntil: 0, UpdatedAt: now, ID: f.ID,
	}); err != nil {
		m.log.Error("recovering a file", "file", f.ID, "err", err)
		return false
	}
	_ = m.st.AddFileEvent(ctx, db.AddFileEventParams{FileID: f.ID, Status: string(to), Message: ev.Text, Code: ev.Code, Args: ev.argsJSON(), CreatedAt: now})
	return true
}

// schedule sends queued files off while dock doors are free.
// Only called from Run's loop: a single scheduling pass at a time.
// Locking rule: never call transition while holding m.mu (it takes it again to publish).
func (m *Manager) schedule(ctx context.Context) {
	m.mu.Lock()
	free := m.settings.Slots - len(m.jobs)
	eff := m.effective
	if m.stopping || !eff.Open || free <= 0 {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()

	// More candidates than free doors: some carriers limit simultaneous departures
	// (1fichier without a subscription: one), their files then wait their turn without blocking the others.
	allowNight := int64(0)
	if eff.Night {
		allowNight = 1
	}
	files, err := m.st.NextQueuedFiles(ctx, db.NextQueuedFilesParams{AllowNight: allowNight, MaxFiles: int64(free*4 + 20)})
	if err != nil {
		m.log.Error("reading the queue", "err", err)
		return
	}
	m.mu.Lock()
	perHoster := map[string]int{}
	for _, j := range m.jobs {
		perHoster[j.hoster]++
	}
	m.mu.Unlock()
	limits := map[string]int{}
	started := 0
	for _, f := range files {
		if started >= free {
			break
		}
		limit, known := limits[f.Hoster]
		if !known {
			limit = m.resolver.SlotLimit(ctx, f.Hoster)
			limits[f.Hoster] = limit
		}
		if limit > 0 && perHoster[f.Hoster] >= limit {
			continue
		}
		perHoster[f.Hoster]++
		// The transfer is registered before the status changes: a pause requested in between
		// cancels its context, and the worker handles it as soon as it starts.
		jctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
		j := &job{fileID: f.ID, hoster: f.Hoster, cancel: cancel, done: make(chan struct{}), lastReceived: f.Received}
		m.mu.Lock()
		m.jobs[f.ID] = j
		m.mu.Unlock()

		if err := m.transition(ctx, f.ID, core.StatusResolving, msg("taken", "Picked up"), update{}); err != nil {
			m.log.Warn("file departure", "file", f.ID, "err", err)
			m.mu.Lock()
			delete(m.jobs, f.ID)
			m.mu.Unlock()
			cancel(nil)
			close(j.done)
			continue
		}
		m.wg.Go(func() { m.work(jctx, j) })
		started++
	}
	if started > 0 {
		m.mu.Lock()
		m.publishStateLocked()
		m.mu.Unlock()
	}
}

// releaseRetries sends retries and customs waits that are due back to the queue.
func (m *Manager) releaseRetries(ctx context.Context) {
	now := m.now().Unix()
	ids, err := m.st.ReleaseDueRetries(ctx, db.ReleaseDueRetriesParams{UpdatedAt: now, WaitUntil: now})
	if err != nil {
		m.log.Error("releasing retries", "err", err)
		return
	}
	for _, id := range ids {
		ev := msg("presented_again", "Presented again")
		_ = m.st.AddFileEvent(ctx, db.AddFileEventParams{FileID: id, Status: string(core.StatusQueued), Message: ev.Text, Code: ev.Code, CreatedAt: now})
		m.publishFile(ctx, id)
	}
}

// shutdown stops every transfer; they save their progress and go back to the queue.
func (m *Manager) shutdown() {
	m.mu.Lock()
	m.stopping = true
	for _, j := range m.jobs {
		j.cancel(errShutdown)
	}
	for _, s := range m.storings {
		s.cancel(errShutdown)
	}
	m.mu.Unlock()
	m.wg.Wait()
}

// update groups the fields changed along with a status.
type update struct {
	Error     string
	Attempts  *int64
	WaitUntil int64
	Delivered bool // the parcel has just arrived: it goes into the delivery log
}

// transition changes a file's status if the state machine allows it, records the step in
// the history and publishes the updated file.
func (m *Manager) transition(ctx context.Context, id int64, to core.Status, ev Msg, u update) error {
	m.statusMu.Lock()
	defer m.statusMu.Unlock()

	f, err := m.st.GetFile(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := core.Transition(core.Status(f.Status), to); err != nil {
		return err
	}
	attempts := f.Attempts
	if u.Attempts != nil {
		attempts = *u.Attempts
	}
	now := m.now().Unix()
	err = m.st.Tx(ctx, func(q *db.Queries) error {
		if err := q.SetFileStatus(ctx, db.SetFileStatusParams{
			Status: string(to), Error: u.Error, Attempts: attempts, WaitUntil: u.WaitUntil, UpdatedAt: now, ID: id,
		}); err != nil {
			return err
		}
		if to == core.StatusQueued && settled(f) {
			// Sent back to the dock: how it ends this time is news.
			if err := q.SetPackageNotify(ctx, db.SetPackageNotifyParams{Notify: 1, ID: f.PackageID}); err != nil {
				return err
			}
		}
		if u.Delivered {
			if err := logDelivery(ctx, q, f, now); err != nil {
				return err
			}
		}
		return q.AddFileEvent(ctx, db.AddFileEventParams{FileID: id, Status: string(to), Message: ev.Text, Code: ev.Code, Args: ev.argsJSON(), CreatedAt: now})
	})
	if err != nil {
		return err
	}
	m.publishFile(ctx, id)
	return nil
}

// publishFile publishes a file's current state, with its in-memory progress while in transit.
func (m *Manager) publishFile(ctx context.Context, id int64) {
	f, err := m.st.GetFile(ctx, id)
	if err != nil {
		return
	}
	m.bus.Publish(EventFileUpdated, m.liveFileView(f))
}

func (m *Manager) liveFileView(f db.File) FileView {
	v := fileView(f)
	m.mu.Lock()
	defer m.mu.Unlock()
	if j, ok := m.jobs[f.ID]; ok {
		if dl := j.dl.Load(); dl != nil {
			v.Received = dl.Received()
		}
		v.Speed = int64(j.speed)
	}
	if e, ok := m.entrusted[f.ID]; ok && v.Status == core.StatusDownloading {
		v.Received, v.Speed = e.received, e.speed
	}
	return v
}

func (m *Manager) publishStateLocked() {
	m.bus.Publish(EventState, State{Settings: m.settings, Effective: m.effective, Active: len(m.jobs), Speed: m.speed})
}

// applySchedule re-evaluates the dock hours: closing (running transfers go back to the queue),
// slot gauge, night slot. Does nothing if nothing changed.
func (m *Manager) applySchedule() {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.settings.Evaluate(m.now())
	if e == m.effective {
		return
	}
	if m.effective.Open && !e.Open {
		for _, j := range m.jobs {
			j.cancel(errClosed)
		}
	}
	if e.SpeedLimit != m.effective.SpeedLimit {
		m.applyLimit(e.SpeedLimit)
	}
	m.effective = e
	m.publishStateLocked()
	m.Wake()
}

// publishProgress computes each transfer's speed (moving average) and publishes progress.
func (m *Manager) publishProgress() {
	m.mu.Lock()
	defer m.mu.Unlock()
	carried := m.entrustedProgress()
	if len(m.jobs) == 0 && len(carried) == 0 {
		if m.speed != 0 {
			m.speed = 0
			m.bus.Publish(EventProgress, ProgressEvent{Files: []Progress{}})
		}
		return
	}
	dt := m.opts.ProgressInterval.Seconds()
	ev := ProgressEvent{Files: make([]Progress, 0, len(m.jobs))}
	for _, j := range m.jobs {
		dl := j.dl.Load()
		if dl == nil {
			continue
		}
		received := dl.Received()
		inst := float64(received-j.lastReceived) / dt
		j.lastReceived = received
		j.speed = 0.25*inst + 0.75*j.speed
		if j.speed < 1 {
			j.speed = 0
		}
		ev.Files = append(ev.Files, Progress{ID: j.fileID, Received: received, Size: dl.Size, Speed: int64(math.Round(j.speed))})
		ev.Speed += int64(math.Round(j.speed))
	}
	m.speed = ev.Speed // what goes through the doors: the gauge does not hold the clients
	ev.Files = append(ev.Files, carried...)
	if len(ev.Files) > 0 {
		m.bus.Publish(EventProgress, ev)
	}
}

// persistAll saves the progress of every running transfer.
func (m *Manager) persistAll(ctx context.Context) {
	m.mu.Lock()
	jobs := make([]*job, 0, len(m.jobs))
	for _, j := range m.jobs {
		jobs = append(jobs, j)
	}
	m.mu.Unlock()
	for _, j := range jobs {
		m.persist(ctx, j, false)
	}
}

// persist saves the segments of a transfer, all at once: a split changes two of them. The worker
// passes last when the transfer is over, and nothing is written after that.
func (m *Manager) persist(ctx context.Context, j *job, last bool) {
	j.saveMu.Lock()
	defer j.saveMu.Unlock()
	if j.saved {
		return
	}
	j.saved = last
	dl := j.dl.Load()
	if dl == nil {
		return
	}
	// Only what is on disk is saved: after a power cut, a saved count ahead of the data would
	// leave a hole in the file that the resume never fills.
	segs, err := dl.Checkpoint()
	if err != nil {
		m.log.Warn("flushing the file before saving progress", "file", j.fileID, "err", err)
		return
	}
	var total int64
	for _, s := range segs {
		total += s.Received
	}
	now := m.now().Unix()
	err = m.st.Tx(ctx, func(q *db.Queries) error {
		if err := saveSegments(ctx, q, j.fileID, segs); err != nil {
			return err
		}
		return q.SetFileReceived(ctx, db.SetFileReceivedParams{Received: total, UpdatedAt: now, ID: j.fileID})
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		m.log.Warn("saving progress", "file", j.fileID, "err", err)
	}
}

// saveSegments replaces the saved segments of a file.
func saveSegments(ctx context.Context, q *db.Queries, id int64, segs []transfer.Segment) error {
	if err := q.DeleteSegments(ctx, id); err != nil {
		return err
	}
	for i, s := range segs {
		if err := q.InsertSegment(ctx, db.InsertSegmentParams{FileID: id, Idx: int64(i), Start: s.Start, End: s.End, Received: s.Received}); err != nil {
			return err
		}
	}
	return nil
}

// finalPath returns a file's delivery path in the warehouse.
func (m *Manager) finalPath(ctx context.Context, f db.File) (string, error) {
	if f.Name == "" {
		return "", errors.New("unknown name")
	}
	p, err := m.st.GetPackage(ctx, f.PackageID)
	if err != nil {
		return "", err
	}
	if p.AutoAisle == 1 {
		return "", errors.New("aisle not chosen yet")
	}
	path := filepath.Join(m.root, filepath.FromSlash(p.DestDir), filepath.FromSlash(f.Subdir), f.Name)
	if !within(m.root, path) {
		return "", errors.New("path outside the warehouse")
	}
	return path, nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
