# Roadmap

Everything in this documentation works today. This page says what each version brought and where Fret
goes next. It is a direction, not a promise of dates; ideas and votes are welcome in the
[issues](https://github.com/opalehq/fret/issues).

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

## Next: the transfer engine

- **A test bench** that reproduces slow connections, connection limits and dropped connections, to
  test the engine and measure each change.
- **Dynamic segmentation**: a connection that has finished its range takes over half of the largest
  remaining one, so every connection stays busy until the last byte. A failing segment retries on its
  own instead of sending the whole parcel back to the dock.
- **Connection limits learned for each host**: when a carrier or a forwarder refuses an extra
  connection, Fret goes on with the ones that work and starts the next parcels below that limit.

## With S.O.K Server

Fret will tell [S.O.K Server](https://github.com/opalehq/S.O.K) when a shipment is delivered, so that it
sorts the files into your media library at once. It builds on the notifications of the warehouse. Today
S.O.K Server can already watch the warehouse folder: it skips files still being carried or unpacked.

## Later

- More carriers and forwarders.
- **Import from pyLoad**: bring over the queue and the accounts.

## Not planned

These are out of scope for now, to keep Fret simple and safe:

- torrents and magnet links;
- solving captchas;
- several users with separate accounts;
- plugins loaded at runtime (plugins are compiled in, reviewed and tested);
- a mobile app (the interface works on phones).
