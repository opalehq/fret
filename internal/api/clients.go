package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/core"
	"github.com/opalehq/fret/internal/queue"
)

func (s *Server) clientRoutes(private func(string, http.HandlerFunc)) {
	private("GET /api/v1/clients", s.handler(s.listClients))
	private("POST /api/v1/clients", s.handler(s.createClient))
	private("PATCH /api/v1/clients/{id}", s.handler(s.updateClient))
	private("DELETE /api/v1/clients/{id}", s.handler(s.deleteClient))
	private("POST /api/v1/clients/{id}/check", s.handler(s.checkClient))
	private("GET /api/v1/clients/{id}/downloads", s.handler(s.listDownloads))
	private("DELETE /api/v1/clients/{id}/downloads/{download}", s.handler(s.removeDownload))
	private("POST /api/v1/clients/{id}/downloads/{download}/pause", s.handler(s.downloadAction(s.Clients.Pause)))
	private("POST /api/v1/clients/{id}/downloads/{download}/resume", s.handler(s.downloadAction(s.Queue.ResumeDownload)))
	private("POST /api/v1/clients/{id}/downloads/{download}/take", s.handler(s.takeDownload))
	private("GET /api/v1/clients/{id}/downloads/{download}/files", s.handler(s.listDownloadFiles))
	private("PATCH /api/v1/clients/{id}/downloads/{download}/files", s.handler(s.chooseDownloadFiles))
	private("GET /api/v1/clients/{id}/downloads/{download}/trackers", s.handler(s.listTrackers))
	private("POST /api/v1/clients/{id}/downloads/{download}/trackers", s.handler(s.addTrackers))
	private("PATCH /api/v1/clients/{id}/downloads/{download}/trackers", s.handler(s.editTracker))
	private("POST /api/v1/clients/{id}/downloads/{download}/trackers/remove", s.handler(s.removeTracker))
	private("POST /api/v1/clients/{id}/downloads/{download}/reannounce", s.handler(s.downloadAction(s.Clients.Reannounce)))
	private("GET /api/v1/clients/{id}/downloads/{download}/peers", s.handler(s.listPeers))
	private("POST /api/v1/clients/{id}/downloads/{download}/peers", s.handler(s.addPeers))
	private("POST /api/v1/clients/{id}/peers/ban", s.handler(s.banPeer))
}

// errShared: the client downloads straight into the warehouse.
var errShared = errorf(http.StatusConflict, "shared_with_client",
	"the warehouse and the client share these files: delete the shipment with files=true&client=files")

func isClientError(err error) bool {
	var input *clients.InputError
	for _, e := range []error{
		clients.ErrNotFound, clients.ErrUnknownDriver, clients.ErrInUse, clients.ErrNoDownload,
		clients.ErrUnreachable, clients.ErrAuth, clients.ErrUnsupported, clients.ErrRejected,
	} {
		if errors.Is(err, e) {
			return true
		}
	}
	return errors.As(err, &input)
}

func clientError(err error) error {
	var input *clients.InputError
	switch {
	case errors.Is(err, clients.ErrNotFound), errors.Is(err, clients.ErrNoDownload):
		return errNotFound
	case errors.Is(err, clients.ErrUnknownDriver):
		return errorf(http.StatusBadRequest, "unknown_driver", "unknown client program")
	case errors.As(err, &input):
		return errorf(http.StatusBadRequest, "invalid_input", "%s", input.Msg)
	case errors.Is(err, clients.ErrInUse):
		return errorf(http.StatusConflict, "client_in_use", "the client still carries parcels")
	case errors.Is(err, clients.ErrUnreachable):
		return errorf(http.StatusBadGateway, "client_unreachable", "the client does not answer")
	case errors.Is(err, clients.ErrAuth):
		return errorf(http.StatusBadGateway, "client_refused", "the client refuses the credentials")
	case errors.Is(err, clients.ErrUnsupported), errors.Is(err, clients.ErrRejected):
		return errorf(http.StatusBadGateway, "client_error", "%s", err.Error())
	}
	return err
}

// clientFate reads ?client=: what becomes of a download in its client when its parcel is deleted.
func clientFate(r *http.Request) (queue.Fate, error) {
	f := queue.Fate(r.URL.Query().Get("client"))
	if !f.Valid() {
		return "", errorf(http.StatusBadRequest, "invalid_input", "client must be keep, remove or files")
	}
	return f, nil
}

