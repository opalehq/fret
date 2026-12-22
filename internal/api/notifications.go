package api

import (
	"errors"
	"net/http"

	"github.com/opalehq/fret/internal/notify"
)

func (s *Server) notificationRoutes(private func(string, http.HandlerFunc)) {
	private("GET /api/v1/settings/notifications", s.handler(s.getNotifications))
	private("PUT /api/v1/settings/notifications", s.handler(s.putNotifications))
	private("POST /api/v1/settings/notifications/test", s.handler(s.testNotification))
}

func notifyError(err error) error {
	var in *notify.InputError
	if errors.As(err, &in) {
		return errorf(http.StatusBadRequest, "invalid_settings", "%s", in.Msg)
	}
	return err
}

func (s *Server) getNotifications(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, s.Notify.Settings())
	return nil
}

func (s *Server) putNotifications(w http.ResponseWriter, r *http.Request) error {
	var in notify.Input
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	out, err := s.Notify.Update(r.Context(), in)
	if err != nil {
		return notifyError(err)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// testNotification sends a test message with the saved settings and says how the service answered.
func (s *Server) testNotification(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Target notify.Target `json:"target"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	out := struct {
		Received bool   `json:"received"`
		Error    string `json:"error"`
	}{Received: true}
	if err := s.Notify.Test(r.Context(), in.Target); err != nil {
		var refused *notify.InputError
		if errors.As(err, &refused) {
			return notifyError(err)
		}
		out.Received, out.Error = false, err.Error()
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}
