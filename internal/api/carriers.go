package api

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/opalehq/fret/internal/accounts"
	"github.com/opalehq/fret/internal/carriers"
	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/queue"
)

const maxCheckLinks = 100

func (s *Server) carrierRoutes(private func(string, http.HandlerFunc)) {
	private("GET /api/v1/carriers", s.handler(s.listCarriers))
	private("POST /api/v1/accounts", s.handler(s.createAccount))
	private("PATCH /api/v1/accounts/{id}", s.handler(s.updateAccount))
	private("DELETE /api/v1/accounts/{id}", s.handler(s.deleteAccount))
	private("POST /api/v1/accounts/{id}/check", s.handler(s.checkAccount))
	private("POST /api/v1/links/check", s.handler(s.checkLinks))
}

func accountError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, accounts.ErrNotFound):
		return errNotFound
	case errors.Is(err, accounts.ErrUnknownPlugin):
		return errorf(http.StatusBadRequest, "unknown_plugin", "unknown service")
	case errors.Is(err, accounts.ErrBadInput):
		msg := err.Error()
		if i := len(accounts.ErrBadInput.Error()) + 1; len(msg) > i {
			msg = msg[i:] // detailed message, without the generic prefix
		}
		return errorf(http.StatusBadRequest, "invalid_input", "%s", msg)
	}
	return err
}

type carrierView struct {
	Name      string   `json:"name"`
	Title     string   `json:"title"`
	Domains   []string `json:"domains,omitempty"`
	FreeSlots int      `json:"freeSlots,omitempty"`
	Hosts     int      `json:"hosts,omitempty"` // forwarder: known supported domains
	// Credentials: what an account is made of (key, login_password, login_key), or none.
	Credentials plugin.Credentials `json:"credentials"`
	Folders     bool               `json:"folders,omitempty"`  // carrier: also opens folder links
	Torrents    bool               `json:"torrents,omitempty"` // forwarder: also downloads torrents
	Accounts    []accounts.View    `json:"accounts"`
}

func (s *Server) listCarriers(w http.ResponseWriter, r *http.Request) error {
	all, err := s.Accounts.List(r.Context())
	if err != nil {
		return err
	}
	byPlugin := map[string][]accounts.View{}
	for _, a := range all {
		byPlugin[a.Plugin] = append(byPlugin[a.Plugin], a)
	}
	reg := s.Accounts.Registry()
	out := struct {
		Debrids []carrierView `json:"debrids"`
		Hosters []carrierView `json:"hosters"`
	}{Debrids: []carrierView{}, Hosters: []carrierView{}}
	for _, d := range reg.Debrids() {
		_, torrents := d.(plugin.Torrents)
		v := carrierView{
			Name: d.Name(), Title: d.Title(), Torrents: torrents, Hosts: s.Accounts.HostsCount(d.Name()),
			Credentials: plugin.CredentialsOf(d), Accounts: byPlugin[d.Name()],
		}
		if v.Accounts == nil {
			v.Accounts = []accounts.View{}
		}
		out.Debrids = append(out.Debrids, v)
	}
	for _, h := range reg.Hosters() {
		_, folders := h.(plugin.Folder)
		v := carrierView{
			Name: h.Name(), Title: h.Title(), Domains: h.Domains(), FreeSlots: h.FreeSlots(),
			Credentials: plugin.CredentialsOf(h), Folders: folders, Accounts: byPlugin[h.Name()],
		}
		if v.Accounts == nil {
			v.Accounts = []accounts.View{}
		}
		out.Hosters = append(out.Hosters, v)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Plugin string `json:"plugin"`
		Label  string `json:"label"`
		Login  string `json:"login"`
		APIKey string `json:"apiKey"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	v, err := s.Accounts.Create(r.Context(), in.Plugin, in.Label, in.Login, in.APIKey)
	if err != nil {
		return accountError(err)
	}
	s.Queue.Wake() // a new account may release queued files
	writeJSON(w, http.StatusCreated, v)
	return nil
}

func (s *Server) updateAccount(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Label   *string `json:"label"`
		Enabled *bool   `json:"enabled"`
		Login   *string `json:"login"`
		APIKey  *string `json:"apiKey"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	v, err := s.Accounts.Update(r.Context(), id, in.Label, in.Enabled, in.Login, in.APIKey)
	if err != nil {
		return accountError(err)
	}
	s.Queue.Wake()
	writeJSON(w, http.StatusOK, v)
	return nil
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.Accounts.Delete(r.Context(), id); err != nil {
		return accountError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) checkAccount(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	v, err := s.Accounts.Check(r.Context(), id)
	if err != nil {
		return accountError(err)
	}
	s.Queue.Wake()
	writeJSON(w, http.StatusOK, v)
	return nil
}

// checkLinks checks the availability of a waybill's links, 4 at a time, at most 15 s per link.
func (s *Server) checkLinks(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Links []string `json:"links"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return err
	}
	links, _ := queue.ParseLinks(in.Links)
	if len(links) > maxCheckLinks {
		links = links[:maxCheckLinks]
	}
	results := make([]carriers.CheckResult, len(links))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, link := range links {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			defer cancel()
			results[i] = s.Carriers.Check(ctx, link)
			if results[i].Online == "" {
				results[i].Online = plugin.Unknown
			}
		})
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
	return nil
}
