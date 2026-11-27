package eleconf

import (
	"context"
	"errors"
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

// WithEnvironments plans, through envs, the environments the tree has a
// "<environment id>.env.hcl" file for and envs answers as existing.
// Without it only the repository is planned.
func WithEnvironments(envs Environments) PlannerOption {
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
	// Environments holds one entry per planned environment, by id.
	Environments []EnvironmentPlan
	// Unplanned names the environments the tree has a file for that were
	// not planned, because the planner had no Environments.
	Unplanned []string
	// NotHeld names the environments the tree has a file for that the
	// installation does not hold, typically another deployment's on a
	// branch that carries every environment's file. They are neither
	// planned nor checked, and never created.
	NotHeld []string
}

// Plan loads the tree's schemas, checks them and the exemplars against the
// lockfile, and computes the repository's changes and the changes of every
// environment that both has a file in the tree and is held by the
// installation (see Plan.NotHeld).
func (p *Planner) Plan(ctx context.Context, tree *Tree) (*Plan, error) {
	if tree.Lockfile == nil {
		return nil, errors.New("missing lock file, run eleconf update")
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

	ids := tree.Config.EnvironmentIDs()

	if p.envs == nil {
		plan.Unplanned = ids

		return &plan, nil
	}

	for _, id := range ids {
		ep, err := GetEnvironmentChange(
			ctx, p.envs, tree.Config, id, schemas)
		if errors.Is(err, ErrEnvironmentNotHeld) {
			plan.NotHeld = append(plan.NotHeld, id)

			continue
		} else if err != nil {
			return nil, fmt.Errorf("plan environment %q: %w", id, err)
		}

		plan.Environments = append(plan.Environments, *ep)
	}

	return &plan, nil
}

// Changes answers every change in execution order: the repository's first,
// so that the environment writes see the schema set the plan activates,
// then each environment's by id.
func (p *Plan) Changes() []ConfigurationChange {
	changes := make([]ConfigurationChange, 0,
		len(p.Repository)+len(p.Environments))

	changes = append(changes, p.Repository...)

	for _, e := range p.Environments {
		if e.Change != nil {
			changes = append(changes, e.Change)
		}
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

// Valid is false when validation found an error in any environment.
func (p *Plan) Valid() bool {
	for i := range p.Environments {
		if !p.Environments[i].Valid() {
			return false
		}
	}

	return true
}

// Lowers is true when an environment change lowers a part or the core and
// so needs to be confirmed with lower.
func (p *Plan) Lowers() bool {
	for _, e := range p.Environments {
		if e.Change != nil && e.Change.Lowers() {
			return true
		}
	}

	return false
}
