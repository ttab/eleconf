// Package eleconf compares a configuration tree with an installation's
// current state and answers what would change: the planner that the eleconf
// command and elephant-environment both use.
//
// A configuration tree holds the repository's configuration (schema sets,
// document types, statuses, workflows, metrics, meta types and exemplars)
// and the environments' (plugins with versions and settings, flags, unit
// targets, services, host settings and the core module) together, so that
// one commit is planned, and applied, as one change.
//
// # Reading a tree
//
// ReadTree reads a tree from an fs.FS: NewGitTreeFS over a commit's tree,
// narrowed with fs.Sub to the configuration's path, or os.DirFS for a
// working copy. It never follows a symlink and refuses submodules and
// special files (ErrSymlink), and it bounds the number of entries it
// visits and the bytes it reads (ErrTreeLimit, DefaultMaxFiles,
// DefaultMaxFileSize, DefaultMaxTreeSize and the With* options). HCL is
// evaluated without variables or functions.
//
// The .hcl files at the root are merged. A file named
// "<environment id>.env.hcl" (EnvironmentFileSuffix) holds the values of
// that environment only, and may hold only environment blocks; every other
// file is shared by all the environments the tree plans. A block or
// attribute set in more than one file that applies to an environment is an
// error, never a merge, and is found when that environment is planned, so
// that a mistake in one environment's file never blocks another's. The
// environments planned are those with a file of their own that the
// installation holds: a branch may carry every environment's file, and an
// environment the installation does not hold is reported in Plan.NotHeld,
// never created (it is created through the API first). The "settings" of a
// plugin and the host's
// "ui_configuration" are HCL objects, encoded as the JSON text the API
// holds and compared by meaning. User targets, the publisher allow-list and
// lowerings are not part of the format.
//
// # Planning
//
// A Planner reads; it never writes. NewPlanner takes the repository Clients
// it reads current state with, and the SchemaSetSource schemas are loaded
// from. WithEnvironments adds the environment half through the
// Environments interface, which elephant-environment implements over its
// own store, so that the current content, normalisation and validation
// are the service's and this package imports none of its internals.
//
// Who the readers act as is the caller's decision. A service plans a
// pushed commit with its own read-only credential and its own hub client;
// the person who applies the plan is not involved until execution.
//
// Schemas come only from the SchemaSetSource the caller supplies. A
// service supplies one that reads signed artifacts from the hub, and the
// planner checks every loaded schema against the tree's schema.lock.json.
// NewHubSchemaSource reads a set's schemas from the hub through a
// HubService client, verifying each signed manifest and the bytes against
// it; eleconf update and eleconf generation pending use it with the
// operator's own hub token. A schema_set names a version and its schemas,
// never an address: a tree that still has "repository" or "url_template"
// fails to read, with a message saying what to change.
//
// A plan that fails over the lockfile wraps ErrLockMismatch, and one whose
// tree does not make an environment's content ErrInvalidEnvironment, so
// that a caller can say why with errors.Is.
//
// Planner.Plan answers a Plan: the repository's changes, and for each
// environment an EnvironmentPlan with its EnvironmentChange (nil when
// nothing changes) and validation's answer. Validation is asked with the
// schema set the plan would leave active (EnvironmentValidation.Schemas),
// so that a plan that bumps schemas and adds a plugin needing them is
// checked against the new set. The current user targets are carried into
// the content written, and problems in them are told apart
// (EnvironmentPlan.UserTargetProblems), since a commit cannot fix them.
//
// # Changes and digests
//
// Every ConfigurationChange has a stable serialised form (MarshalChange)
// and says which scopes executing it needs (Scopes). Plan.Changes is the
// execution order: the repository first, then the environments by id.
// Plan.Digest is a hash over the changes' serialised forms in that order.
// It covers only what the tree says the changes write: an environment
// change's carried-over user targets, its if_revision and its lower flag
// are outside it, so a plan recomputed after a user target changed has the
// same digest. Planning is deterministic: the same tree against the same
// state answers the same changes in the same order.
//
// An applier recomputes the plan, compares its digest with the one the
// person approved, checks Plan.Scopes against the person's token,
// Plan.Valid, each EnvironmentChange's Pending and Lowers, and only then
// executes.
//
// # Executing
//
// Execution is separate from reading. Each change's Execute takes an
// Executor: repository clients and an EnvironmentWriter that act as the
// person applying the plan, with their token, never a service's own
// credential. An EnvironmentChange sends UpdateEnvironment with the
// revision it was planned over and the carried-over user targets; set
// EnvironmentChange.Lower when the person confirmed a lowering. The writer
// sees every request and response, which is where an applier records the
// revisions a plan made. ConnectEnvironmentWriter writes through the
// Connect API, for a client.
package eleconf
