# Upgrading

Fret follows [semantic versioning](https://semver.org/): a `1.x` release never breaks your setup; a
change that needs your attention only comes with a new major version, and is described in the
[changelog](https://opalehq.github.io/fret/project/changelog/).

## With Docker Compose

```sh
docker compose pull
docker compose up -d
```

To stay on a minor version, pin the tag: `ghcr.io/opalehq/fret:1.3` receives the `1.3.x` fixes only.

## With Docker

```sh
docker pull ghcr.io/opalehq/fret:latest
docker stop fret && docker rm fret
docker run -d --name fret … ghcr.io/opalehq/fret:latest   # same options as before
```

Your data is in the volumes: removing the container does not remove it.

## With the binary

Download the new archive, replace the `fret` program, and restart Fret (`sudo systemctl restart fret`
with systemd).

## What happens at startup

- The database is **migrated automatically**, step by step, each step in its own transaction.
- Parcels that were in transit go back to the dock and **resume where they were**.
- `fret version` and **Your access**, on the right of **Settings**, show the running version.

Downgrading is not supported: a database migrated by a newer version may not work with an older one.
Take a [backup](backup.md) before a major upgrade.

## Before you upgrade

Read the [changelog](https://opalehq.github.io/fret/project/changelog/) for the versions between yours and
the new one, especially anything marked **BREAKING CHANGES**.
