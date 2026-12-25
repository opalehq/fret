// Package api exposes the REST API (/api/v1), the SSE event stream and the embedded web UI.
package api

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/opalehq/fret/internal/accounts"
	"github.com/opalehq/fret/internal/auth"
	"github.com/opalehq/fret/internal/carriers"
	"github.com/opalehq/fret/internal/clicknload"
	"github.com/opalehq/fret/internal/clients"
	"github.com/opalehq/fret/internal/config"
	"github.com/opalehq/fret/internal/events"
	"github.com/opalehq/fret/internal/notify"
	"github.com/opalehq/fret/internal/queue"
)

// Deps groups what the API needs.
type Deps struct {
	Auth        *auth.Service
	AuthMode    config.AuthMode
	Bus         *events.Bus
	Queue       *queue.Manager
	Notify      *notify.Service
	Accounts    *accounts.Service
	Carriers    *carriers.Resolver
	Clients     *clients.Service
	Collect     *clicknload.Server
	CollectAddr string // collection listening address, for display
	Warehouse   string // warehouse folder (download directory), for display
	Log         *slog.Logger
	Version     string
	Web         fs.FS  // compiled UI (content of web/build), may be empty
	DevCORS     string // Vite server origin in development, empty otherwise
}

// Server is the main HTTP handler.
type Server struct {
	Deps
	log     *slog.Logger
	mux     *http.ServeMux
	limiter *loginLimiter
	root    http.Handler
}

// New builds the server and its routes.
func New(d Deps) *Server {
	s := &Server{Deps: d, log: d.Log, mux: http.NewServeMux(), limiter: newLoginLimiter()}
	s.routes()

	// Standard library CSRF protection: refuses unsafe requests coming from another site
	// (Sec-Fetch-Site / Origin headers). Non-browser clients (CLI, scripts) are not affected.
	csrf := http.NewCrossOriginProtection()
	if d.DevCORS != "" {
		_ = csrf.AddTrustedOrigin(d.DevCORS)
	}
	s.root = s.recoverer(s.logRequests(securityHeaders(csrf.Handler(s.mux))))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.root.ServeHTTP(w, r)
}

func (s *Server) routes() {
	public := func(pattern string, h http.HandlerFunc) { s.mux.Handle(pattern, h) }
	private := func(pattern string, h http.HandlerFunc) { s.mux.Handle(pattern, s.requireAuth(h)) }

	public("GET /api/v1/health", s.handler(s.health))
	public("GET /api/v1/auth/state", s.handler(s.authState))
	public("POST /api/v1/auth/setup", s.handler(s.authSetup))
	public("POST /api/v1/auth/login", s.handler(s.authLogin))
	public("POST /api/v1/auth/logout", s.handler(s.authLogout))

	private("POST /api/v1/auth/password", s.handler(s.authChangePassword))
	private("GET /api/v1/tokens", s.handler(s.listTokens))
	private("POST /api/v1/tokens", s.handler(s.createToken))
	private("DELETE /api/v1/tokens/{id}", s.handler(s.deleteToken))
	private("GET /api/v1/events", s.handler(s.events))
	if s.Queue != nil {
		s.queueRoutes(private)
		s.warehouseRoutes(private)
		s.postprocessRoutes(private)
	}
	if s.Notify != nil {
		s.notificationRoutes(private)
	}
	if s.Queue != nil && s.Accounts != nil && s.Carriers != nil {
		s.carrierRoutes(private)
	}
	if s.Queue != nil && s.Clients != nil {
		s.clientRoutes(private)
	}

	// Any other API route: JSON 404, never the UI page.
	public("/api/", s.handler(func(http.ResponseWriter, *http.Request) error { return errNotFound }))
	public("/", s.spa())
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.Version})
	return nil
}

// RunPurge deletes expired sessions regularly, until ctx is cancelled.
func (s *Server) RunPurge(ctx context.Context) {
	if s.AuthMode == config.AuthNone {
		return
	}
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if err := s.Auth.PurgeExpired(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("session purge", "err", err)
		}
		s.limiter.cleanup()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler { //nolint:errorlint // value passed to panic, not a wrapped error
					panic(v)
				}
				s.log.Error("panic in a handler", "path", r.URL.Path, "panic", v, "stack", string(debug.Stack()))
				s.writeError(w, r, errorf(http.StatusInternalServerError, "internal", "internal error"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.log.Log(r.Context(), logLevelFor(rec.status), "request",
			"method", r.Method, "path", r.URL.Path, "status", rec.status, "duration", time.Since(start).Round(time.Microsecond))
	})
}

func securityHeaders(next http.Handler) http.Handler {
	const csp = "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", csp)
		next.ServeHTTP(w, r)
	})
}
