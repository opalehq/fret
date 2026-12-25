// Package app wires Fret's components together and manages their lifecycle.
package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/opalehq/fret/internal/accounts"
	"github.com/opalehq/fret/internal/api"
	"github.com/opalehq/fret/internal/auth"
	"github.com/opalehq/fret/internal/carriers"
	"github.com/opalehq/fret/internal/clicknload"
	"github.com/opalehq/fret/internal/config"
	"github.com/opalehq/fret/internal/events"
	"github.com/opalehq/fret/internal/notify"
	"github.com/opalehq/fret/internal/plugin"
	"github.com/opalehq/fret/internal/plugin/alldebrid"
	"github.com/opalehq/fret/internal/plugin/debriditalia"
	"github.com/opalehq/fret/internal/plugin/debridlink"
	"github.com/opalehq/fret/internal/plugin/dropbox"
	"github.com/opalehq/fret/internal/plugin/get24"
	"github.com/opalehq/fret/internal/plugin/googledrive"
	"github.com/opalehq/fret/internal/plugin/highway"
	"github.com/opalehq/fret/internal/plugin/linksnappy"
	"github.com/opalehq/fret/internal/plugin/mediafire"
	"github.com/opalehq/fret/internal/plugin/mega"
	"github.com/opalehq/fret/internal/plugin/megadebrid"
	"github.com/opalehq/fret/internal/plugin/onefichier"
	"github.com/opalehq/fret/internal/plugin/pixeldrain"
	"github.com/opalehq/fret/internal/plugin/premiumize"
	"github.com/opalehq/fret/internal/plugin/rapidgator"
	"github.com/opalehq/fret/internal/plugin/realdebrid"
	"github.com/opalehq/fret/internal/plugin/torbox"
	"github.com/opalehq/fret/internal/plugin/webshare"
	"github.com/opalehq/fret/internal/plugin/wetransfer"
	"github.com/opalehq/fret/internal/queue"
	"github.com/opalehq/fret/internal/secret"
	"github.com/opalehq/fret/internal/store"
	"github.com/opalehq/fret/internal/transfer"
)

const shutdownTimeout = 10 * time.Second

// Run starts Fret and blocks until ctx is cancelled, then stops cleanly.
func Run(ctx context.Context, cfg config.Config, log *slog.Logger, version string, web fs.FS) error {
	for _, dir := range []string{cfg.DataDir, cfg.DownloadDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("creating %s: %w", dir, err)
		}
	}

	// Encryption key for account credentials: created on first start.
	box, err := secret.LoadOrCreate(filepath.Join(cfg.DataDir, "secret.key"))
	if err != nil {
		return err
	}

	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	bus := events.New()
	ua := "Fret/" + version
	pluginWeb := plugin.NewWeb(ua)
	registry := plugin.NewRegistry(
		[]plugin.Hoster{
			onefichier.New(pluginWeb),
			rapidgator.New(pluginWeb),
			mega.New(pluginWeb),
			googledrive.New(pluginWeb),
			dropbox.New(pluginWeb),
			mediafire.New(pluginWeb),
			pixeldrain.New(pluginWeb),
			wetransfer.New(pluginWeb),
			webshare.New(pluginWeb),
		},
		[]plugin.Debrid{
			alldebrid.New(pluginWeb),
			realdebrid.New(pluginWeb),
			debridlink.New(pluginWeb),
			premiumize.New(pluginWeb),
			torbox.New(pluginWeb),
			linksnappy.New(pluginWeb),
			megadebrid.New(pluginWeb),
			debriditalia.New(pluginWeb),
			get24.New(pluginWeb),
			highway.New(pluginWeb),
		},
	)
	accs := accounts.New(st, box, registry, log.With("component", "accounts"))
	client := transfer.NewClient(ua)
	resolver := carriers.New(registry, accs, client, log.With("component", "carriers"))
	notifier, err := notify.New(ctx, st, box, log.With("component", "notifications"), ua)
	if err != nil {
		return err
	}
	q, err := queue.New(ctx, queue.Options{
		Store:       st,
		Bus:         bus,
		Log:         log.With("component", "queue"),
		Client:      client,
		Resolver:    resolver,
		DownloadDir: cfg.DownloadDir,
		Notifier:    notifier,
	})
	if err != nil {
		return err
	}
	collect, err := clicknload.New(ctx, st, q, log.With("component", "collection"))
	if err != nil {
		return err
	}
	srv := api.New(api.Deps{
		Collect:     collect,
		CollectAddr: cfg.CollectAddr,
		Warehouse:   cfg.DownloadDir,
		Queue:       q,
		Notify:      notifier,
		Accounts:    accs,
		Carriers:    resolver,
		Auth:        auth.New(st),
		AuthMode:    cfg.Auth,
		Bus:         bus,
		Log:         log,
		Version:     version,
		Web:         web,
		DevCORS:     cfg.DevCORS,
	})

	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second, // the SSE stream lifts this limit for itself
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", cfg.Addr, err)
	}

	purgeCtx, stopPurge := context.WithCancel(ctx)
	defer stopPurge()
	go srv.RunPurge(purgeCtx)
	go accs.Run(purgeCtx)
	go notifier.Run(purgeCtx)
	go func() {
		if err := collect.Run(purgeCtx, cfg.CollectAddr); err != nil {
			// Port taken (JDownloader, pyLoad…): Fret runs without collection.
			log.Warn("collection unavailable", "err", err)
		}
	}()

	// The queue has its own context: it stops after the HTTP server, to finish transfers
	// cleanly and save their progress.
	queueCtx, stopQueue := context.WithCancel(context.WithoutCancel(ctx))
	queueDone := make(chan error, 1)
	go func() { queueDone <- q.Run(queueCtx) }()
	defer func() {
		stopQueue()
		if err := <-queueDone; err != nil {
			log.Error("stopping the queue", "err", err)
		}
	}()

	if cfg.Auth == config.AuthNone {
		log.Warn("authentication disabled (FRET_AUTH=none): do not expose Fret without protection in front")
	}
	log.Info("Fret is opening the dock", "version", version, "addr", displayAddr(ln.Addr()), "data", cfg.DataDir, "warehouse", cfg.DownloadDir)

	serveErr := make(chan error, 1)
	go func() { serveErr <- httpSrv.Serve(ln) }()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	log.Info("closing the dock…")
	bus.Close() // ends running SSE streams, otherwise Shutdown would wait for them
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("stopping the HTTP server: %w", err)
	}
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Info("dock closed")
	return nil
}

func displayAddr(a net.Addr) string {
	tcp, ok := a.(*net.TCPAddr)
	if ok && tcp.IP.IsUnspecified() {
		return fmt.Sprintf("http://localhost:%d", tcp.Port)
	}
	return "http://" + a.String()
}
