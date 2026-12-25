# Command line

The `fret` program that runs the server also drives a running Fret from a terminal, on the same machine
or another one. It talks to the [REST API](/api/) with an API token.

## Setting up

1. In **Settings › API tokens**, create a token and copy it.
2. Tell the command line where Fret is and which token to use:

```sh
export FRET_URL=http://nas:8080   # default: http://localhost:8080
export FRET_TOKEN=fret_…
```

With Docker, the command line is inside the image:

```sh
docker exec -e FRET_TOKEN=fret_… fret /fret status
```

## Adding links

```sh
fret add https://example.com/ubuntu.iso https://example.com/debian.iso
```

```text
Shipment "Shipment of 2 parcels": 2 parcels
  FR-0012  ubuntu.iso  (at the dock)
  FR-0013  debian.iso  (at the dock)
```

A link that is already at the dock is not carried twice: its line gives the parcel that has it.

```sh
fret add https://example.com/ubuntu.iso
```

```text
Shipment "ubuntu.iso": 1 parcel
  FR-0014  ubuntu.iso  (already at the dock as FR-0012)
```

With options, before the links:

```sh
fret add -name "Series" -dir series/doc -priority express URL1 URL2
```

`-aisle Films` sends the shipment to an [aisle](warehouse.md#aisles) instead of a folder. With neither, the
rules of the aisles choose; `-dir .` forces the warehouse root.

From a file or another command, with `-` to read the links from standard input:

```sh
cat links.txt | fret add -
```

Magnets, `.torrent` and `.nzb` files go in the same way, and may be mixed with links:

```sh
fret add "magnet:?xt=urn:btih:…" debian.torrent archive.nzb
```

They need a [client or a forwarder](torrents-usenet.md) to carry them. Keep the quotes around a magnet: its
`&` means something to the shell.

## Watching the dock

```sh
fret status
```

```text
DOCK OPEN · doors 1/3 · 2.0 MB/s · gauge unlimited

Ubuntu 24.04
  FR-0002  In transit   10%  314.6 MB  ubuntu-24.04.3-desktop-amd64.iso
Holiday photos
  FR-0003  At the dock    -         ?  holiday-photos-2024.zip
```

Every command and option is listed in the [CLI reference](../reference/cli.md).
