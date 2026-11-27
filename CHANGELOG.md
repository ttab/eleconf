# Changelog

All notable changes after v1.0.0 are documented here. Entries are derived from
the release tags; the linked commits and PRs hold the detail.

## Unreleased

**Library change:** the package is now the planner elephant-environment
imports. `ConfigurationChange` gains `Scopes` and `MarshalChange`, and
`Execute` takes an `Executor` instead of `Clients`. The command-line tool
behaves as before.

**Behaviour change (`eleconf update`):** `update` reads schemas from the
hub, as the person running it, and requires `--env` (or `ENV`). Configure
the hub once per environment with `eleconf hub login --env <env> <hub-url>`.
See [The hub](README.md#the-hub).

Changes:

- `eleconf update` reads every schema of a set from the hub at the set's
  version, verifies the signed manifest as `hub-cli verify` does, refuses
  bytes that do not match the manifest, and locks the SHA-256 the manifest
  declares. A schema the hub does not hold at the set's version is named in
  the error. `NewHubSchemaSource` is the `SchemaSetSource` that does this.
- `eleconf hub login` signs in to the hub's issuer and records the hub for
  an environment: its address as the environment's `hub` endpoint, its OIDC
  configuration in a clitools environment named after the hub's host.
- The configuration format gains the environments' blocks: `core`,
  `plugin`, `flags`, `unit`, `environment`, `services` and `host`, shared in
  ordinary files and per environment in `<environment id>.env.hcl`. See
  [Environments](README.md#environments) and `examples/environment`.
  `eleconf apply` skips them with a note.
- A configuration is read from an `fs.FS` (`ReadTree`, `NewGitTreeFS`),
  without following symlinks and within limits on file count and size.
  This applies to `eleconf apply`, `update` and `generation pending` too.
- `Planner` and `Plan` compute the repository's changes and every
  environment's, with a digest over the changes and the scopes they need.
  Only the environments the installation holds are planned; the files of
  others are reported in `Plan.NotHeld` and never create an environment.
  Planning is deterministic, where it followed map order before.
- Schemas load through a `SchemaSetSource` the caller supplies;
  `AddressedSchemaSources` keeps `url_template` and `repository` working.
- Every refusal over the lockfile (a missing lockfile, a schema or
  exemplar without an entry, another version or hash) wraps
  `ErrLockMismatch`, and a plan whose tree does not make an environment's
  content wraps `ErrInvalidEnvironment`, so that a caller can name why a
  plan failed with `errors.Is`. The messages are unchanged but for the
  latter's prefix.
- Unregistering an unused meta type names the meta type.
- Dependency upgrades: elephant-api to v0.32.0, elephantine to v0.32.0.
  New dependency: elephant-public-api v0.4.0, for the hub's API.

## [v1.2.0] - 2026-10-29

**Behaviour change (environment selection):** `apply` and
`generation pending` now fail when no environment is given, instead of
reading and writing configuration in the shared `elephant-clitools`
directory itself. Pass `--env` or set `ENV`. See [Usage](README.md#usage).

Changes:

- `configure` gains `--env`, `--alias`, `--reset-endpoints` and
  `--well-known`, which sets up `tt-stage`, `tt-prod`, `ntb-stage` and
  `ntb-prod` and makes `stage` and `prod` aliases for the TT environments.
  `configure list` shows every environment with its URLs, alias target and
  token expiry.
- An environment without an OIDC configuration gives an error naming the
  `configure` command rather than a crash, and login prompts are written to
  stderr so output can be piped while logging in.
- The `examples/tt` configuration loads again; it declared `core/organiser`
  twice.
- Dependency upgrades: clitools to v1.1.1.

## [v1.1.1] - 2026-04-22

- `eleconf diff [<dir-a>] <dir-b>` compares the `.hcl` files in two
  configuration directories, listing added, removed and changed files followed
  by unified diffs.

## [v1.1.0] - 2026-04-14

- Document blocks accept the `type#variant` notation, such as
  `core/article#timeless`, so that variants can have their own statuses and
  workflows. A variant must be declared on its base type, and variants cannot
  declare variants of their own.

## [v1.0.0] - 2026-04-13

- First stable release, managing schemas, document types, statuses,
  workflows, metrics and meta types, including schema generations.
