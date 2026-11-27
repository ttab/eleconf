package eleconf_test

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ttab/eleconf"
	environmentv1 "github.com/ttab/elephant-api/elephant/environment/v1"
	"github.com/ttab/elephant-api/repository"
	"github.com/twitchtv/twirp"
	"google.golang.org/protobuf/proto"
)

const testSchema = `{"version":1,"name":"core","documents":[{"declares":"core/article"}]}`

type fakeSchemas struct {
	repository.Schemas
}

func (fakeSchemas) ListActive(
	context.Context, *repository.ListActiveSchemasRequest,
) (*repository.ListActiveSchemasResponse, error) {
	return &repository.ListActiveSchemasResponse{}, nil
}

func (fakeSchemas) GetMetaTypes(
	context.Context, *repository.GetMetaTypesRequest,
) (*repository.GetMetaTypesResponse, error) {
	return &repository.GetMetaTypesResponse{}, nil
}

func (fakeSchemas) GetDocumentTypes(
	context.Context, *repository.GetDocumentTypesRequest,
) (*repository.GetDocumentTypesResponse, error) {
	return &repository.GetDocumentTypesResponse{
		Types: []string{"core/old", "core/article", "core/older"},
	}, nil
}

func (fakeSchemas) GetTypeConfiguration(
	context.Context, *repository.GetTypeConfigurationRequest,
) (*repository.GetTypeConfigurationResponse, error) {
	return nil, twirp.NotFoundError("no configuration")
}

type fakeWorkflows struct {
	repository.Workflows
}

func (fakeWorkflows) GetStatuses(
	context.Context, *repository.GetStatusesRequest,
) (*repository.GetStatusesResponse, error) {
	return &repository.GetStatusesResponse{
		Statuses: []*repository.WorkflowStatus{
			{Name: "zeta"}, {Name: "alpha"}, {Name: "mu"},
		},
	}, nil
}

func (fakeWorkflows) GetWorkflow(
	_ context.Context, req *repository.GetWorkflowRequest,
) (*repository.GetWorkflowResponse, error) {
	return &repository.GetWorkflowResponse{
		Workflow: &repository.DocumentWorkflow{StepZero: req.Type},
	}, nil
}

type fakeMetrics struct {
	repository.Metrics
}

func (fakeMetrics) GetKinds(
	context.Context, *repository.GetMetricKindsRequest,
) (*repository.GetMetricKindsResponse, error) {
	return &repository.GetMetricKindsResponse{
		Kinds: []*repository.MetricKind{
			{Name: "y", Aggregation: repository.MetricAggregation_REPLACE},
			{Name: "x", Aggregation: repository.MetricAggregation_INCREMENT},
		},
	}, nil
}

type fakeSource struct{}

func (fakeSource) LoadSchema(_ context.Context, name string) (eleconf.LoadedSchema, error) {
	sum := sha256.Sum256([]byte(testSchema))

	return eleconf.LoadedSchema{
		Lock: eleconf.SchemaLock{
			Name:    name,
			Version: "v1.0.0",
			Hash:    hex.EncodeToString(sum[:]),
		},
		Data: []byte(testSchema),
	}, nil
}

var fakeSources = eleconf.SchemaSetSourceFunc(func(
	context.Context, eleconf.SchemaSet,
) (eleconf.SchemaSource, error) {
	return fakeSource{}, nil
})

type fakeEnvironments struct {
	states    map[string]*eleconf.EnvironmentState
	validated []eleconf.EnvironmentValidation
}

func (f *fakeEnvironments) GetEnvironmentState(
	_ context.Context, id string,
) (*eleconf.EnvironmentState, error) {
	s, ok := f.states[id]
	if !ok {
		return &eleconf.EnvironmentState{}, nil
	}

	return s, nil
}

