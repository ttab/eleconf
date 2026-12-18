# Eleconf

Tool for the configuration of an Elephant installation: the [Elephant repository](https://github.com/ttab/elephant-repository)'s, and the newsroom client's environment, which [elephant-environment](https://github.com/ttab/elephant-environment) holds.

The configuration is kept in a git repository the organisation owns, such as ttab/repository-config-tt. The installation's elephant-environment registers it as its config source, plans every commit of its branch, and applies the head's plan when a person asks it to. eleconf is a client of that: it shows the installation's plan and asks it to apply, as you. It also refreshes the schema lockfile in a working copy before a commit, and registers a pending schema generation.

The repository's configuration covers:

    * Schema versions
    * Meta type configuration
    * Document statuses
    * Document workflows
    * Document type configuration (bounded collections, time/label expressions, eviction)
    * Metric kinds

## Configuration

Eleconf uses HCL as its configuration language.

See example configuration files in the examples/tt folder.

### Schema sets

An organisations schemas are often split into several files for readability, but versioned together. Therefore schemas are configured as schema sets.

A schema set is a name, a version and the schemas it holds. Every schema is a signed artifact on the hub, published at the set's version; the configuration never says where to fetch it from. `eleconf update` reads every schema from the hub configured for the environment (see [The hub](#the-hub)), at the set's version, and records in `schema.lock.json` the SHA-256 the schema's signed manifest declares. Every schema of a set must be on the hub at the set's version; the error names the first one that is not.

Example schema set block:

``` hcl
schema_set "core" {
  version = "v1.0.5"

  schemas = [
    "core",
    "core-planning",
    "core-metadoc",
  ]
}
```

A schema set used to name a `repository` or a `url_template` to load its schemas from. Both are gone, and a directory that still has either fails to read with a message saying what to change: remove the attribute, make sure the set's schemas are published on the hub at its version, and run `eleconf update`.

### Document types

Document blocks are used to configure document types.

* `meta_doc` string: the document type that should be used for meta documents, optional.
* `statuses` string slice: all the statuses that are valid for the document type.
* `workflow` object: defintion of the workflow for the document, optional.
* `attachment` block: attachment configuration with `name` (label), `required` (bool), and `match_mimetype` (string slice).
* `bounded_collection` bool: whether the document type is a bounded collection (finite and small number of documents).
* `evict_noncurrent_after` int: evict non-current document versions after this many seconds, optional.
* `time_expression` [object](https://pkg.go.dev/github.com/ttab/eleconf#TimeExpression): time expression used to extract timestamps.
* `label_expression` [object](https://pkg.go.dev/github.com/ttab/eleconf#LabelExpression): label expression used to extract labels.

#### Workflow object

* `step_zero` string: the workflow step that a document starts on, and reverts to after a new revision is created after a checkpoint status.
* `checkpoint` string: the name of the status to use as a checkpoint step, usually "usable" to signal that something is published.
* `negative_checkpoint` string: the checkpoint name to use when the checkpoint status is set with a negative version.
* `steps` string slice: the statuses that should be used as steps between checkpoints.

#### Example

``` hcl
document "core/article" {
  meta_doc = "core/article+meta"

  statuses = [
    "draft",
    "done",
    "approved",
    "withheld",
    "cancelled",
    "usable",
  ]

  workflow = {
    step_zero  = "draft"
    checkpoint = "usable"
    negative_checkpoint = "unpublished"
    steps      = [
      "draft",
      "done",
      "approved",
      "withheld",
      "cancelled",
    ]
  }
}
```

### Metrics

Metric blocks are used to configure metric kinds:

``` hcl
metric "charcount" {
  aggregation = "replace"
}
```

`aggregation` can be "replace" or "increment", defaults to "replace".

### The environment

The same directory holds the configuration of the newsroom client's environment, which elephant-environment holds: the identity, the core module, plugins with versions and settings, flags, unit targets and the host's UI configuration. A deployment of elephant-environment is one environment, and plans these blocks with the repository's configuration as that environment's content; `eleconf apply` applies both. See `examples/environment` for a complete example.

The directory holds only what installations share. Stage follows one branch and production another (`develop` and `main` in TT's repository), each deployment's config source names its branch, and promotion is a merge. What differs between installations is not in the directory: service addresses and the observability collector are the newsroom client's deployment configuration, and the label (development, stage or production) is elephant-environment's `--environment-label`.

Every `.hcl` file is shared, and the blocks may be spread over several files. A block or attribute set in two files is an error, never a merge. A directory with no environment blocks at all plans no environment. An installation with no revision yet plans its first: the first apply writes revision 1.

``` hcl
environment {
  name     = "TT"
  language = "sv-se"
}

core {
  version = "v1.4.0"
}

# A hub plugin, with its settings as an HCL object.
plugin "se.tt.print" {
  version  = "v2.3.1"
  settings = {
    default_layout = "broadsheet"
  }
}

# A built-in plugin: no version, settings only.
plugin "core.editor" {
  settings = {
    spellcheck = true
  }
}

flags = {
  "new-planning" = true
}

unit "core://unit/sport" {
  plugin "se.tt.results" {
    version = "v1.2.0"
  }

  flags = {
    "live-scores" = true
  }

  preferred_handlers = {
    "core/article" = "se.tt.print"
  }
}

host {
  ui_configuration = {
    theme = "tt"
  }
}
```

`settings` and `ui_configuration` are HCL objects, encoded to the JSON text the API holds and compared by meaning, not bytes. Numbers keep their exact value: an integer beyond what a 64-bit float holds is written as given. A plugin's settings are set in one place, its base `plugin` block or a unit's. User targets and the publisher allow-list are not part of the format: they are written through elephant-environment's API, the allow-list with `eleconf environment publishers`.

A directory in the format of v1.4 and earlier fails to read with a message saying what to change: a `<environment id>.env.hcl` file, a `services` attribute, a `label` in the `environment` block and an `observability_collector` in the `host` block are each refused. See [Moving from v1.4](#moving-from-v14).

HCL is evaluated without variables or functions, and a configuration directory is read without following symlinks, within limits on the number and size of files.

## The planner library

The `eleconf` package is the planner that both this tool and elephant-environment use. `ReadTree` reads a configuration from an `fs.FS` (`NewGitTreeFS` over a commit's tree, or `os.DirFS`), `NewPlanner` takes the repository clients to read current state with and the source to load schemas from, `WithEnvironment` adds the deployment's one environment through an interface the service implements, and a `Plan` answers its changes, each with a stable serialised form and the scopes executing it needs, and a digest over them. Executing goes through separate clients that act as the person applying. The package documentation describes the contract.

## The hub

Schemas are read from the hub as the person running eleconf. The hub accepts tokens of its own issuer, not the installation's, so eleconf signs in to the hub separately, as `hub-cli login` does. Configure the hub for an environment once:

``` shellsession
eleconf hub login --env stage https://hub.example.com
```

This reads the hub's sign-in configuration from `<hub-url>/.well-known/cli-auth`, opens a browser to sign in to the hub's issuer, and records:

* the hub's address as the `hub` endpoint of the environment, beside the installation's own endpoints (`eleconf configure list` shows it);
* the hub's OIDC configuration in a clitools environment of its own, named after the hub's host as `hub-cli login` names it, which holds eleconf's hub token;
* in `[user config dir]/eleconf/hub/<environment>.json`, the hub's client id and the name of that clitools environment.

clitools holds one OIDC provider per environment, which is why the hub's provider is not in the installation's environment itself. An alias shares its target's hub. Later commands sign in again when the token has run out.

Each schema is read as the hub's verification contract asks: the version must not be revoked, the manifest's signature must verify with an active publishing key that hashes to the fingerprint the version names, the manifest must name the schema and the version asked for, and `eleconf update` refuses bytes that do not hash to the SHA-256 the manifest declares. Whether the publisher is one the organisation trusts is not checked here: elephant-environment checks that against the environment's publisher allow-list when it plans.

## Usage

Every command but `diff` and `version` takes `--env` (or `ENV`) to select the installation, a clitools environment, and the endpoints come from its configuration: `repository` and `environment` (elephant-environment, `environment.api.<host>` unless configured otherwise), and `hub` once `eleconf hub login` has run. Environments are shared with the other elephant CLI tools; `eleconf configure --well-known` sets up the TT and NTB stage and prod environments, and `eleconf configure list` shows what is configured. `--client-id` and `--client-secret` select client credentials instead of signing in in a browser.

eleconf acts as you throughout. The token it sends to elephant-environment carries `env_admin` and the repository's `schema_admin`, `workflow_admin` and `metrics_admin`, since elephant-environment forwards it to the repository to execute the repository's changes; eleconf never holds a credential of the service's. eleconf asks clitools for the token again for every request rather than keeping the one it signed in with, so a token that runs low while you read a plan is renewed before the apply, and the apply starts with at least five minutes left on it; when the cached token has five minutes or less left, the browser opens to sign in again.

### The config source

The installation plans one config source: a repository, a branch and a folder within it. Register it once, and add the public key it answers to the repository as a read-only deploy key:

``` shellsession
eleconf source register -env stage --repository git@github.com:ttab/repository-config-tt.git --branch develop
```

`eleconf source` shows the source, the outcome of the latest check and poll, and the deploy key. `eleconf source rekey` generates a new deploy key; the old one stops working at once, so replace it in the repository. Changing or removing the source is done through elephant-environment's API.

### Refreshing the lockfile

All changes to schemas require a lockfile update, made in a working copy and committed with the change. This does not change anything in the installation, but checks that the referenced schema versions exist on the hub and updates the lock file. Exemplars are locked as before.

``` shellsession
eleconf update -env stage -dir .
```

### Planning and applying

Push the commit, then look at the installation's plan of the source's head:

``` shellsession
eleconf plan -env stage
```

The installation polls the branch, so a commit pushed a moment ago may not be planned yet; `plan` says when the latest poll saw another head or failed. `eleconf plan --branch <branch>` plans any pushed branch of the source's repository now, to look at before it is merged. Such a plan is never applied.

A plan lists the repository's changes, colour-coded `+`, `~` and `-`, with warnings such as a schema downgrade, and for the environment whether it changes, whether the change starts a new generation, the diff of its content, and what validation thinks of it. A new generation means the environment's configuration (the core or a plugin's part) changes: every open document restarts on first contact, and active users are moved onto it.

``` shellsession
eleconf apply -env stage
```

`apply` shows the plan of the head and asks before applying it. The installation applies the commit and digest you saw, the repository's changes first, as you; when the head has moved or the plan changed since, `apply` shows the new plan and asks again. An apply that fails part way leaves part of the commit applied: `apply` shows what was made and the plan of what remains, and asks again. When the apply writes a revision, `apply` says whether it is current or registering with collab: a revision that starts a new generation is not current until the collab instance has registered it, when elephant-environment is configured with one. `eleconf environment get` shows each revision's generation and its registration.

Example use:

``` shellsession
❯ eleconf apply -env stage

Plan of develop at 5f0c1e2d4a9b...
digest sha256:9a3c..., made 2026-11-27T10:12:04Z
Applying it needs: schema_admin, workflow_admin, env_admin

Repository
~ schema downgrade tt v1.1.1 => v1.0.5-pre1
 Warning:  downgrading schema
+ status "print_done" for "tt/print-article"
- status "nonsense" for "tt/print-article"

Environment
  unchanged

Do you want to apply these changes? [y/n]: y

Apply 12 of develop at 5f0c1e2d4a9b...: succeeded
  ~ schema downgrade tt v1.1.1 => v1.0.5-pre1
  + status "print_done" for "tt/print-article"
  - status "nonsense" for "tt/print-article"

Configuration has been updated
```

### Registering a pending schema generation

`eleconf generation pending` registers the working copy's schema set as a pending generation, from your machine and with your token, without applying anything else. It reads the schemas from the hub and checks them against the lockfile. An apply through the installation always activates the schema set it applies.

``` shellsession
eleconf generation pending -env stage -dir .
```

### Administering the environment

`eleconf environment` reads the installation's environment in elephant-environment, writes its revisions directly and keeps its publisher allow-list. A deployment of elephant-environment is one environment, so no command names one: `--env` selects the installation. Each command asks only for the scope it needs: `get` for `env_read`, `validate` for `env_validate`, `update` and `abandon` for `env_admin`, and `publishers` for `env_trust`. The token must name the installation's organisation, as every caller's must. Every command answers in protojson; `validate` and the refusals exit non-zero, a refusal with its reason.

Write a revision from the environment's whole content as protojson, in a file or `-` for standard input. `update` reads the current revision to write over unless `--if-revision` names it, so the same command writes the first revision and later ones.

``` shellsession
eleconf environment update -env stage --file stage.json
```

`eleconf environment get` prints the label, the current and pending revision with each one's generation and registration, the publishers, the alerts and the collab instance's generations; on an installation with no revision yet it answers with no current revision. `get --content` prints only the current content, in the form `update --file` takes, so `get --content`, edit, `update` is the round trip. `validate --file` validates content without writing it, and says whether writing it would start a new generation. `abandon --reason` gives up on the pending revision, one registering with collab.

The allow-list holds the keys whose signed plugins the environment accepts. Add a key with the base64 public key and fingerprint that `hub-cli serve` or `hub-cli publishing-key` print; the fingerprint is optional and checked against the key:

``` shellsession
eleconf environment publishers add -env stage --key <base64> --label "TT plugins" --fingerprint <fingerprint>
```

`publishers list` shows the keys and the allow-list's log, and `publishers remove --fingerprint` removes a key at once.

### Moving from v1.4

v1.5 configures one environment per installation, and the configuration repository holds only what installations share. A repository in the earlier layout fails to read, with a message naming the file and what to change. To move:

1. Move what each `<environment id>.env.hcl` file sets, other than the values in the next step, into an ordinary `.hcl` file: typically the `environment` block's `name` and `language`, the `core` block and the `host` block's `ui_configuration`. Where two environments' files differed, the branches differ instead: keep stage's values on the branch stage follows and production's on production's.
2. Remove `label` from the `environment` block, the `services` attribute and the `host` block's `observability_collector`. They are each installation's own: the label is elephant-environment's `--environment-label`, and the addresses and the collector are the newsroom client's deployment configuration.
3. Delete the `.env.hcl` files, commit and push, and check the plan with `eleconf plan`.
4. Drop the environment id from `eleconf environment` commands: `eleconf environment get -env stage`, not `eleconf environment get -env stage tt-stage`.

`eleconf apply` no longer asks a second time for a lowering, and `eleconf environment update` has no `--lower`: there is no lowering any more. Every plan's digest changes once, since the environment's change no longer carries an id.

### Moving from applying a working copy

`eleconf apply -dir <path>` used to work out the changes on your machine and apply them from a working copy. That is gone: the installation plans and applies, and records who applied which commit. To move:

1. Remove `repository` and `url_template` from every `schema_set`, publish the sets' schemas on the hub if they are not, configure the hub with `eleconf hub login`, and run `eleconf update`.
2. Commit and push.
3. Register the config source with `eleconf source register`, add the deploy key to the repository, and check the plan with `eleconf plan`.
4. Apply with `eleconf apply`.
