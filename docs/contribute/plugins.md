# Writing a plugin

New file hosters and debrid services are the most useful contributions. A plugin is a Go package in
`internal/plugin/<name>/`, compiled into the binary: a **carrier** (a file hoster) or a **forwarder**
(a debrid service).

A plugin knows nothing about the database or the dock. It receives a link (and, when there is one, an
account with its credentials already decrypted) and returns a direct link, or a **classified error**
that tells the dock what to do next.

## The interfaces

```go
// internal/plugin/plugin.go

// A carrier.
type Hoster interface {
    Name() string          // stable lowercase identifier: "1fichier"
    Title() string         // display name: "1fichier"
    Domains() []string     // recognised domains, the main one first
    Match(u *url.URL) bool // is this link mine?
    FreeSlots() int        // parcels at a time without a premium account (0 = no limit)
    Check(ctx context.Context, link string) (FileInfo, error)
    Resolve(ctx context.Context, link, password string, acc *Account) (Delivery, error) // acc nil: free mode
    AccountInfo(ctx context.Context, acc Account) (AccountStatus, error)
}

// A forwarder.
type Debrid interface {
    Name() string
    Title() string
    Hosts(ctx context.Context, acc Account) ([]string, error) // supported domains, cached 6 h by Fret
    Unrestrict(ctx context.Context, link, password string, acc Account) (Delivery, error)
    AccountInfo(ctx context.Context, acc Account) (AccountStatus, error)
}
```

- `Check` gives the name, the size and the availability of a file before departure (the waybill check
  of [New shipment](../use/new-shipment.md)). It must be quick and never download the file.
- `Resolve` and `Unrestrict` return a `Delivery`: the direct `URL`, and when the service gives them, the
  `Filename`, the `Size` and `MaxSegments` (`1` for a service that accepts a single connection). A
  forwarder fills `Via` with its display name. `Header` holds the headers the file server expects
  (cookie, referer); `Decrypt` returns the keystream of files the carrier encrypts (MEGA), from any
  offset, so that resume and segments keep working. `NoRanges` is for a file server that refuses partial
  requests instead of ignoring them: Fret then asks for the whole file, on one connection.
- `AccountInfo` checks an account: `Premium`, `ExpiresAt`, `Username`, and a readable `Detail` (quota,
  points).

### Optional interfaces

- **Accounts**: a carrier says what its account is made of with `Credentials() plugin.Credentials`:
  `CredKey` (an API key, the default), `CredLoginPassword` or `CredLoginKey` (a user name in
  `Account.Login` and a password or premium key in `Account.APIKey`), or `CredNone` (public links only:
  the Carriers screen shows no account form).
- **Folders**: a carrier that opens folder links implements `plugin.Folder` (`IsFolder(u)` and
  `List(ctx, link, password, acc)`). The listed files replace the folder link in the shipment, one
  parcel each. An `Entry` gives its subfolder in `Dir` (`"a/b"`) when `List` walks the whole tree
  itself (MEGA), or is a subfolder link with `Folder: true` when it does not (Google Drive, MediaFire):
  Fret then opens it in turn. Either way, the warehouse gets the same tree.

### Sites that share a software

Many file hosts run the same software. Before writing a carrier, check whether an engine already covers it:

- **XFileSharing** (`internal/plugin/xfilesharing/`) and **YetiShare** (`internal/plugin/yetishare/`): add the
  site to `Sites`, with its identifier, title, hosts and free slots.
- **Nextcloud** and **Seafile**: servers are recognised by the form of their links or by their name. Add to
  `Clouds` a hosted cloud whose links do not show it.

Only add a site whose free path works without a captcha, checked with a live link.

## Classifying errors

The dock decides what happens from the error kind, created with `plugin.Errorf(kind, …)` or
`plugin.WaitFor(delay, …)`:

| Kind | The dock |
| --- | --- |
| `ErrTemporary` | Missed delivery: tries again later, after `Wait` if given |
| `ErrWait` | Held at customs until `Wait` is over (wait imposed by the hoster, or file being prepared by a forwarder: the other forwarders are tried first) |
| `ErrOffline` | Return to sender (dead link); no other route is tried |
| `ErrPassword` | Held: password required; no other route is tried |
| `ErrPremium` | Held: subscribers only |
| `ErrAuth` | The account turns **Refused**, and the next route is tried |
| `ErrQuota` | The account is set aside for an hour, and the next route is tried |
| `ErrUnsupported` | This forwarder does not take this link: the next route is tried |
| `ErrPermanent` | Held: action needed |

An unclassified error counts as temporary. Error messages are shown to the user as the parcel's
**Reason**: write them in plain English and start with the service name (`"MEGA: transfer quota
exceeded"`).

The direct link is saved in the database and may appear in the logs: it must never hold the key or the
password of an account. A service whose only download link carries them does not fit.

## Helpers

- `plugin.Web` is an HTTP client with short timeouts and Fret's User-Agent. Its `Do` sends JSON or form
  bodies and the `Authorization: Bearer` header, and returns network errors already classified and
  stripped of the URL (which may hold a key). `plugin.HTTPStatusError(status, "Service")` classifies an
  HTTP status.
- For carriers without an API, `plugin.Forms`, `plugin.FindForm`, `plugin.Attrs`, `plugin.ParseSize`
  and `plugin.Text` read HTML forms, attributes and sizes; `plugin.IsFile` and
  `plugin.DispositionName` tell a file from a web page and read its name.
- `Web.FileAt` reads the name and size of a file from the headers of its direct link, and
  `plugin.OfflineInfo` turns an `ErrOffline` into the answer `Check` must give for a dead link.
  `plugin.Sleep` waits for a short countdown; leave the long ones to the dock with `plugin.WaitFor`.
- Expose the base address of the service in a field (`Base`, `API`…) so that tests can point it at a
  fake server.

## Registering it

Add the plugin to the registry in `internal/app/app.go`:

```go
// Services without account, sorted by title.
public := slices.Concat([]plugin.Hoster{
    archiveorg.New(pluginWeb),
    // …
    mypublichoster.New(pluginWeb),
}, …)
registry := plugin.NewRegistry(
    append([]plugin.Hoster{
        onefichier.New(pluginWeb),
        // …
        myhoster.New(pluginWeb), // takes an account
    }, public...),
    []plugin.Debrid{
        alldebrid.New(pluginWeb),
        // …
    },
)
```

The **Carriers** screen shows it right away. A carrier with `CredNone` needs nothing more: its tag says
that Fret downloads its public links. For a service that takes an account, tell where to find the
credentials: add it to `brand` in `web/src/routes/(app)/carriers/+page.svelte`, and its
`carrier.help.<name>` text to `web/src/lib/i18n/en.ts` and the seven other dictionaries. Mark it `customs`
when its free mode imposes waits.

## Testing it

Tests never call the real service: they imitate it with `httptest`, with answers copied from its
documentation or recorded by hand (and stripped of anything personal).

- `internal/plugin/plugintest` provides a fake service with canned replies per route and the recorded
  requests.
- See `internal/plugin/alldebrid/alldebrid_test.go` for a complete example: direct link, delayed link,
  wrong key, and one case per documented error code.
- Cover at least: a valid link, a dead link, a refused account, and every wait or limit the service
  documents.

For a one-off check against the real service, use a demo key when the service publishes one (AllDebrid:
`staticDemoApikeyPrem`), and never commit a personal key or link.

## Documenting it

Add the service to [Supported services](../reference/services.md) and to the tables of
[Carriers and forwarders](../use/carriers.md) when it takes an account.
