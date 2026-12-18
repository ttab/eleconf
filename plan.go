package eleconf

import (
	"context"
	"fmt"

	"github.com/ttab/elephant-api/repository"
)

// DefaultActivation is how a plan registers the schema generation: active
// at once.
const DefaultActivation = repository.SchemaActivation_ACTIVATION_ACTIVE

// Planner compares a configuration tree with an installation's current
// state. It only reads: the clients it is given are used for reading, and
// nothing is executed until a plan's changes are executed through an
// Executor, which may act as someone else entirely.
type Planner struct {
	repo       Clients
	schemas    SchemaSetSource
	envs       Environments
	activation repository.SchemaActivation
}

// PlannerOption changes how a Planner plans.
type PlannerOption func(p *Planner)

// WithEnvironment plans, through envs, the deployment's one environment,
// whose content is the tree's environment blocks. Without it only the
// repository is planned.
func WithEnvironment(envs Environments) PlannerOption {
	return func(p *Planner) {
		p.envs = envs
	}
}

// WithActivation sets how the schema generation is registered, by default
// DefaultActivation.
func WithActivation(a repository.SchemaActivation) PlannerOption {
	return func(p *Planner) {
		p.activation = a
	}
}

// NewPlanner creates a planner that reads the repository's current state
// through repo and loads schemas from schemas.
func NewPlanner(
	repo Clients, schemas SchemaSetSource, opts ...PlannerOption,
) *Planner {
	p := Planner{
		repo:       repo,
		schemas:    schemas,
		activation: DefaultActivation,
	}

	for _, o := range opts {
		o(&p)
	}

	return &p
}

// Plan is what executing a configuration tree would change.
type Plan struct {
	// Schemas is the schema set the plan leaves active, as loaded and
	// checked against the lockfile.
	Schemas   []LoadedSchema
	Exemplars []LoadedExemplar
	// Repository holds the repository's changes in execution order.
	Repository []ConfigurationChange
	// Environment is the environment's plan. It is nil when the tree
	// sets no environment block or attribute, or when the planner had no
	// Environments (see Unplanned).
	Environment *EnvironmentPlan
	// Unplanned is true when the tree sets environment blocks that were
	// not planned, because the planner had no Environments.
	Unplanned bool
}

// Plan loads the tree's schemas, checks them and the exemplars against the
// lockfile, and computes the repository's changes and the environment's.
// The tree's environment blocks are the content of the deployment's one
// environment; an environment with no revision yet plans its first.
func (p *Planner) Plan(ctx context.Context, tree *Tree) (*Plan, error) {
	if tree.Lockfile == nil {
		return nil, errMissingLockfile()
	}

	schemas, err := tree.LoadSchemas(ctx, p.schemas)
	if err != nil {
		return nil, fmt.Errorf("load schemas: %w", err)
	}

	err = tree.Lockfile.CheckExemplars(tree.Exemplars)
	if err != nil {
		return nil, err
	}

	repoChanges, err := GetChanges(ctx, p.repo, tree.Config,
		schemas, tree.Exemplars, p.activation)
	if err != nil {
		return nil, err
	}

	plan := Plan{
		Schemas:    schemas,
		Exemplars:  tree.Exemplars,
		Repository: repoChanges,
	}

	if !tree.Config.HasEnvironment() {
		return &plan, nil
	}

	if p.envs == nil {
		plan.Unplanned = true

		return &plan, nil
	}

	ep, err := GetEnvironmentChange(ctx, p.envs, tree.Config, schemas)
	if err != nil {
		return nil, fmt.Errorf("plan the environment: %w", err)
	}

	plan.Environment = ep

	return &plan, nil
}

// Changes answers every change in execution order: the repository's first,
// so that the environment's write sees the schema set the plan activates,
// then the environment's.
func (p *Plan) Changes() []ConfigurationChange {
	changes := make([]ConfigurationChange, 0, len(p.Repository)+1)

	changes = append(changes, p.Repository...)

	if p.Environment != nil && p.Environment.Change != nil {
		changes = append(changes, p.Environment.Change)
	}

	return changes
}

// Digest answers the hash over the plan's changes (see Digest). Two plans
// with the same digest make the same writes, whatever the installation's
// revision numbers and user targets were when each was made.
func (p *Plan) Digest() (string, error) {
	return Digest(p.Changes())
}

// Scopes answers the scopes a token needs to execute every change.
func (p *Plan) Scopes() []string {
	return RequiredScopes(p.Changes())
}

// Valid is false when validation found an error in the environment.
func (p *Plan) Valid() bool {
	return p.Environment == nil || p.Environment.Valid()
}

// NewGeneration is true when the environment's change starts a new
// generation (see EnvironmentChange.NewGeneration).
func (p *Plan) NewGeneration() bool {
	return p.Environment != nil && p.Environment.Change != nil &&
		p.Environment.Change.NewGeneration()
}
