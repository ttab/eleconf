# TT repository configuration

Contains the configuration of TT's installations: the repository's schemas,
document types, statuses, workflows and metrics, and the environment that
configures elephant-chrome. elephant-environment plans and applies the
directory as one; see [eleconf](https://github.com/ttab/eleconf/) for the
format and the commands.

## Layout

* The document, `schema_set` and `metric` blocks configure the repository.
* `chrome.hcl` holds the environment's content: its identity (name and
  language), the core module, the plugins with their versions and settings,
  the base flags, the unit targets and the host's UI configuration. A
  deployment of elephant-environment is one environment, and plans these
  blocks as its content.
* The directory holds only what installations share. Stage follows
  `develop` and production `main`, and promotion is a merge. Service
  addresses and the observability collector are the newsroom client's
  deployment configuration, and the label is elephant-environment's
  `--environment-label`.

A block or attribute set in two files is an error. The publisher allow-list,
secrets and user targets are never kept here.

## Schemas

Every `schema_set` names schemas the hub holds as signed artifacts, at the
set's version. `schema.lock.json` records the SHA-256 each schema's signed
manifest declares, and a plan whose hub bytes differ from it is refused.
Refresh it with `eleconf update` after changing a set.
