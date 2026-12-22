package queue

import (
	"context"
	"time"

	"github.com/opalehq/fret/internal/store/db"
)

// Statistics of the deliveries. They come from the delivery log, not from the register: removing a
// shipment does not change them.

// Periods of the statistics.
const (
	StatsMonth = "30d" // the last 30 days, day by day
	StatsYear  = "1y"  // the last 12 months, month by month
	StatsAll   = "all" // since the first delivery, by month, then by year past maxMonths
)

// maxMonths is the longest history shown month by month.
const maxMonths = 36

// Statistics counts the deliveries of a period.
type Statistics struct {
	Period     string          `json:"period"`
	Unit       string          `json:"unit"` // day, month or year: what a bucket covers
	Parcels    int64           `json:"parcels"`
	Bytes      int64           `json:"bytes"`
	First      *time.Time      `json:"first"`      // first delivery ever, null when there is none
	Buckets    []StatsBucket   `json:"buckets"`    // oldest first, empty ones included
	Carriers   []DeliveryCount `json:"carriers"`   // most parcels first
	Forwarders []DeliveryCount `json:"forwarders"` // most parcels first; "" = without a forwarder
}

// StatsBucket is a day, a month or a year.
type StatsBucket struct {
	Start   string `json:"start"` // first day, YYYY-MM-DD, in the server's time zone
	Parcels int64  `json:"parcels"`
	Bytes   int64  `json:"bytes"`
}

// DeliveryCount is the share of a carrier or a forwarder.
type DeliveryCount struct {
	Name    string `json:"name"`
	Parcels int64  `json:"parcels"`
	Bytes   int64  `json:"bytes"`
}

// logDelivery records a delivered parcel for the statistics.
func logDelivery(ctx context.Context, q *db.Queries, f db.File, now int64) error {
	return q.AddDelivery(ctx, db.AddDeliveryParams{DeliveredAt: now, Hoster: f.Hoster, Debrid: f.Debrid, Bytes: max(f.Size, 0)})
}

// Statistics returns the deliveries of a period, in days and months of the server's time zone.
func (m *Manager) Statistics(ctx context.Context, period string) (Statistics, error) {
	out := Statistics{Period: period, Unit: "month", Buckets: []StatsBucket{}, Carriers: []DeliveryCount{}, Forwarders: []DeliveryCount{}}
	first, err := m.st.FirstDelivery(ctx)
	if err != nil {
		return Statistics{}, err
	}
	if first > 0 {
		at := unix(first)
		out.First = &at
	}
	now := m.now()
	// Calendar dates are handled in UTC, where every day has a midnight: some time zones skip theirs
	// when the clocks change.
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	month := today.AddDate(0, 0, 1-today.Day())
	var start time.Time
	switch period {
	case StatsMonth:
		out.Unit = "day"
		start = today.AddDate(0, 0, -29)
	case StatsYear:
		start = month.AddDate(0, -11, 0)
	case StatsAll:
		if first == 0 {
			return out, nil
		}
		at := time.Unix(first, 0).In(now.Location())
		start = time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, time.UTC)
		if start.Before(month.AddDate(0, 1-maxMonths, 0)) {
			out.Unit = "year"
			start = time.Date(at.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
		}
	default:
		return Statistics{}, &InputError{"period must be 30d, 1y or all"}
	}

	// Every bucket up to today, so that a day without a delivery shows as empty.
	index := map[string]int{}
	for at := start; !at.After(today); {
		index[bucketOf(at, out.Unit)] = len(out.Buckets)
		out.Buckets = append(out.Buckets, StatsBucket{Start: at.Format(time.DateOnly)})
		switch out.Unit {
		case "day":
			at = at.AddDate(0, 0, 1)
		case "month":
			at = at.AddDate(0, 1, 0)
		default:
			at = at.AddDate(1, 0, 0)
		}
	}

	since := startOfDay(start, now.Location()).Unix()
	quarters, err := m.st.DeliveriesByQuarter(ctx, since)
	if err != nil {
		return Statistics{}, err
	}
	for _, q := range quarters {
		out.Parcels += q.Parcels
		out.Bytes += q.Bytes
		if i, ok := index[bucketOf(time.Unix(q.At, 0).In(now.Location()), out.Unit)]; ok {
			out.Buckets[i].Parcels += q.Parcels
			out.Buckets[i].Bytes += q.Bytes
		}
	}
	hosters, err := m.st.DeliveriesByHoster(ctx, since)
	if err != nil {
		return Statistics{}, err
	}
	for _, h := range hosters {
		out.Carriers = append(out.Carriers, DeliveryCount{Name: h.Hoster, Parcels: h.Parcels, Bytes: h.Bytes})
	}
	debrids, err := m.st.DeliveriesByDebrid(ctx, since)
	if err != nil {
		return Statistics{}, err
	}
	for _, d := range debrids {
		out.Forwarders = append(out.Forwarders, DeliveryCount{Name: d.Debrid, Parcels: d.Parcels, Bytes: d.Bytes})
	}
	return out, nil
}

// startOfDay is the first instant of a calendar date in a time zone: 1 a.m. where midnight is skipped.
func startOfDay(date time.Time, loc *time.Location) time.Time {
	y, m, d := date.Date()
	t := time.Date(y, m, d, 0, 0, 0, 0, loc)
	if t.Day() != d {
		t = time.Date(y, m, d, 1, 0, 0, 0, loc)
	}
	return t
}

// bucketOf is the key of the day, month or year that holds t.
func bucketOf(t time.Time, unit string) string {
	switch unit {
	case "day":
		return t.Format(time.DateOnly)
	case "month":
		return t.Format("2006-01")
	}
	return t.Format("2006")
}
