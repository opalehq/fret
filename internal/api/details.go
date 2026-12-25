package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/queue"
)

// What is inside a download of a client: its files, its trackers and its peers. They are asked to the
// client at each request, and never stored.

// readDownload answers with a list read in the client.
func readDownload[T any](w http.ResponseWriter, r *http.Request, name string, read func(context.Context, int64, string) ([]T, error)) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	list, err := read(r.Context(), id, r.PathValue("download"))
	if err != nil {
		return clientError(err)
	}
	if list == nil {
		list = []T{}
	}
	writeJSON(w, http.StatusOK, map[string]any{name: list})
	return nil
}

// changeDownload decodes the body into in, then runs fn.
func (s *Server) changeDownload(w http.ResponseWriter, r *http.Request, in any, fn func(context.Context, int64, string) error) error {
	if err := decodeJSON(w, r, in); err != nil {
		return err
	}
	return s.downloadAction(fn)(w, r)
}

func (s *Server) listDownloadFiles(w http.ResponseWriter, r *http.Request) error {
	return readDownload(w, r, "files", s.Clients.Files)
}

func (s *Server) chooseDownloadFiles(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Files []clients.FileChoice `json:"files"`
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.Queue.CheckChoosable(r.Context(), id, r.PathValue("download")); errors.Is(err, queue.ErrPlaced) {
		return errorf(http.StatusConflict, "already_stored", "%s", err.Error())
	} else if err != nil {
		return err
	}
	return s.changeDownload(w, r, &in, func(ctx context.Context, id int64, download string) error {
		return s.Clients.ChooseFiles(ctx, id, download, in.Files)
	})
}

func (s *Server) listTrackers(w http.ResponseWriter, r *http.Request) error {
	return readDownload(w, r, "trackers", s.Clients.Trackers)
}

func (s *Server) addTrackers(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		URLs []string `json:"urls"`
	}
	return s.changeDownload(w, r, &in, func(ctx context.Context, id int64, download string) error {
		return s.Clients.AddTrackers(ctx, id, download, in.URLs)
	})
}

func (s *Server) editTracker(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		URL    string `json:"url"`
		NewURL string `json:"newUrl"`
	}
	return s.changeDownload(w, r, &in, func(ctx context.Context, id int64, download string) error {
		return s.Clients.EditTracker(ctx, id, download, in.URL, in.NewURL)
	})
}

// removeTracker reads the address in the body: it often holds a personal key, which an address of the
// API would leave in the logs of a proxy.
func (s *Server) removeTracker(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		URL string `json:"url"`
	}
	return s.changeDownload(w, r, &in, func(ctx context.Context, id int64, download string) error {
		return s.Clients.RemoveTracker(ctx, id, download, in.URL)
	})
}

func (s *Server) listPeers(w http.ResponseWriter, r *http.Request) error {
	return readDownload(w, r, "peers", s.Clients.Peers)
}

func (s *Server) addPeers(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Peers []string `json:"peers"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	n, err := s.Clients.AddPeers(r.Context(), id, r.PathValue("download"), in.Peers)
	if err != nil {
		return clientError(err)
	}
	writeJSON(w, http.StatusOK, map[string]int{"added": n})
	return nil
}

func (s *Server) banPeer(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		IP string `json:"ip"`
	}
	return s.changeDownload(w, r, &in, func(ctx context.Context, id int64, _ string) error {
		return s.Clients.BanPeer(ctx, id, in.IP)
	})
}

// listContents lists the files of a torrent held at its forwarder until they are chosen.
func (s *Server) listContents(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	files, err := s.Queue.Contents(r.Context(), id)
	if err != nil {
		return queueError(err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
	return nil
}

func (s *Server) chooseContents(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Files []clients.FileChoice `json:"files"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	if err := s.Queue.ChooseContents(r.Context(), id, in.Files); err != nil {
		return queueError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
