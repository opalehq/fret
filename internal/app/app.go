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
	"slices"
	"strings"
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
	"github.com/opalehq/fret/internal/plugin/androidfilehost"
	"github.com/opalehq/fret/internal/plugin/anonymninja"
	"github.com/opalehq/fret/internal/plugin/archiveorg"
	boxcom "github.com/opalehq/fret/internal/plugin/box"
	"github.com/opalehq/fret/internal/plugin/civitai"
	"github.com/opalehq/fret/internal/plugin/cloudmailru"
	"github.com/opalehq/fret/internal/plugin/cloudup"
	"github.com/opalehq/fret/internal/plugin/debriditalia"
	"github.com/opalehq/fret/internal/plugin/debridlink"
	"github.com/opalehq/fret/internal/plugin/docdroid"
	"github.com/opalehq/fret/internal/plugin/dropbox"
	"github.com/opalehq/fret/internal/plugin/easyupload"
	"github.com/opalehq/fret/internal/plugin/f2h"
	"github.com/opalehq/fret/internal/plugin/fexnet"
	"github.com/opalehq/fret/internal/plugin/filedon"
	"github.com/opalehq/fret/internal/plugin/filesfm"
	"github.com/opalehq/fret/internal/plugin/filester"
	"github.com/opalehq/fret/internal/plugin/get24"
	"github.com/opalehq/fret/internal/plugin/gigafile"
	"github.com/opalehq/fret/internal/plugin/googledrive"
	"github.com/opalehq/fret/internal/plugin/hidrive"
	"github.com/opalehq/fret/internal/plugin/highway"
	"github.com/opalehq/fret/internal/plugin/icedrive"
	"github.com/opalehq/fret/internal/plugin/icloud"
	"github.com/opalehq/fret/internal/plugin/jumpshare"
	"github.com/opalehq/fret/internal/plugin/kdrive"
	"github.com/opalehq/fret/internal/plugin/linksnappy"
	"github.com/opalehq/fret/internal/plugin/mediafire"
	"github.com/opalehq/fret/internal/plugin/mega"
	"github.com/opalehq/fret/internal/plugin/megadebrid"
	"github.com/opalehq/fret/internal/plugin/moddb"
	"github.com/opalehq/fret/internal/plugin/nextcloud"
	"github.com/opalehq/fret/internal/plugin/onedrive"
	"github.com/opalehq/fret/internal/plugin/onefichier"
	"github.com/opalehq/fret/internal/plugin/opendrive"
	"github.com/opalehq/fret/internal/plugin/pcloud"
	"github.com/opalehq/fret/internal/plugin/pixeldrain"
	"github.com/opalehq/fret/internal/plugin/premiumize"
	"github.com/opalehq/fret/internal/plugin/rapidgator"
	"github.com/opalehq/fret/internal/plugin/realdebrid"
	"github.com/opalehq/fret/internal/plugin/rootz"
	"github.com/opalehq/fret/internal/plugin/seafile"
	"github.com/opalehq/fret/internal/plugin/sfile"
	"github.com/opalehq/fret/internal/plugin/sharepoint"
	"github.com/opalehq/fret/internal/plugin/simfileshare"
	"github.com/opalehq/fret/internal/plugin/stackstorage"
	"github.com/opalehq/fret/internal/plugin/swisstransfer"
	"github.com/opalehq/fret/internal/plugin/top4top"
	"github.com/opalehq/fret/internal/plugin/torbox"
	"github.com/opalehq/fret/internal/plugin/transferit"
	"github.com/opalehq/fret/internal/plugin/udrop"
	"github.com/opalehq/fret/internal/plugin/webshare"
	"github.com/opalehq/fret/internal/plugin/wetransfer"
	"github.com/opalehq/fret/internal/plugin/xfilesharing"
	"github.com/opalehq/fret/internal/plugin/yandexdisk"
	"github.com/opalehq/fret/internal/plugin/yetishare"
	"github.com/opalehq/fret/internal/plugin/zoho"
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
	// Services without account, sorted by title: the list of the Carriers screen follows this order.
	public := slices.Concat([]plugin.Hoster{
		androidfilehost.New(pluginWeb),
		anonymninja.New(pluginWeb),
		archiveorg.New(pluginWeb),
		boxcom.New(pluginWeb),
		civitai.New(pluginWeb),
		cloudmailru.New(pluginWeb),
		cloudup.New(pluginWeb),
		docdroid.New(pluginWeb),
		easyupload.New(pluginWeb),
		f2h.New(pluginWeb),
		fexnet.New(pluginWeb),
		filedon.New(pluginWeb),
		filesfm.New(pluginWeb),
		filester.New(pluginWeb),
		gigafile.New(pluginWeb),
		hidrive.New(pluginWeb),
		icedrive.New(pluginWeb),
		icloud.New(pluginWeb),
		jumpshare.New(pluginWeb),
		kdrive.New(pluginWeb),
		moddb.New(pluginWeb),
		nextcloud.New(pluginWeb),
		onedrive.New(pluginWeb),
		opendrive.New(pluginWeb),
		pcloud.New(pluginWeb),
		rootz.New(pluginWeb),
		seafile.New(pluginWeb),
		sfile.New(pluginWeb),
		sharepoint.New(pluginWeb),
		simfileshare.New(pluginWeb),
		stackstorage.New(pluginWeb),
		swisstransfer.New(pluginWeb),
		top4top.New(pluginWeb),
		transferit.New(pluginWeb),
		udrop.New(pluginWeb),
		yandexdisk.New(pluginWeb),
		zoho.New(pluginWeb),
	}, xfilesharing.All(pluginWeb), yetishare.All(pluginWeb))
	slices.SortFunc(public, func(a, b plugin.Hoster) int {
		return strings.Compare(strings.ToLower(a.Title()), strings.ToLower(b.Title()))
	})
	registry := plugin.NewRegistry(
		append([]plugin.Hoster{
			onefichier.New(pluginWeb),
			rapidgator.New(pluginWeb),
			mega.New(pluginWeb),
			googledrive.New(pluginWeb),
			dropbox.New(pluginWeb),
			mediafire.New(pluginWeb),
			pixeldrain.New(pluginWeb),
			wetransfer.New(pluginWeb),
			webshare.New(pluginWeb),
		}, public...),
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
