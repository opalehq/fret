# Settings

Everything that changes how Fret runs day to day is set in **Settings** and applies **at once**,
without restarting. The few startup options (addresses, folders, authentication mode) are environment
variables: see [Configuration](../operate/configuration.md).

Each section has its name on the left and its settings on the right, one per line: a choice in words
(the chosen one in full ink), a switch, or a field. The right of the screen shows a live preview of
the [dock hours](dock-hours.md) and your access: the address of Fret, its access mode and its version.

## Gauge

The **gauge** is the maximum total speed of the dock, shared by every transfer. Pick a preset (20, 40,
80 or 120 MB/s), **No limit**, or click **Other** to type any other value. The lowest accepted value is
64 kB/s. Changing the gauge slows down or speeds up the running transfers right away.

[Dock hours](dock-hours.md) can lower the gauge during some slots.

## Dock doors

- **Dock doors**: how many parcels travel at the same time, 1 to 12 in the interface (the API accepts up
  to 20). Default: 3.
- **Segments per parcel**: how many parallel connections a large parcel may use, 1 to 16. Default: 4.
  A service may allow fewer (free 1fichier and free Pixeldrain accept a single one; Real-Debrid states
  its own maximum),
  and small files use fewer connections (one per 8 MiB). When a service refuses some of the
  connections, Fret goes on with the others and starts its next parcels with as many, for 24 hours or
  until it restarts.
- **Dock open**: when off, no parcel leaves and the parcels in transit go back to the dock with their
  progress. Same as **Close the dock** under the lists of the dock.
- **Torrents carried by**: shown when both a torrent client and a forwarder are connected. Who takes the
  torrents by default; each shipment can choose otherwise. See
  [Torrents and usenet](torrents-usenet.md#through-a-forwarder).

## Dock hours

Weekly slots to close the dock, limit the gauge or open the night slot of the **Overnight** shipments.
See [Dock hours](dock-hours.md).

## Warehouse

**Store delivered shipments**: how long a fully delivered shipment stays on the dock before moving to
the [warehouse](warehouse.md) register: 1 hour, 6 hours, 1 day (default), 3 days, 7 days, or **Never**
(only when you click **Store**).

**Forget stored shipments**: how long a stored shipment stays in the register: **Never** (default),
30 days, 90 days or 1 year. Its files stay in the warehouse. See
[Register cleanup](warehouse.md#register-cleanup).

## Aisles

Named folders of the warehouse, with the rules that sort shipments into them: see
[Aisles](warehouse.md#aisles). Changes apply once you click **Save the aisles**.

## Collection and unpacking

- **Collection (Click'n'Load)**: receive links from websites and browser extensions. The address Fret
  listens on is shown here. See [Collection](collection.md).
- **Confirm collected shipments**: collected shipments wait for your confirmation on the dock (on by
  default).
- **Automatic unpacking**: unpack ZIP, RAR and 7z archives as soon as they are complete (on by default).
- **Discard the boxes**: delete the archives after a successful unpacking (off by default).
- **Saved passwords**: one per line, up to 50; tried in order after the password of the shipment. See
  [Unpacking](unpacking.md#passwords).

## Notifications

One message when a shipment is over, through ntfy or a webhook, and S.O.K Server told what to
sort: see [Notifications](notifications.md).

## Appearance

These choices are kept **in this browser** only:

- **Theme**: **Night dock** (dark), **Day dock** (light), or **Auto** to follow the system.
- **Language**: chosen in a list. By default, the language of the browser, otherwise English.

## Dock access

**Change password**: type the current password and the new one (at least 8 characters). Every session
is closed, this one included: every device has to sign in again. API tokens keep working.

When Fret runs with `FRET_AUTH=none`, this section only reminds you that your reverse proxy must protect
it.

## API tokens

Tokens let the [command line](command-line.md) and your scripts use the API without a browser session.

1. Give the token a name (`NAS CLI`) and click **Create**.
2. **Copy** it at once: it is shown **only once**.
3. Use it in the `Authorization: Bearer <token>` header, or in `FRET_TOKEN` for the command line.

The list shows each token's name, its start and when it was last used. **Revoke** removes a token;
scripts using it lose access immediately.

## Your access

On the right of the screen: the address Fret is reached at, its access mode (**Password**, or **None
(reverse proxy)**) and its version.
