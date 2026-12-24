// Package notify tells the user about their shipments through ntfy and a webhook, and S.O.K Server about
// the files to sort. Messages wait in the
// database until the service takes them, so they survive a restart.
package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/secret"
	"github.com/opalehq/fret/internal/store"
	"github.com/opalehq/fret/internal/store/db"
)

const (
	settingsKey = "notify.settings"
	defaultNtfy = "https://ntfy.sh"

	sendTimeout = 10 * time.Second
	checkEvery  = 15 * time.Second
	retryBase   = 30 * time.Second // then doubled
	retryMax    = time.Hour
	giveUpAfter = 24 * time.Hour
)

// Target is a service that receives the messages.
type Target string

const (
	Ntfy    Target = "ntfy"
	Webhook Target = "webhook"
	SOK     Target = "sok" // S.O.K Server, which sorts what was delivered
)

// config is what the database keeps, encrypted as a whole: a webhook address can be a secret too.
type config struct {
	Lang    string `json:"lang"`
	Ntfy    ntfy   `json:"ntfy"`
	Webhook hook   `json:"webhook"`
	SOK     hook   `json:"sok"` // the address of the server, and its sort key as the token
}

type ntfy struct {
	Server string `json:"server"`
	Topic  string `json:"topic"` // empty: off
	Token  string `json:"token"`
}

type hook struct {
	URL   string `json:"url"` // empty: off
	Token string `json:"token"`
}

// Settings is what the API shows: never a token.
type Settings struct {
	Lang    string          `json:"lang"` // language of the messages
	Ntfy    NtfySettings    `json:"ntfy"`
	Webhook WebhookSettings `json:"webhook"`
	SOK     SOKSettings     `json:"sok"`
}

type NtfySettings struct {
	Server   string `json:"server"`
	Topic    string `json:"topic"`
	HasToken bool   `json:"hasToken"`
}

type WebhookSettings struct {
	URL      string `json:"url"`
	HasToken bool   `json:"hasToken"`
}

type SOKSettings struct {
	URL    string `json:"url"`
	HasKey bool   `json:"hasKey"`
}

// Input edits the settings. A nil token keeps the saved one, as long as the server stays the same.
type Input struct {
	Lang string `json:"lang"`
	Ntfy struct {
		Server string  `json:"server"`
		Topic  string  `json:"topic"`
		Token  *string `json:"token"`
	} `json:"ntfy"`
	Webhook struct {
		URL   string  `json:"url"`
		Token *string `json:"token"`
	} `json:"webhook"`
	SOK struct {
		URL string  `json:"url"`
		Key *string `json:"key"`
	} `json:"sok"`
}

// InputError is a refused setting.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// Service keeps the settings and sends the messages.
type Service struct {
	st        *store.Store
	box       *secret.Box
	log       *slog.Logger
	client    *http.Client
	userAgent string
	now       func() time.Time
	wake      chan struct{}

	saveMu sync.Mutex // one Update at a time
	mu     sync.Mutex // guards cfg only, never held during a query: Enqueue runs in a transaction
	cfg    config
}

// New loads the settings.
func New(ctx context.Context, st *store.Store, box *secret.Box, log *slog.Logger, userAgent string) (*Service, error) {
	s := &Service{
		st: st, box: box, log: log, userAgent: userAgent, now: time.Now, wake: make(chan struct{}, 1),
		cfg:    config{Lang: "en", Ntfy: ntfy{Server: defaultNtfy}},
		client: &http.Client{Timeout: sendTimeout, Transport: noRedirect{http.DefaultTransport}},
	}
	var sealed []byte
	found, err := st.LoadJSON(ctx, settingsKey, &sealed)
	if err != nil || !found {
		return s, err
	}
	plain, err := box.Open(sealed)
	if err == nil {
		err = json.Unmarshal(plain, &s.cfg)
	}
	if err != nil {
		// Another secret.key: like the accounts, the settings only have to be entered again.
		log.Warn("the notification settings cannot be read, enter them again", "err", err)
	}
	return s, nil
}

// noRedirect hides where a redirect leads, so that the client does not follow it: the POST would become
// a GET. The answer is reported as it is, "HTTP 301".
type noRedirect struct{ http.RoundTripper }

func (t noRedirect) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.RoundTripper.RoundTrip(r)
	if err == nil {
		resp.Header.Del("Location")
	}
	return resp, err
}

func (s *Service) config() config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Settings returns the settings, without the tokens.
func (s *Service) Settings() Settings {
	c := s.config()
	return Settings{
		Lang:    c.Lang,
		Ntfy:    NtfySettings{Server: c.Ntfy.Server, Topic: c.Ntfy.Topic, HasToken: c.Ntfy.Token != ""},
		Webhook: WebhookSettings{URL: c.Webhook.URL, HasToken: c.Webhook.Token != ""},
		SOK:     SOKSettings{URL: c.SOK.URL, HasKey: c.SOK.Token != ""},
	}
}

