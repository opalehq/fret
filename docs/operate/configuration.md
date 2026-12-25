# Configuration

Fret has two levels of configuration:

- **startup options**, read once when Fret starts: addresses, folders, authentication, logs. They are
  set with environment variables or options of `fret serve`, and need a restart to change;
- **everything else** (doors, gauge, dock hours, accounts, clients, aisles, notifications, collection,
  unpacking…), stored in the database and changed live in [Settings](../use/settings.md) or through the API.

## Startup options

| Variable | Option | Default | Docker image | Purpose |
| --- | --- | --- | --- | --- |
| `FRET_ADDR` | `-addr` | `:8080` | `:8080` | Address of the interface and the API |
| `FRET_COLLECT_ADDR` | `-collect-addr` | `127.0.0.1:9666` | `:9666` | Address of [collection](../use/collection.md); `off` to disable it |
| `FRET_DATA_DIR` | `-data-dir` | `./data` | `/data` | Folder of the database and the encryption key |
| `FRET_DOWNLOAD_DIR` | `-download-dir` | `./downloads` | `/downloads` | The warehouse: root of every download |
| `FRET_AUTH` | `-auth` | `password` | `password` | `password`, or `none` behind an authenticating proxy |
| `FRET_LOG_LEVEL` | `-log-level` | `info` | `info` | `debug`, `info`, `warn` or `error` |
| `FRET_LOG_FORMAT` | `-log-format` | `text` | `text` | `text` or `json` |
| `TZ` | | system | UTC | Time zone of the [dock hours](../use/dock-hours.md) and of the [statistics](../use/warehouse.md#statistics), such as `Europe/Paris` |

An option given to `fret serve` wins over its environment variable:

```sh
FRET_ADDR=:9000 fret serve -addr :7000   # listens on :7000
```

An invalid value (`FRET_AUTH=ldap`, `FRET_LOG_LEVEL=chatty`) stops Fret at startup with a message that
names the option.

### Addresses

An address is `host:port`. `:8080` listens on every interface; `127.0.0.1:8080` only on the machine
itself, which is what you want behind a [reverse proxy](reverse-proxy.md) on the same host.

### Folders

Fret creates both folders if they do not exist. The data folder must be writable, otherwise Fret stops
at startup. What it holds is described in [Backup and restore](backup.md).

To store what a torrent or usenet client downloads, Fret must also see the folder of that client: see
[Matching folders](../use/torrents-usenet.md#matching-folders).

### Authentication

- `password` (default): a single password, chosen on the first visit, protects the interface and the
  API. Scripts use [API tokens](../use/settings.md#api-tokens).
- `none`: no sign-in at all. Only use it when a reverse proxy in front of Fret authenticates every
  request, and Fret cannot be reached any other way. See [Security](security.md).

### Logs

Fret writes its logs to the standard error output: `docker logs fret`, or `journalctl -u fret` with
systemd. `debug` details every request and every decision of the dock; `json` suits log collectors.

Logs may contain file names and links: check them before sharing them in a bug report.

## Development option

`FRET_DEV_CORS` (`-dev-cors`) allows the development server of the interface (`make dev-web`, on
`http://localhost:5173`) to call the API. Leave it empty in production. See
[Development](../contribute/development.md).

## Live settings

| Setting | Where | Default |
| --- | --- | --- |
| Dock doors | [Settings › Dock doors](../use/settings.md#dock-doors) | 3 |
| Segments per parcel | [Settings › Dock doors](../use/settings.md#dock-doors) | 4 |
| Gauge | [Settings › Gauge](../use/settings.md#gauge) | No limit |
| Torrents carried by | [Settings › Dock doors](../use/settings.md#dock-doors) | The forwarder, when there is one |
| Dock open | Dock band, Settings | Open |
| Dock hours | [Settings › Dock hours](../use/dock-hours.md) | None |
| Store delivered shipments | [Settings › Warehouse](../use/settings.md#warehouse) | After 24 hours |
| Forget stored shipments | [Settings › Warehouse](../use/warehouse.md#register-cleanup) | Never |
| Aisles | [Settings › Aisles](../use/warehouse.md#aisles) | None |
| Collection | [Settings › Collection and unpacking](../use/collection.md#settings) | On, with confirmation |
| Unpacking | [Settings › Collection and unpacking](../use/unpacking.md#options) | Automatic, archives kept |
| Notifications | [Settings › Notifications](../use/notifications.md) | Off |
| Accounts | [Carriers](../use/carriers.md) | None |
| Clients | [Carriers](../use/torrents-usenet.md#connecting-a-client) | None |

They are also available through the API: `GET` and `PUT` on `/settings/queue`, `/settings/aisles`,
`/settings/unpack`, `/settings/collect` and `/settings/notifications`; accounts and clients have their own routes, `/accounts`
and `/clients`. See the [API reference](/api/).
