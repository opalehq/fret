<div align="center">

# Fret

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
  <img src="docs/assets/logo-light.svg" alt="Fret logo" height="72">
</picture>

**The self-hosted download manager where every file travels as a parcel.**

[![CI](https://img.shields.io/github/actions/workflow/status/opalehq/fret/ci.yml?branch=main&label=CI&logo=github)](https://github.com/opalehq/fret/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/opalehq/fret)](https://github.com/opalehq/fret/releases/latest)
[![Docker image](https://img.shields.io/badge/image-ghcr.io%2Fopalehq%2Ffret-2496ED?logo=docker&logoColor=white)](https://github.com/opalehq/fret/pkgs/container/fret)
![Go](https://img.shields.io/badge/go-1.27+-00ADD8?logo=go&logoColor=white)
![License](https://img.shields.io/badge/license-AGPL--3.0-blue)

[Website](https://fret.opalehq.dev) • [Features](#-features) • [Install](#-install) •
[User guide](https://fret.opalehq.dev/guide) •
[Documentation](https://opalehq.github.io/fret/) •
[Contribute](#-contribution)

</div>

---

## 👋 Why Fret?

Are you tired of a download queue that forgets everything after a restart,
of links that fail because a premium key expired, or of a stack of PHP, Python
and plugins to keep alive just to fetch a few files?

**Fret** was born to make downloading boring again, in the good sense. Paste
links into a **shipment**: each file becomes a **parcel** with its own label
and tracking number, goes through a **dock door**, travels **in transit**, is
**delivered** to the **warehouse** (your download folder) and, if it is an
archive, **unpacked**. Fret picks the best route for every parcel (your debrid
service, your premium account, the free mode or the direct link) and keeps
going on its own when one fails.

It is a modern, single-binary alternative to pyLoad: **one Go binary** (or a
Docker image under 20 MB) with the web interface built in, a SQLite database,
a REST API and a command line. No PHP, no Python runtime, no plugin zoo to
babysit.

---

## 📸 Screenshots

<!-- markdownlint-disable MD013 -->
<table>
  <tr>
    <td colspan="2"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dock-dark.png"><img src="docs/screenshots/dock-light.png" alt="The dock: three doors busy and one free, the parcels listed by step, and the label of the selected parcel on the right"></picture></td>
  </tr>
  <tr>
    <td colspan="2" align="center"><sub>The dock: the doors, the parcels by step, and the label of the selected parcel</sub></td>
  </tr>
  <tr>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/new-shipment-dark.png"><img src="docs/screenshots/new-shipment-light.png" alt="New shipment: pasted links and magnets are recognised, weighed and checked before departure, with a preview of the label"></picture></td>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/parcel-dark.png"><img src="docs/screenshots/parcel-light.png" alt="Parcel detail: its segments filling up in one bar, the tracking history and the stamped label"></picture></td>
  </tr>
  <tr>
    <td align="center"><sub>New shipment: links and magnets recognised, weighed and checked before departure</sub></td>
    <td align="center"><sub>Parcel detail: label, live segments and tracking history</sub></td>
  </tr>
  <tr>
    <td colspan="2"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/warehouse-dark.png"><img src="docs/screenshots/warehouse-light.png" alt="The warehouse: two shipments in stock in the register, with the free space on the disk and the stamped label of the selected shipment"></picture></td>
  </tr>
  <tr>
    <td colspan="2" align="center"><sub>The warehouse: delivered shipments in a searchable register, with the stock of your disk</sub></td>
  </tr>
</table>
<!-- markdownlint-enable MD013 -->

---

## ✨ Features

### 🚚 Downloads that survive anything

- **Segmented**: up to 16 connections per file, all busy until the last byte: one
  that has finished helps the slowest.
- **Adapts to each host**: when one refuses extra connections, Fret goes on with
  those it accepts, and remembers it.
- **Exact resume** after a network cut, a restart or a crash.
- **Checked on arrival**: the size is verified, and a file is never
  overwritten.

### 🛣️ The best route, every time

- **Debrid first**: AllDebrid and Real-Debrid, then your premium account, the
  free mode and the direct link.
- **Automatic fallbacks**: when a key is refused or a quota is spent, the
  parcel takes the next route on its own.

### 📦 Eight carriers

- 1fichier, Rapidgator, MEGA, Google Drive, Dropbox, MediaFire, Pixeldrain and
  WeTransfer, **folder links** included.
- Any other link goes by the **direct route**.

### 🧲 Torrents and usenet

- **The client you already run**: qBittorrent, Transmission, SABnzbd and
  NZBGet, driven from the dock.
- **One place for everything**: magnets, `.torrent` and `.nzb` files next to your
  links, with the choice of the files, trackers and peers.
- **Stored while shared**: a finished torrent joins the warehouse without taking
  the space twice on the same disk.
- **No client?** AllDebrid and Real-Debrid download torrents too.

### 🎛️ A dock you control

- **Dock doors** and **priorities** (Express, Standard, Overnight).
- A **speed gauge**, and weekly **dock hours** to close the dock, slow it down
  or open a night slot.

### 🗜️ Collection and unpacking

- **Click'n'Load** from websites and browser extensions.
- **ZIP, RAR and 7z** unpacked as soon as every volume is in.

### 🏬 The warehouse

- Delivered shipments leave the dock for a **searchable register**, with the
  stock of your disk and an optional cleanup of old entries.
- **Aisles**: named folders whose rules sort your shipments, by extension,
  carrier or name.
- **Statistics** of the deliveries: over time, by carrier and by forwarder.
- **Notifications** through ntfy or a webhook when a shipment is over.
- **[S.O.K Server](https://github.com/opalehq/S.O.K)** told what was delivered,
  so that it sorts it into your media library at once.

### 🎨 And everywhere

- **Built to be automated**: REST API described in OpenAPI, live event
  stream, API tokens, command line.
- **Secure by default**: argon2id password, cross-site protection, encrypted
  accounts, rootless distroless image.
- **8 languages**: English, French, German, Spanish, Italian, Portuguese,
  Russian and Polish.
- **Feels at home**: light and dark themes, accessible, and it works on
  phones too.

---

## 🏷️ The Fret vocabulary

The interface speaks logistics. The essentials:

| You know it as | In Fret |
| --- | --- |
| Download queue | **The dock** |
| Package / link group | **Shipment** |
| File | **Parcel** (`FR-0042`) |
| File hoster | **Carrier** |
| Debrid service | **Forwarder** |
| Download folder | **Warehouse** |

Every term is in the [glossary](https://opalehq.github.io/fret/reference/glossary).

---

## 📥 Install

| System | Package | Notes |
| --- | --- | --- |
| 🐳 Docker | `ghcr.io/opalehq/fret` | Recommended; also the way to run Fret on macOS and Windows |
| 🐧 Linux | Archive (`amd64`, `arm64`) | A single binary, see the [releases](https://github.com/opalehq/fret/releases/latest) |

Grab the latest version from the [download page](https://fret.opalehq.dev/download) or the
[GitHub releases](https://github.com/opalehq/fret/releases/latest).

```yaml
# compose.yaml
services:
  fret:
    image: ghcr.io/opalehq/fret:latest
    container_name: fret
    restart: unless-stopped
    ports:
      - "8080:8080" # web interface and API
      - "9666:9666" # Click'n'Load collection
    volumes:
      - fret-data:/data
      - fret-downloads:/downloads
    environment:
      TZ: Europe/Paris # time zone of the dock hours

volumes:
  fret-data:
  fret-downloads:
```

```sh
docker compose up -d
```

Open `http://localhost:8080`, choose your password, and send your first
shipment. New to Fret? The [user guide](https://fret.opalehq.dev/guide) walks you through it, in
eight languages.

> [!TIP]
> No debrid service or premium account is needed to start: Fret uses the free
> mode or the direct link when it has nothing better. Add your keys later in
> **Carriers**.

Next: the [installation options](https://opalehq.github.io/fret/guide/installation)
(host folders, systemd), [your first shipment](https://opalehq.github.io/fret/guide/first-shipment)
and [reverse proxy](https://opalehq.github.io/fret/operate/reverse-proxy) setups.

---

## 💻 For Developers

Fret is made to be driven by scripts. The same binary is a command line for a
running Fret, through its API (`FRET_URL`, and `FRET_TOKEN` created in the
settings):

```txt
fret serve [options]   opens the dock (web UI and API)
fret add <link|file>…  creates a shipment on a running Fret
fret status            shows the state of the dock
fret healthcheck       checks that a local Fret answers (for Docker)
fret version           shows the version
```

```sh
$ fret add https://example.com/ubuntu.iso https://example.com/debian.iso
Shipment "Shipment of 2 parcels": 2 parcels
  FR-0012  ubuntu.iso  (at the dock)
  FR-0013  debian.iso  (at the dock)
```

The REST API is described in OpenAPI ([`docs/api/openapi.yaml`](docs/api/openapi.yaml)),
with a live event stream for everything that moves on the dock.

To run Fret from source, you need Go 1.27, Node 24 with pnpm, sqlc and
golangci-lint:

```sh
# 1. Clone the project
git clone https://github.com/opalehq/fret.git
cd fret

# 2. Run the API and the interface with hot reload
make dev-api   # terminal 1
make dev-web   # terminal 2: http://localhost:5173

# Or build the full binary into bin/fret
make build
```

The code is organised in layers:

- `internal/queue`: the dock (doors, priorities, dock hours).
- `internal/carriers`: picks the route of each parcel, with its fallbacks.
- `internal/plugin`: one plugin per carrier and forwarder.
- `internal/clients`: the torrent and usenet clients Fret drives.
- `internal/transfer`: segmented downloads with exact resume.
- `internal/unpack` and `internal/clicknload`: unpacking and collection.
- `internal/notify`: notifications, through ntfy and a webhook, and S.O.K Server.
- `internal/api` and `web/`: the REST API and its SvelteKit interface.

The [developer documentation](https://opalehq.github.io/fret/contribute/development)
covers the architecture, every `make` target, writing a plugin and releasing.

---

## 📚 Documentation

| | |
| --- | --- |
| [Getting started](https://opalehq.github.io/fret/guide/what-is-fret) | What Fret is, installation, your first shipment |
| [Using Fret](https://opalehq.github.io/fret/use/dock) | The dock, shipments, carriers, torrents and usenet, warehouse, unpacking, notifications, collection, settings |
| [Operating Fret](https://opalehq.github.io/fret/operate/configuration) | Configuration, reverse proxy, security, backups, upgrades, troubleshooting |
| [Reference](https://opalehq.github.io/fret/reference/cli) | CLI, REST API, statuses, supported services, glossary |
| [Contributing](https://opalehq.github.io/fret/contribute/development) | Development, architecture, writing a plugin, releasing |

The sources of the documentation are in [`docs/`](docs/), readable on GitHub
too.

---

## 🛠️ Roadmap

**✅ Available**

- The dock: doors, priorities, gauge, dock hours, segmented downloads with
  exact resume
- The transfer engine: every connection busy until the last byte, connection
  limits learned for each host
- Two forwarders (AllDebrid, Real-Debrid) and eight carriers, with folder
  links for four of them
- Torrents and usenet through the client you already run (qBittorrent,
  Transmission, SABnzbd, NZBGet), and torrents through a forwarder
- Collection (Click'n'Load) and unpacking (ZIP, RAR, 7z)
- The warehouse: delivered shipments in a searchable register, with the stock
  of the disk, statistics of the deliveries and an optional cleanup
- Aisles: named warehouse folders with sorting rules
- Notifications when a shipment is over: ntfy, webhook
- S.O.K Server told what was delivered, so that it sorts it at once
- Interface in eight languages, REST API with OpenAPI, command line, Docker
  image and binaries

**🔭 Later**

- More carriers and forwarders
- Import from pyLoad: the queue and the accounts

**🚫 Not planned**

- A built-in torrent client, captchas, several users, plugins loaded at runtime

The details are in the [roadmap](https://opalehq.github.io/fret/project/roadmap)
and the [changelog](CHANGELOG.md).

---

## 🤝 Contribution

Open Source is at the heart of this project. Have an idea? Found a bug?

1. Take a look at the [Issues](https://github.com/opalehq/fret/issues).
2. Fork the project.
3. Create your branch from `develop` (`git checkout -b feat/super-feature`).
4. Submit your Pull Request!

Check out our [Contribution Guide](CONTRIBUTING.md) for the commit
conventions and the checks to run. New carriers are the most useful
contributions: see [writing a plugin](https://opalehq.github.io/fret/contribute/plugins).

> [!IMPORTANT]
> Please report vulnerabilities privately, never in a public issue: see
> [SECURITY.md](SECURITY.md).

---

<div align="center">

**Made with ❤️ by Opale**, the team behind [S.O.K](https://github.com/opalehq/S.O.K)

AGPL-3.0 License © 2026

<sub>Thanks to pyLoad, JDownloader and rclone, whose work documented the
protocols and services Fret talks to.</sub>

</div>
