package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/fatih/color"
	environmentv1 "github.com/ttab/elephant-api/elephant/environment/v1"
	"github.com/ttab/elephant-api/elephant/environment/v1/environmentv1connect"
	"github.com/ttab/elephantine/rpc"
	"github.com/urfave/cli/v3"
)

// The refusal reasons and metadata keys of elephant-environment's config
// source API that eleconf acts on.
const (
	reasonNotPlanned   = "not_planned"
	reasonNotHead      = "not_head"
	reasonPlanChanged  = "plan_changed"
	reasonApplyPartial = "apply_partial"
	metaReason         = "reason"
	metaApply          = "apply"
	metaMissingScopes  = "missing_scopes"
)

func planAction(ctx context.Context, cmd *cli.Command) error {
	client, err := getConfigSourceClient(ctx, cmd)
	if err != nil {
		return fmt.Errorf("get API client: %w", err)
	}

	branch := cmd.String("branch")
	if branch != "" {
		res, err := client.PlanBranch(ctx, connect.NewRequest(
			&environmentv1.PlanBranchRequest{Branch: branch}))
		if err != nil {
			return serviceError("plan the branch", err)
		}

		printPlan(res.Msg.GetPlan())

		return nil
	}

	src, err := client.GetConfigSource(ctx, connect.NewRequest(
		&environmentv1.GetConfigSourceRequest{}))
	if err != nil {
		return serviceError("read the config source", err)
	}

	if src.Msg.GetSource() == nil {
		return errors.New("the installation has no config source: register one with eleconf source register")
	}

	plan, err := latestPlan(ctx, client)
	if err != nil {
		return err
	}

	printPollWarning(src.Msg.GetSource(), plan)
	printPlan(plan)

	return nil
}

// latestPlan answers the stored plan of the source's head, or plans the
// head now when none is stored yet.
func latestPlan(
	ctx context.Context,
	client environmentv1connect.ConfigSourceServiceClient,
) (*environmentv1.Plan, error) {
	res, err := client.GetPlan(ctx, connect.NewRequest(
		&environmentv1.GetPlanRequest{}))
	if refusalReason(err) == reasonNotPlanned {
		return planHead(ctx, client)
	} else if err != nil {
		return nil, serviceError("read the plan", err)
	}

	return res.Msg.GetPlan(), nil
}

// planHead asks the installation to plan the source's head now.
func planHead(
	ctx context.Context,
	client environmentv1connect.ConfigSourceServiceClient,
) (*environmentv1.Plan, error) {
	res, err := client.PlanBranch(ctx, connect.NewRequest(
		&environmentv1.PlanBranchRequest{}))
	if err != nil {
		return nil, serviceError("plan the source's head", err)
	}

	return res.Msg.GetPlan(), nil
}

func applyAction(ctx context.Context, cmd *cli.Command) error {
	client, err := getConfigSourceClient(ctx, cmd)
	if err != nil {
		return fmt.Errorf("get API client: %w", err)
	}

	return runApply(ctx, client, askForConfirmation)
}

// runApply shows the plan of the source's head, asks, and asks the
// installation to apply it. A plan that changed, a head that moved and a
// partial apply show the new plan and ask again.
func runApply(
	ctx context.Context,
	client environmentv1connect.ConfigSourceServiceClient,
	ask func(question string) bool,
) error {
	plan, err := latestPlan(ctx, client)
	if err != nil {
		return err
	}

	for {
		printPlan(plan)

		if !plan.GetHead() {
			return errors.New("only the plan of the source's head can be applied")
		}

		if !plan.GetValid() {
			return errors.New("validation found an error in the plan: fix it in the configuration repository, or through the API for a user target")
		}

		if planChanges(plan) == 0 {
			println("No changes needed")

			return nil
		}

		if !ask("Do you want to apply these changes?") {
			return errors.New("aborted by user")
		}

		if plan.GetLowers() {
			printLowerings(plan)

			if !ask("The plan lowers the versions above. Do you want to lower them?") {
				return errors.New("aborted by user")
			}
		}

		println()

		res, err := client.ApplyPlan(ctx, connect.NewRequest(
			&environmentv1.ApplyPlanRequest{
				Commit: plan.GetCommit(),
				Digest: plan.GetDigest(),
				Lower:  plan.GetLowers(),
			}))
		if err == nil {
			printApply(res.Msg.GetApply())
			println()
			println("Configuration has been updated")

			return nil
		}

		switch refusalReason(err) {
		case reasonPlanChanged:
			fmt.Printf("The plan of the head has changed since it was " +
				"read; this is the new plan.\n\n")

			next := changedPlan(err)
			if next == nil {
				next, err = planHead(ctx, client)
				if err != nil {
					return err
				}
			}

			plan = next
		case reasonNotHead:
			fmt.Printf("%s; planning the new head.\n\n", errorMessage(err))

			plan, err = planHead(ctx, client)
			if err != nil {
				return err
			}
		case reasonApplyPartial:
			fmt.Printf("The apply was cut short: %s\n\n", errorMessage(err))

			showApply(ctx, client, err)

			println()
			println("What remains to apply:")
			println()

			plan, err = planHead(ctx, client)
			if err != nil {
				return err
			}
		default:
			showApply(ctx, client, err)

			return serviceError("apply the plan", err)
		}
	}
}

