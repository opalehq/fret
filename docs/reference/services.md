# Supported services

| Service | Role | Account | Folders | Without a subscription |
| --- | --- | --- | --- | --- |
| [Direct links](#direct-links) | Built in | None | | Segmented when the server allows it |
| [AllDebrid](#alldebrid) | Forwarder | API key | | Not usable |
| [Real-Debrid](#real-debrid) | Forwarder | API token | | Not usable |
| [Debrid-Link](#debrid-link) | Forwarder | API key | | Not usable |
| [Premiumize.me](#premiumizeme) | Forwarder | API key | | Not usable |
| [TorBox](#torbox) | Forwarder | API key | | Not usable |
| [LinkSnappy](#linksnappy) | Forwarder | User name and password | | Not usable |
| [Mega-Debrid](#mega-debrid) | Forwarder | User name and password | | Not usable |
| [DebridItalia](#debriditalia) | Forwarder | User name and password | | Not usable |
| [GeT24](#get24) | Forwarder | API secret | | Not usable |
| [High-Way.me](#high-wayme) | Forwarder | User name and password | | Not usable |
| [1fichier](#1fichier) | Carrier | Optional API key | | 1 at a time, imposed wait, 1 segment |
| [Rapidgator](#rapidgator) | Carrier | User name and password | | Not supported (captcha) |
| [MEGA](#mega) | Carrier | None | Yes | 1 at a time, transfer quota per IP |
| [Google Drive](#google-drive) | Carrier | None | Yes | Public links |
| [Dropbox](#dropbox) | Carrier | None | As a zip | Public links |
| [MediaFire](#mediafire) | Carrier | None | Yes | Public links |
| [Pixeldrain](#pixeldrain) | Carrier | Optional API key | Lists | 2 at a time, 1 segment, daily limits |
| [WeTransfer](#wetransfer) | Carrier | None | Whole transfer | Public links |
| [Webshare](#webshare) | Carrier | Optional user name and password | Yes | 2 at a time, 1 segment, no resume |
| [Yandex Disk](#yandex-disk) | Carrier | None | Yes | Public links |
| [Box](#box) | Carrier | None | Yes | Public links |
| [Cloud Mail.ru](#cloud-mailru) | Carrier | None | Yes | Public links |
| [Cloudup](#cloudup) | Carrier | None | Streams | Public links |
| [FEX.NET](#fexnet) | Carrier | None | Yes | Public links |
| [Files.fm](#filesfm) | Carrier | None | Yes | Public links |
| [GigaFile](#gigafile) | Carrier | None |  | Public links |
| [HiDrive](#hidrive) | Carrier | None | Yes | Public links |
| [Icedrive](#icedrive) | Carrier | None | Yes | Public links |
| [iCloud Drive](#icloud-drive) | Carrier | None |  | Public links |
| [Jumpshare](#jumpshare) | Carrier | None |  | Public links |
| [kDrive](#kdrive) | Carrier | None | Yes | Public links |
| [Nextcloud](#nextcloud) | Carrier | None | Yes | Public links |
| [OneDrive](#onedrive) | Carrier | None | Yes | Public links |
| [OpenDrive](#opendrive) | Carrier | None |  | Public links |
| [pCloud](#pcloud) | Carrier | None | Yes | Public links |
| [Seafile](#seafile) | Carrier | None | Yes | Public links |
| [SharePoint](#sharepoint) | Carrier | None | Yes | Links open to anyone |
| [STACK](#stack) | Carrier | None | Yes | Public links |
| [SwissTransfer](#swisstransfer) | Carrier | None | Whole transfer | Public links |
| [transfer.it](#transferit) | Carrier | None | Yes | Public links |
| [Zoho WorkDrive](#zoho-workdrive) | Carrier | None | Yes | Public links |

How Fret chooses between them is explained in [Carriers and forwarders](../use/carriers.md).

## Direct links

Any `http` or `https` link to a file. Fret asks the server for the size and whether it accepts partial
downloads; if it does, the file is split into segments. A link that answers a web page is not
downloaded: it needs a carrier or a forwarder.

## Forwarders

### AllDebrid

- **Account**: API key, created on alldebrid.com in the **API keys** section of your account.
- Unlocks the links of every hoster AllDebrid supports; their list is refreshed every 6 hours.
- Uses the official API v4.

### Real-Debrid

- **Account**: API token, at real-debrid.com/apitoken.
- Unlocks the links of every hoster Real-Debrid supports, with the number of connections it allows per
  file.
- Uses the official REST API 1.0.

### Debrid-Link

- **Account**: API key, at debrid-link.com/webapp/apikey.
- Unlocks the links of the hosters Debrid-Link reports as up, with the number of connections it allows
  per file.
- Uses the official API v2.

### Premiumize.me

- **Account**: API key, at premiumize.me/account.
- Unlocks the links Premiumize.me delivers at once. The services it only fetches into its cloud
  (Rapidgator, for instance) are left to the next route.
- Links protected by a password are not supported by its API.

### TorBox

- **Account**: API key, at torbox.app/settings, with a paid plan.
- Uses its "web downloads": TorBox first fetches the file, unless it already has it. Meanwhile the parcel
  is held at customs. The file also shows in your TorBox account.

### LinkSnappy

- **Account**: your user name and password.
- LinkSnappy may first fetch the file; the parcel is then held at customs.

### Mega-Debrid

- **Account**: your user name and password. Each sign-in cancels the previous one of the API.
- Links protected by a password are left to the next route.

### DebridItalia

- **Account**: your user name and password.
- Unlocks the links of the hosters DebridItalia lists.

### GeT24

- **Account**: the secret of an API integration, created in **Settings**, **Apps** at get24.org. You can
  revoke it there at any time.
- Uses the official API v0, with the number of connections it allows per file. While GeT24 prepares a
  file, the parcel is held at customs.
- Links protected by a password are not supported by its API.

### High-Way.me

- **Account**: your user name and password.
- High-Way.me may first fetch the file; the parcel is then held at customs.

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

### Webshare

- **Links**: `webshare.cz` files (`/#/file/…`) and folders (`/#/folder/…`).
- **VIP** (optional): your user name and password; uses the official API.
- **Free**: two files at a time, one slow connection per file. The free servers refuse partial downloads,
  so an interrupted parcel starts over from zero.
- **Folders**: files and subfolders are listed.
- **Password-protected files**: supported.

### Yandex Disk

- **Links**: `disk.yandex.*` and `yadi.sk`, files and folders (`/d/…`, `/i/…`).
- **Folders**: files and subfolders are listed.
- A file downloaded too often is blocked by Yandex for a while: the parcel is held at customs.
- **Password-protected links**: not supported.

### Box

- **Links**: `box.com` shared links (`/s/…`, `/v/…`), including those of a company (`company.box.com`).
- **Folders**: files and subfolders are listed.
- Links with a password or limited to a company are not supported.

### Cloud Mail.ru

- **Links**: `cloud.mail.ru/public/…`, files and folders.
- **Folders**: files and subfolders are listed.

### Cloudup

- **Links**: `cloudup.com` streams and files.
- **Streams**: every file becomes a parcel; notes and bookmarks are left out.
- **Password-protected streams**: not supported.

### FEX.NET

- **Links**: `fex.net/s/…`.
- **Folders**: files and subfolders are listed.
- **Password-protected links**: supported.

### Files.fm

- **Links**: `files.fm` and `failiem.lv`, files (`/f/…`) and folders (`/u/…`).
- **Folders**: files are listed. Files.fm may refuse to deliver the files of a folder outside its own
  pages.

### GigaFile

- **Links**: `gigafile.nu`. A link that holds several files arrives as one zip archive.
- **Files with a download key**: supported, the key is the password of the shipment.

### HiDrive

- **Links**: `my.hidrive.com`, `hidrive.ionos.com` and `hidrive.strato.com`, files (`/lnk/…`) and
  folders (`/share/…`).
- **Folders**: files and subfolders are listed.
- **Password-protected links**: supported.

### Icedrive

- **Links**: `icedrive.net/s/…`.
- **Folders**: files and subfolders are listed.

### iCloud Drive

- **Links**: `icloud.com/iclouddrive/…`, for a file.
- Shared folders ask for an Apple account: not supported.

### Jumpshare

- **Links**: `jumpshare.com/v/…` and `/share/…`.

### kDrive

- **Links**: `kdrive.infomaniak.com/app/share/…`.
- **Folders**: files and subfolders are listed.
- **Password-protected links**: supported.

### Nextcloud

- **Links**: the public links of any Nextcloud or ownCloud server, in the form
  `https://server/index.php/s/…`. The short form `/s/…` is recognised on the main hosted clouds, and on
  servers whose name holds `nextcloud` or `owncloud`.
- **Folders**: files and subfolders are listed.
- **Password-protected links**: supported.
- A share that only receives files has nothing to download.

### OneDrive

- **Links**: `1drv.ms` and shared `onedrive.live.com` links. Company links are [SharePoint](#sharepoint)
  ones.
- **Folders**: files and subfolders are listed.

### OpenDrive

- **Links**: `od.lk` and `opendrive.com` files.

### pCloud

- **Links**: `pcloud.link` and `u.pcloud.com`, `e.pcloud.com`, `my.pcloud.com`, European accounts
  included.
- **Folders**: files and subfolders are listed.
- **Password-protected links**: supported.

### Seafile

- **Links**: the public links (`/f/…` and `/d/…`) of servers whose name holds `seafile`, and of a few
  known ones (`keeper.mpdl.mpg.de`, `cloud.tsinghua.edu.cn`, `box.nju.edu.cn`).
- **Folders**: files and subfolders are listed.
- **Password-protected links**: not supported.

### SharePoint

- **Links**: `company.sharepoint.com/:x:/…` links shared with "anyone with the link", OneDrive for
  Business included.
- **Folders**: files and subfolders are listed.
- **Password-protected links**: supported.
- A link that asks to sign in is not supported.

### STACK

- **Links**: `name.stackstorage.com/s/…`.
- **Folders**: files and subfolders are listed.
- **Password-protected links**: supported.

### SwissTransfer

- **Links**: `swisstransfer.com/d/…`.
- Every file of the transfer becomes a parcel.
- **Password-protected transfers**: supported.

### transfer.it

- **Links**: `transfer.it/t/…`, the transfer service of MEGA. Files are decrypted while they are written.
- **Folders**: files and subfolders are listed.
- **Password-protected transfers**: supported.

### Zoho WorkDrive

- **Links**: `workdrive.zohoexternal.com/external/…` and the `zohopublic` addresses, in every region.
- **Folders**: files and subfolders are listed.
- When the owner does not allow downloads, the parcel is held. Password-protected links are not
  supported.

## Not supported

Torrents and magnet links, captchas, and hosters without a carrier unless a forwarder supports them.
New carriers and forwarders are welcome: see [Writing a plugin](../contribute/plugins.md).