func (f *fakeEnvironments) NormaliseEnvironment(
	content *environmentv1.EnvironmentContent,
) *environmentv1.EnvironmentContent {
	c, _ := proto.Clone(content).(*environmentv1.EnvironmentContent)

	for _, p := range c.Plugins {
		p.Pin = nil
	}

	slices.SortStableFunc(c.Plugins, func(a, b *environmentv1.PluginEntry) int {
		return cmp.Compare(a.Id, b.Id)
	})

	slices.SortStableFunc(c.Targets, func(a, b *environmentv1.Target) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Subject, b.Subject))
	})

	return c
}

func (f *fakeEnvironments) ValidateEnvironment(
	_ context.Context, req eleconf.EnvironmentValidation,
) (*environmentv1.ValidateEnvironmentResponse, error) {
	f.validated = append(f.validated, req)

	res := environmentv1.ValidateEnvironmentResponse{Valid: true}

	for _, t := range req.Content.Targets {
		if t.Kind == environmentv1.TargetKind_TARGET_KIND_USER && t.Subject == "broken" {
			res.Valid = false
			res.Problems = append(res.Problems, &environmentv1.Problem{
				Severity: environmentv1.Severity_SEVERITY_ERROR,
				Rule:     "user_rule",
				Path:     "targets[user:broken]",
			})
		}
	}

	return &res, nil
}

type fakeWriter struct {
	requests []*environmentv1.UpdateEnvironmentRequest
}

func (w *fakeWriter) UpdateEnvironment(
	_ context.Context, req *environmentv1.UpdateEnvironmentRequest,
) (*environmentv1.UpdateEnvironmentResponse, error) {
	w.requests = append(w.requests, req)

	return &environmentv1.UpdateEnvironmentResponse{}, nil
}

func writePlanTree(t *testing.T, stageFlags string) string {
	t.Helper()

	dir := t.TempDir()

	writeHCL(t, dir, "schemas.hcl", `
schema_set "core" {
  version = "v1.0.0"
  schemas = ["core"]
}

document "core/article" {
  statuses = ["alpha", "beta"]
}

metric "x" {
  aggregation = "increment"
}

metric "z" {}

plugin "se.a" {
  version  = "v1.0.0"
  settings = {
    b = 2
    a = [1, "two"]
  }
}
`)
	writeHCL(t, dir, "stage.env.hcl", `
environment {
  name  = "Test"
  label = "stage"
}

flags = `+stageFlags+`
`)

	sum := sha256.Sum256([]byte(testSchema))

	lock := eleconf.NewSchemaLockFile([]eleconf.LoadedSchema{{
		Lock: eleconf.SchemaLock{
			Name: "core", Version: "v1.0.0",
			Hash: hex.EncodeToString(sum[:]),
		},
	}}, nil)

	err := lock.Save(filepath.Join(dir, eleconf.LockFileName))
	if err != nil {
		t.Fatal(err)
	}

	return dir
}

func stageState(revision int64, userTarget string) *eleconf.EnvironmentState {
	return &eleconf.EnvironmentState{
		Exists:   true,
		Revision: revision,
		Content: &environmentv1.EnvironmentContent{
			Identity: &environmentv1.Identity{Name: "Test", Label: "stage"},
			Plugins: []*environmentv1.PluginEntry{{
				Id: "se.a", Version: "v1.0.0",
				Pin: &environmentv1.Pin{ManifestSha256: "abc"},
			}},
			// The same settings as the tree's, written differently.
			Settings: map[string]string{"se.a": `{ "a": [1.0, "two"], "b": 2 }`},
			Flags:    map[string]bool{"old": true},
			Host:     &environmentv1.HostSettings{},
			Targets: []*environmentv1.Target{{
				Kind:    environmentv1.TargetKind_TARGET_KIND_USER,
				Subject: userTarget,
				Flags:   map[string]bool{"mine": true},
			}},
		},
	}
}

func plan(
	t *testing.T, dir string, envs eleconf.Environments,
) *eleconf.Plan {
	t.Helper()

	tree, err := eleconf.ReadTree(os.DirFS(dir))
	if err != nil {
		t.Fatalf("read the tree: %v", err)
	}

	clients := &eleconf.StaticClients{
		Schemas:   fakeSchemas{},
		Workflows: fakeWorkflows{},
		Metrics:   fakeMetrics{},
	}

	p, err := eleconf.NewPlanner(clients, fakeSources,
		eleconf.WithEnvironments(envs)).Plan(t.Context(), tree)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}

	return p
}

