# TT repository configuration

Contains the configuration of TT's installations: the repository's schemas,
document types, statuses, workflows and metrics, and the environments that
configure elephant-chrome. elephant-environment plans and applies the
directory as one; see [eleconf](https://github.com/ttab/eleconf/) for the
format and the commands.

## Layout

* The document, `schema_set` and `metric` blocks configure the repository.
  They live in ordinary `.hcl` files and are planned once.
* `chrome.hcl` holds what every environment has in common: the core module,
  the plugins with their versions and settings, the base flags and the unit
  targets.
* `<environment id>.env.hcl` holds one environment's own values: its
  identity, its public service addresses and its host settings. The file is
  read only for the environment with that id; every other `*.env.hcl` file
  is skipped, so both branches carry every installation's file.
  `tt-stage.env.hcl` is stage's. Production's file follows when production
  is configured.

A block or attribute set both in a shared file and in an environment's file
is an error. The publisher allow-list, secrets and user targets are never
kept here.

## Schemas

Every `schema_set` names schemas the hub holds as signed artifacts, at the
set's version. `schema.lock.json` records the SHA-256 each schema's signed
manifest declares, and a plan whose hub bytes differ from it is refused.
Refresh it with `eleconf update` after changing a set.
