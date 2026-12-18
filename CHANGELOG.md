# Changelog

All notable changes after v1.0.0 are documented here. Entries are derived from
the release tags; the linked commits and PRs hold the detail.

## [v1.5.0] - Unreleased

**Breaking (configuration format):** the configuration directory holds only
what installations share, and is the content of the deployment's one
environment. `<environment id>.env.hcl` files are gone, and so are the
`services` attribute, the `environment` block's `label` and the `host`
block's `observability_collector`; a directory that still has any of them
fails to read, naming the file and what to change. Move the rest of each
`.env.hcl` file into an ordinary `.hcl` file, let stage and production
follow their own branches, and set the label (elephant-environment's
`--environment-label`), the service addresses and the collector (the
newsroom client's) in each deployment's configuration. See
[Moving from v1.4](README.md#moving-from-v14).

**Breaking (`eleconf environment`):** `get`, `update`, `validate`, `abandon`
and `publishers list|add|remove` take no environment id: `--env` selects the
installation, which is the environment. `update` loses `--lower`, and
`eleconf apply` no longer asks a second time for a lowering.

**Breaking (library):** the planner plans one environment.
`WithEnvironments` is `WithEnvironment`; `Plan.Environments` is one
`Plan.Environment` (nil when the tree has no environment blocks), and
`Plan.Unplanned` a bool; `Plan.NotHeld`, `Plan.Lowers`,
`ErrEnvironmentNotHeld`, `EnvironmentFileSuffix`, `Config.EnvironmentIDs`,
`Config.EnvironmentFiles`, `EnvironmentState.Exists`, the `ID` of
`EnvironmentValidation`, `EnvironmentPlan` and `EnvironmentChange`, and
`EnvironmentChange.Lower` and `Lowers` are removed.
`Environments.GetEnvironmentState` and `GetEnvironmentChange` take no id,
and `Config.EnvironmentContent` takes no argument. An environment with no
revision plans its first, over revision 0, so the first apply on an empty
deployment writes revision 1. Builds against the single-environment
`elephant.environment.v1` API.

**Behaviour change (plan digests):** the environment change's serialised
form no longer carries `"id"`, so every plan's digest changes once.

Changes:

- `eleconf plan` and `eleconf apply` say whether the environment's change
  starts a new generation, and `apply` whether the revision it wrote is
  current or registering with collab. Neither prints an environment id or
  environments the installation does not hold.
- The planner's environment change warns when it starts a new generation
  (`EnvironmentChange.NewGeneration`, `Plan.NewGeneration`).
- `examples/environment` is the one shared file, `chrome.hcl`.

## [v1.4.0] - 2026-12-17

**Breaking (library):** `HubSchemaClient.GetArtifactAsset` returns a
`*connect.ServerStreamForClient`, following elephant-public-api v0.5.0, where
the hub streams an asset in chunks. `hubv1connect.HubServiceClient` still
implements the interface; an implementation of your own has to stream.

**Behaviour change (hub):** reading schemas needs a hub that serves
`GetArtifactAsset` as a stream, which is elephant-public-api v0.5.0 or later.

Changes:

- Dependency upgrades: elephant-api to v0.35.3, elephant-public-api to
  v0.5.1, elephantine to v0.34.1, revisor to v1.0.4, go-git to v5.19.5, hcl
  to v2.26.0 and urfave/cli to v3.15.2. (#26)

## [v1.3.0] - 2026-12-09

**Library change:** the package is now the planner elephant-environment
imports. `ConfigurationChange` gains `Scopes` and `MarshalChange`, and
`Execute` takes an `Executor` instead of `Clients`.

**Behaviour change (`eleconf apply`):** eleconf no longer works out or
applies changes itself. `eleconf apply` asks the installation's
elephant-environment to apply the plan of its config source's head, as you,
and no longer takes `--dir`. `eleconf plan` shows the installation's plan,
and `eleconf source` registers the config source. See
[Moving from applying a working copy](README.md#moving-from-applying-a-working-copy).

**Behaviour change (`schema_set`):** a schema set is a name, a version and
its schemas, which load from the hub only. A directory whose sets still have
`repository` or `url_template` fails to read, with a message saying what to
change. See [Schema sets](README.md#schema-sets).

**Behaviour change (`eleconf update`):** `update` reads schemas from the
hub, as the person running it, and requires `--env` (or `ENV`). Configure
the hub once per environment with `eleconf hub login --env <env> <hub-url>`.
See [The hub](README.md#the-hub).

Changes:

- `eleconf environment` reads an environment in elephant-environment and
  writes it through the service's API: `get` (`--content` for the current
  content alone), `update --file` (creating the environment when it has
  none), `validate`, `abandon` and `publishers list|add|remove` for the
  publisher allow-list. Each command asks for only `env_read`,
  `env_validate`, `env_admin` or `env_trust`, and answers in protojson. See
  [Administering the environment](README.md#administering-the-environment).
- `eleconf plan` shows the installation's stored plan of the config
  source's head, and says when the latest poll saw another head or failed;
  `--branch` plans any pushed branch now. The display is colour-coded as
  before, and shows each environment's diff and validation's problems.
- `eleconf apply` shows the head's plan, asks, asks again for a lowering,
  and applies it by commit and plan digest. When the head moved or the plan
  changed it shows the new plan and asks again; after a partial apply it
  shows what was made and what remains, and asks again.
- `eleconf source` shows the config source and its public deploy key;
  `source register` registers it and `source rekey` generates a new key.
- The token eleconf sends to elephant-environment asks for `env_admin`
  beside `schema_admin`, `workflow_admin` and `metrics_admin`, since the
  service forwards it to the repository to execute an apply's changes. The
  service's endpoint is the clitools endpoint `environment`.
- eleconf asks clitools for the token on every request instead of
  holding the first one, so the token an apply forwards is renewed after
  the confirmations and has at least five minutes left. The hub's token
  is handled the same way.
- `eleconf generation pending` reads schemas from the hub, as `update`
  does, and checks them against the lockfile. It stays a local command
  with your token.
- Removed: the local apply path, `AddressedSchemaSources`,
  `HttpSchemaSource`, `GitSchemaSource`, `LoadSchemaSet`, `SchemaCache`,
  `SchemaSet.Repository`, `SchemaSet.URLTemplate` and `SchemaLock.URL`. A
  lockfile's `url` entries are ignored and dropped on the next update.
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
  [Environments](README.md#the-environment) and `examples/environment`.
- A configuration is read from an `fs.FS` (`ReadTree`, `NewGitTreeFS`),
  without following symlinks and within limits on file count and size.
  This applies to `eleconf update` and `generation pending` too.
- `Planner` and `Plan` compute the repository's changes and every
  environment's, with a digest over the changes and the scopes they need.
  Only the environments the installation holds are planned; the files of
  others are reported in `Plan.NotHeld` and never create an environment.
  Planning is deterministic, where it followed map order before.
- Schemas load through a `SchemaSetSource` the caller supplies.
- Every refusal over the lockfile (a missing lockfile, a schema or
  exemplar without an entry, another version or hash) wraps
  `ErrLockMismatch`, and a plan whose tree does not make an environment's
  content wraps `ErrInvalidEnvironment`, so that a caller can name why a
  plan failed with `errors.Is`. The messages are unchanged but for the
  latter's prefix.
- Unregistering an unused meta type names the meta type.
- Dependency upgrades: elephant-api to v0.32.0, elephantine to v0.32.0.
  New dependency: elephant-public-api v0.4.0, for the hub's API.
  elephant-api's `ConfigSourceService` is not released yet.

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
