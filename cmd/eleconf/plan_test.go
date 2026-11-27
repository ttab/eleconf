package main

import (
	"context"
	"errors"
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

func headPlan(commit, digest string, lowers bool) *environmentv1.Plan {
	return &environmentv1.Plan{
		Branch: "develop",
		Commit: commit,
		Digest: digest,
		Head:   true,
		Valid:  true,
		Lowers: lowers,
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
	f := &fakeSource{stored: headPlan("c1", "sha256:a", false)}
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
	if a.GetCommit() != "c1" || a.GetDigest() != "sha256:a" || a.GetLower() {
		t.Errorf("unexpected apply request %v", a)
	}
}

func TestRunApply_Declined(t *testing.T) {
	f := &fakeSource{stored: headPlan("c1", "sha256:a", false)}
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
	p := headPlan("c1", "sha256:a", false)
	p.Repository = nil
	p.Environments = []*environmentv1.EnvironmentPlan{{Id: "tt-stage"}}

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

func TestRunApply_Lowering(t *testing.T) {
	t.Run("confirmed", func(t *testing.T) {
		f := &fakeSource{stored: headPlan("c1", "sha256:a", true)}
		ask, asked := answers(t, true, true)

		err := runApply(t.Context(), f, ask)
		if err != nil {
			t.Fatalf("apply: %v", err)
		}

		if *asked != 2 {
			t.Errorf("expected a separate question for the lowering, got %d questions",
				*asked)
		}

		if len(f.applies) != 1 || !f.applies[0].GetLower() {
			t.Fatalf("expected one apply with lower set, got %v", f.applies)
		}
	})

	t.Run("declined", func(t *testing.T) {
		f := &fakeSource{stored: headPlan("c1", "sha256:a", true)}
		ask, _ := answers(t, true, false)

		err := runApply(t.Context(), f, ask)
		if err == nil {
			t.Fatal("expected a declined lowering to fail")
		}

		if len(f.applies) != 0 {
			t.Error("a declined lowering was applied")
		}
	})
}

func TestRunApply_PlanChanged(t *testing.T) {
	newer := headPlan("c1", "sha256:b", false)

	changed := connect.NewError(connect.CodeFailedPrecondition,
		errors.New("the plan has changed"))

	detail, err := connect.NewErrorDetail(newer)
	if err != nil {
		t.Fatal(err)
	}

	changed.AddDetail(detail)

	f := &fakeSource{
		stored: headPlan("c1", "sha256:a", false),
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
		stored: headPlan("c1", "sha256:a", false),
		head:   []*environmentv1.Plan{headPlan("c2", "sha256:c", false)},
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
		stored: headPlan("c1", "sha256:a", false),
		head:   []*environmentv1.Plan{headPlan("c1", "sha256:rest", false)},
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
		stored: headPlan("c1", "sha256:a", false),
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
		head: []*environmentv1.Plan{headPlan("c1", "sha256:a", false)},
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
	p := headPlan("c1", "sha256:a", false)
	p.Valid = false

	f := &fakeSource{stored: p}
	ask, _ := answers(t)

	err := runApply(t.Context(), f, ask)
	if err == nil {
		t.Fatal("expected an invalid plan to be refused before asking")
	}
}