var topicRe = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

// Update stores the settings.
func (s *Service) Update(ctx context.Context, in Input) (Settings, error) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	old := s.config()
	c := config{Lang: in.Lang}
	if c.Lang == "" {
		c.Lang = "en"
	}
	if _, ok := texts[c.Lang]; !ok {
		return Settings{}, &InputError{"unknown language"}
	}

	c.Ntfy.Topic = strings.TrimSpace(in.Ntfy.Topic)
	if c.Ntfy.Topic != "" && !topicRe.MatchString(c.Ntfy.Topic) {
		return Settings{}, &InputError{"an ntfy topic has 1 to 64 letters, digits, - or _"}
	}
	c.Ntfy.Server = strings.TrimRight(strings.TrimSpace(in.Ntfy.Server), "/")
	if c.Ntfy.Server == "" {
		c.Ntfy.Server = defaultNtfy
	}
	if err := checkURL(c.Ntfy.Server); err != nil {
		return Settings{}, err
	}
	c.Webhook.URL = strings.TrimSpace(in.Webhook.URL)
	if c.Webhook.URL != "" {
		if err := checkURL(c.Webhook.URL); err != nil {
			return Settings{}, err
		}
	}
	c.SOK.URL = strings.TrimRight(strings.TrimSpace(in.SOK.URL), "/")
	if c.SOK.URL != "" {
		if err := checkURL(c.SOK.URL); err != nil {
			return Settings{}, err
		}
	}
	var err error
	if c.Ntfy.Token, err = token(in.Ntfy.Token, old.Ntfy.Token, c.Ntfy.Server, old.Ntfy.Server); err != nil {
		return Settings{}, err
	}
	if c.Webhook.Token, err = token(in.Webhook.Token, old.Webhook.Token, c.Webhook.URL, old.Webhook.URL); err != nil {
		return Settings{}, err
	}

	if c.SOK.Token, err = token(in.SOK.Key, old.SOK.Token, c.SOK.URL, old.SOK.URL); err != nil {
		return Settings{}, err
	}

	plain, err := json.Marshal(c)
	if err != nil {
		return Settings{}, err
	}
	sealed, err := s.box.Seal(plain)
	if err != nil {
		return Settings{}, err
	}
	if err := s.st.SaveJSON(ctx, settingsKey, sealed); err != nil {
		return Settings{}, err
	}
	s.mu.Lock()
	s.cfg = c
	s.mu.Unlock()
	return s.Settings(), nil
}

func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(raw) > 2000 {
		return &InputError{"an address must start with http:// or https://"}
	}
	return nil
}

// token returns the token to keep. A saved token is never sent to another server than its own.
func token(in *string, saved, target, savedTarget string) (string, error) {
	if in == nil {
		if origin(target) != origin(savedTarget) {
			return "", nil
		}
		return saved, nil
	}
	t := strings.TrimSpace(*in)
	if len(t) > 500 || strings.ContainsFunc(t, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", &InputError{"a token has at most 500 characters, without spaces or accents"}
	}
	return t, nil
}

func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// Report says how a shipment ended.
type Report struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"` // empty for an unnamed shipment of several parcels
	Dir         string    `json:"dir"`  // warehouse subfolder, "" = root
	Source      string    `json:"source"`
	Parcels     int       `json:"parcels"`
	Delivered   int       `json:"delivered"`
	Failed      int       `json:"failed"`
	NotUnpacked int       `json:"notUnpacked"` // delivered, but their unpacking failed
	Duplicates  int       `json:"duplicates"`  // already in the warehouse
	Bytes       int64     `json:"bytes"`       // weight of the delivered parcels
	Problems    []Problem `json:"problems"`    // the first 50
	Items       []string  `json:"-"`           // files and folders placed in Dir, for S.O.K Server
}

// Problem is a parcel that needs the user. The error text stays in Fret: it may quote a link.
type Problem struct {
	Number string `json:"number"`
	Name   string `json:"name"`
	Reason string `json:"reason"` // offline, corrupted, held, unpack
}

// MaxProblems bounds the list of a message.
const MaxProblems = 50

// hookBody is the body of a webhook request.
type hookBody struct {
	Event    string    `json:"event"` // shipment.delivered, shipment.failed, test
	ID       string    `json:"id"`    // the same when a message is sent again
	At       time.Time `json:"at"`
	Shipment *Report   `json:"shipment,omitempty"`
}

// ntfyBody is the body of a message published as JSON on an ntfy server.
type ntfyBody struct {
	Topic   string `json:"topic"`
	Title   string `json:"title"`
	Message string `json:"message"`
}