// showApply prints what a failed or partial apply executed, when the
// refusal names its record.
func showApply(
	ctx context.Context,
	client environmentv1connect.ConfigSourceServiceClient,
	refusal error,
) {
	id := rpc.Meta(refusal)[metaApply]
	if id == "" {
		return
	}

	var applyID int64

	_, err := fmt.Sscan(id, &applyID)
	if err != nil {
		return
	}

	res, err := client.GetApply(ctx, connect.NewRequest(
		&environmentv1.GetApplyRequest{Id: applyID}))
	if err != nil {
		fmt.Printf("Could not read apply %d: %v\n", applyID, err)

		return
	}

	printApply(res.Msg.GetApply())
}

// changedPlan answers the new plan a plan_changed refusal carries.
func changedPlan(err error) *environmentv1.Plan {
	cErr, ok := errors.AsType[*connect.Error](err)
	if !ok {
		return nil
	}

	for _, d := range cErr.Details() {
		v, err := d.Value()
		if err != nil {
			continue
		}

		p, ok := v.(*environmentv1.Plan)
		if ok {
			return p
		}
	}

	return nil
}

// refusalReason answers the reason elephant-environment gave for refusing
// a call, empty for any other error.
func refusalReason(err error) string {
	if err == nil {
		return ""
	}

	return rpc.Meta(err)[metaReason]
}

func errorMessage(err error) string {
	cErr, ok := errors.AsType[*connect.Error](err)
	if ok {
		return cErr.Message()
	}

	return err.Error()
}

// serviceError describes a refused call with its reason, and the scopes a
// token lacked.
func serviceError(action string, err error) error {
	reason := refusalReason(err)
	if reason == "" {
		return fmt.Errorf("%s: %w", action, err)
	}

	msg := fmt.Sprintf("%s: %s (%s)", action, errorMessage(err), reason)

	if missing := rpc.Meta(err)[metaMissingScopes]; missing != "" {
		msg += "; sign in with a token that has " + missing
	}

	return errors.New(msg)
}

// planChanges counts the changes applying the plan would make.
func planChanges(p *environmentv1.Plan) int {
	n := len(p.GetRepository())

	for _, e := range p.GetEnvironments() {
		if e.GetChanged() {
			n++
		}
	}

	return n
}

// printPollWarning says when the source's latest poll did not plan the
// head, so that the stored plan shown is older than the branch.
func printPollWarning(src *environmentv1.ConfigSource, plan *environmentv1.Plan) {
	poll := src.GetLastPoll()
	if poll == nil {
		return
	}

	switch {
	case !poll.GetOk():
		printWarnings([]string{fmt.Sprintf(
			"the latest poll of %s (%s) failed: %s (%s); the plan shown is older",
			src.GetBranch(), poll.GetPolledAt(), poll.GetMessage(),
			poll.GetReason())})
		println()
	case poll.GetCommit() != plan.GetCommit():
		printWarnings([]string{fmt.Sprintf(
			"the head of %s is %s, the plan shown is of %s",
			src.GetBranch(), poll.GetCommit(), plan.GetCommit())})
		println()
	}
}

