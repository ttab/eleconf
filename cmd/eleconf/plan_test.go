package main

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	environmentv1 "github.com/ttab/elephant-api/elephant/environment/v1"
	"github.com/ttab/elephant-api/elephant/environment/v1/environmentv1connect"
	"github.com/ttab/elephantine/rpc"
)

// fakeSource answers the config source calls runApply makes. The embedded
// interface panics on any other call.
type fakeSource struct {
	environmentv1connect.ConfigSourceServiceClient

	stored   *environmentv1.Plan
	head     []*environmentv1.Plan
	applies  []*environmentv1.ApplyPlanRequest
	outcomes []error
	records  map[int64]*environmentv1.Apply
}

func (f *fakeSource) GetPlan(
	_ context.Context, _ *connect.Request[environmentv1.GetPlanRequest],
) (*connect.Response[environmentv1.GetPlanResponse], error) {
	if f.stored == nil {
		return nil, testRefusal(connect.CodeNotFound, reasonNotPlanned)
	}

	return connect.NewResponse(&environmentv1.GetPlanResponse{
		Plan: f.stored, Latest: true,
	}), nil
}

func (f *fakeSource) PlanBranch(
	_ context.Context, req *connect.Request[environmentv1.PlanBranchRequest],
) (*connect.Response[environmentv1.PlanBranchResponse], error) {
	if req.Msg.GetBranch() != "" {
		return nil, errors.New("runApply only plans the source's own branch")
	}

	if len(f.head) == 0 {
		return nil, errors.New("no head plan left")
	}

	p := f.head[0]
	f.head = f.head[1:]

	return connect.NewResponse(&environmentv1.PlanBranchResponse{Plan: p}), nil
}

func (f *fakeSource) ApplyPlan(
	_ context.Context, req *connect.Request[environmentv1.ApplyPlanRequest],
) (*connect.Response[environmentv1.ApplyPlanResponse], error) {
	f.applies = append(f.applies, req.Msg)

	if len(f.outcomes) > 0 {
		err := f.outcomes[0]
		f.outcomes = f.outcomes[1:]

		if err != nil {
			return nil, err
		}
	}

	return connect.NewResponse(&environmentv1.ApplyPlanResponse{
		Apply: &environmentv1.Apply{
			Id:     int64(len(f.applies)),
			Commit: req.Msg.GetCommit(),
			Digest: req.Msg.GetDigest(),
			State:  environmentv1.ApplyState_APPLY_STATE_SUCCEEDED,
		},
	}), nil
}

func (f *fakeSource) GetApply(
	_ context.Context, req *connect.Request[environmentv1.GetApplyRequest],
) (*connect.Response[environmentv1.GetApplyResponse], error) {
	a, ok := f.records[req.Msg.GetId()]
	if !ok {
		return nil, testRefusal(connect.CodeNotFound, "no_such_apply")
	}

	return connect.NewResponse(&environmentv1.GetApplyResponse{Apply: a}), nil
}

// testRefusal is a refusal as elephant-environment makes one.
func testRefusal(code connect.Code, reason string, meta ...string) error {
	err := rpc.WithMeta(connect.NewError(code, errors.New(reason)),
		metaReason, reason)

	for i := 0; i+1 < len(meta); i += 2 {
		err = rpc.WithMeta(err, meta[i], meta[i+1])
	}

	return err
}

func headPlan(commit, digest string) *environmentv1.Plan {
	return &environmentv1.Plan{
		Branch: "develop",
		Commit: commit,
		Digest: digest,
		Head:   true,
		Valid:  true,
		Repository: []*environmentv1.RepositoryChange{{
			Kind:        "status",
			Operation:   "+",
			Description: `status "done" for "core/article"`,
		}},
	}
}

// answers answers the questions asked in order, and fails the test on a
// question too many.
func answers(t *testing.T, replies ...bool) (func(string) bool, *int) {
	t.Helper()

	var asked int

	return func(q string) bool {
		if asked >= len(replies) {
			t.Fatalf("unexpected question %q", q)
		}

		r := replies[asked]
		asked++

		return r
	}, &asked
}

