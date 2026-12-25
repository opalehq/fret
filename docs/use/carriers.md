# Carriers and forwarders

Fret reaches files through two kinds of services:

- **Carriers** are the file hosters themselves: 1fichier, Rapidgator, MEGA, Google Drive, Dropbox,
  OneDrive, Nextcloud, WeTransfer, Internet Archive and about forty others, listed in
  [Supported services](../reference/services.md). Fret knows how to talk to each of them, with or without
  an account.
- **Forwarders** are debrid services: AllDebrid, Real-Debrid, Debrid-Link, Premiumize.me, TorBox,
  LinkSnappy, Mega-Debrid, DebridItalia, GeT24 and High-Way.me. With a paid subscription, they unlock
  links from many hosters (including hosters Fret has no carrier for) and deliver them at full speed.

Any other `http` or `https` link is downloaded as a **direct link**.

The **Carriers** screen lists them all, with the state of your accounts.

## How Fret chooses a route

For every parcel, when it leaves the dock, Fret tries in this order:

1. **Your forwarders** that support the link's hoster, one after the other;
2. **your premium account** at the carrier;
3. **the carrier's free mode**, when it has one;
4. **the link itself**, when no carrier knows it.

When a route fails because of the account (key refused, quota spent, link not supported by this
forwarder), Fret moves on to the next one by itself. When the file itself is the problem (dead link,
wrong password), it stops there: another route would get the same answer. When a forwarder is still
preparing the file and neither another one nor your premium account delivers it now, the parcel waits
**at customs** and asks again.

A link that leads to a web page rather than a file, with no carrier or forwarder for it, is held rather
than downloaded as an HTML page.

## Adding an account

On the **Carriers** screen, click the service: it shows on the right, on its carrier tag. Enter its
credentials and click **Add**. Fret checks them
at once with the service, then every 12 hours.

| Service | Credentials | Where to find them |
| --- | --- | --- |
| AllDebrid | API key | alldebrid.com, your account, **API keys** section |
| Real-Debrid | API token | real-debrid.com/apitoken |
| Debrid-Link | API key | debrid-link.com/webapp/apikey |
| Premiumize.me | API key | premiumize.me/account |
| TorBox | API key | torbox.app/settings |
| LinkSnappy | User name and password | Your LinkSnappy login |
| Mega-Debrid | User name and password | Your Mega-Debrid login |
| DebridItalia | User name and password | Your DebridItalia login |
| GeT24 | API secret | get24.org, **Settings**, **Apps**: create an API integration |
| High-Way.me | User name and password | Your High-Way.me login |
| 1fichier | API key | Your account settings (subscribers only). Without a key: free mode. |
| Rapidgator | User name and password | Your Rapidgator login. Without an account: see below. |
| Pixeldrain | API key, optional | pixeldrain.com/user/api_keys. Without a key: free mode. |
| Webshare | User name and password, optional | Your Webshare login (VIP). Without an account: free mode. |

Every other carrier needs no account: Fret downloads its **public links**, and its tag is stamped **Public
links**.

Credentials are encrypted on the server, and the API never shows them again: only the last four
characters of the key. Each service has one account in the interface: **Replace** changes its
credentials, **Remove** erases them.

Each service is a line of the list with its state; the selected one shows its **carrier tag** on the
right, stamped with that state, then its facts and its actions.

### Account states

| State | Meaning | Used for downloads |
| --- | --- | --- |
| **Approved** | Valid premium account | Yes |
| **To check** | Saved, not checked yet | Yes |
| **Not premium** | Valid key, but no subscription | No |
| **Expired** | The subscription has ended | No |
| **Refused** | The service rejects the key or the password | No |
| **Unreachable** | The check failed (service down, network) | Only if it was premium at the last successful check |
| **Disabled** | Turned off with **Disable** | No |

**Test** checks the account again right away. **Disable** keeps the account but stops using it.

When the service refuses the key during a download, the account turns **Refused** at once. When it
reports a spent quota, the account is set aside for one hour. In both cases, the parcel moves on to the
next route.

## Doors per carrier

Without a subscription, some carriers accept only a few parcels at a time from the same address:

| Carrier | At a time, without a subscription |
| --- | --- |
| 1fichier | 1 |
| MEGA | 1 |
| Rapidgator | 1 |
| Pixeldrain | 2 |
| Webshare | 2 |
| Others | 1 to 3, or no limit |

The other parcels of this carrier wait their turn **without blocking** the rest of the dock. As soon as
an approved forwarder or a premium account covers the carrier, the limit is lifted, and the parcels use
as many [dock doors](dock.md#dock-doors) as you allow.

## Free mode and customs

In free mode, some hosters impose a wait before a download (1fichier, for instance). The parcel is then
**Held at customs** until the given time, and leaves again on its own. Its page shows "At customs until
14:32".

**Rapidgator** without an account asks for a captcha, which Fret does not solve: its links wait, held,
until you add an account or a forwarder that supports Rapidgator.

## Forwarders

A forwarder is used for every hoster it supports. Fret fetches the list of these hosters from the
service and refreshes it every 6 hours; its sheet shows how many carriers it covers. Links of hosters
Fret has no carrier for are covered too, as long as the forwarder supports them.

The parcel page shows which forwarder unlocked it: "via AllDebrid".

## Direct links

Any `http` or `https` link that leads straight to a file is downloaded as is, segmented when the server
accepts partial downloads. Only links that lead to a web page need a carrier or a forwarder.

## More services

The services and what each of them supports are detailed in
[Supported services](../reference/services.md). A missing hoster can be added as a plugin: see
[Writing a plugin](../contribute/plugins.md).
