# CLI reference

```txt
fret serve [options]   opens the dock (web UI and API)
fret add <link|file>…  creates a shipment on a running Fret
fret status            shows the state of the dock
fret healthcheck       checks that a local Fret answers (for Docker)
fret version           shows the version
fret help              shows this help
```

Without a command, `fret` runs `fret serve`.

## fret serve

Starts Fret: the interface, the API, the dock and collection. It runs until it receives `SIGINT`
(<kbd>Ctrl</kbd>+<kbd>C</kbd>) or `SIGTERM`, then stops cleanly: transfers save their progress and
resume at the next start.

| Option | Variable | Default |
| --- | --- | --- |
| `-addr` | `FRET_ADDR` | `:8080` |
| `-collect-addr` | `FRET_COLLECT_ADDR` | `127.0.0.1:9666` (`off` disables it) |
| `-data-dir` | `FRET_DATA_DIR` | `./data` |
| `-download-dir` | `FRET_DOWNLOAD_DIR` | `./downloads` |
| `-auth` | `FRET_AUTH` | `password` |
| `-log-level` | `FRET_LOG_LEVEL` | `info` |
| `-log-format` | `FRET_LOG_FORMAT` | `text` |
| `-dev-cors` | `FRET_DEV_CORS` | empty |

Each option is described in [Configuration](../operate/configuration.md). `fret serve -h` lists them.

## fret add

Creates a shipment on a running Fret, through its API.

```txt
fret add [options] <link|file>…
fret add [options] -
```

| Option | Default | Value |
| --- | --- | --- |
| `-name` | from the links | Shipment name |
| `-dir` | the [aisles](../use/warehouse.md#aisles) decide, or the warehouse root | Warehouse subfolder, such as `series/doc`, or `.` for the root |
| `-aisle` | none | Aisle, by its name; not with `-dir` |
| `-priority` | `standard` | `express`, `standard` or `night` (Overnight) |

A link may be a **magnet**, and an argument that ends with `.torrent` or `.nzb` is read as a file of this
machine. Who carries them is decided as in the interface: see [Torrents and usenet](../use/torrents-usenet.md).

Options come **before** the links. With `-` as the only link, the links are read from the standard
input, one per line (any text is accepted, as in [New shipment](../use/new-shipment.md)).

It prints the shipment and its parcels, with the state of each one (at the dock, or already known):

```txt
Shipment "Shipment of 2 parcels": 2 parcels
  FR-0012  ubuntu.iso  (at the dock)
  FR-0013  debian.iso  (at the dock)
```

## fret status

Prints the state of the dock, then every shipment on the dock with its parcels: number, status,
progress, weight and name.

```txt
DOCK OPEN · doors 1/3 · 2.0 MB/s · gauge unlimited

Ubuntu 24.04
  FR-0002  In transit   10%  314.6 MB  ubuntu-24.04.3-desktop-amd64.iso
```

## fret healthcheck

Calls `/api/v1/health` on the local Fret (the address of `FRET_ADDR`, or of `-addr`) and exits with `0`
if it answers within 3 seconds. The Docker image uses it as its health check.

## fret version

Prints `fret <version>`, for example `fret 1.3.0` (`fret v1.3.0` in the Docker image). A build from the
sources prints the output of `git describe` with `make build` (`fret v1.0.1-3-g1a2b3c4`), or `dev-<commit>`
with a plain `go build`.

## Environment of add and status

| Variable | Default | Use |
| --- | --- | --- |
| `FRET_URL` | `http://localhost:8080` | Address of the Fret to drive |
| `FRET_TOKEN` | none | API token, created in **Settings › API tokens** |

With `FRET_AUTH=none` on the server, no token is needed.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | Success |
| `1` | Failure: Fret unreachable, access denied, request refused, or `serve` stopped on an error |
| `2` | Wrong usage: unknown command, invalid option or configuration |
