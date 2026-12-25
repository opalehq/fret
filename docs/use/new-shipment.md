# New shipment

A **shipment** groups links that travel together: same folder, same priority, same password. Each link
becomes a **parcel**. Open the screen with **New shipment**, under the lists of the dock, or press **N** from any screen.

![New shipment: pasted links and magnets are recognised, weighed and checked before departure, with a preview of the label](../screenshots/new-shipment-dark.png)

## The waybill

Paste your links into **Links to ship**. The field accepts any text:

- every `http` or `https` link becomes a parcel, in the order of the text;
- every **magnet** becomes a parcel too, carried by your torrent client or a forwarder;
- a link pasted twice only counts once;
- anything else (words, other kinds of links) is ignored, and the number of ignored fragments is shown;
- the `#fragment` of a link is kept: MEGA links carry their decryption key there.

**Add a .torrent or .nzb** adds files, or drop them on the page. What carries them, and the choice of the
files of a torrent before departure: [Torrents and usenet](torrents-usenet.md).

A shipment holds up to **1,000 links**.

### Checking before departure

Less than a second after you stop typing, the links are checked with their carrier (the first 100 of
the waybill). Each row shows the detected name, the carrier, the weight and the availability, with
an icon:

| Availability | Meaning |
| --- | --- |
| **Available** | The file is online. For a folder link, the weight is the total of its files. |
| **Not found** | The link is dead or the folder is empty. The parcel is **left out** of the shipment. |
| **On departure** | The service gave no answer in advance; the link is checked when it leaves. |

This check is a preview: if it fails, you can still ship.

## The dispatch

The title counts the parcels to ship ("3 parcels to ship."), and the line above it what the paste gave
(links detected, fragments ignored). On the right, a **preview of the label** shows the shipment as it
will leave: its folder, its total weight, its carriers, its priority.

| Field | Use |
| --- | --- |
| **Shipment name** | Up to 120 characters. Empty: the file name for a single link, otherwise "Shipment of N parcels", written in the language of whoever looks at it. |
| **Password** | Password of protected links (1fichier, MediaFire, WeTransfer, or through a forwarder) and of archives to unpack. Up to 200 characters. |
| **Warehouse** | Subfolder of the warehouse where the files go, such as `series/doc`. Empty: the warehouse root. Once you have created [aisles](warehouse.md#aisles), choose **Automatic** (their rules decide when the first parcel leaves), one of them, or **Another folder**. |
| **Priority** | **Standard**, **Express** or **Overnight**, see below. |

The warehouse folder is always **inside** your download folder: `..` and absolute paths are refused.

**Ship N parcels** sends the shipment, as does **Cmd + Enter** (**Ctrl + Enter**) in the links field.
**Cancel** goes back to the dock.

### Priorities

| Priority | When the parcels leave |
| --- | --- |
| **Standard** | Next in line, in the order of the shipments |
| **Express** | Before every Standard and Overnight parcel, at the next free door |
| **Overnight** | During a night slot of the [dock hours](dock-hours.md); without any night slot, after all the others |

A running transfer is never interrupted to make room: priority decides who takes the **next** free
door. You can change the priority of a shipment later, from the page of any of its parcels.

## Folder links (consignments)

A folder link from MEGA, Google Drive, MediaFire or Pixeldrain (a list) is a **consignment**: when it
is picked up, Fret opens it and replaces it with one parcel per file, in the same shipment. Each of
these parcels then takes the best route on its own, and the folder tree is rebuilt in the warehouse.

A folder holds up to 1,000 files. Nested folders are opened in turn.

## Links already known

Fret does not download twice what it still knows. A shipment removed from the register, by hand or by the
[register cleanup](warehouse.md#register-cleanup), is forgotten. Otherwise:

- a link that is already at the dock or already delivered (including a shipment stored in the
  [warehouse](warehouse.md) register) becomes a parcel **Already in the warehouse**, which points at
  the first one;
- a file whose name already exists in the destination folder, or is being delivered there, is not
  overwritten: the parcel is also marked **Already in the warehouse**.

These parcels go to the **Returns** list of the dock. To download the file again, first delete or rename the
existing file in the warehouse, then open the parcel and use **Send back to the dock**.

## From the command line or the API

The same shipment can be created without the interface:

```sh
fret add -name "Holiday photos" -dir photos/2026 -priority express https://example.com/photos.zip
```

See [Command line](command-line.md) and [`POST /packages`](/api/shipments/post-packages/) in the API reference.
