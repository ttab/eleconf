package eleconf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/pmezard/go-difflib/difflib"
	environmentv1 "github.com/ttab/elephant-api/elephant/environment/v1"
	"github.com/ttab/elephant-api/elephant/environment/v1/environmentv1connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// Environments is the environment half of an installation as the planner
// reads it. elephant-environment implements it over its own store, so that
// the current content, normalisation and validation are the service's own
// and the library never imports its internals.
type Environments interface {
	// GetEnvironmentState answers what the environment holds now. An
	// environment that does not exist answers Exists false, not an
	// error, and is not planned (see Plan.NotHeld).
	GetEnvironmentState(ctx context.Context, id string) (*EnvironmentState, error)
	// NormaliseEnvironment answers content in the form a revision stores
	// it: pins cleared, versions in canonical form, lists in a stable
	// order. It must not change its argument.
	NormaliseEnvironment(
		content *environmentv1.EnvironmentContent,
	) *environmentv1.EnvironmentContent
	// ValidateEnvironment runs validation's rules over content without
	// writing anything.
	ValidateEnvironment(
		ctx context.Context, req EnvironmentValidation,
	) (*environmentv1.ValidateEnvironmentResponse, error)
}

// EnvironmentState is an environment's current state as the planner needs
// it.
type EnvironmentState struct {
	Exists bool
	// Revision is the current revision's number, 0 when none is current.
	Revision int64
	// Content is the current revision's content, nil when none is
	// current.
	Content *environmentv1.EnvironmentContent
	// Pending is the pending revision's number, 0 when none is pending.
	Pending int64
	// RestoredFrom is set when the current revision was made by Restore.
	RestoredFrom int64
}

// EnvironmentValidation is what the planner asks validation about.
type EnvironmentValidation struct {
	ID string
	// Content is the whole content a write would supply: the tree's
	// content with the current user targets carried over, normalised.
	Content *environmentv1.EnvironmentContent
	// Schemas is the schema set the plan would leave active. Validation
	// should hold plugins' schema requirements to this set rather than
	// the active one, so that a plan that bumps schemas and adds a plugin
	// needing them is not refused for schemas the same plan registers.
	Schemas []LoadedSchema
}

// EnvironmentWriter writes an environment's revision. The writer an
// Executor answers acts as the person applying the plan: in
// elephant-environment the in-process write as the authenticated caller,
// in a client the Connect API with the person's token. A writer sees every
// request and response, so it is also where an applier records the
// revisions a plan made.
type EnvironmentWriter interface {
	UpdateEnvironment(
		ctx context.Context, req *environmentv1.UpdateEnvironmentRequest,
	) (*environmentv1.UpdateEnvironmentResponse, error)
}

// ConnectEnvironmentWriter writes through elephant-environment's Connect
// API, with whatever token the client carries.
func ConnectEnvironmentWriter(
	client environmentv1connect.EnvironmentAdminServiceClient,
) EnvironmentWriter {
	return connectWriter{client: client}
}

type connectWriter struct {
	client environmentv1connect.EnvironmentAdminServiceClient
}

func (w connectWriter) UpdateEnvironment(
	ctx context.Context, req *environmentv1.UpdateEnvironmentRequest,
) (*environmentv1.UpdateEnvironmentResponse, error) {
	res, err := w.client.UpdateEnvironment(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, fmt.Errorf("call UpdateEnvironment: %w", err)
	}

	return res.Msg, nil
}

// EnvironmentPlan is what the plan says about one environment.
type EnvironmentPlan struct {
	ID    string
	State EnvironmentState
	// Change is nil when the environment already holds what the tree
	// says.
	Change *EnvironmentChange
	// Validation is validation's answer for the content the plan would
	// write, or for the current content with the plan's schema set when
	// nothing changes.
	Validation *environmentv1.ValidateEnvironmentResponse
}

// Valid is false when validation found an error.
func (p *EnvironmentPlan) Valid() bool {
	return p.Validation == nil || p.Validation.GetValid()
}

// UserTargetProblems answers the problems that sit in a carried-over user
// target, which the tree cannot fix: they are fixed through the API.
func (p *EnvironmentPlan) UserTargetProblems() []*environmentv1.Problem {
	var out []*environmentv1.Problem

	for _, pr := range p.Validation.GetProblems() {
		if strings.HasPrefix(pr.GetPath(), "targets[user:") {
			out = append(out, pr)
		}
	}

	return out
}

// ErrInvalidEnvironment is the cause of a plan that failed because the
// tree's blocks for an environment do not make its content: a block or
// attribute set in two files, or a value of the wrong shape. A commit
// fixes it, unlike a failure to read the installation's state.
var ErrInvalidEnvironment = errors.New("the tree does not make the environment's content")

// ErrEnvironmentNotHeld is answered by GetEnvironmentChange for an
// environment the installation does not hold. A plan never creates an
// environment: it is created first, through the API, and the tree's file
// then plans its revisions.
var ErrEnvironmentNotHeld = errors.New("the installation does not hold the environment")

