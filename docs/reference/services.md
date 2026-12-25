# Supported services

| Service | Role | Account | Folders | Without a subscription |
| --- | --- | --- | --- | --- |
| [Direct links](#direct-links) | Built in | None | | Segmented when the server allows it |
| [AllDebrid](#alldebrid) | Forwarder | API key | | Not usable |
| [Real-Debrid](#real-debrid) | Forwarder | API token | | Not usable |
| [qBittorrent](#qbittorrent) | Client | User name and password, or API key | | |
| [Transmission](#transmission) | Client | User name and password, if it has them | | |
| [SABnzbd](#sabnzbd) | Client | API key | | |
| [NZBGet](#nzbget) | Client | User name and password | | |
| [1fichier](#1fichier) | Carrier | Optional API key | | 1 at a time, imposed wait, 1 segment |
| [Rapidgator](#rapidgator) | Carrier | User name and password | | Not supported (captcha) |
| [MEGA](#mega) | Carrier | None | Yes | 1 at a time, transfer quota per IP |
| [Google Drive](#google-drive) | Carrier | None | Yes | Public links |
| [Dropbox](#dropbox) | Carrier | None | As a zip | Public links |
| [MediaFire](#mediafire) | Carrier | None | Yes | Public links |
| [Pixeldrain](#pixeldrain) | Carrier | Optional API key | Lists | 2 at a time, 1 segment, daily limits |
| [WeTransfer](#wetransfer) | Carrier | None | Whole transfer | Public links |

How Fret chooses between them is explained in [Carriers and forwarders](../use/carriers.md).

## Direct links

Any `http` or `https` link to a file. Fret asks the server for the size and whether it accepts partial
downloads; if it does, the file is split into segments. A link that answers a web page is not
downloaded: it needs a carrier or a forwarder.

## Forwarders

### AllDebrid

- **Account**: API key, created on alldebrid.com in the **API keys** section of your account.
- Unlocks the links of every hoster AllDebrid supports; their list is refreshed every 6 hours.
- Downloads [torrents](../use/torrents-usenet.md#through-a-forwarder): magnets and `.torrent` files.
- Uses the official API v4.

### Real-Debrid

- **Account**: API token, at real-debrid.com/apitoken.
- Unlocks the links of every hoster Real-Debrid supports, with the number of connections it allows per
  file.
- Downloads [torrents](../use/torrents-usenet.md#through-a-forwarder): magnets and `.torrent` files.
- Uses the official REST API 1.0.

## Clients

Your own programs, driven by Fret: see [Torrents and usenet](../use/torrents-usenet.md).

### qBittorrent

- **Version**: 5.0 or later, with its Web interface turned on.
- **Carries**: magnets and `.torrent` files.

### Transmission

- **Version**: 4.0.1 or later, with its remote access turned on. In 4.0.0, a magnet stops by itself once its
  files are known.
- **Carries**: magnets and `.torrent` files.
- **Not offered by Transmission**: adding or banning a peer. Its files have two priorities, normal and high.

### SABnzbd

- **Version**: 4.0 or later.
- **Carries**: `.nzb` files.

### NZBGet

- **Version**: 24.3 or later, from [nzbget.com](https://nzbget.com). Older ones can damage files: 24.0 says it has
  repaired some that are still broken.
- **Carries**: `.nzb` files.
- **Files of a download**: only those it still has to receive are listed.

## Carriers

### 1fichier

- **Links**: `1fichier.com/?…` and its alias domains (`alterupload.com`, `cjoint.net`,
  `desfichiers.com`, `dfichiers.com`, `dl4free.com`, `megadl.fr`, `mesfichiers.org`,
  `piecejointe.net`, `pjointe.com`, `tenvoi.com`).
- **Premium**: API key from your account settings; uses the official API.
- **Free**: one file at a time, a single connection, and an imposed wait between files (the parcel is
  held at customs meanwhile).
- **Password-protected files**: supported.

### Rapidgator

- **Links**: `rapidgator.net`, `rapidgator.asia`, `rg.to`.
- **Premium**: your user name and password; uses the API v2.
- **Free**: needs a captcha, which Fret does not solve. Without an account or a forwarder that supports
  Rapidgator, its parcels are held ("subscribers only").

### MEGA

- **Links**: `mega.nz`, `mega.co.nz`, `mega.io`, `mega.app`; public file and folder links with their
  key after `#`.
- Files are decrypted while they are written, so resume and segments keep working.
- **Folders**: every file of the folder and its subfolders becomes a parcel.
- **Limits**: one file at a time, and a transfer quota per IP address. Past the quota, the parcel is
  held at customs for an hour.

### Google Drive

- **Links**: `drive.google.com`, `docs.google.com`, `drive.usercontent.google.com`; files and folders
  shared with "anyone with the link".
- The warning page shown for large files ("can't scan for viruses") is handled.
- **Folders**: files and subfolders are listed; native Google documents (Docs, Sheets…) are skipped,
  since they are not files.

### Dropbox

- **Links**: `dropbox.com` shared links and `db.tt` short links.
- A shared file arrives as is; a shared **folder** arrives as a zip archive built by Dropbox (then
  unpacked like any archive).
- Password-protected links are not supported.

### MediaFire

- **Links**: `mediafire.com` files and folders.
- **Folders**: files and subfolders are listed.
- **Password-protected files**: supported.
- MediaFire sometimes refuses automated clients (`403`); sending the parcel back to the dock later
  usually works.

### Pixeldrain

- **Links**: `pixeldrain.com`, `pixeldra.in`, `pixeldrain.net`; files (`/u/…`) and lists (`/l/…`).
- **API key** (optional), from pixeldrain.com/user/api_keys: with a subscription, it lifts the free
  limits.
- **Free**: two files at a time, one connection per file, and daily transfer limits. Past a limit, the
  parcel is held at customs; a file that requires a captcha or a subscription is held ("subscribers
  only").

### WeTransfer

- **Links**: `wetransfer.com/downloads/…` and `we.tl` short links.
- The whole transfer is downloaded: a single file as is, several files as one zip archive.
- **Password-protected transfers**: supported.

## Not supported

Captchas, and hosters without a carrier unless a forwarder supports them.
New carriers and forwarders are welcome: see [Writing a plugin](../contribute/plugins.md).
