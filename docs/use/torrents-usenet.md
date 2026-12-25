# Torrents and usenet

Fret is neither a torrent client nor a usenet client: it **drives the one you already run**. You add a
magnet, a `.torrent` or a `.nzb` in the same place as your links; the client downloads it, Fret follows
it on the dock and stores the result in the warehouse.

| Client | Version | Carries |
| --- | --- | --- |
| **qBittorrent** | 5.0 or later | Magnets and `.torrent` files |
| **Transmission** | 4.0.1 or later | Magnets and `.torrent` files |
| **SABnzbd** | 4.0 or later | `.nzb` files |
| **NZBGet** | 24.3 or later | `.nzb` files |

Without a torrent client, [AllDebrid or Real-Debrid](#through-a-forwarder) can download a torrent for you.

## Connecting a client

![The Carriers screen: two clients connected, and the sheet of the selected one with its version, its downloads and its matching folder](../screenshots/clients-dark.png)

On the **Carriers** screen, under **Clients**, choose your program, fill in its **Address** (such as
`http://192.168.1.10:8080`) and its credentials, then click **Connect**. Fret checks them at once.

- **qBittorrent**: turn its Web interface on, then give its user name and password, or an API key with an
  empty user name where your version has them. In Docker, keep the **same port inside and outside** the
  container: qBittorrent refuses an address whose port is not its own.
- **Transmission**: turn its remote access on, then give its user name and password, if it has them. Use its
  **IP address**: Transmission may refuse a name it does not know, and an address outside its whitelist.
- **SABnzbd**: its API key is in its settings, under **General**.
- **NZBGet**: its user name and password are in its settings, under **Security** (`ControlUsername` and
  `ControlPassword`). Keep its history on (`KeepHistory`): Fret finds the finished downloads there.

Credentials are encrypted like those of your accounts. Changing the address asks for them again, so that
they never leave for another machine by mistake.

### Matching folders

To store a download, Fret has to **see the files of the client**. When both see them under the same path,
there is nothing to do. Otherwise, with Docker for example, add a line under **Matching folders**: the
folder as the client names it, and the same folder as Fret sees it.

| For the client | For Fret |
| --- | --- |
| `/downloads` | `/media/torrents` |

A parcel held with "Fret does not see the files of the client" points at this setting.

### With Docker

Give both containers **one common folder**, and put the warehouse in it:

```yaml
services:
  fret:
    # …
    user: "1000:1000"
    environment:
      FRET_DOWNLOAD_DIR: /media/warehouse
    volumes:
      - fret-data:/data
      - /srv/media:/media

  qbittorrent:
    # … saves into /media/torrents, as the same user
    volumes:
      - /srv/media:/media
```

> [!IMPORTANT]
> Two separate mounts count as two disks, even when their folders are on the same one. Fret then has to
> **copy** what it stores, and a shared torrent takes its space twice.

## Adding downloads

In [New shipment](new-shipment.md):

- paste **magnets** among your links;
- choose **Add a .torrent or .nzb**, or drop the files on the page.

One shipment can mix links, torrents and `.nzb` files: each takes its own way. Parcels entrusted to a
client take **no dock door**, and the gauge and the [dock hours](dock-hours.md) do not slow them: the
client has its own limits.

### Choosing the files of a torrent

Turn on **Choose the files before departure**: the torrent waits at the dock until you open its parcel and
pick what leaves. A magnet has to find its files first, which may take a moment. Transmission cannot stop
by itself at that point: Fret pauses it, and a little of the content may arrive before.

You can still change your mind on the way, from the parcel: take a file out, or let it go first. The
choice is closed once the parcel is stored. With a usenet client, a file taken out cannot come back.

## Following a download

The parcel shows its progress like any other. **Hold at the dock** and **Release** pause and resume the
download in the client, and what you do in the client shows in Fret.

The page of a torrent also has its **files**, its **trackers** (add, remove, announce again) and its
**peers** (add, ban). Transmission shows its peers, but lets no program add or ban
one. Only the host of a tracker is shown: its address often holds a personal key.

If the client stops answering, or Fret restarts, nothing is lost: the client goes on by itself and Fret
catches up.

## Storing in the warehouse

| | A torrent | A `.nzb` |
| --- | --- | --- |
| When | Its files are complete | The client has repaired and unpacked it |
| How | Hard links, or a copy to another disk | Moved |
| In the client | It goes on sharing | Its files have left |

With **hard links**, the warehouse and the client share the same data: the disk is used once. Shipments are
sorted into the [aisles](warehouse.md#aisles) as usual.

If the client downloads **straight into the warehouse**, there is nothing to move: the file is already in
its place.

**Archives inside a torrent** are unpacked next to it: see [Unpacking](unpacking.md#archives-inside-a-torrent).

If the usenet client puts several downloads in one folder (a sorting rule or script, or a category without a
folder for each job), Fret does not touch it, and holds the parcel with the reason.

## Deleting

| You delete | In the client | On the disk |
| --- | --- | --- |
| A parcel on its way | The download leaves too | The files stay, unless you ask otherwise |
| A delivered parcel, or its shipment | The torrent goes on sharing | The files stay |
| **Delete the files**, in the warehouse | The torrent goes on sharing | Those of the warehouse go |

When the client downloads straight into the warehouse, there is only one copy: Fret asks before deleting
the files **and** the torrent.

## What the client holds

**See its downloads**, on the sheet of the client, lists everything it holds, even what was added without
Fret. From there you can pause, resume or remove a download, see its **Details**, or **Take charge** of it:
it becomes a shipment, followed then stored like the others.

## Through a forwarder

AllDebrid and Real-Debrid also download torrents on their side. The parcel waits there without taking a
door; then each file of the torrent becomes a parcel, carried like a link. Your address never joins the
swarm, and nothing is shared from your side.

**Torrents carried by**, in New shipment, chooses between your forwarders and your torrent client. The
default is in [Settings](settings.md#dock-doors): a forwarder when there is one.

You can choose the files before departure here too. A torrent nobody shares comes back as a **Return to
sender**, with the reason of the service.

> [!NOTE]
> This was written from the documentation of both services and tested against a simulation, not with real
> accounts. If something goes wrong with yours, please open an
> [issue](https://github.com/opalehq/fret/issues).