// GetEnvironmentChange plans one environment: what the tree says it should
// hold compared with what it holds, and validation's answer for the
// result. schemas is the schema set the plan would leave active. It
// answers ErrEnvironmentNotHeld, before building the content, when the
// environment does not exist, so that another deployment's file is
// neither planned nor checked.
func GetEnvironmentChange(
	ctx context.Context,
	envs Environments,
	conf *Config,
	id string,
	schemas []LoadedSchema,
) (*EnvironmentPlan, error) {
	state, err := envs.GetEnvironmentState(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("read the current state: %w", err)
	}

	if !state.Exists {
		return nil, ErrEnvironmentNotHeld
	}

	built, err := conf.EnvironmentContent(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidEnvironment, err)
	}

	plan := EnvironmentPlan{
		ID:    id,
		State: *state,
	}

	wanted := envs.NormaliseEnvironment(built)

	var (
		current     *environmentv1.EnvironmentContent
		userTargets []*environmentv1.Target
	)

	if state.Content != nil {
		current = envs.NormaliseEnvironment(state.Content)
		current, userTargets = splitUserTargets(current)
	}

	full := envs.NormaliseEnvironment(withTargets(wanted, userTargets))

	changed := current == nil ||
		!proto.Equal(comparable(current), comparable(wanted))

	toValidate := full
	if !changed && state.Content != nil {
		toValidate = envs.NormaliseEnvironment(state.Content)
	}

	validation, err := envs.ValidateEnvironment(ctx, EnvironmentValidation{
		ID:      id,
		Content: toValidate,
		Schemas: schemas,
	})
	if err != nil {
		return nil, fmt.Errorf("validate: %w", err)
	}

	plan.Validation = validation

	if !changed {
		return &plan, nil
	}

	op := OpUpdate
	if current == nil {
		op = OpAdd
	}

	plan.Change = &EnvironmentChange{
		ID:           id,
		Operation:    op,
		IfRevision:   state.Revision,
		Pending:      state.Pending,
		Current:      current,
		Wanted:       wanted,
		UserTargets:  userTargets,
		Validation:   validation,
		RestoredFrom: state.RestoredFrom,
	}

	return &plan, nil
}

var _ ConfigurationChange = &EnvironmentChange{}

// EnvironmentChange is one environment's new revision: the tree's content
// with the current user targets carried over, written as UpdateEnvironment.
type EnvironmentChange struct {
	ID        string
	Operation ChangeOp
	// IfRevision is the current revision the write is made over.
	IfRevision int64
	// Pending is the pending revision when the plan was made; the write
	// is refused while one is pending.
	Pending int64
	// Current is the current content without user targets, normalised;
	// nil when there is none.
	Current *environmentv1.EnvironmentContent
	// Wanted is the tree's content, normalised.
	Wanted *environmentv1.EnvironmentContent
	// UserTargets are carried over from the current content.
	UserTargets []*environmentv1.Target
	Validation  *environmentv1.ValidateEnvironmentResponse
	// RestoredFrom is set when the current revision was made by
	// Restore, which this change undoes.
	RestoredFrom int64
	// Lower is sent with the write. The tree never says it: the applier
	// sets it when the person confirmed a lowering (see Lowers).
	Lower bool
}

// Lowers is true when the write lowers a part or the core, and so needs
// Lower set.
func (e *EnvironmentChange) Lowers() bool {
	return e.Validation.GetLowers()
}

// Request answers the UpdateEnvironment request the change makes.
func (e *EnvironmentChange) Request() *environmentv1.UpdateEnvironmentRequest {
	return &environmentv1.UpdateEnvironmentRequest{
		Id:         e.ID,
		IfRevision: e.IfRevision,
		Content:    withTargets(e.Wanted, e.UserTargets),
		Lower:      e.Lower,
	}
}

// Describe implements ConfigurationChange.
func (e *EnvironmentChange) Describe() (ChangeOp, string) {
	if e.Operation == OpAdd {
		return OpAdd, fmt.Sprintf("create environment %q:\n%s",
			e.ID, contentDiff(nil, e.Wanted))
	}

	return OpUpdate, fmt.Sprintf(
		"update environment %q over revision %d:\n%s",
		e.ID, e.IfRevision, contentDiff(e.Current, e.Wanted))
}

// Warnings implements Warner.
func (e *EnvironmentChange) Warnings() []string {
	var w []string

	if e.Pending != 0 {
		w = append(w, fmt.Sprintf(
			"revision %d is pending, the write is refused until it is decided",
			e.Pending))
	}

	if e.RestoredFrom != 0 {
		w = append(w, fmt.Sprintf(
			"the current revision %d restored revision %d, and this change undoes that",
			e.IfRevision, e.RestoredFrom))
	}

	for _, l := range e.Validation.GetLowerings() {
		to := l.GetToVersion()
		if to == "" {
			to = "removed"
		}

		w = append(w, fmt.Sprintf("lowers %s: %s => %s",
			l.GetName(), l.GetFromVersion(), to))
	}

	for _, p := range e.Validation.GetProblems() {
		sev := "warning"
		if p.GetSeverity() == environmentv1.Severity_SEVERITY_ERROR {
			sev = "error"
		}

		msg := fmt.Sprintf("%s %s at %s: %s",
			sev, p.GetRule(), p.GetPath(), p.GetMessage())

		if strings.HasPrefix(p.GetPath(), "targets[user:") {
			msg += " (a user target, fixed through the API, not in git)"
		}

		w = append(w, msg)
	}

	return w
}