// Enqueue stores the messages of a shipment, in the transaction that settles it. Wake sends them.
func (s *Service) Enqueue(ctx context.Context, q *db.Queries, r Report) error {
	c := s.config()
	for _, t := range []Target{Ntfy, Webhook, SOK} {
		if !c.enabled(t) || t == SOK && len(r.Items) == 0 {
			continue
		}
		body, err := s.body(c, t, &r)
		if err != nil {
			return err
		}
		now := s.now().Unix()
		if err := q.AddNotification(ctx, db.AddNotificationParams{Target: string(t), Body: string(body), NextAt: now, CreatedAt: now}); err != nil {
			return err
		}
	}
	return nil
}

func (c config) enabled(t Target) bool {
	switch t {
	case Ntfy:
		return c.Ntfy.Topic != ""
	case Webhook:
		return c.Webhook.URL != ""
	case SOK:
		return c.SOK.URL != ""
	}
	return false
}

// body writes a message; a nil report is a test.
func (s *Service) body(c config, t Target, r *Report) ([]byte, error) {
	if t == Ntfy {
		title, message := "Fret", texts[c.Lang].test
		if r != nil {
			title, message = wording(c.Lang, *r)
		}
		return json.Marshal(ntfyBody{Title: title, Message: message})
	}
	if t == SOK {
		b := sokBody{Names: []string{sokTestName}}
		if r != nil {
			b.Names = r.Items
		}
		return json.Marshal(b)
	}
	event := "test"
	if r != nil {
		event = "shipment.delivered"
		if r.Failed+r.NotUnpacked > 0 {
			event = "shipment.failed"
		}
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return json.Marshal(hookBody{Event: event, ID: hex.EncodeToString(id), At: s.now().UTC().Truncate(time.Second), Shipment: r})
}

// Test sends a test message at once.
func (s *Service) Test(ctx context.Context, t Target) error {
	c := s.config()
	if !c.enabled(t) {
		return &InputError{"this service is not set up"}
	}
	body, err := s.body(c, t, nil)
	if err != nil {
		return err
	}
	return s.send(ctx, c, t, body)
}

func (s *Service) send(ctx context.Context, c config, t Target, body []byte) error {
	if t == SOK {
		return s.sendSOK(ctx, c.SOK, body)
	}
	target, tok := c.Webhook.URL, c.Webhook.Token
	if t == Ntfy {
		target, tok = c.Ntfy.Server, c.Ntfy.Token
		// The topic is the one of today: it may have changed since the message was written.
		var m ntfyBody
		if err := json.Unmarshal(body, &m); err != nil {
			return err
		}
		m.Topic = c.Ntfy.Topic
		var err error
		if body, err = json.Marshal(m); err != nil {
			return err
		}
	}
	status, _, err := s.post(ctx, target, tok, body)
	if err == nil && (status < 200 || status > 299) {
		err = fmt.Errorf("HTTP %d", status)
	}
	return err
}

// post sends a JSON body and returns the answer, its first 64 KiB.
func (s *Service) post(ctx context.Context, target, tok string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, nil, withoutURL(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", s.userAgent)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, nil, withoutURL(err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, answer, nil
}

// withoutURL drops the address from an error: it can hold a secret.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// Wake sends the waiting messages now.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run sends the messages until ctx is cancelled.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		s.sendDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-tick.C:
		}
	}
}

func (s *Service) sendDue(ctx context.Context) {
	due, err := s.st.ListDueNotifications(ctx, s.now().Unix())
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("reading the notifications", "err", err)
		}
		return
	}
	var down []Target // a service that does not answer is not asked again for each message
	for _, n := range due {
		t := Target(n.Target)
		if slices.Contains(down, t) {
			continue
		}
		c := s.config()
		if c.enabled(t) {
			err := s.send(ctx, c, t, []byte(n.Body))
			if ctx.Err() != nil {
				return // stopping: it leaves at the next start
			}
			if errors.Is(err, errSortingOff) {
				// The user's choice: S.O.K would refuse the message until it is too old to matter.
				s.log.Warn("S.O.K Server does not sort by itself, message dropped")
				err = nil
			}
			if err != nil {
				down = append(down, t)
				if s.postpone(ctx, n, err) {
					continue
				}
			}
		}
		// Received, given up, or the service was turned off meanwhile.
		if err := s.st.DeleteNotification(ctx, n.ID); err != nil {
			s.log.Error("removing a notification", "err", err)
		}
	}
}

// postpone plans another attempt; it returns false when the message is given up.
func (s *Service) postpone(ctx context.Context, n db.Notification, cause error) bool {
	now := s.now()
	if now.Sub(time.Unix(n.CreatedAt, 0)) >= giveUpAfter {
		s.log.Warn("notification given up", "service", n.Target, "err", cause)
		return false
	}
	delay := min(retryBase<<min(n.Attempts, 10), retryMax)
	s.log.Warn("notification not received", "service", n.Target, "retry_in", delay, "err", cause)
	if err := s.st.DelayNotification(ctx, db.DelayNotificationParams{NextAt: now.Add(delay).Unix(), ID: n.ID}); err != nil {
		s.log.Error("delaying a notification", "err", err)
	}
	return true
}
