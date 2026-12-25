package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/opalehq/fret/internal/store/db"
)

const settingsKey = "queue.settings"

// Settings are the dock settings, editable at runtime from the UI.
type Settings struct {
	Open        bool     `json:"open"`        // dock open: files leave
	Slots       int      `json:"slots"`       // dock doors: simultaneous transfers
	SpeedLimit  int64    `json:"speedLimit"`  // gauge in bytes/s, 0 = unlimited
	Segments    int      `json:"segments"`    // maximum parallel segments per file
	Schedule    []Window `json:"schedule"`    // dock hours
	StoreAfter  int      `json:"storeAfter"`  // hours before a delivered shipment is stored in the warehouse, 0 = never
	ForgetAfter int      `json:"forgetAfter"` // days before a stored shipment leaves the register, 0 = never
	TorrentsBy  string   `json:"torrentsBy"`  // who carries the torrents when both can: "forwarder" or "client"
}

// DefaultSettings are the settings of a new dock.
var DefaultSettings = Settings{Open: true, Slots: 3, SpeedLimit: 0, Segments: 4, Schedule: []Window{}, StoreAfter: 24, TorrentsBy: TorrentsByForwarder}

// MaxStoreAfter bounds the storing delay: 30 days.
const MaxStoreAfter = 720

// MaxForgetAfter bounds the register cleanup: 10 years.
const MaxForgetAfter = 3650

// SettingsError reports an out-of-bounds setting.
type SettingsError struct{ Msg string }

func (e *SettingsError) Error() string { return e.Msg }

// Validate checks the setting bounds.
func (s Settings) Validate() error {
	switch {
	case s.Slots < 1 || s.Slots > 20:
		return &SettingsError{"the number of dock doors must be between 1 and 20"}
	case s.Segments < 1 || s.Segments > 16:
		return &SettingsError{"the number of segments must be between 1 and 16"}
	case s.SpeedLimit < 0:
		return &SettingsError{"the gauge cannot be negative"}
	case s.SpeedLimit > 0 && s.SpeedLimit < 64<<10:
		return &SettingsError{"the gauge must be at least 64 kB/s (or 0 for unlimited)"}
	case s.StoreAfter < 0 || s.StoreAfter > MaxStoreAfter:
		return &SettingsError{"the storing delay must be between 0 (never) and 720 hours"}
	case s.ForgetAfter < 0 || s.ForgetAfter > MaxForgetAfter:
		return &SettingsError{"the register cleanup must be between 0 (never) and 3650 days"}
	case s.TorrentsBy != TorrentsByForwarder && s.TorrentsBy != TorrentsByClient:
		return &SettingsError{"torrents are carried by forwarder or client"}
	case len(s.Schedule) > 50:
		return &SettingsError{"50 schedule windows at most"}
	}
	for _, w := range s.Schedule {
		if err := w.validate(); err != nil {
			return err
		}
	}
	return nil
}

func loadSettings(ctx context.Context, q *db.Queries) (Settings, error) {
	raw, err := q.GetSetting(ctx, settingsKey)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultSettings, nil
	}
	if err != nil {
		return Settings{}, err
	}
	s := DefaultSettings
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return Settings{}, fmt.Errorf("unreadable dock settings: %w", err)
	}
	if s.Schedule == nil {
		s.Schedule = []Window{}
	}
	if err := s.Validate(); err != nil {
		return DefaultSettings, nil //nolint:nilerr // corrupted settings: start again from the defaults
	}
	return s, nil
}

func saveSettings(ctx context.Context, q *db.Queries, s Settings, now int64) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return q.SetSetting(ctx, db.SetSettingParams{Key: settingsKey, Value: string(raw), UpdatedAt: now})
}
