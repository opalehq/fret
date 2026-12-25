# Statuses

Every parcel has one status at a time. The interface shows its label and a stamp; the API and the logs
use the technical name.

## Parcel statuses

| API | Label | Stamp | Dock list | Meaning |
| --- | --- | --- | --- | --- |
| `queued` | At the dock | <span class="stamp idle">At the dock</span> | At the dock | Waiting for a free door |
| `resolving` | Picked up | <span class="stamp transit">Picked up</span> | In transit | Fret looks for the best route and the direct link |
| `waiting` | Held at customs | <span class="stamp info">Customs</span> | In transit | The hoster imposes a wait; the parcel leaves again on its own |
| `downloading` | In transit | <span class="stamp transit">In transit</span> | In transit | The file is being downloaded |
| `retrying` | Missed delivery | <span class="stamp warn">Missed delivery</span> | At the dock | A temporary failure; a new attempt is planned |
| `paused` | Held at the dock | <span class="stamp idle">Held</span> | At the dock | Put aside by you, or waiting for an action (the reason says which) |
| `verifying` | Inspection on arrival | <span class="stamp transit">Inspection</span> | In transit | The received size is being checked |
| `extracting` | Unpacking | <span class="stamp transit">Unpacking</span> | In transit | The archive is being unpacked |
| `finished` | Delivered | <span class="stamp ok">Delivered</span> | Delivered, or Unpacked | The file is in the warehouse |
| `offline` | Return to sender | <span class="stamp err">Return to sender</span> | Returns | The link is dead or access is refused |
| `corrupted` | Damaged parcel | <span class="stamp err">Damaged</span> | Returns | Wrong size on arrival, or damaged archive |
| `duplicate` | Already in the warehouse | <span class="stamp idle">Already received</span> | Returns | Same link already known, or same file name already in the folder |

A delivered parcel whose archive was unpacked shows **Delivered and unpacked** and moves to the
**Unpacked** list; its status stays `finished`.

## The journey of a parcel

```txt
queued ──▶ resolving ──▶ downloading ──▶ verifying ──▶ finished ──▶ extracting ──▶ finished
(At the    (Picked up)   (In transit)    (Inspection)  (Delivered)  (Unpacking)    (Delivered,
 dock)          │             │                                                    unpacked)
                ├──▶ waiting (Held at customs) ──▶ back to queued when the wait is over
                ├──▶ offline (Return to sender)
                └──▶ paused (Held: password, subscribers only, action needed)

network error, 5xx ──▶ retrying (Missed delivery) ──▶ queued after the delay
                       after 5 attempts ──▶ paused
wrong size ──▶ corrupted (Damaged)
existing file or link ──▶ duplicate (Already in the warehouse)
```

The state machine refuses any transition that is not planned: a parcel never jumps from **At the
dock** to **Delivered**.

## Reasons of a held parcel

A parcel in `paused` shows its reason in its tracking history:

| History | Cause | What to do |
| --- | --- | --- |
| Held at the dock | You held it | **Release** |
| Held: password required | Protected link | Send it again with the password |
| Held: subscribers only | Premium file, or free mode not supported | Add an account or a forwarder, then **Release** |
| Held: action needed | Key refused, quota spent, link unsupported, disk error | Read the reason, fix it, then **Release** |
| Given up after 5 attempts | Repeated temporary failures | **Release** to try again |
| Held: Fret does not see the files of the client | The client and Fret see different paths | Fix the [matching folders](../use/torrents-usenet.md#matching-folders), then **Release** |
| Storing failed | Disk full, or a folder the client shares between downloads | Read the reason, fix it, then **Release** |
| Collected: awaiting confirmation | Received by [collection](../use/collection.md) | **Ship** on the dock |

## Account statuses

| API | Stamp | Meaning |
| --- | --- | --- |
| `unknown` | To check | Saved, not checked yet |
| `ok` | Approved | Valid premium account |
| `free` | Not premium | Valid credentials, no subscription |
| `expired` | Expired | The subscription has ended |
| `invalid` | Refused | The service rejects the credentials |
| `error` | Unreachable | The check failed (service down, network) |

A disabled account shows **Disabled**, whatever its last status. See
[Carriers and forwarders](../use/carriers.md#account-states).

## Client statuses

| API | Stamp | Meaning |
| --- | --- | --- |
| `unknown` | To check | Saved, not reached yet |
| `ok` | Connected | The client answers |
| `unreachable` | No answer | Stopped, or at another address; its parcels wait for it |
| `refused` | Refused | The client rejects the credentials |
| `unsupported` | Not supported | Too old, or another program |

A disabled client shows **Disabled**. See [Torrents and usenet](../use/torrents-usenet.md).
