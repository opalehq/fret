# Contributing to Fret

Thanks for your interest! Issues and pull requests are welcome.

## Before coding

- **A bug**: open an issue with the "Bug" template, the version (`fret version`) and the relevant logs
  (`FRET_LOG_LEVEL=debug`). Remove your API keys and private links.
- **A new feature**: open an issue first to discuss it, especially if it touches the dock, storage or
  the API.
- **A file hoster or a debrid service**: follow [Writing a plugin](https://opalehq.github.io/fret/contribute/plugins)
  ([source](docs/contribute/plugins.md)).
- **A security flaw**: never in a public issue, see [SECURITY.md](SECURITY.md).

## Setting up

Go 1.27, Node 24 with pnpm 12 (`corepack enable` installs the version pinned in `web/package.json`), sqlc
and golangci-lint 2. Then:

```sh
make dev-api   # terminal 1
make dev-web   # terminal 2: http://localhost:5173
```

The full guide, with every `make` target and the layout of the repository, is
[Development](https://opalehq.github.io/fret/contribute/development) in the documentation.

## Project rules

- **Everything in English**: code, comments, logs, API errors, docs, tests. The only exceptions are
  the texts shown in the other languages: the dictionaries of the UI in `web/src/lib/i18n/`, and
  `internal/notify/texts.go`.
- **Technical English in code and API** (`Package`, `File`, `Hoster`…); the **Fret lexicon** (shipment,
  parcel, carrier, dock…) only appears in displayed text, through `web/src/lib/i18n/en.ts` (the
  reference) and the seven other dictionaries. A new UI key goes into all eight
  files; TypeScript rejects a missing one.
- **English URLs**, for the UI as for the API.
- **SQL queries** in `internal/store/queries/*.sql` (ASCII only: sqlc miscounts multi-byte characters),
  then `make sqlc`. Every schema change goes through a new numbered migration in
  `internal/store/migrations/`.
- **Tests**: every behaviour of the dock, the downloader or a plugin has its test; external services are
  imitated with `httptest`, never called.
- **Documentation**: a user-visible change updates the pages of `docs/` (`make docs-dev` previews them with Docker)
  and an API change `docs/api/openapi.yaml`. `CHANGELOG.md` is written at release time, never by hand.
- **Before sending**: `make test lint` must pass.

## Pull requests

One PR = one topic, on its own branch from `develop`. Describe what changes and how you checked it (the
template asks for a **Summary** and a **Testing** list). Commit messages follow
[Conventional Commits](https://www.conventionalcommits.org/) with a scope from a closed list
(`feat(carriers): …`, `fix(queue): …`, `docs: …`): the list and the rules are in
[docs/contribute/development.md](docs/contribute/development.md#commits), and every pull request is
checked against them.

## How the project is run

Who reviews and merges, how a version is planned and how to become a member of the organisation:
[GOVERNANCE.md](https://github.com/opalehq/.github/blob/main/GOVERNANCE.md). Everyone follows the
[Code of Conduct](https://github.com/opalehq/.github/blob/main/CODE_OF_CONDUCT.md).

By contributing, you agree that your code is published under the AGPL-3.0 license.
