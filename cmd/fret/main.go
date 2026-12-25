// Command fret: self-hosted download manager.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"
	_ "time/tzdata" // embedded time zones: the Docker image has none, TZ=Europe/Paris must work

	"github.com/opalehq/fret/internal/app"
	"github.com/opalehq/fret/internal/config"
	"github.com/opalehq/fret/web"
)

// version is injected at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

const usage = `Fret, self-hosted download manager

Usage:
  fret serve [options]   opens the dock (web UI and API)
  fret add <link|file>…  creates a shipment on a running Fret (fret add -h)
  fret status            shows the state of the dock
  fret healthcheck       checks that a local Fret answers (for Docker)
  fret version           shows the version
  fret help              shows this help

Options of "fret serve": fret serve -h
"add" and "status" use FRET_URL (default http://localhost:8080)
and FRET_TOKEN (API token created in Settings).
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}

	switch cmd {
	case "serve":
		return serve(args, stderr)
	case "add":
		return cmdAdd(args, os.Stdin, stdout, stderr)
	case "status":
		return cmdStatus(stdout, stderr)
	case "healthcheck":
		return healthcheck(args, stderr)
	case "version", "-v", "--version":
		fmt.Fprintln(stdout, "fret", resolvedVersion())
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command: %s\n\n%s", cmd, usage)
		return 2
	}
}

func serve(args []string, stderr io.Writer) int {
	cfg, err := config.Load(args, os.Getenv)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "configuration:", err)
		return 2
	}
	log := cfg.Logger()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, cfg, log, resolvedVersion(), web.FS()); err != nil {
		log.Error("stopped on error", "err", err)
		return 1
	}
	return 0
}

// healthcheck queries /api/v1/health on the configured listening address (FRET_ADDR or -addr).
func healthcheck(args []string, stderr io.Writer) int {
	cfg, err := config.Load(args, os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, "configuration:", err)
		return 2
	}
	host, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		fmt.Fprintln(stderr, "invalid address:", err)
		return 2
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/api/v1/health", nil)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Fprintln(stderr, "Fret is not answering:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(stderr, "Fret answered", resp.Status)
		return 1
	}
	return 0
}

// resolvedVersion completes "dev" with the Git commit when the binary was built from the repository.
func resolvedVersion() string {
	if version != "dev" {
		return version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return version
	}
	var rev, dirty string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "-dirty"
			}
		}
	}
	if len(rev) >= 7 {
		return "dev-" + rev[:7] + dirty
	}
	return version
}
