package api

import (
	"net/http"

	"github.com/opalehq/fret/internal/clicknload"
	"github.com/opalehq/fret/internal/queue"
)

func (s *Server) postprocessRoutes(private func(string, http.HandlerFunc)) {
	private("GET /api/v1/settings/unpack", s.handler(s.getUnpackSettings))
	private("PUT /api/v1/settings/unpack", s.handler(s.putUnpackSettings))
	private("GET /api/v1/settings/aisles", s.handler(s.getAisles))
	private("PUT /api/v1/settings/aisles", s.handler(s.putAisles))
	private("POST /api/v1/packages/{id}/confirm", s.handler(s.packageAction(s.Queue.ConfirmPackage)))
	private("POST /api/v1/packages/{id}/unpack", s.handler(s.unpackPackage))
	if s.Collect != nil {
		private("GET /api/v1/settings/collect", s.handler(s.getCollectSettings))
		private("PUT /api/v1/settings/collect", s.handler(s.putCollectSettings))
	}
}

func (s *Server) getUnpackSettings(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, s.Queue.UnpackSettings())
	return nil
}

func (s *Server) putUnpackSettings(w http.ResponseWriter, r *http.Request) error {
	in := s.Queue.UnpackSettings()
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	out, err := s.Queue.UpdateUnpackSettings(r.Context(), in)
	if err != nil {
		return queueError(err)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) getAisles(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, s.Queue.Aisles())
	return nil
}

func (s *Server) putAisles(w http.ResponseWriter, r *http.Request) error {
	var in queue.AisleSettings
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	if in.Aisles == nil { // a forgotten list must not erase every aisle: [] does
		return errorf(http.StatusBadRequest, "invalid_settings", "the list of aisles is missing")
	}
	out, err := s.Queue.UpdateAisles(r.Context(), in)
	if err != nil {
		return queueError(err)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) unpackPackage(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Password *string `json:"password"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(w, r, &in); err != nil {
			return err
		}
	}
	if err := s.Queue.UnpackPackage(r.Context(), id, in.Password); err != nil {
		return queueError(err)
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

type collectView struct {
	clicknload.Settings
	Addr string `json:"addr"` // listening address, "" when collection is not listening
}

func (s *Server) getCollectSettings(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, collectView{Settings: s.Collect.Settings(), Addr: s.CollectAddr})
	return nil
}

func (s *Server) putCollectSettings(w http.ResponseWriter, r *http.Request) error {
	in := s.Collect.Settings()
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	out, err := s.Collect.UpdateSettings(r.Context(), in)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, collectView{Settings: out, Addr: s.CollectAddr})
	return nil
}
