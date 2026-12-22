# Releasing

Fret releases itself, as S.O.K does: every merge into `main` may publish a version. Nobody chooses the
number or writes the notes: [semantic-release](https://semantic-release.gitbook.io/) reads the commits
merged since the last version.

## Branches

- **`develop`** receives the work: each change has its own branch, merged into `develop` by a pull
  request.
- **`main`** only moves to release: a pull request from `develop` into `main`, merged with a merge
  commit. A documentation fix that must go online at once can also go straight into `main`.

## What a merge into `main` triggers

`.github/workflows/release.yml`:

1. **Checks**: the jobs of `ci.yml` (Go, interface, Docker build).
2. **Release**: semantic-release looks at the commits since the last version tag. Nothing to release
   (only `docs`, `ci`, `build`, `chore`, `test`, `refactor`, `style` commits): it stops there. Otherwise it
   writes the notes at the top of `CHANGELOG.md`, commits them as `chore(release): x.y.z [skip ci]`,
   tags `vx.y.z` and creates a **draft** GitHub release with the same notes.
3. **Sync develop**: `main` is merged back into `develop`, so that `develop` has the release commit.
4. **Binaries**: GoReleaser (`.goreleaser.yaml`) builds the archives from the tag, Linux only, amd64
   and arm64, with the license, the README, the changelog and `compose.yaml`, plus `checksums.txt`; they are
   attached to the draft. macOS and Windows get no binary: Docker serves them, and the code still builds
   there from source (`make build`).
5. **Docker image** `ghcr.io/opalehq/fret` for `linux/amd64` and `linux/arm64`, tagged `x.y.z`, `x.y`
   and `latest`.
6. **Publish**: once the archives and the image are there, the draft gets a line about the image and is
   published as the latest release; the documentation is rebuilt so that its changelog page shows the
   version. If a build fails, the release stays a draft.
7. **Website**: [fret.opalehq.dev](https://fret.opalehq.dev) shows the latest release when it is built. Its
   changes for a version wait on the branch `release/vx.y.z` of
   [opalehq/fret-site](https://github.com/opalehq/fret-site), made from its `main`. `publish`
   fast-forwards `main` to it, which Vercel deploys, and deletes the branch. This needs the `SITE_TOKEN`
   secret: a fine-grained token with _Contents: read and write_ on opalehq/fret-site. Without the branch,
   or if `main` moved since, `publish` calls the Vercel deploy hook of the website (`SITE_DEPLOY_HOOK`
   secret), which rebuilds `main` as it is. A failure only leaves a warning: the release goes on.
8. **Opale website**: the journal of [opalehq.dev](https://opalehq.dev) lists the releases of the
   family as GitHub gives them when it is built. `publish` calls its Vercel deploy hook, kept in the
   `OPALE_SITE_DEPLOY_HOOK` secret; without it, or if the call fails, the release goes on and the
   journal shows the version at its next build.

## Versions

The version follows [semantic versioning](https://semver.org/), from the commit types (see
[Commits](development.md#commits)):

| Commits since the last version | Version |
| --- | --- |
| `fix:` or `perf:` | **patch** (`1.0.1`) |
| `feat:` | **minor** (`1.1.0`) |
| `!` after the type, or a `BREAKING CHANGE:` footer | **major** (`2.0.0`) |
| Only other types | No release |

A breaking change is one that needs action from users (configuration, API, data); its footer says
what to do.

The version is set at build time (`-X main.version=…`); `fret version` prints it.

## Before merging `develop` into `main`

1. CI is green on `develop`.
2. The documentation describes what changes; screenshots in `docs/screenshots/` show the current
   interface.
3. The commit messages say what users get: they become the release notes.
4. The changes of the website, if any, are on its branch `release/vx.y.z`, level with its `main`.

## The documentation site

`.github/workflows/docs.yml` builds this site with Kiln's reusable workflow and publishes it on GitHub
Pages at every push to `main`, and again after each release. The repository must have **Settings ›
Pages › Source** set to **GitHub Actions**.
