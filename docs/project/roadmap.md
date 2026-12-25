# Roadmap

Everything in the rest of this documentation works today. This page says what each version brought and
where Fret goes next. It is a direction, not a promise of dates; ideas and votes are welcome in the
[issues](https://github.com/opalehq/fret/issues).

## Fret 1.3: torrents and usenet

Fret does not become a torrent or usenet client: it drives the one you already run.

- **[qBittorrent, Transmission, SABnzbd and NZBGet](../use/torrents-usenet.md)** connected to Fret, their
  downloads followed on the dock without taking a door.
- **Magnets, `.torrent` and `.nzb` files** added in the same place as links, and from the command line.
- **[Everything the client holds](../use/torrents-usenet.md#what-the-client-holds)**, even added without Fret,
  with its files, trackers and peers.
- **[The warehouse](../use/torrents-usenet.md#storing-in-the-warehouse)**: a finished torrent is stored there
  while it goes on sharing, without taking the space twice on the same disk, and its archives are unpacked.
- **[Torrents through AllDebrid and Real-Debrid](../use/torrents-usenet.md#through-a-forwarder)**, for those who
  run no client.

## Fret 1.2: the transfer engine

- **[Every connection stays busy](../use/parcels.md)** until the last byte: one that has finished takes
  half of the largest range left. A failing segment retries on its own instead of sending the whole
  parcel back to the dock.
- **[Connection limits learned for each host](../use/settings.md#dock-doors)**: when a carrier or a
  forwarder refuses extra connections, Fret goes on with the ones that work and starts the next parcels
  with as many.
- **[S.O.K Server](../use/notifications.md#sok-server)** told what was delivered, so that it sorts the
  files into your media library at once.
- **A test bench** that reproduces slow, limited and dropped connections, to measure each change.

## Fret 1.1: more from the warehouse

- **[Aisles](../use/warehouse.md#aisles)**: named warehouse folders whose rules sort the shipments, by
  extension, carrier or name.
- **[Register cleanup](../use/warehouse.md#register-cleanup)**: old shipments forgotten after a chosen
  delay, their files kept.
- **[Statistics](../use/warehouse.md#statistics)**: deliveries over time, by carrier and by forwarder.
- **[Notifications](../use/notifications.md)** when a shipment is over, through ntfy or a webhook.

## Fret 1.0

- The dock: dock doors, priorities, gauge, dock hours, segmented downloads with exact resume.
- Two forwarders (AllDebrid, Real-Debrid) and eight carriers (1fichier, Rapidgator, MEGA, Google Drive,
  Dropbox, MediaFire, Pixeldrain, WeTransfer), with folder links for four of them.
- Collection (Click'n'Load) and unpacking (ZIP, RAR, 7z).
- The warehouse: storing delivered shipments, a searchable register, the stock of the disk.
- Interface in eight languages, REST API with OpenAPI, command line, Docker image and binaries.

The details are in the [changelog](https://opalehq.github.io/fret/project/changelog/).

## Later

- More carriers and forwarders.
- **Import from pyLoad**: bring over the queue and the accounts.

## Not planned

These are out of scope for now, to keep Fret simple and safe:

- a built-in torrent or usenet client (Fret drives yours);
- solving captchas;
- several users with separate accounts;
- plugins loaded at runtime (plugins are compiled in, reviewed and tested);
- a mobile app (the interface works on phones).
