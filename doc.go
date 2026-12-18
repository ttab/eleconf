// Package eleconf compares a configuration tree with an installation's
// current state and answers what would change: the planner that the eleconf
// command and elephant-environment both use.
//
// A configuration tree holds the repository's configuration (schema sets,
// document types, statuses, workflows, metrics, meta types and exemplars)
// and the environment's (the core module, plugins with versions and
// settings, flags, unit targets, the identity and the host's UI
// configuration) together, so that one commit is planned, and applied, as
// one change. A deployment of elephant-environment is one environment, and
// the tree holds only what installations share: stage follows one branch
// and production another, and what differs between installations (service
// addresses, the observability collector, the label) is each deployment's
// configuration, never the tree's.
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
// The .hcl files at the root are merged, and every one is shared. A block
// or attribute set in more than one file is an error, never a merge. The
// environment blocks are the content of the deployment's one environment.
// A tree that still has a "<environment id>.env.hcl" file, a "services"
// attribute, an environment block's "label" or a host block's
// "observability_collector", all of an older format, fails to read with a
// message saying what to change. The "settings" of a plugin and the host's
// "ui_configuration" are HCL objects, encoded as the JSON text the API
// holds and compared by meaning. User targets and the publisher allow-list
// are not part of the format.
//
// # Planning
//
// A Planner reads; it never writes. NewPlanner takes the repository Clients
// it reads current state with, and the SchemaSetSource schemas are loaded
// from. WithEnvironment adds the environment half through the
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
// tree does not make the environment's content ErrInvalidEnvironment, so
// that a caller can say why with errors.Is.
//
// Planner.Plan answers a Plan: the repository's changes, and for the
// environment an EnvironmentPlan with its EnvironmentChange (nil when
// nothing changes) and validation's answer. An environment with no
// revision yet plans its first, so the first apply on an empty deployment
// writes revision 1. A tree with no environment blocks plans no
// environment. Validation's answer says whether the write starts a new
// generation (EnvironmentChange.NewGeneration), which restarts every open
// document on first contact. Validation is asked with the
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
// execution order: the repository first, then the environment.
// Plan.Digest is a hash over the changes' serialised forms in that order.
// It covers only what the tree says the changes write: an environment
// change's carried-over user targets and its if_revision are outside it, so a plan recomputed after a user target changed has the
// same digest. Planning is deterministic: the same tree against the same
// state answers the same changes in the same order.
//
// An applier recomputes the plan, compares its digest with the one the
// person approved, checks Plan.Scopes against the person's token,
// Plan.Valid and the EnvironmentChange's Pending, and only then executes.
//
// # Executing
//
// Execution is separate from reading. Each change's Execute takes an
// Executor: repository clients and an EnvironmentWriter that act as the
// person applying the plan, with their token, never a service's own
// credential. An EnvironmentChange sends UpdateEnvironment with the
// revision it was planned over and the carried-over user targets. The writer
// sees every request and response, which is where an applier records the
// revisions a plan made. ConnectEnvironmentWriter writes through the
// Connect API, for a client.
package eleconf
