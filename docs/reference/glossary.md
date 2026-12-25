# Glossary

Fret's interface speaks logistics, in English and in French. The code and the API use the usual
technical words.

| Fret | French | Usual term | In the API |
| --- | --- | --- | --- |
| **The dock** | Le quai | Download queue | `queue` |
| **Shipment** | Envoi | Package, group of links | `package` |
| **Parcel** (`FR-0042`) | Colis | File | `file` |
| **Waybill** | Bordereau | List of links | `links` |
| **New shipment** | Nouvel envoi | Add links | `POST /packages` |
| **Dock door** | Porte de quai | Simultaneous download slot | `slots` |
| **Gauge** | Gabarit | Speed limit | `speedLimit` |
| **Segment** | Segment | Part of a file, fetched by one connection | `segments` |
| **Dock hours** | Horaires du quai | Schedule | `schedule` |
| **Night slot** | Créneau de nuit | Night window | `night` |
| **Carrier** | Transporteur | File hoster (1fichier, MEGA…) | `hoster` |
| **Forwarder** | Transitaire | Debrid service (AllDebrid…) | `debrid` |
| **Client** | Client | Torrent or usenet program driven by Fret | `clientId`, `/clients` |
| **Take charge** | Prendre en charge | Follow a download added without Fret | `POST /clients/{id}/downloads/{download}/take` |
| **Consignment** | Groupage | Folder link | `subdir` of each file |
| **Collection** | Collecte | Click'n'Load | `collect` |
| **Warehouse** | Entrepôt | Download folder, and the register of stored shipments | `warehouse` |
| **Register** | Registre | History of finished downloads | `GET /warehouse` |
| **Aisle** | Allée | Named warehouse folder with sorting rules | `aisle`, `/settings/aisles` |
| **Inspection on arrival** | Contrôle à réception | Integrity check | `verifying` |
| **Unpacking** | Déballage | Extraction | `extracting`, `unpack` |
| **Discard the boxes** | Jeter les cartons | Delete archives after extraction | `deleteArchives` |

## Parcel journey

| Fret | French | Status |
| --- | --- | --- |
| **At the dock** | À quai | `queued` |
| **Picked up** | Pris en charge | `resolving` |
| **Held at customs** | Retenu en douane | `waiting` |
| **In transit** | En transit | `downloading` |
| **Missed delivery** | Avis de passage | `retrying` |
| **Held at the dock** | Bloqué au quai | `paused` |
| **Inspection on arrival** | Contrôle à réception | `verifying` |
| **Unpacking** | Déballage | `extracting` |
| **Delivered** | Livré | `finished` |
| **Return to sender** | Retour expéditeur | `offline` |
| **Damaged parcel** | Colis endommagé | `corrupted` |
| **Already in the warehouse** | Déjà en entrepôt | `duplicate` |

## Priorities

| Fret | French | API |
| --- | --- | --- |
| **Express** | Express | `express` |
| **Standard** | Standard | `standard` |
| **Overnight** | De nuit | `night` |

The full identity (colours, type, logo) is described in [Brand](../brand/index.md).
