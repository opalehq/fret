# Your first shipment

This walk-through takes about five minutes. It assumes Fret is [installed](installation.md) and that
you have chosen your password.

## 1. Add your accounts (optional)

Open **Carriers** in the navigation. If you use a debrid service (AllDebrid, Real-Debrid) or have a
premium account at a file hoster (1fichier, Rapidgator, Pixeldrain), add its key there: Fret checks it
at once and shows **Approved** when it is valid.

You can skip this step. Without any account, Fret still downloads direct links and the free mode of
the hosters that allow it (1fichier, MEGA, Google Drive, Dropbox, MediaFire, Pixeldrain, WeTransfer).
See [Carriers and forwarders](../use/carriers.md).

## 2. Paste your links

Click **New shipment** (under the lists of the dock, or press **N**) and paste your links into **Links
to ship**. You can paste a whole block of text: Fret keeps the `http` and `https` links, one parcel per
link, and ignores the rest. Magnets are kept too, once a torrent client or a forwarder can carry them.

![New shipment: pasted links and magnets are recognised, weighed and checked before departure, with a preview of the label](../screenshots/new-shipment-dark.png)

A moment later, every link is checked with its carrier. Each row shows the detected file name, the
carrier, the weight and the availability:

- **Available**: the file is online.
- **Not found**: the link is dead. It will be left out of the shipment.
- **On departure**: Fret could not tell in advance (no information from the service); the parcel is
  checked when it leaves.

## 3. Prepare the dispatch

Under the links, everything is optional:

- **Shipment name**: by default, the file name for a single link, otherwise "Shipment of N parcels", in the language of the interface.
- **Password**: for links or archives protected by a password.
- **Warehouse**: a subfolder of your download folder, such as `series/doc`. Empty: the root.
- **Priority**: **Standard** (next in line), **Express** (takes the next free door) or **Overnight**
  (leaves during the night slot of the [dock hours](../use/dock-hours.md)).

The label on the right shows a preview of the shipment as it will leave.

## 4. Ship

Click **Ship N parcels**. You are back on **The dock**, where your parcels appear in the **At the
dock** list. As soon as a dock door is free, a parcel is **picked up** and takes the door, with its
speed and the time left.

## 5. Follow a parcel

Click a parcel: its label shows on the right, stamped at each step. **Open the parcel** opens its page:
its segments filling up in one bar, and its **tracking history**, step by step.

![Parcel detail: its segments filling up in one bar, the tracking history and the stamped label](../screenshots/parcel-dark.png)

When the parcel arrives, it is checked (**Inspection on arrival**), then **Delivered** to the
warehouse. If it was an archive, it is **unpacked** as soon as all of its volumes are in.

## 6. Find it in the warehouse

Once all its parcels are delivered, the shipment leaves the dock: 24 hours after its last parcel by
default, or at once if you click **Store**. It is then listed in the **Warehouse** register, where you
can search for it, unpack it again or delete its files. See [The warehouse](../use/warehouse.md).

## What next?

- Learn what the dock shows and how to steer it: [The dock](../use/dock.md).
- Add torrents and `.nzb` files: [Torrents and usenet](../use/torrents-usenet.md).
- Send links from your browser in one click: [Collection](../use/collection.md).
- Add links from a terminal or a script: [Command line](../use/command-line.md).
