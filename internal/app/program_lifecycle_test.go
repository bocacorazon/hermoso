package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bocacorazon/hermoso/internal/domain"
	"github.com/bocacorazon/hermoso/internal/program"
	"github.com/bocacorazon/hermoso/internal/state"
	"github.com/bocacorazon/hermoso/internal/testutil"
)

func TestProgramLifecycleAndCompleteCLI(t *testing.T) {
	t.Parallel()

	repo := testutil.NewRepository(t)
	var out, errBuf bytes.Buffer
	deps := testDependencies(&out, &errBuf)

	if code := Run(context.Background(), []string{"init", repo.Root, "--json"}, deps); code != ExitOK {
		t.Fatalf("init: code=%d output=%s", code, out.String())
	}

	out.Reset()
	if code := Run(context.Background(), []string{"start", "my-program", repo.Root, "--kind", "program", "--json"}, deps); code != ExitOK {
		t.Fatalf("start --kind program: code=%d output=%s", code, out.String())
	}
	var started response
	if err := json.Unmarshal(out.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	runMap := started.Data["run"].(map[string]any)
	execution := runMap["context"].(map[string]any)
	projectID := execution["project_id"].(string)
	featureID := execution["feature_id"].(string)
	runID := execution["run_id"].(string)
	full := []string{projectID, featureID, runID, repo.Root}

	// Author plan.json with two increments: feat-alpha and feat-beta.
	plan := program.Plan{
		SchemaVersion: program.SchemaVersion,
		ProjectID:     projectID,
		FeatureID:     "my-program",
		Increments: []program.Increment{
			{ID: "inc-01", FeatureID: "feat-alpha", Title: "Alpha", Status: program.StatusReady},
			{ID: "inc-02", FeatureID: "feat-beta", Title: "Beta", Status: program.StatusReady, DependsOn: []string{"inc-01"}},
		},
		Decisions: []program.Decision{},
	}
	if err := program.SavePlan(repo.Root, "my-program", plan); err != nil {
		t.Fatalf("SavePlan: %v", err)
	}

	// Put design and verification contract for the program run.
	writeContextFixture(t, repo, "../contracts/testdata/feature-design.valid.json", "design.json", execution)
	seedModelForDesign(t, repo, execution, filepath.Join(repo.Root, "design.json"))
	out.Reset()
	args := append([]string{"design", "put"}, full...)
	args = append(args, filepath.Join(repo.Root, "design.json"), "--json")
	if code := Run(context.Background(), args, deps); code != ExitOK {
		t.Fatalf("design put: code=%d output=%s", code, out.String())
	}
	var persisted response
	if err := json.Unmarshal(out.Bytes(), &persisted); err != nil {
		t.Fatal(err)
	}
	design := persisted.Data["design"].(map[string]any)
	writeVerificationFixture(t, repo, design)
	out.Reset()
	args = append([]string{"verification", "put"}, full...)
	args = append(args, filepath.Join(repo.Root, "verification.json"), "--json")
	if code := Run(context.Background(), args, deps); code != ExitOK {
		t.Fatalf("verification put: code=%d output=%s", code, out.String())
	}
	var verification response
	if err := json.Unmarshal(out.Bytes(), &verification); err != nil {
		t.Fatal(err)
	}
	design = verification.Data["design"].(map[string]any)

	// Calling program complete before approval (run is design/awaiting_approval) must fail with exit 1.
	out.Reset()
	errBuf.Reset()
	if code := Run(context.Background(), []string{"program", "complete", "my-program", repo.Root, "--json"}, deps); code != ExitFailure {
		t.Fatalf("program complete before approval: exit=%d, want 1 (stdout=%s)", code, out.String())
	}

	// Approve design -> program run must transition to tracking/in_progress.
	out.Reset()
	errBuf.Reset()
	args = append([]string{"approve", "design"}, full...)
	args = append(
		args,
		fmt.Sprintf("%.0f", design["revision"].(float64)),
		design["package_hash"].(string),
		"cli-test",
		"--json",
	)
	if code := Run(context.Background(), args, deps); code != ExitOK {
		t.Fatalf("approve design: code=%d output=%s stderr=%s", code, out.String(), errBuf.String())
	}
	var approvedResp response
	if err := json.Unmarshal(out.Bytes(), &approvedResp); err != nil {
		t.Fatal(err)
	}
	approvedRun := approvedResp.Data["run"].(map[string]any)
	if approvedRun["phase"] != "tracking" || approvedRun["status"] != "in_progress" {
		t.Fatalf("approved program run phase/status = %v/%v, want tracking/in_progress", approvedRun["phase"], approvedRun["status"])
	}

	// Calling program complete when increments are unreleased must exit 1 and name feat-alpha and feat-beta.
	for _, completeArgs := range [][]string{
		{"program", "complete", "my-program", repo.Root, "--json"},
		{"program", "complete", repo.Root, "my-program", "--json"},
	} {
		out.Reset()
		errBuf.Reset()
		code := Run(context.Background(), completeArgs, deps)
		if code != ExitFailure {
			t.Fatalf("args %v: exit=%d, want 1 (stdout=%s)", completeArgs, code, out.String())
		}
		var errResp response
		if err := json.Unmarshal(out.Bytes(), &errResp); err != nil {
			t.Fatal(err)
		}
		if errResp.OK || errResp.Error == nil {
			t.Fatalf("expected ok=false error response, got %#v", errResp)
		}
		if !strings.Contains(errResp.Error.Message, "feat-alpha") || !strings.Contains(errResp.Error.Message, "feat-beta") {
			t.Errorf("error message %q does not name both unreleased increments (feat-alpha, feat-beta)", errResp.Error.Message)
		}
	}

	// Simulate releasing feat-alpha only: feat-beta should still be named as unreleased.
	store, _, err := state.Load(context.Background(), repo.Root)
	if err != nil {
		t.Fatal(err)
	}
	alphaRun, err := store.StartRun(context.Background(), "feat-alpha", deps.Now())
	if err != nil {
		t.Fatal(err)
	}
	// Advance alphaRun to release/released with a valid 40-char hex commit.
	markRunReleasedForTest(t, store, alphaRun.Context, strings.Repeat("a", 40))

	out.Reset()
	errBuf.Reset()
	if code := Run(context.Background(), []string{"program", "complete", "my-program", repo.Root, "--json"}, deps); code != ExitFailure {
		t.Fatalf("program complete with feat-beta unreleased: exit=%d, want 1", code)
	}
	var partialResp response
	if err := json.Unmarshal(out.Bytes(), &partialResp); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(partialResp.Error.Message, "feat-alpha") || !strings.Contains(partialResp.Error.Message, "feat-beta") {
		t.Errorf("error message = %q, want feat-beta only", partialResp.Error.Message)
	}

	// Release feat-beta as well.
	betaRun, err := store.StartRun(context.Background(), "feat-beta", deps.Now())
	if err != nil {
		t.Fatal(err)
	}
	markRunReleasedForTest(t, store, betaRun.Context, strings.Repeat("b", 40))

	// Now program complete must succeed and transition to tracking/completed.
	out.Reset()
	errBuf.Reset()
	if code := Run(context.Background(), []string{"program", "complete", "my-program", repo.Root, "--json"}, deps); code != ExitOK {
		t.Fatalf("program complete: exit=%d, stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	var compResp response
	if err := json.Unmarshal(out.Bytes(), &compResp); err != nil {
		t.Fatal(err)
	}
	if !compResp.OK {
		t.Fatalf("expected ok=true, got %#v", compResp)
	}
	if compResp.Data["feature_id"] != "my-program" || compResp.Data["phase"] != "tracking" || compResp.Data["status"] != "completed" {
		t.Errorf("complete data = %#v, want {feature_id:my-program, phase:tracking, status:completed}", compResp.Data)
	}

	// Persisted program run must be in tracking/completed.
	persistedProg, err := store.Run(context.Background(), domain.ContextRef{
		SchemaVersion: domain.ContextSchemaVersion,
		ProjectID:     projectID,
		FeatureID:     featureID,
		RunID:         runID,
		Repository:    alphaRun.Context.Repository,
	})
	if err != nil {
		t.Fatal(err)
	}
	if persistedProg.Phase != domain.PhaseTracking || persistedProg.Status != domain.StatusCompleted {
		t.Errorf("persisted program run = %s/%s, want tracking/completed", persistedProg.Phase, persistedProg.Status)
	}
}

func markRunReleasedForTest(t *testing.T, store state.Store, ctx domain.ContextRef, commit string) {
	t.Helper()
	steps := []struct {
		phase  domain.Phase
		status domain.RunStatus
	}{
		{domain.PhaseDesign, domain.StatusAwaitingApproval},
		{domain.PhaseConstruction, domain.StatusPending},
		{domain.PhaseConstruction, domain.StatusInProgress},
		{domain.PhaseConstruction, domain.StatusAwaitingVerification},
		{domain.PhaseVerification, domain.StatusPending},
		{domain.PhaseVerification, domain.StatusInProgress},
		{domain.PhaseVerification, domain.StatusAwaitingRelease},
		{domain.PhaseRelease, domain.StatusPending},
		{domain.PhaseRelease, domain.StatusInProgress},
		{domain.PhaseRelease, domain.StatusReleased},
	}
	for _, s := range steps {
		_, err := store.UpdateRun(context.Background(), ctx, func(r *domain.Run) error {
			r.Phase = s.phase
			r.Status = s.status
			if s.status == domain.StatusReleased {
				r.ReleaseCommit = commit
			}
			r.Revision++
			return nil
		})
		if err != nil {
			t.Fatalf("step %s/%s: %v", s.phase, s.status, err)
		}
	}
}
