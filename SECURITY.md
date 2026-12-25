# Security

## Reporting a vulnerability

Do not disclose a vulnerability in an issue. Use **GitHub private reporting**: the repository's
*Security* tab › *Report a vulnerability*. Describe the problem, its impact and, if possible, how to
reproduce it. You will get an answer within a week.

## Supported versions

Only the latest released version receives security fixes.

## What Fret protects

- Password hashed with argon2id, sessions and API tokens stored as SHA-256 hashes.
- Credentials of accounts and of torrent and usenet clients encrypted (AES-256-GCM) with `data/secret.key`, never returned by the API.
- Notification addresses and tokens encrypted the same way; the tokens never returned by the API.
- Unsafe requests coming from another site refused; sign-in attempts limited per IP address.
- Downloads and unpacking confined to the warehouse (names cleaned, `..` and absolute paths refused,
  symbolic links ignored, no existing file overwritten).
- Click'n'Load collection: received shipments held until confirmation by default, local-only listening
  outside Docker.

With `FRET_AUTH=none`, Fret no longer protects its interface: it must then stay behind a reverse proxy
that authenticates.