func serialised(t *testing.T, p *eleconf.Plan) []string {
	t.Helper()

	var out []string

	for _, c := range p.Changes() {
		data, err := c.MarshalChange()
		if err != nil {
			t.Fatal(err)
		}

		if !json.Valid(data) {
			t.Fatalf("invalid serialised form %s", data)
		}

		out = append(out, string(data))
	}

	return out
}

func TestPlan_Environment(t *testing.T) {
	dir := writePlanTree(t, `{ "new" = true }`)

	envs := &fakeEnvironments{states: map[string]*eleconf.EnvironmentState{
		"stage": stageState(7, "user-1"),
	}}

	p := plan(t, dir, envs)

	if len(p.Environments) != 1 {
		t.Fatalf("expected one environment plan, got %d", len(p.Environments))
	}

	ch := p.Environments[0].Change
	if ch == nil {
		t.Fatal("expected an environment change for the flags")
	}

	req := ch.Request()

	if req.IfRevision != 7 || req.Lower {
		t.Errorf("unexpected preconditions: if_revision %d, lower %v",
			req.IfRevision, req.Lower)
	}

	if !req.Content.Flags["new"] || req.Content.Flags["old"] {
		t.Errorf("unexpected flags %v", req.Content.Flags)
	}

	if len(req.Content.Targets) != 1 || req.Content.Targets[0].Subject != "user-1" {
		t.Errorf("the user target was not carried over: %v", req.Content.Targets)
	}

	if len(envs.validated) != 1 || len(envs.validated[0].Schemas) != 1 {
		t.Errorf("validation was not given the plan's schema set: %+v", envs.validated)
	}

	if !slices.Equal(p.Scopes(), []string{
		eleconf.ScopeEnvAdmin, eleconf.ScopeMetricsAdmin,
		eleconf.ScopeSchemaAdmin, eleconf.ScopeWorkflowAdmin,
	}) {
		t.Errorf("unexpected scopes %v", p.Scopes())
	}

	digest, err := p.Digest()
	if err != nil {
		t.Fatal(err)
	}

	// Another revision number and another user target: the same digest.
	envs.states["stage"] = stageState(9, "user-2")

	again := plan(t, dir, envs)

	digestAgain, err := again.Digest()
	if err != nil {
		t.Fatal(err)
	}

	if digest != digestAgain {
		t.Errorf("the digest covers state outside the tree: %s != %s",
			digest, digestAgain)
	}

	if again.Environments[0].Change.Request().IfRevision != 9 {
		t.Error("the replanned change is not made over the new revision")
	}

	// Another tree: another digest.
	other := plan(t, writePlanTree(t, `{ "newer" = true }`), envs)

	digestOther, err := other.Digest()
	if err != nil {
		t.Fatal(err)
	}

	if digest == digestOther {
		t.Error("a different tree has the same digest")
	}

	w := fakeWriter{}

	err = ch.Execute(t.Context(), &eleconf.StaticClients{Environments: &w})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}

	if len(w.requests) != 1 || w.requests[0].Id != "stage" {
		t.Errorf("unexpected writes %v", w.requests)
	}
}

func TestPlan_EnvironmentUnchanged(t *testing.T) {
	dir := writePlanTree(t, `{ "old" = true }`)

	envs := &fakeEnvironments{states: map[string]*eleconf.EnvironmentState{
		"stage": stageState(3, "broken"),
	}}

	p := plan(t, dir, envs)

	ep := p.Environments[0]

	if ep.Change != nil {
		op, desc := ep.Change.Describe()
		t.Fatalf("expected no change, got %s %s", op, desc)
	}

	if p.Valid() {
		t.Error("expected the broken user target to make the plan invalid")
	}

	if len(ep.UserTargetProblems()) != 1 {
		t.Errorf("expected one user target problem, got %v", ep.UserTargetProblems())
	}
}

