# Notifications

Fret can tell you when a shipment is over, through [ntfy](https://ntfy.sh) (a phone or desktop
notification) or a **webhook** (a request to a program of yours). It can also tell
[S.O.K Server](#sok-server) to sort what was delivered. All are off until you fill them in, in
**Settings › Notifications**.

## When a message leaves

**One message per shipment**, once nothing moves in it any more:

- every parcel is delivered, returned to sender, damaged, held with an error, or already in the
  warehouse;
- the unpacking of its archives is over.

The message says how it ended: `48 delivered, 2 failed`. A damaged archive counts as
failed. One that could not be unpacked for another reason, such as a missing password, counts as
delivered, and the message says so.

- A parcel **you hold** is not a failure: the message waits until you release or delete it.
- A shipment whose parcels were all **Already in the warehouse** sends nothing.
- If you send a parcel back to the dock, or unpack again, the new outcome gets a new message.
- Turning automatic unpacking on later sends nothing for the shipments already reported.
- Shipments created before the update to Fret 1.1 send nothing, unless you send one of their parcels back
  to the dock or unpack them again.

If the service does not answer, or refuses the message, Fret tries again after 30 seconds, then less and
less often, up to every hour, for a day. Waiting messages survive a restart. One is dropped if its
topic or address is empty when its next attempt comes.

## ntfy

| Field | Use |
| --- | --- |
| **Topic** | The topic you subscribed to in the ntfy app: letters, digits, `-` and `_`. Empty: no ntfy message. |
| **Server** | `https://ntfy.sh` by default, or your own server. |
| **Access token** | Only for a protected topic (`tk_…`). |

> [!WARNING]
> Messages hold the **name of the shipment**. On a public server such as ntfy.sh, anyone who knows the
> topic can read them: choose a name nobody can guess, or use your own server with a token.

## Webhook

Fret sends a `POST` request with a JSON body to the **address**. With an **access token**, it adds the
header `Authorization: Bearer <token>`. Any `2xx` answer within 10 seconds means received; redirects are
not followed.

```json
{
  "event": "shipment.failed",
  "id": "5f0c1f0e9b7d4a52b0b8c1f3f1f0a6d2",
  "at": "2026-12-22T18:30:00Z",
  "shipment": {
    "id": 12,
    "name": "Holiday photos",
    "dir": "photos/2026",
    "source": "",
    "parcels": 3,
    "delivered": 2,
    "failed": 1,
    "notUnpacked": 0,
    "duplicates": 0,
    "bytes": 734003200,
    "problems": [{ "number": "FR-0042", "name": "photos-3.zip", "reason": "offline" }]
  }
}
```

| Field | Value |
| --- | --- |
| `event` | `shipment.delivered`, `shipment.failed` (at least one parcel failed or was not unpacked), or `test`, which has no `shipment` |
| `id` | Unique, and the same when a message is sent again: use it to ignore a repeated one |
| `name` | Empty for an unnamed shipment of several parcels |
| `dir` | Folder inside the warehouse, empty for its root |
| `source` | `collect` for a collected shipment, otherwise empty |
| `delivered`, `failed`, `duplicates` | Add up to `parcels`. `notUnpacked` counts among the delivered ones |
| `bytes` | Weight of the delivered parcels |
| `problems` | The first 50. `reason`: `offline`, `corrupted`, `held` (needs you) or `unpack` |

New fields may be added: ignore those you do not know. Links and error texts are never sent; the page of
the parcel has the details.

**Language of the messages** sets the language of the ntfy texts, one of the eight of the interface. The
webhook does not depend on it.

## S.O.K Server

[S.O.K Server](https://github.com/opalehq/S.O.K) (1.8 or later) sorts films, series and music into your
library. When a shipment is over, Fret tells it what was delivered, and S.O.K sorts it at once instead of
waiting for its next check.

1. In S.O.K, add the warehouse of Fret, or one of its folders, to the source folders. In Docker, both
   containers mount the same folder; the paths may differ.
2. In S.O.K, turn on **Automatic sorting** and create a key under **Sort as soon as a torrent ends**.
3. In Fret, enter the **address** of S.O.K, such as `http://sok:8080`, and the **sort key**.

Fret sends the names of the files and folders it placed in the warehouse, one request each
(`POST /api/sort-now`): the delivered parcels, and what came out of their archives. A shipment with
failures still sends what was delivered. If S.O.K does not answer, Fret tries again as for the other
messages. If its automatic sorting is off, the message is dropped.

## Trying it

Save, then **Send a test**: Fret sends a message at once and shows the answer of the service.

The addresses and tokens are encrypted in the database, and a saved token is never shown again. Leave its
field empty to keep it, or click **Remove the token**. If you change the ntfy server or the host of the
webhook or of S.O.K, enter the token or the key again: Fret does not send it elsewhere.