func TestRunApply_Applies(t *testing.T) {
	f := &fakeSource{stored: headPlan("c1", "sha256:a")}
	ask, asked := answers(t, true)

	err := runApply(t.Context(), f, ask)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}

	if *asked != 1 || len(f.applies) != 1 {
		t.Fatalf("expected one question and one apply, got %d and %d",
			*asked, len(f.applies))
	}

	a := f.applies[0]
	if a.GetCommit() != "c1" || a.GetDigest() != "sha256:a" {
		t.Errorf("unexpected apply request %v", a)
	}
}

func TestRunApply_Declined(t *testing.T) {
	f := &fakeSource{stored: headPlan("c1", "sha256:a")}
	ask, _ := answers(t, false)

	err := runApply(t.Context(), f, ask)
	if err == nil {
		t.Fatal("expected a declined apply to fail")
	}

	if len(f.applies) != 0 {
		t.Error("a declined plan was applied")
	}
}

func TestRunApply_NothingToApply(t *testing.T) {
	p := headPlan("c1", "sha256:a")
	p.Repository = nil
	p.Environment = &environmentv1.EnvironmentPlan{CurrentRevision: 3}

	f := &fakeSource{stored: p}
	ask, _ := answers(t)

	err := runApply(t.Context(), f, ask)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}

	if len(f.applies) != 0 {
		t.Error("an empty plan was applied")
	}
}

func TestRunApply_FirstRevision(t *testing.T) {
	p := headPlan("c1", "sha256:a")
	p.Environment = &environmentv1.EnvironmentPlan{
		Changed:    true,
		Operation:  "+",
		Validation: &environmentv1.ValidateEnvironmentResponse{Valid: true, NewGeneration: true},
	}

	f := &fakeSource{stored: p}
	ask, asked := answers(t, true)

	err := runApply(t.Context(), f, ask)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}

	if *asked != 1 || len(f.applies) != 1 {
		t.Fatalf("expected one question and one apply, got %d and %d",
			*asked, len(f.applies))
	}
}

func TestPrintPlan_ShowsTheGeneration(t *testing.T) {
	p := headPlan("c1", "sha256:a")
	p.Environment = &environmentv1.EnvironmentPlan{
		Changed:         true,
		Operation:       "~",
		CurrentRevision: 4,
		Validation: &environmentv1.ValidateEnvironmentResponse{
			Valid: true, NewGeneration: true,
		},
	}

	out := captureStdout(t, func() { printPlan(p) })

	if !strings.Contains(out, "new revision over revision 4, starting a new generation") {
		t.Errorf("the plan does not say it starts a new generation:\n%s", out)
	}

	p.Environment.Validation.NewGeneration = false

	out = captureStdout(t, func() { printPlan(p) })

	if !strings.Contains(out, "new revision over revision 4, in the current generation") {
		t.Errorf("the plan does not say it keeps the generation:\n%s", out)
	}
}

func TestPrintApply_ShowsTheRegistration(t *testing.T) {
	a := &environmentv1.Apply{
		Id:       3,
		State:    environmentv1.ApplyState_APPLY_STATE_SUCCEEDED,
		Revision: &environmentv1.AppliedRevision{Revision: 1, Pending: true},
	}

	out := captureStdout(t, func() { printApply(a) })

	if !strings.Contains(out, "environment revision 1: registering with collab") {
		t.Errorf("the apply does not say the revision is registering:\n%s", out)
	}

	a.Revision.Pending = false

	out = captureStdout(t, func() { printApply(a) })

	if !strings.Contains(out, "environment revision 1: current") {
		t.Errorf("the apply does not say the revision is current:\n%s", out)
	}
}

// captureStdout answers what fn writes to standard output through fmt.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	orig := os.Stdout
	os.Stdout = w

	defer func() { os.Stdout = orig }()

	done := make(chan []byte)

	go func() {
		data, _ := io.ReadAll(r)
		done <- data
	}()

	fn()

	_ = w.Close()
	os.Stdout = orig

	return string(<-done)
}