type driverView struct {
	Name  string       `json:"name"`
	Title string       `json:"title"`
	Kind  clients.Kind `json:"kind"`
}

func (s *Server) listClients(w http.ResponseWriter, _ *http.Request) error {
	drivers := []driverView{}
	for _, d := range s.Clients.Drivers() {
		drivers = append(drivers, driverView{Name: d.Name(), Title: d.Title(), Kind: d.Kind()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"drivers": drivers, "clients": s.Clients.List()})
	return nil
}

func (s *Server) createClient(w http.ResponseWriter, r *http.Request) error {
	var in clients.Input
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	v, err := s.Clients.Create(r.Context(), in)
	if err != nil {
		return clientError(err)
	}
	writeJSON(w, http.StatusCreated, v)
	return nil
}

func (s *Server) updateClient(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in clients.Input
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	if in.Driver != "" {
		return errorf(http.StatusBadRequest, "invalid_input", "the program of a client cannot change")
	}
	v, err := s.Clients.Update(r.Context(), id, in)
	if err != nil {
		return clientError(err)
	}
	writeJSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) deleteClient(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.Clients.Delete(r.Context(), id); err != nil {
		return clientError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) checkClient(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	v, err := s.Clients.Check(r.Context(), id)
	if err != nil {
		return clientError(err)
	}
	writeJSON(w, http.StatusOK, v)
	return nil
}

type downloadView struct {
	clients.Download
	FileID int64 `json:"fileId"` // its parcel, 0 when it was added without Fret
}

func (s *Server) listDownloads(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	v, list, at, err := s.Clients.Downloads(id)
	if err != nil {
		return clientError(err)
	}
	owners, err := s.Queue.ClientFiles(r.Context(), id)
	if err != nil {
		return err
	}
	out := struct {
		Client    clients.View   `json:"client"`
		ReadAt    *time.Time     `json:"readAt"` // null: never read since Fret started
		Downloads []downloadView `json:"downloads"`
	}{Client: v, Downloads: make([]downloadView, 0, len(list))}
	if !at.IsZero() {
		at = at.UTC()
		out.ReadAt = &at
	}
	for _, d := range list {
		out.Downloads = append(out.Downloads, downloadView{Download: d, FileID: owners[d.ID]})
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// downloadAction adapts an action on a download into a body-less handler. The dock follows its client,
// so it also serves the downloads that are parcels.
func (s *Server) downloadAction(fn func(context.Context, int64, string) error) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r)
		if err != nil {
			return err
		}
		if err := fn(r.Context(), id, r.PathValue("download")); err != nil {
			return clientError(err)
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

// removeDownload takes a download out of its client, with its files if ?files=true. One still on its
// way to the warehouse is deleted through its parcel.
func (s *Server) removeDownload(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	owners, err := s.Queue.ClientFiles(r.Context(), id)
	if err != nil {
		return err
	}
	if file := owners[r.PathValue("download")]; file > 0 {
		d, err := s.Queue.Detail(r.Context(), file)
		if err != nil && !errors.Is(err, queue.ErrNotFound) {
			return err
		}
		if err == nil && !d.File.Status.Terminal() {
			return errorf(http.StatusConflict, "download_is_parcel", "this download is parcel %s: delete the parcel instead", d.File.Number)
		}
		if r.URL.Query().Get("files") == "true" {
			if shared, err := s.Queue.SharesFiles(r.Context(), file); err != nil && !errors.Is(err, queue.ErrNotFound) {
				return err
			} else if shared {
				return errShared
			}
		}
	}
	return s.downloadAction(func(ctx context.Context, id int64, download string) error {
		return s.Clients.Remove(ctx, id, download, r.URL.Query().Get("files") == "true")
	})(w, r)
}

func (s *Server) takeDownload(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Name     string        `json:"name"`
		Dir      string        `json:"dir"`
		Aisle    string        `json:"aisle"`
		Priority core.Priority `json:"priority"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	p, err := s.Queue.TakeCharge(r.Context(), id, r.PathValue("download"), queue.NewPackage{
		Name: in.Name, Dir: in.Dir, Aisle: in.Aisle, Priority: in.Priority,
	})
	if err != nil {
		return queueError(err)
	}
	writeJSON(w, http.StatusCreated, p)
	return nil
}
