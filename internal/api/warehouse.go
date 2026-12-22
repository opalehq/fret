package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/opalehq/fret/internal/queue"
)

func (s *Server) warehouseRoutes(private func(string, http.HandlerFunc)) {
	private("GET /api/v1/warehouse", s.handler(s.getWarehouse))
	private("GET /api/v1/warehouse/stock", s.handler(s.getStock))
	private("GET /api/v1/warehouse/statistics", s.handler(s.getStatistics))
	private("POST /api/v1/warehouse/store", s.handler(s.storeDelivered))
	private("POST /api/v1/packages/{id}/store", s.handler(s.packageAction(s.Queue.StorePackage)))
}

// getWarehouse lists the stored shipments: ?q= (name, link or parcel number), ?carrier=, ?period=7d|30d
// (any time without), ?offset=, ?limit= (25 by default, 100 at most).
func (s *Server) getWarehouse(w http.ResponseWriter, r *http.Request) error {
	v := r.URL.Query()
	q := queue.WarehouseQuery{Text: v.Get("q"), Hoster: v.Get("carrier")}
	switch v.Get("period") {
	case "", "all":
	case "7d":
		q.Since = time.Now().Add(-7 * 24 * time.Hour)
	case "30d":
		q.Since = time.Now().Add(-30 * 24 * time.Hour)
	default:
		return errorf(http.StatusBadRequest, "invalid_input", "period must be 7d, 30d or all")
	}
	for name, dst := range map[string]*int{"offset": &q.Offset, "limit": &q.Limit} {
		if raw := v.Get(name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 {
				return errorf(http.StatusBadRequest, "invalid_input", "%s must be a positive number", name)
			}
			*dst = n
		}
	}
	page, err := s.Queue.Warehouse(r.Context(), q)
	if err != nil {
		return queueError(err)
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

func (s *Server) getStock(w http.ResponseWriter, r *http.Request) error {
	stock, err := s.Queue.Stock(r.Context(), s.Warehouse)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, stock)
	return nil
}

// getStatistics counts the deliveries: ?period=30d (by default), 1y or all.
func (s *Server) getStatistics(w http.ResponseWriter, r *http.Request) error {
	period := r.URL.Query().Get("period")
	if period == "" {
		period = queue.StatsMonth
	}
	stats, err := s.Queue.Statistics(r.Context(), period)
	if err != nil {
		return queueError(err)
	}
	writeJSON(w, http.StatusOK, stats)
	return nil
}

// storeDelivered stores every fully delivered shipment now.
func (s *Server) storeDelivered(w http.ResponseWriter, r *http.Request) error {
	n, err := s.Queue.StoreDelivered(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]int{"stored": n})
	return nil
}