// Scopes implements ConfigurationChange.
func (e *EnvironmentChange) Scopes() []string {
	return []string{ScopeEnvAdmin}
}

// MarshalChange implements ConfigurationChange. It covers the environment
// id and the tree's content, never the carried-over user targets,
// if_revision or lower.
func (e *EnvironmentChange) MarshalChange() ([]byte, error) {
	content, err := canonicalContent(e.Wanted)
	if err != nil {
		return nil, err
	}

	return marshalChange("environment", struct {
		Op      ChangeOp        `json:"op"`
		ID      string          `json:"id"`
		Content json.RawMessage `json:"content"`
	}{e.Operation, e.ID, content})
}

// Execute implements ConfigurationChange.
func (e *EnvironmentChange) Execute(ctx context.Context, c Executor) error {
	w := c.GetEnvironmentWriter()
	if w == nil {
		return errors.New("no environment writer to execute the change with")
	}

	_, err := w.UpdateEnvironment(ctx, e.Request())
	if err != nil {
		return fmt.Errorf("update environment %q: %w", e.ID, err)
	}

	return nil
}

// splitUserTargets answers content without its user targets, and the user
// targets.
func splitUserTargets(
	c *environmentv1.EnvironmentContent,
) (*environmentv1.EnvironmentContent, []*environmentv1.Target) {
	out, _ := proto.Clone(c).(*environmentv1.EnvironmentContent)

	var (
		kept  []*environmentv1.Target
		users []*environmentv1.Target
	)

	for _, t := range out.Targets {
		if t.Kind == environmentv1.TargetKind_TARGET_KIND_USER {
			users = append(users, t)

			continue
		}

		kept = append(kept, t)
	}

	out.Targets = kept

	return out, users
}

// withTargets answers a copy of content with targets added.
func withTargets(
	c *environmentv1.EnvironmentContent, targets []*environmentv1.Target,
) *environmentv1.EnvironmentContent {
	out, _ := proto.Clone(c).(*environmentv1.EnvironmentContent)

	for _, t := range targets {
		tc, _ := proto.Clone(t).(*environmentv1.Target)
		out.Targets = append(out.Targets, tc)
	}

	return out
}

// comparable answers a copy of normalised content in which two contents
// that mean the same are equal: JSON texts canonical, and empty messages
// dropped.
func comparable(c *environmentv1.EnvironmentContent) *environmentv1.EnvironmentContent {
	out, _ := proto.Clone(c).(*environmentv1.EnvironmentContent)

	for id, text := range out.Settings {
		canon, err := canonicalJSON([]byte(text))
		if err == nil {
			out.Settings[id] = canon
		}
	}

	if out.Host != nil && out.Host.UiConfiguration != "" {
		canon, err := canonicalJSON([]byte(out.Host.UiConfiguration))
		if err == nil {
			out.Host.UiConfiguration = canon
		}
	}

	if out.Identity != nil && proto.Size(out.Identity) == 0 {
		out.Identity = nil
	}

	if out.Host != nil && proto.Size(out.Host) == 0 {
		out.Host = nil
	}

	if out.Core != nil && proto.Size(out.Core) == 0 {
		out.Core = nil
	}

	return out
}

// canonicalContent answers content as canonical JSON: protojson's names,
// members sorted, no insignificant space, settings and UI configuration
// canonical. protojson's own output is deliberately unstable, so it is
// re-encoded.
func canonicalContent(c *environmentv1.EnvironmentContent) (json.RawMessage, error) {
	if c == nil {
		return json.RawMessage("null"), nil
	}

	data, err := protojson.Marshal(comparable(c))
	if err != nil {
		return nil, fmt.Errorf("marshal the content: %w", err)
	}

	text, err := canonicalJSON(data)
	if err != nil {
		return nil, err
	}

	return json.RawMessage(text), nil
}

// contentDiff answers a unified diff of two contents as indented JSON.
func contentDiff(a, b *environmentv1.EnvironmentContent) string {
	ta := indentedContent(a)
	tb := indentedContent(b)

	diff, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A:        difflib.SplitLines(ta),
		B:        difflib.SplitLines(tb),
		FromFile: "current",
		ToFile:   "planned",
		Context:  3,
	})
	if err != nil {
		return err.Error()
	}

	return diff
}

func indentedContent(c *environmentv1.EnvironmentContent) string {
	if c == nil {
		return ""
	}

	raw, err := canonicalContent(c)
	if err != nil {
		return err.Error()
	}

	var v any

	err = json.Unmarshal(raw, &v)
	if err != nil {
		return err.Error()
	}

	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err.Error()
	}

	return string(out) + "\n"
}
