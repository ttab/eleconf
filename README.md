# Eleconf

Tool for applying configuration to changes to the [Elephant repository](https://github.com/ttab/elephant-repository).

Enforces configuration for:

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

`eleconf update` reads every schema from the hub configured for the environment (see [The hub](#the-hub)), at the set's version, and records in `schema.lock.json` the SHA-256 the schema's signed manifest declares. Every schema of a set must be on the hub at the set's version; the error names the first one that is not. `eleconf apply` and `eleconf generation pending` still load schemas from the set's `repository` or `url_template`, described below, and check them against the lock.

Example schema set block:

``` hcl
schema_set "core" {
  version      = "v1.0.5-pre1"
  repository   = "https://github.com/ttab/revisorschemas.git"

  schemas = [
    "core",
    "core-planning",
    "core-metadoc",
  ]
}
```

As we specify a `repository` here the version must be a valid git tag. And the schemas files themselves are assumed to be located in the root of the repository.

If the schemas are to be loaded over http we can instead provide an URL template like so:

``` hcl
url_template = "https://raw.githubusercontent.com/ttab/revisorschemas/refs/tags/{{.Version}}/{{.Name}}.json"
```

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

### Environments

The same directory can hold the configuration of the newsroom client's environments, which elephant-environment holds: plugins with versions and settings, flags, unit targets, services, host settings and the core module. `eleconf apply` does not apply them; elephant-environment plans and applies them from the configuration repository. See `examples/environment` for a complete example.

Blocks in ordinary `.hcl` files are shared by every environment. A file named `<environment id>.env.hcl` holds the values of that environment only; every other `*.env.hcl` file is skipped for it. A deployment plans only the environments that have such a file and that it holds: a branch can carry every environment's file, and the files of environments the deployment does not hold are neither planned nor checked, and never create an environment. An environment is created through elephant-environment's API first, and its file then plans its revisions. An environment file may hold only environment blocks. A block or attribute set both in a shared file and in the environment's file, or in two files, is an error, never a merge; it is reported when that environment is planned, so a mistake in one environment's file does not block another's.

``` hcl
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
```

And in `tt-stage.env.hcl`:

``` hcl
environment {
  name     = "TT"
  language = "sv-se"
  label    = "stage"
}

services = {
  repository = "https://repository.api.stage.tt.se"
}

host {
  observability_collector = "https://faro.stage.tt.se/collect"
  ui_configuration = {
    theme = "tt"
  }
}
```

`settings` and `ui_configuration` are HCL objects, encoded to the JSON text the API holds and compared by meaning, not bytes. Numbers keep their exact value: an integer beyond what a 64-bit float holds is written as given. A plugin's settings are set in one place, its base `plugin` block or a unit's. User targets, the publisher allow-list and lowerings are not part of the format: they are written through elephant-environment's API, and a lowering is confirmed when applying.

HCL is evaluated without variables or functions, and a configuration directory is read without following symlinks, within limits on the number and size of files.

## The planner library

The `eleconf` package is the planner that both this tool and elephant-environment use. `ReadTree` reads a configuration from an `fs.FS` (`NewGitTreeFS` over a commit's tree, or `os.DirFS`), `NewPlanner` takes the repository clients to read current state with and the source to load schemas from, `WithEnvironments` adds the environments through an interface the service implements, and a `Plan` answers its changes, each with a stable serialised form and the scopes executing it needs, and a digest over them. Executing goes through separate clients that act as the person applying. The package documentation describes the contract.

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

All changes to schemas require lockfile update. So the first thing you have to do for a new configuration directory is to run the update command. This will not change anything in the repository, but will check that the referenced schema versions exist on the hub and update the lock file. Exemplars are locked as before.

``` shellsession
eleconf update -env stage -dir examples/tt
```

`update` requires `--env` (or `ENV`) to select the environment whose hub schemas are read from.

To apply the configuration to a repository installation run `apply`:

``` shellsession
eleconf apply -env stage -dir examples/tt
```

The `apply` command requires `--env` (or `ENV`) to select the environment configuration, and optionally accepts `--client-id` and `--client-secret` for client credentials authentication. The repository endpoint is resolved from the environment configuration. Environments are shared with the other elephant CLI tools; `eleconf configure --well-known` sets up the TT and NTB stage and prod environments, and `eleconf configure list` shows what is configured.

This will compare the current configuration with the one declared in the configuration directory, detail the changes, and ask for confirmation before applying.

Example use:

``` shellsession
❯ go run ./cmd/eleconf apply -dir tt

~ schema downgrade tt v1.1.1 => v1.0.5-pre1
 Warning:  downgrading schema
+ status "print_done" for "tt/print-article"
- status "nonsense" for "tt/print-article"
~ update workflow for "core/event":
  &eleconf.DocumentWorkflow{
  	StepZero:           "draft",
  	Checkpoint:         "usable",
  	NegativeCheckpoint: "unpublished",
  	Steps: []string{
+ 		"draft",
  		"done",
  		"cancelled",
  	},
  }


Do you want to apply these changes? [y/n]: y

~ schema downgrade tt v1.1.1 => v1.0.5-pre1
+ status "print_done" for "tt/print-article"
- status "nonsense" for "tt/print-article"
~ update workflow for "core/event"

Configuration has been updated
```
