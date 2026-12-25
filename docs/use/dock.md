# The dock

**The dock** is Fret's main screen: everything that is waiting, moving or just arrived. It updates
live; there is nothing to refresh.

![The dock: three doors busy and one free, the parcels listed by step, and the label of the selected parcel on the right](../screenshots/dock-dark.png)

## The title and its line

The title says what matters on the dock right now, in two tones: "4 parcels" then "in transit." (or
"at the dock.", "delivered.", "returned."). Under it, a line gives the total speed, the free doors
and the expected time of the last arrival among the parcels in transit. Torrents and usenet count in the
speed and the time; the gauge only limits the doors.

Above the title, a line of capitals sums up the state of the dock:

- **DOCK OPEN** or **DOCK CLOSED**. When **DOCK HOURS** is shown next to it, a
  [dock hours](dock-hours.md) slot is currently in force.
- The **gauge** (the speed limit in force) and the number of **segments per parcel**.

When the dock is closed, a warning says so under the title: no parcel leaves, and the parcels in
transit go back to the dock **keeping what they already received**. They resume when the dock opens
again. **Close the dock** and **Open the dock** come after the lists, next to **New shipment** (or
press **N** from any screen).

At the top of every screen, each word of the navigation carries a small count: the parcels on the
dock, the shipments in the [warehouse](warehouse.md), the carriers ready to deliver. The gear on the
right opens the [settings](settings.md).

## Dock doors

Each **door** is a download slot. The doors are the first section of the list, **At the doors**,
with how many are busy ("3 / 4"). Each door is a row, its number in front: a busy door shows its
parcel, the progress and the time left, with a yellow line under the row; a free door stays in the
list, faint, **waiting for a parcel**. The number of doors is set in [Settings](settings.md#dock-doors)
(3 by default, up to 12).

Some carriers also limit how many parcels they accept at once **without a subscription**: one at a
time for free 1fichier and MEGA, for instance. Their other parcels wait for their turn without
blocking the rest of the dock. A forwarder or a premium account that covers the carrier lifts this
limit. See [Carriers and forwarders](carriers.md#doors-per-carrier).

Parcels entrusted to [a client](torrents-usenet.md) or a forwarder's torrents take no door: they
are listed under **In transit**.

## The lists

Under the doors, the other parcels are listed by step of their journey. A step with no parcel is not
shown.

| List | Parcels |
| --- | --- |
| **At the dock** | Waiting for a door, held at the dock, or waiting for a new attempt after a missed delivery |
| **In transit** | Picked up, held at customs, inspected or being unpacked (those downloading are in a door) |
| **Delivered** | Arrived in the warehouse |
| **Unpacked** | Delivered archives whose content has been extracted |
| **Returns** | Dead links (return to sender), damaged parcels, and links already in the warehouse |

Each list shows up to 30 parcels, then "… and N more". Every parcel's status is explained in
[Statuses](../reference/statuses.md).

## The label of the selected parcel

Click a door or a parcel: the column on the right shows its **label**, laid on its drop zone. The
label carries the parcel number, its door, where it will be delivered, its weight, its carrier, its
shipment and its priority, a barcode, and a **tracking stub** stamped with its last steps. Under the
label come the file name in large type and a sheet with the shipment, the priority and what has
been received, then the folder where the file lands. **Open the parcel** opens its page, with its
actions and its full tracking history: see [Parcels and shipments](parcels.md).

## In what order parcels leave

When a door frees up, the dock picks the next parcel:

1. by **priority** of its shipment: **Express** first, then **Standard**, then **Overnight**;
2. then by the **position of the shipment** at the dock (the oldest first, unless you used
   **Move to the front**);
3. then in the order of the links within the shipment.

**Overnight** shipments only leave during a night slot of the [dock hours](dock-hours.md). Without any
night slot defined, "Overnight" simply means "after all the others".

## Collected shipments

Shipments received from a website or a browser extension by [collection](collection.md) arrive
**held**, in a **Collection** panel at the top of the dock: **Ship** sends them off, **Refuse** deletes
them. This
protects your dock from any web page that would send links on its own.

## Storing delivered shipments

When shipments have all their parcels delivered, a button **Store N delivered shipments**, next to the
**Delivered** list, moves them to
the [warehouse](warehouse.md) at once. Otherwise they leave on their own after the delay chosen in
[Settings](settings.md#warehouse) (24 hours by default). The dock thus only shows what is still moving.

## Connection indicator

The interface receives the changes from the server through a live stream. If the connection is lost
(the server restarts, the network drops), the indicator at the top right shows **Connection lost**,
then
**Connecting…**, and the dock reloads itself once the connection is back.