func printPlan(p *environmentv1.Plan) {
	bold := color.New(color.Bold)

	_, _ = bold.Printf("Plan of %s at %s\n", p.GetBranch(), p.GetCommit())
	fmt.Printf("digest %s, made %s\n", p.GetDigest(), p.GetCreatedAt())

	if !p.GetHead() {
		fmt.Println("Not the source's head: it is shown, and cannot be applied.")
	}

	if scopes := p.GetRequiredScopes(); len(scopes) > 0 {
		fmt.Printf("Applying it needs: %s\n", strings.Join(scopes, ", "))
	}

	println()

	if len(p.GetRepository()) > 0 {
		_, _ = bold.Println("Repository")

		for _, c := range p.GetRepository() {
			printChange(c.GetOperation(), c.GetDescription(), c.GetWarnings())
		}

		println()
	}

	for _, e := range p.GetEnvironments() {
		printEnvironmentPlan(e)
	}

	if held := p.GetNotHeld(); len(held) > 0 {
		fmt.Printf("Not held by the installation, so not planned: %s\n\n",
			strings.Join(held, ", "))
	}

	if planChanges(p) == 0 {
		println("The installation holds what the commit says.")
		println()
	}
}

func printEnvironmentPlan(e *environmentv1.EnvironmentPlan) {
	_, _ = color.New(color.Bold).Printf("Environment %s\n", e.GetId())

	if !e.GetChanged() {
		fmt.Println("  unchanged")
	} else {
		info := fmt.Sprintf("new revision over revision %d", e.GetCurrentRevision())
		if e.GetCurrentRevision() == 0 {
			info = "first revision"
		}

		printChange(e.GetOperation(), info, nil)
		printDiff(e.GetDiff())
	}

	printWarnings(e.GetWarnings())

	for _, pr := range e.GetValidation().GetProblems() {
		printProblem(pr)
	}

	for _, pr := range e.GetUserTargetProblems() {
		fmt.Print("  in a user target, fix it through the API: ")
		printProblem(pr)
	}

	println()
}

func printProblem(pr *environmentv1.Problem) {
	col := color.New(color.FgYellow)
	label := "warning"

	if pr.GetSeverity() == environmentv1.Severity_SEVERITY_ERROR {
		col = color.New(color.FgRed)
		label = "error"
	}

	_, _ = col.Printf("  %s %s", label, pr.GetRule())
	fmt.Printf(" at %s: %s\n", pr.GetPath(), pr.GetMessage())
}

func printDiff(diff string) {
	if diff == "" {
		return
	}

	add := color.New(color.FgGreen)
	remove := color.New(color.FgRed)

	for line := range strings.SplitSeq(strings.TrimRight(diff, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			fmt.Printf("  %s\n", line)
		case strings.HasPrefix(line, "+"):
			_, _ = add.Printf("  %s\n", line)
		case strings.HasPrefix(line, "-"):
			_, _ = remove.Printf("  %s\n", line)
		default:
			fmt.Printf("  %s\n", line)
		}
	}
}

func printLowerings(p *environmentv1.Plan) {
	var lines []string

	for _, e := range p.GetEnvironments() {
		for _, l := range e.GetValidation().GetLowerings() {
			to := l.GetToVersion()
			if to == "" {
				to = "removed"
			}

			lines = append(lines, fmt.Sprintf("%s: %s %s => %s",
				e.GetId(), l.GetName(), l.GetFromVersion(), to))
		}
	}

	if len(lines) == 0 {
		lines = append(lines, "the plan lowers a part or the core")
	}

	println()
	printWarnings(lines)
	println()
}

func printApply(a *environmentv1.Apply) {
	if a == nil {
		return
	}

	fmt.Printf("Apply %d of %s at %s: %s\n", a.GetId(), a.GetBranch(),
		a.GetCommit(), applyState(a.GetState()))

	if a.GetMessage() != "" {
		fmt.Printf("  %s\n", a.GetMessage())
	}

	for _, c := range a.GetRepository() {
		fmt.Printf("  %s %s\n", c.GetOperation(), firstLine(c.GetDescription()))
	}

	for _, r := range a.GetRevisions() {
		pending := ""
		if r.GetPending() {
			pending = ", pending until chrome's server takes it"
		}

		fmt.Printf("  environment %s revision %d%s\n",
			r.GetEnvironment(), r.GetRevision(), pending)
	}
}

func applyState(s environmentv1.ApplyState) string {
	name := strings.TrimPrefix(s.String(), "APPLY_STATE_")

	return strings.ToLower(name)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")

	return strings.TrimRight(line, ":")
}