func TestPlan_EnvironmentNotHeld(t *testing.T) {
	dir := writePlanTree(t, `{}`)
	// Another deployment's file, with a mistake in it: flags are set in
	// a shared file too. It is neither planned nor checked.
	writeHCL(t, dir, "prod.env.hcl", `flags = { "x" = true }`)

	envs := &fakeEnvironments{states: map[string]*eleconf.EnvironmentState{
		"stage": stageState(3, "user-1"),
	}}

	p := plan(t, dir, envs)

	if len(p.Environments) != 1 || p.Environments[0].ID != "stage" {
		t.Fatalf("expected only stage planned, got %v", p.Environments)
	}

	if !slices.Equal(p.NotHeld, []string{"prod"}) {
		t.Errorf("expected prod not held, got %v", p.NotHeld)
	}

	for _, c := range p.Changes() {
		if ec, ok := c.(*eleconf.EnvironmentChange); ok && ec.ID == "prod" {
			t.Errorf("planned a change for prod: %v", ec)
		}
	}
}

func TestPlan_EnvironmentWithoutRevision(t *testing.T) {
	p := plan(t, writePlanTree(t, `{}`), &fakeEnvironments{
		states: map[string]*eleconf.EnvironmentState{
			"stage": {Exists: true},
		},
	})

	ch := p.Environments[0].Change
	if ch == nil {
		t.Fatal("expected a change writing the first revision")
	}

	op, _ := ch.Describe()
	if op != eleconf.OpAdd || ch.Request().IfRevision != 0 {
		t.Errorf("unexpected first revision: %s over %d", op, ch.Request().IfRevision)
	}
}

func TestPlan_Deterministic(t *testing.T) {
	dir := writePlanTree(t, `{ "new" = true }`)

	envs := func() *fakeEnvironments {
		return &fakeEnvironments{states: map[string]*eleconf.EnvironmentState{
			"stage": stageState(7, "user-1"),
		}}
	}

	first := serialised(t, plan(t, dir, envs()))

	for range 20 {
		again := serialised(t, plan(t, dir, envs()))

		if !slices.Equal(first, again) {
			t.Fatalf("planning is not deterministic:\n%s\n%s",
				strings.Join(first, "\n"), strings.Join(again, "\n"))
		}
	}

	want := []string{
		`{"kind":"schema_generation"`,
		`{"kind":"status","type":"core/article","status":"beta"`,
		`{"kind":"status","type":"core/article","status":"mu","disabled":true}`,
		`{"kind":"status","type":"core/article","status":"zeta","disabled":true}`,
		`{"kind":"workflow","op":"-","type":"core/article"}`,
		`{"kind":"workflow","op":"-","type":"core/old"}`,
		`{"kind":"workflow","op":"-","type":"core/older"}`,
		`{"kind":"metric_kind","op":"-","name":"y"}`,
		`{"kind":"metric_kind","op":"+","name":"z","aggregation":"replace"}`,
		`{"kind":"environment","op":"~","id":"stage"`,
	}

	if len(first) != len(want) {
		t.Fatalf("expected %d changes, got:\n%s", len(want), strings.Join(first, "\n"))
	}

	for i := range want {
		if !strings.HasPrefix(first[i], want[i]) {
			t.Errorf("change %d: expected %s..., got %s", i, want[i], first[i])
		}
	}
}

func TestPlan_WithoutEnvironments(t *testing.T) {
	dir := writePlanTree(t, `{}`)

	tree, err := eleconf.ReadTree(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}

	p, err := eleconf.NewPlanner(&eleconf.StaticClients{
		Schemas:   fakeSchemas{},
		Workflows: fakeWorkflows{},
		Metrics:   fakeMetrics{},
	}, fakeSources).Plan(t.Context(), tree)
	if err != nil {
		t.Fatal(err)
	}

	if len(p.Environments) != 0 || !slices.Equal(p.Unplanned, []string{"stage"}) {
		t.Errorf("expected stage unplanned, got %v and %v", p.Environments, p.Unplanned)
	}
}
