# The warehouse

The **warehouse** is two things:

- on disk, your **download folder** (`/downloads` in Docker, set with `FRET_DOWNLOAD_DIR`), where every
  parcel is delivered;
- in the interface, the **Warehouse** screen: the **register** of the shipments that have arrived, the
  **stock** of the disk, and the **statistics** of the deliveries.

The dock keeps what is moving; the warehouse keeps what has arrived.

![The warehouse: the register of stored shipments and the label of the selected one](../screenshots/warehouse-dark.png)

## Where files go

Each shipment is delivered into its **warehouse folder**, chosen in [New shipment](new-shipment.md)
(`series/doc` gives `/downloads/series/doc/`), or at the root of the warehouse, unless an
[aisle](#aisles) takes it. A
[folder link](new-shipment.md#folder-links-consignments) rebuilds its own tree inside it.

File names are cleaned before writing: path separators, control characters and names reserved by
Windows are replaced, and very long names are shortened. A file being downloaded carries the
`.fret` extension until it is delivered, then takes its final name. An existing file is **never
overwritten**: the parcel is marked **Already in the warehouse** instead.

### Aisles

An **aisle** is a named folder of the warehouse, such as **Films** for `video/films`, created in
**Settings › Aisles**. Its rules sort the shipments sent without a folder:

| Rule | Matches |
| --- | --- |
| **Extensions** | The end of the file name: `mkv, mp4`. A volume counts as its archive: `film.7z.001` is a `7z`, `film.r00` a `rar`. |
| **Carriers** | The carrier of the parcel, by its name in Fret (`Google Drive`), or the domain of a direct link (`example.com`). |
| **Words in the name** | Text found in the name of the file or of the shipment, in any case: `s01`. |

- One matching rule on one parcel is enough, and the **first** matching aisle wins: order them with the
  arrows. An aisle without rules is only used when you choose it.
- The choice is made **once, for the whole shipment**, when its first parcel leaves: the real name
  of that parcel is known by then, and the volumes of an archive stay together. Without a match, the
  shipment goes to the root of the warehouse. Until then its folder shows as `…`.
- An aisle or a folder chosen in [New shipment](new-shipment.md) always wins over the rules.
- [Collected](collection.md) shipments are sorted too.
- Nothing is moved afterwards, even if you edit or delete the aisle.

## Storing shipments

A shipment is **stored** (it leaves the dock for the register) when **all** its parcels are delivered,
or already in the warehouse:

- automatically, after the delay set in [Settings › Warehouse](settings.md#warehouse): **24 hours**
  after its last parcel by default; choices go from 1 hour to 7 days, or **Never**;
- at once, with **Store N delivered shipments** on the dock, or **Store in the warehouse** on the page
  of one of its parcels.

A shipment with a return to sender or a damaged parcel stays on the dock, so that you see it.

Storing changes nothing on disk: it only moves the shipment from one screen to the other.

## The register

Stored shipments are listed from the most recent, 20 at a time (**Show N more** for the next ones).

- **Search the register**: a word of a shipment name, a parcel name or a link; or a parcel number such
  as `FR-0042`.
- **Carrier**: only the shipments that hold a parcel from this carrier.
- **Stored**: in the last 7 days, 30 days, or all.

Each shipment shows its weight, its number of parcels, its folder and its storing date. Click it: the
right of the screen shows its label (stamped registered, delivered and stored), its name in large type, its weight, carriers
and priority, its folder, the list of its parcels (with the folder tree of a consignment), and its
actions.

### Actions

| Action | Effect |
| --- | --- |
| **Unpack again** | Shown when archives of the shipment were not unpacked. Takes an optional password. |
| **Remove from the register** | Forgets the shipment. **Its files stay in the warehouse.** |
| **Delete the files** | Deletes the shipment **and its files**, see below. Asks for confirmation; it cannot be undone. |

**Delete the files** removes:

- every delivered file of the shipment;
- everything their unpacking placed in the warehouse;
- the folders left empty, the shipment folder included, but never the warehouse root.

It never touches a parcel **Already in the warehouse**: that file belongs to another shipment. A torrent
goes on sharing in its client: see [Torrents and usenet](torrents-usenet.md#deleting).

### Register cleanup

The register keeps everything unless you choose a delay in [Settings › Warehouse](settings.md#warehouse):
30 days, 90 days or 1 year. Fret then forgets the shipments stored for longer than that, checked every
minute, as if you had clicked **Remove from the register** on each:

- **no file is deleted**, and the [statistics](#statistics) keep their deliveries;
- a shipment stays while one of its parcels is damaged or carried again, while it is being unpacked, or
  if its unpacking failed;
- a forgotten link can be sent again: Fret no longer knows it was delivered. If the file is still at the
  same place, it is not overwritten: the parcel is **Already in the warehouse**.

## The stock

The title counts the stored shipments; under it, their total weight and the free space of the disk.
Above it, a line of capitals gives the storing delay and the parcels delivered this week.

Under the selected shipment, on the right:

- **Your disk**: the download folder, the space used of the disk's total, and a gauge;
- **Heaviest folders**: the 8 warehouse folders holding the most delivered data.

## Statistics

**Statistics**, next to **Register** at the top of the screen, counts the parcels delivered over the
last **30 days** (day by day), the last 12 months (**1 year**, month by month) or since the first one
(**All**, by month, then by year beyond three years):

- the chart gives the parcels of each day, month or year; point at a column, or move with the arrow
  keys, to read its date, its parcels and their weight;
- **By carrier** and **By forwarder** list who carried them. A direct link counts under its domain.

Only delivered parcels count: not returns to sender, damaged parcels or those **Already in the
warehouse**. The figures stay when you remove a shipment from the register or delete its files: Fret
keeps the date, the carrier, the forwarder and the weight of each delivery, never its name or link.
After an update from 1.0, the count starts with the parcels still known to the dock and the register.

Days follow the time zone of the server (`TZ`), like the [dock hours](dock-hours.md).

## Files you move yourself

Fret does not watch the folder. If you move or delete files by hand, the register still lists their
shipment; **Remove from the register** cleans it up.

As long as a shipment is in the register, its links count as delivered: sending one of them again gives
a parcel **Already in the warehouse**. To download a link again, remove its shipment from the register
first (and delete or rename the old file if it is still there).
