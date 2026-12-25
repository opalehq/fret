# Changelog

# [1.3.0](https://github.com/opalehq/fret/compare/v1.2.0...v1.3.0) (2026-12-25)

### Bug Fixes

* **queue:** count torrents and usenet in the speed of the dock ([9deb07e](https://github.com/opalehq/fret/commit/9deb07eecf0bac1fd232144b6ae80573794f877f))
* **queue:** keep a parcel released while its client is read ([7cf0793](https://github.com/opalehq/fret/commit/7cf079345ec4f2f03550d282f3967084c8b73cd4))
* **ui:** break long titles and file names between words ([576a2fe](https://github.com/opalehq/fret/commit/576a2fe156f5061d7e93df46560dcb4c30ee9814))
* **ui:** keep the height of the open parcel button on short screens ([72d9177](https://github.com/opalehq/fret/commit/72d9177f864d7a2ca0b89058d7dc9783519837eb))

### Features

* **api:** choose the files of a torrent, manage trackers and peers ([5e9726c](https://github.com/opalehq/fret/commit/5e9726ca0885b9ff28851b189852921bef9024e6))
* **api:** tell what each torrent client lets Fret do ([2a87a6b](https://github.com/opalehq/fret/commit/2a87a6b9d74a41a8ea7a0cc78547a38af021ae91))
* **cli:** add torrent and nzb files from the command line ([0f33a12](https://github.com/opalehq/fret/commit/0f33a12023eda9d949c39168d69c901e19b7595e))
* connect to external torrent and usenet clients ([a290f4c](https://github.com/opalehq/fret/commit/a290f4cece1083da81c12712a6de0eb6dfa294b2))
* drive qBittorrent ([9c23da8](https://github.com/opalehq/fret/commit/9c23da8fb9e2045462a9babd1c2b9ec448144609))
* **plugin:** download torrents through AllDebrid and Real-Debrid ([78df059](https://github.com/opalehq/fret/commit/78df059f4377f4ec940bdc7094ccfed51cca1b9d))
* **queue:** entrust nzb files to NZBGet ([8c603d9](https://github.com/opalehq/fret/commit/8c603d95361f8cafb588308fdb7f466d1c01ab80))
* **queue:** entrust nzb files to SABnzbd ([27b4528](https://github.com/opalehq/fret/commit/27b4528377132af2f40c64a8f8cc1204d082d72b))
* **queue:** entrust parcels to external clients ([fa91b96](https://github.com/opalehq/fret/commit/fa91b96812a2eeb96224d30523f24c38a9aee7c1))
* **queue:** entrust torrents to a forwarder ([a5ee016](https://github.com/opalehq/fret/commit/a5ee016a870d282ca97749289d0ce7a33fdd6549))
* **queue:** entrust torrents to Transmission ([4f84327](https://github.com/opalehq/fret/commit/4f843276218091774f17b2b7ff661ba9857fd889))
* **ui:** add nzb files and manage SABnzbd ([ab63d68](https://github.com/opalehq/fret/commit/ab63d688963e57a8730eea9a893574fd74f70066))
* **ui:** add torrents and manage external clients ([1a5d96a](https://github.com/opalehq/fret/commit/1a5d96abeb66c57ba7fef808b12b431dca3381a0))
* **ui:** send torrents through a forwarder ([fba63fc](https://github.com/opalehq/fret/commit/fba63fca4524de3c1e023d55a8d5c9f7f133b8a5))
* **ui:** show what is inside a torrent and choose its files ([00e9008](https://github.com/opalehq/fret/commit/00e9008f0a386db79b81d053e3b8e9916d10e6ca))
* **unpack:** unpack the archives inside torrents ([51f9143](https://github.com/opalehq/fret/commit/51f91431ff7a94669ad55798fbb37dd213511d07))
* **warehouse:** store torrents while they go on sharing ([3178455](https://github.com/opalehq/fret/commit/31784553c13d3294956afdff6666c905ed254475))

# [1.2.0](https://github.com/opalehq/fret/compare/v1.1.0...v1.2.0) (2026-12-24)

### Features

* **api:** tell S.O.K Server what was delivered ([fc8d381](https://github.com/opalehq/fret/commit/fc8d381a6481232495604349cee13d789de95686)), closes [#11](https://github.com/opalehq/fret/issues/11)
* **transfer:** keep every connection busy and learn the limit of each host ([d32920d](https://github.com/opalehq/fret/commit/d32920d5cfa84d8e4b43861cfbadbe4046654618)), closes [#23](https://github.com/opalehq/fret/issues/23) [#24](https://github.com/opalehq/fret/issues/24)
* **ui:** show the segments of a parcel as one bar ([3e90ea1](https://github.com/opalehq/fret/commit/3e90ea13bd1f970ec6e1648c3f60f37bb42970ce)), references [#23](https://github.com/opalehq/fret/issues/23)

# [1.1.0](https://github.com/opalehq/fret/compare/v1.0.1...v1.1.0) (2026-12-22)

### Bug Fixes

* **api:** refuse aisle settings without their list ([b340acf](https://github.com/opalehq/fret/commit/b340acfe82cd286b1d6c0492048009d04ddbff17))
* **cli:** leave the aisle out of fret add when none is chosen ([0a33d21](https://github.com/opalehq/fret/commit/0a33d21721452928e62d6abafffe4a046ba37c74))
* **i18n:** use the same Italian word for carriers in the aisles ([2a4ca1b](https://github.com/opalehq/fret/commit/2a4ca1b9cb9740f6074077644c1617c345bcaa9b))

### Features

* **api:** notify when a shipment is over, with ntfy or a webhook ([b7125ac](https://github.com/opalehq/fret/commit/b7125aca26adc5fb074b63aeb92e978e49d6ad4b)), closes [#13](https://github.com/opalehq/fret/issues/13)
* **ui:** show the statistics of the deliveries ([46ee3b9](https://github.com/opalehq/fret/commit/46ee3b98e679445be65ea385af169983aace8b93)), closes [#10](https://github.com/opalehq/fret/issues/10)
* **warehouse:** count the deliveries in a log of their own ([94a16f5](https://github.com/opalehq/fret/commit/94a16f502066fb7852e0cecab0f81d4caecd8f57)), references [#10](https://github.com/opalehq/fret/issues/10)
* **warehouse:** forget old shipments after a chosen delay ([43f6596](https://github.com/opalehq/fret/commit/43f65967759865cd67efe9a66df58e8d41500165)), closes [#9](https://github.com/opalehq/fret/issues/9)
* **warehouse:** sort shipments into aisles with rules ([f5657eb](https://github.com/opalehq/fret/commit/f5657ebd69ca6fd9a900c6d1bc0a7a1651788825)), closes [#8](https://github.com/opalehq/fret/issues/8)

## [1.0.1](https://github.com/opalehq/fret/compare/v1.0.0...v1.0.1) (2026-12-21)

### Bug Fixes

* **cli:** count one parcel and keep parcel numbers in fret add ([bf7339b](https://github.com/opalehq/fret/commit/bf7339bbd626eccfedb2802e5d5e9dd8c164048e)), closes [#15](https://github.com/opalehq/fret/issues/15)
* **transfer:** check the remote file version before resuming ([2c6b097](https://github.com/opalehq/fret/commit/2c6b0978cd562d188312f26b00e0f2adacd4badb)), closes [#25](https://github.com/opalehq/fret/issues/25)
* **transfer:** sync the file before saving download progress ([2056949](https://github.com/opalehq/fret/commit/20569494a2ae198d549a162781bb2e01f1c3ea43)), closes [#22](https://github.com/opalehq/fret/issues/22)

# 1.0.0 (2026-11-30)

* feat!: finish the 1.0 core in English with dock hours and consignments ([043ec9b](https://github.com/SOKTeam/fret/commit/043ec9b794ce30cd0258cb3ae89bfc8b36ed51be))

### Bug Fixes

* **queue:** let each client word an unnamed shipment ([afad17e](https://github.com/SOKTeam/fret/commit/afad17e5f085b1832f8b78d04a872180f4d75eb8))
* **transfer:** deliver empty files instead of failing on HTTP 416 ([72d3dbc](https://github.com/SOKTeam/fret/commit/72d3dbc3459b49a9624a21c9b0c678f48591515c))
* **ui:** keep the #fragment of links typed in New shipment ([0889876](https://github.com/SOKTeam/fret/commit/0889876f8574ea9dcc7aa0ed6747ef70a834d251))
* **ui:** list every heaviest folder of the warehouse ([cea56c9](https://github.com/SOKTeam/fret/commit/cea56c90ab33fa75dad73caa4b8aadfab1159ebf))
* **ui:** shrink long steps to fit the ink stamp ([d187788](https://github.com/SOKTeam/fret/commit/d187788ca565e426276063823e262287f77e2e08))

### Features

* add Click'n'Load collection and archive unpacking ([644e593](https://github.com/SOKTeam/fret/commit/644e5936b71b4ac2455b3b3df0f8fb4da5405e78))
* add the server foundation, authentication and embedded UI ([5e778c3](https://github.com/SOKTeam/fret/commit/5e778c357d63e0ec6efac8915d6b3884815987f0))
* **carriers:** add 1fichier, AllDebrid and Real-Debrid ([acb9f67](https://github.com/SOKTeam/fret/commit/acb9f671c5c64c352823e7fcd8ddc6e88a56fe2c))
* **carriers:** add seven carriers, from MEGA to WeTransfer ([7a4aba8](https://github.com/SOKTeam/fret/commit/7a4aba844aaad02c7f7eec2367554de452da2039))
* **dock:** download links with resume, segments and live tracking ([715dcd2](https://github.com/SOKTeam/fret/commit/715dcd27721dfa94108fbc233d368042651fca1c))
* **i18n:** speak the eight languages of the SOKTeam family ([bfbdaf0](https://github.com/SOKTeam/fret/commit/bfbdaf0d41d498b49e5f2293f6cd197e5ffb845a))
* **ui:** add the warehouse screen ([f7608b8](https://github.com/SOKTeam/fret/commit/f7608b8de352d97b8c01e3d548e355f172932c37))
* **ui:** align the frame and the dock doors with S.O.K Server ([aa1bb47](https://github.com/SOKTeam/fret/commit/aa1bb47ea557a310da5f9a07eb9f3a7facaa0743))
* **ui:** give the dock and parcel titles the S.O.K line and two tones ([c2d3d19](https://github.com/SOKTeam/fret/commit/c2d3d19568e6e30e8434f020ba36be34fbb09000))
* **ui:** give the sign-in and first run the lit cube of S.O.K's login ([f755d66](https://github.com/SOKTeam/fret/commit/f755d665cfafb5cc066bc787c376ccb6e064f73e))
* **ui:** lay out the settings like S.O.K, with a live preview of the hours ([3c71bcc](https://github.com/SOKTeam/fret/commit/3c71bccc4332e9a600c12313abac033de44a2cb4))
* **ui:** list the carriers and show the picked one on a carrier tag ([e82e889](https://github.com/SOKTeam/fret/commit/e82e88954e785e8db364b083f9e57a8267bcfbae))
* **ui:** move the interface to the SOKTeam design system ([81ee17c](https://github.com/SOKTeam/fret/commit/81ee17c6cb190130198beb27433f1a35f052af81))
* **ui:** redesign the dock with the parcel label scene ([c1e2e17](https://github.com/SOKTeam/fret/commit/c1e2e177e7ed09f3b74fdc3abadfa72139c4f930))
* **ui:** redesign the new shipment screen with a label preview ([6fd2a7e](https://github.com/SOKTeam/fret/commit/6fd2a7eaa9855d01f24223db9a1a936784393ff8))
* **ui:** redesign the parcel page with its stamped label ([fbc46b3](https://github.com/SOKTeam/fret/commit/fbc46b37ba41348d36adc4c315b040c502546158))
* **ui:** redesign the warehouse around the selected shipment ([7cb04f5](https://github.com/SOKTeam/fret/commit/7cb04f5a62c94a348f462660c1e5f16a2fa93a1f))
* **ui:** translate the interface and finish the screens ([8ba8dee](https://github.com/SOKTeam/fret/commit/8ba8dee2b2bf44e34fc75389904cfaa186ce8caf))
* **warehouse:** store delivered shipments away from the dock ([7fe15d5](https://github.com/SOKTeam/fret/commit/7fe15d58cceb5075fd0470a605b1d88cd1cb54b9))

### BREAKING CHANGES

* FRET_COLLECTE_ADDR and -collecte-addr are renamed to
  FRET_COLLECT_ADDR and -collect-addr; saved collection settings are migrated
  (migration 0005).

## What 1.0.0 brings, in short

From 1.0.0 on, the notes of each version are written from its commits when it is released, above this
summary. Versions follow [semantic versioning](https://semver.org/).

### Added
- **Warehouse** screen: delivered shipments are stored away from the dock after a delay (24 hours by
  default, adjustable or never) or with **Store**; a searchable register (name, link, parcel number,
  carrier, period) with unpack again, remove from the register and delete the files (unpacked content
  included); stock: disk space, stored shipments, deliveries of the week, heaviest folders.
- **Dock hours**: weekly windows to close the dock, reduce the gauge or open the night slot for
  "Overnight" shipments; time zone set with `TZ`.
- **Interface in eight languages**, those of the SOKTeam family: English, French, German, Spanish,
  Italian, Polish, Portuguese (Portugal) and Russian, with the logistics lexicon and the informal
  address in each; the browser language by default, otherwise English, with a choice in the settings;
  plurals, sizes, speeds and dates written the way each language writes them; tracking history
  translated from codes sent by the server.
- Code 128 barcode on parcel labels.
- Seven new carriers: **Rapidgator** (premium account: user name and password), **MEGA** (public files
  and folders, decrypted while downloading), **Google Drive**, **Dropbox**, **MediaFire**, **Pixeldrain**
  (optional API key) and **WeTransfer**.
- **Consignments**: a folder link (MEGA, Google Drive, MediaFire, Pixeldrain) is split into one parcel per
  file in the same shipment, keeping the folder tree (subfolders, archives unpacked where they are).
- Accounts made of a user name and a password (or premium key); carriers with public links only show no
  account form.
- Documentation: installation, configuration, writing plugins, OpenAPI description of the API.
- Open source project files: AGPL-3.0 license, contribution guide, security policy, issue templates;
  release configuration (GoReleaser, multi-architecture image).

### Changed
- The whole repository is in English (code, logs, API errors, CLI, docs); English is the default
  interface language.
- `FRET_COLLECTE_ADDR` and `-collecte-addr` renamed to `FRET_COLLECT_ADDR` and `-collect-addr`.
- Secondary text contrast raised to WCAG AA (4.5:1) in both themes.
- The interface is built with pnpm (`pnpm-lock.yaml`) instead of npm.
- Carriers are shown by their name (Google Drive) rather than their identifier (googledrive).
- Fret joins the **SOKTeam** family, next to S.O.K: repository `SOKTeam/fret`, Go module
  `github.com/sokteam/fret`, image `ghcr.io/sokteam/fret`, documentation `sokteam.github.io/fret`.
- **New look**, the SOKTeam design shared with S.O.K Server: Geist and Geist Mono, dark by default
  (light follows the system), the navigation in words with a count on each, screen titles written as a
  sentence, keys lit from above, dotted sheets, a signal yellow accent and a new logo (the S.O.K cube,
  sealed with yellow tape). On the right of every screen, the selected item is shown on a scene: a
  parcel is a real shipping label laid on its drop zone, stamped in ink at each step of its journey.
- The dock doors are rows of the list, a free door included; the actions follow the list.
- **Settings** laid out like S.O.K Server: a section per theme, one setting per line (choices in words,
  switches), a live preview of the dock hours on the right. Changes apply at once; edited dock hours
  are saved with a button.

### Fixed
- An empty file (0 bytes) is delivered instead of failing with "range refused" (HTTP 416 on the probe).
- Links typed in **New shipment** keep their `#fragment`: MEGA links carry their key there.

## [0.4.0] - collection and unpacking
- Click'n'Load collection (`/flash/add`, `/flash/addcrypted2`) with confirmation of received shipments.
- Automatic unpacking of ZIP, RAR (RAR5, multi-volume) and 7z, saved passwords, "Discard the boxes"
  option, manual retry with a password.

## [0.3.0] - carriers
- 1fichier (free and premium), AllDebrid and Real-Debrid plugins; encrypted and verified accounts.
- Resolution chain with fallbacks, doors per carrier, customs, waybill check.

## [0.2.0] - the dock
- Segmented downloader with exact resume, gauge, stalled transfers restarted.
- Dock: doors, priorities, missed deliveries, returns to sender, duplicates, resume on restart.
- `fret add` and `fret status` CLI; The dock, New shipment and Parcel detail screens.

## [0.1.0] - foundation
- Single binary (REST API, SSE stream, embedded UI), SQLite, authentication, Docker, CI.
