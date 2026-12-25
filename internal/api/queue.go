package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/queue"
)

func (s *Server) queueRoutes(private func(string, http.HandlerFunc)) {
	private("GET /api/v1/queue", s.handler(s.getQueue))
	private("GET /api/v1/settings/queue", s.handler(s.getQueueSettings))
	private("PUT /api/v1/settings/queue", s.handler(s.putQueueSettings))

	private("POST /api/v1/packages", s.handler(s.createPackage))
	private("PATCH /api/v1/packages/{id}", s.handler(s.updatePackage))
	private("DELETE /api/v1/packages/{id}", s.handler(s.deletePackage))
	private("POST /api/v1/packages/{id}/pause", s.handler(s.packageAction(s.Queue.PausePackage)))
	private("POST /api/v1/packages/{id}/resume", s.handler(s.packageAction(s.Queue.ResumePackage)))

	private("GET /api/v1/files/{id}", s.handler(s.getFile))
	private("DELETE /api/v1/files/{id}", s.handler(s.deleteFile))
	private("GET /api/v1/files/{id}/contents", s.handler(s.listContents))
	private("PATCH /api/v1/files/{id}/contents", s.handler(s.chooseContents))
	private("POST /api/v1/files/{id}/pause", s.handler(s.fileAction(s.Queue.PauseFile)))
	private("POST /api/v1/files/{id}/resume", s.handler(s.fileAction(s.Queue.ResumeFile)))
}

// queueError turns queue errors into API errors.
func queueError(err error) error {
	var (
		input    *queue.InputError
		settings *queue.SettingsError
		trans    *core.TransitionError
	)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, queue.ErrNotFound):
		return errNotFound
	case errors.Is(err, queue.ErrNotStorable):
		return errorf(http.StatusConflict, "not_storable", "the shipment still has parcels that are not delivered")
	case errors.Is(err, queue.ErrTaken):
		return errorf(http.StatusConflict, "already_taken", "this download already belongs to a shipment")
	case errors.Is(err, queue.ErrShared):
		return errShared
	case isClientError(err):
		return clientError(err)
	case errors.Is(err, queue.ErrInvalidAction), errors.As(err, &trans):
		return errorf(http.StatusConflict, "invalid_state", "action not possible in the file's current state")
	case errors.As(err, &input):
		return errorf(http.StatusBadRequest, "invalid_input", "%s", input.Msg)
	case errors.As(err, &settings):
		return errorf(http.StatusBadRequest, "invalid_settings", "%s", settings.Msg)
	}
	return err
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		// Files are displayed as "FR-0042": that form is accepted too.
		if id, err = core.ParseParcelNumber(r.PathValue("id")); err != nil {
			return 0, errNotFound
		}
	}
	return id, nil
}

func (s *Server) getQueue(w http.ResponseWriter, r *http.Request) error {
	snap, err := s.Queue.Snapshot(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, snap)
	return nil
}

func (s *Server) getQueueSettings(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, s.Queue.Settings())
	return nil
}

func (s *Server) putQueueSettings(w http.ResponseWriter, r *http.Request) error {
	in := s.Queue.Settings()
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	out, err := s.Queue.UpdateSettings(r.Context(), in)
	if err != nil {
		return queueError(err)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) createPackage(w http.ResponseWriter, r *http.Request) error {
	var in queue.NewPackage
	if err := decodeLarge(w, r, &in, maxPackageSize); err != nil {
		return err
	}
	p, err := s.Queue.AddPackage(r.Context(), in)
	if err != nil {
		return queueError(err)
	}
	writeJSON(w, http.StatusCreated, p)
	return nil
}

func (s *Server) updatePackage(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in queue.PackageUpdate
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	p, err := s.Queue.UpdatePackage(r.Context(), id, in)
	if err != nil {
		return queueError(err)
	}
	writeJSON(w, http.StatusOK, p)
	return nil
}

func (s *Server) deletePackage(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	fate, err := clientFate(r)
	if err != nil {
		return err
	}
	// ?files=true also deletes what the shipment put in the warehouse.
	if r.URL.Query().Get("files") == "true" {
		err = s.Queue.DeletePackageFiles(r.Context(), id, fate)
	} else {
		err = s.Queue.DeletePackage(r.Context(), id, fate)
	}
	if err != nil {
		return queueError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) getFile(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	d, err := s.Queue.Detail(r.Context(), id)
	if err != nil {
		return queueError(err)
	}
	writeJSON(w, http.StatusOK, d)
	return nil
}

func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	fate, err := clientFate(r)
	if err != nil {
		return err
	}
	if err := s.Queue.DeleteFile(r.Context(), id, fate); err != nil {
		return queueError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// fileAction and packageAction adapt a queue action (pause, resume…) into a body-less handler.
func (s *Server) fileAction(fn func(context.Context, int64) error) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r)
		if err != nil {
			return err
		}
		if err := fn(r.Context(), id); err != nil {
			return queueError(err)
		}
		d, err := s.Queue.Detail(r.Context(), id)
		if err != nil {
			return queueError(err)
		}
		writeJSON(w, http.StatusOK, d.File)
		return nil
	}
}

func (s *Server) packageAction(fn func(context.Context, int64) error) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r)
		if err != nil {
			return err
		}
		if err := fn(r.Context(), id); err != nil {
			return queueError(err)
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}