func TestRunApply_PlanChanged(t *testing.T) {
	newer := headPlan("c1", "sha256:b")

	changed := connect.NewError(connect.CodeFailedPrecondition,
		errors.New("the plan has changed"))

	detail, err := connect.NewErrorDetail(newer)
	if err != nil {
		t.Fatal(err)
	}

	changed.AddDetail(detail)

	f := &fakeSource{
		stored: headPlan("c1", "sha256:a"),
		outcomes: []error{
			rpc.WithMeta(rpc.WithMeta(changed, metaReason, reasonPlanChanged),
				"digest", "sha256:b"),
		},
	}
	ask, asked := answers(t, true, true)

	err = runApply(t.Context(), f, ask)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}

	if *asked != 2 || len(f.applies) != 2 {
		t.Fatalf("expected the new plan to be asked about and applied, got %d questions and %d applies",
			*asked, len(f.applies))
	}

	if d := f.applies[1].GetDigest(); d != "sha256:b" {
		t.Errorf("expected the new plan's digest, got %q", d)
	}
}

func TestRunApply_NotHead(t *testing.T) {
	f := &fakeSource{
		stored: headPlan("c1", "sha256:a"),
		head:   []*environmentv1.Plan{headPlan("c2", "sha256:c")},
		outcomes: []error{
			testRefusal(connect.CodeFailedPrecondition, reasonNotHead,
				"head", "c2"),
		},
	}
	ask, _ := answers(t, true, true)

	err := runApply(t.Context(), f, ask)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}

	last := f.applies[len(f.applies)-1]
	if last.GetCommit() != "c2" || last.GetDigest() != "sha256:c" {
		t.Errorf("expected the new head to be applied, got %v", last)
	}
}

func TestRunApply_Partial(t *testing.T) {
	f := &fakeSource{
		stored: headPlan("c1", "sha256:a"),
		head:   []*environmentv1.Plan{headPlan("c1", "sha256:rest")},
		outcomes: []error{
			testRefusal(connect.CodeAborted, reasonApplyPartial,
				metaApply, "7"),
		},
		records: map[int64]*environmentv1.Apply{
			7: {
				Id:    7,
				State: environmentv1.ApplyState_APPLY_STATE_PARTIAL,
				Repository: []*environmentv1.AppliedChange{{
					Kind: "status", Operation: "+",
				}},
			},
		},
	}
	ask, asked := answers(t, true, true)

	err := runApply(t.Context(), f, ask)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}

	if *asked != 2 {
		t.Errorf("expected to be asked again about what remains, got %d questions",
			*asked)
	}

	last := f.applies[len(f.applies)-1]
	if last.GetDigest() != "sha256:rest" {
		t.Errorf("expected the resume to name the new plan's digest, got %q",
			last.GetDigest())
	}
}

func TestRunApply_Refused(t *testing.T) {
	f := &fakeSource{
		stored: headPlan("c1", "sha256:a"),
		outcomes: []error{
			testRefusal(connect.CodePermissionDenied, "missing_scopes",
				metaMissingScopes, "schema_admin"),
		},
	}
	ask, _ := answers(t, true)

	err := runApply(t.Context(), f, ask)
	if err == nil {
		t.Fatal("expected the refusal to fail the apply")
	}

	if len(f.applies) != 1 {
		t.Errorf("expected one apply, got %d", len(f.applies))
	}
}

func TestRunApply_NotPlannedYet(t *testing.T) {
	f := &fakeSource{
		head: []*environmentv1.Plan{headPlan("c1", "sha256:a")},
	}
	ask, _ := answers(t, true)

	err := runApply(t.Context(), f, ask)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}

	if len(f.applies) != 1 || f.applies[0].GetDigest() != "sha256:a" {
		t.Errorf("expected the head planned now to be applied, got %v",
			f.applies)
	}
}

func TestRunApply_InvalidPlan(t *testing.T) {
	p := headPlan("c1", "sha256:a")
	p.Valid = false

	f := &fakeSource{stored: p}
	ask, _ := answers(t)

	err := runApply(t.Context(), f, ask)
	if err == nil {
		t.Fatal("expected an invalid plan to be refused before asking")
	}
}
