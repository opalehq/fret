# Parcels and shipments

Every file is a **parcel** with a number (`FR-0042`) that never changes, and every parcel belongs to a
**shipment**. Click a parcel on the dock to open its page.

![Parcel detail: its segments filling up in one bar, the tracking history and the stamped label](../screenshots/parcel-dark.png)

## The parcel page

- **The title** says where the parcel stands: "FR-0042" then "is in transit.", "is delivered.", "went
  back to the sender."… Above it, its carrier (and the forwarder that unlocked it, "via AllDebrid")
  and when it was registered; under it, what has been received and the expected time of arrival.
- **Reason**: when the parcel is held or failed, the message of the service or of Fret that explains
  why.
- **Segments**: the file from its first byte to its last, filled where it is received, with the number of
  connections at work. A connection that has finished its part takes half of the largest one left.
- **Tracking history**: every step with its time, from "Registered at the dock" to "Delivered to the
  warehouse" and "Unpacked".
- **Original link**: the link the parcel came from.
- **The label**, on the right: number, door, destination folder, weight, carrier, shipment, barcode,
  and a tracking stub with a **stamp for each of its last steps**, timed from the history. Under it,
  the file name in large type, then a sheet gives the weight, what was received, the speed and time left while it travels (or the number
  of attempts), and the folder where the file lands.

### Parcel actions

The buttons, under the shipment, depend on the status of the parcel:

| Button | Available when | Effect |
| --- | --- | --- |
| **Hold at the dock** | At the dock, in transit, at customs, missed delivery | Puts the parcel aside. In transit, the transfer stops and keeps what it received. |
| **Release** | Held at the dock | Sends the parcel back to the dock; it resumes where it stopped. |
| **Send back to the dock** | Missed delivery, at customs | Tries again now instead of waiting. |
| **Send back to the dock** | Return to sender, damaged, already in the warehouse | Gives the parcel a new chance, attempts counter reset. A damaged parcel starts over from zero. |
| **Delete** | Not delivered | Removes the parcel and its partial file. |
| **Remove from the dock** | Delivered | Removes the parcel from the dock; **the file stays in the warehouse**. |

A shipment left without any parcel disappears.

A parcel entrusted to a client also shows its files, and a torrent its trackers and peers:
see [Torrents and usenet](torrents-usenet.md#following-a-download). What **Delete** does in the client is
in [Deleting](torrents-usenet.md#deleting).

### Unpacking pending

When an archive could not be unpacked (missing password, missing volume), the page shows **Unpacking
pending** with a password field and an **Unpack** button. See [Unpacking](unpacking.md).

## The shipment

The same page shows the shipment the parcel belongs to, with actions on all of its parcels:

| Action | Effect |
| --- | --- |
| **Priority** | Standard, Express or Overnight; applies to the parcels that have not left yet. |
| **Store in the warehouse** | Shown when every parcel is delivered: moves the shipment to the [warehouse](warehouse.md) now. |
| **Move to the front** | Puts the shipment first in its priority at the dock. |
| **Hold all** | Holds every parcel that can be held. |
| **Release all** | Sends every held parcel back to the dock. |
| **Delete shipment** | Removes the shipment and its parcels. Partial files are erased; **delivered files stay in the warehouse**. |

Once the shipment is stored, the page says so and links to it in the warehouse.

## When something goes wrong

During a transfer, a segment that fails is tried again on its own while the others go on, and a refused
extra connection is given up. The parcel itself fails only when no connection makes progress. If its link
stops working on the way, Fret asks for a new one.

Fret classifies every failure of a parcel and reacts on its own:

| What happened | Status | What Fret does |
| --- | --- | --- |
| Network cut, server error (5xx), timeout (408), too many requests (429) | **Missed delivery** | New attempt after 10 s, then 20, 40 and 80 s, or later if the service asks for it. After 5 attempts, the parcel is held. |
| The hoster imposes a wait (free mode) | **Held at customs** | Waits until the given time (at least 30 s), then leaves again on its own. |
| Dead link or access refused when Fret asks for the file (404, 410, 403 and other 4xx, file removed by the hoster) | **Return to sender** | Stops. **Send back to the dock** if the link comes back. |
| Password missing or wrong | **Held at the dock** | Waits for you: give the password, then release the parcel. |
| File for subscribers only | **Held at the dock** | Waits for a premium account or a forwarder, then for you to release it. |
| Key refused, quota spent, unsupported link | **Held at the dock** | The reason says what to do; Fret first tries every other route. |
| Wrong size on arrival | **Damaged parcel** | Stops. **Send back to the dock** starts it over from zero. |

> [!NOTE]
> The password of a shipment is set when it is created. For a parcel held for its password, delete it
> and send its link again in a new shipment with the right password; for an archive, use the
> **Unpack** field instead.

### Resuming after a stop

Progress is saved every few seconds. When Fret stops (restart, update, crash) or the dock closes, the
parcels in transit go back to the dock and resume **exactly where they were**, as long as the server
still accepts to send parts of the file. A server that does not makes the parcel start over, rather
than risk a corrupted file. So does a file that changed at the sender since the parcel left (same size,
new version): its history says **The sender changed the file: starting over**.

A segment that receives nothing for 60 seconds is cut and restarted.

## Statuses

Every status, its stamp and its list are listed in [Statuses](../reference/statuses.md).
