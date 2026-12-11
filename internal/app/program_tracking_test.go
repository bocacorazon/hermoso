package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bocacorazon/hermoso/internal/domain"
	"github.com/bocacorazon/hermoso/internal/program"
	"github.com/bocacorazon/hermoso/internal/state"
	"github.com/bocacorazon/hermoso/internal/testutil"
)

func initTestRepoWithProgram(t *testing.T, slug string, plan program.Plan) (*testutil.Repository, string) {
	t.Helper()
	repo := testutil.NewRepository(t)
	var out, errBuf bytes.Buffer
	if code := Run(context.Background(), []string{"init", repo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
		t.Fatalf("init exit = %d", code)
	}
	_, st, err := state.Load(context.Background(), repo.Root)
	if err != nil {
		t.Fatal(err)
	}
	plan.SchemaVersion = program.SchemaVersion
	plan.ProjectID = st.Project.ProjectID
	plan.FeatureID = slug
	if err := program.SavePlan(repo.Root, slug, plan); err != nil {
		t.Fatalf("SavePlan: %v", err)
	}
	return repo, st.Project.ProjectID
}

func TestProgramCLIMissingPlan(t *testing.T) {
	t.Parallel()

	repo := testutil.NewRepository(t)
	var out, errBuf bytes.Buffer
	if code := Run(context.Background(), []string{"init", repo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
		t.Fatalf("init exit = %d", code)
	}

	subcommands := [][]string{
		{"program", "show", "nonexistent", repo.Root, "--json"},
		{"program", "show", repo.Root, "nonexistent", "--json"},
		{"program", repo.Root, "--program", "nonexistent", "--json"},
		{"program", "next", "nonexistent", repo.Root, "--json"},
		{"program", "next", repo.Root, "--program", "nonexistent", "--json"},
		{"program", "set-status", "nonexistent", "inc-01", "done", repo.Root, "--json"},
		{"program", "set-status", repo.Root, "nonexistent", "inc-01", "done", "--json"},
		{"program", "sync", "nonexistent", repo.Root, "--json"},
		{"program", "sync", repo.Root, "nonexistent", "--json"},
	}

	for _, cmdArgs := range subcommands {
		t.Run(strings.Join(cmdArgs, "_"), func(t *testing.T) {
			var cmdOut, cmdErr bytes.Buffer
			code := Run(context.Background(), cmdArgs, testDependencies(&cmdOut, &cmdErr))
			if code != ExitFailure {
				t.Fatalf("args %v: exit = %d, want 1 (stdout=%s stderr=%s)", cmdArgs, code, cmdOut.String(), cmdErr.String())
			}
			var resp response
			if err := json.Unmarshal(cmdOut.Bytes(), &resp); err != nil {
				t.Fatalf("args %v: decode response: %v (stdout=%q)", cmdArgs, err, cmdOut.String())
			}
			if resp.OK || resp.Error == nil {
				t.Fatalf("args %v: expected ok=false, got %#v", cmdArgs, resp)
			}
			if !strings.Contains(strings.ToLower(resp.Error.Message), "no program") {
				t.Errorf("args %v: error message %q does not contain 'no program'", cmdArgs, resp.Error.Message)
			}
		})
	}
}

func TestProgramCLINext(t *testing.T) {
	t.Parallel()

	t.Run("topological selection and tie-break", func(t *testing.T) {
		t.Parallel()
		repo, _ := initTestRepoWithProgram(t, "my-prog", program.Plan{
			Increments: []program.Increment{
				{ID: "inc-00", FeatureID: "feat-00", Title: "Zero", Status: program.StatusDone},
				{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: program.StatusReady, DependsOn: []string{"inc-00"}},
				{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: program.StatusReady},
			},
		})

		for _, args := range [][]string{
			{"program", "next", "my-prog", repo.Root, "--json"},
			{"program", "next", repo.Root, "--program", "my-prog", "--json"},
		} {
			var out, errBuf bytes.Buffer
			code := Run(context.Background(), args, testDependencies(&out, &errBuf))
			if code != ExitOK {
				t.Fatalf("args %v: exit = %d, stdout=%s stderr=%s", args, code, out.String(), errBuf.String())
			}
			var resp response
			if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if !resp.OK {
				t.Fatalf("expected ok=true, got %#v", resp)
			}
			nextMap, ok := resp.Data["next"].(map[string]any)
			if !ok {
				nextMap = resp.Data
			}
			if nextMap["increment_id"] != "inc-02" || nextMap["feature_id"] != "feat-02" || nextMap["program_slug"] != "my-prog" {
				t.Errorf("next = %#v, want inc-02", resp.Data)
			}
		}
	})

	t.Run("exhausted plan returns next null", func(t *testing.T) {
		t.Parallel()
		repo, _ := initTestRepoWithProgram(t, "my-prog", program.Plan{
			Increments: []program.Increment{
				{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: program.StatusDone},
				{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: program.StatusBlocked},
			},
		})
		var out, errBuf bytes.Buffer
		code := Run(context.Background(), []string{"program", "next", "my-prog", repo.Root, "--json"}, testDependencies(&out, &errBuf))
		if code != ExitOK {
			t.Fatalf("exit = %d, stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var resp response
		if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if val, exists := resp.Data["next"]; !exists || val != nil {
			t.Errorf("data = %#v, want {\"next\": null}", resp.Data)
		}
	})

	t.Run("cycle rejected with exit 1", func(t *testing.T) {
		t.Parallel()
		repo, projID := initTestRepoWithProgram(t, "my-prog", program.Plan{
			Increments: []program.Increment{
				{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: program.StatusReady},
			},
		})
		// Write a cyclic plan directly to disk
		cyclicJSON := `{"schema_version":"hermoso-program-plan/v1","project_id":"` + projID + `","feature_id":"my-prog","increments":[{"id":"inc-01","feature_id":"feat-01","title":"One","status":"ready","depends_on":["inc-02"],"sources":[]},{"id":"inc-02","feature_id":"feat-02","title":"Two","status":"ready","depends_on":["inc-01"],"sources":[]}],"decisions":[]}`
		if err := os.WriteFile(program.PlanPath(repo.Root, "my-prog"), []byte(cyclicJSON), 0o644); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		code := Run(context.Background(), []string{"program", "next", "my-prog", repo.Root, "--json"}, testDependencies(&out, &errBuf))
		if code != ExitFailure {
			t.Fatalf("exit = %d, want 1", code)
		}
	})
}

func TestProgramCLISetStatusAndSync(t *testing.T) {
	t.Parallel()

	repo, _ := initTestRepoWithProgram(t, "my-prog", program.Plan{
		Increments: []program.Increment{
			{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: program.StatusReady},
			{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: program.StatusInProgress},
		},
	})

	// set-status valid
	var out, errBuf bytes.Buffer
	code := Run(context.Background(), []string{"program", "set-status", "my-prog", "inc-01", "in_progress", repo.Root, "--json"}, testDependencies(&out, &errBuf))
	if code != ExitOK {
		t.Fatalf("set-status exit = %d, stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	var resp response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Data["increment_id"] != "inc-01" || resp.Data["from"] != "ready" || resp.Data["to"] != "in_progress" {
		t.Errorf("set-status data = %#v", resp.Data)
	}
	if !strings.Contains(out.String(), "plan updated, uncommitted") {
		t.Errorf("set-status output %q missing 'plan updated, uncommitted'", out.String())
	}

	// set-status invalid status -> exit 1, no mutation
	planPath := program.PlanPath(repo.Root, "my-prog")
	beforeBytes, _ := os.ReadFile(planPath)
	out.Reset()
	errBuf.Reset()
	if code := Run(context.Background(), []string{"program", "set-status", "my-prog", "inc-01", "invalid_status", repo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitFailure {
		t.Fatalf("set-status invalid status exit = %d, want 1", code)
	}
	afterBytes, _ := os.ReadFile(planPath)
	if string(beforeBytes) != string(afterBytes) {
		t.Errorf("invalid set-status mutated plan.json")
	}

	// sync dry-run
	out.Reset()
	errBuf.Reset()
	if code := Run(context.Background(), []string{"program", "sync", "my-prog", repo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
		t.Fatalf("sync dry-run exit = %d, stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Data["applied"] != false {
		t.Errorf("sync dry-run applied = %v, want false", resp.Data["applied"])
	}
	changes, ok := resp.Data["changes"].([]any)
	if !ok || len(changes) != 2 {
		t.Errorf("sync dry-run changes = %#v, want 2 changes", resp.Data["changes"])
	}
	afterDryBytes, _ := os.ReadFile(planPath)
	if string(beforeBytes) != string(afterDryBytes) {
		t.Errorf("sync dry-run mutated plan.json")
	}

	// sync --apply
	out.Reset()
	errBuf.Reset()
	if code := Run(context.Background(), []string{"program", "sync", "my-prog", "--apply", repo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
		t.Fatalf("sync --apply exit = %d, stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Data["applied"] != true {
		t.Errorf("sync --apply applied = %v, want true", resp.Data["applied"])
	}
	loaded, err := program.LoadPlan(repo.Root, "my-prog", "")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Increments[0].Status != program.StatusReady || loaded.Increments[1].Status != program.StatusReady {
		t.Errorf("after sync --apply, increments = %#v, want both ready", loaded.Increments)
	}
}

func TestProgramCLIShowAndList(t *testing.T) {
	t.Parallel()

	repo, _ := initTestRepoWithProgram(t, "my-prog", program.Plan{
		Increments: []program.Increment{
			{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: program.StatusDone},
			{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: program.StatusReady, DependsOn: []string{"inc-01"}},
		},
	})

	// Start an untracked run
	var out, errBuf bytes.Buffer
	if code := Run(context.Background(), []string{"start", "feat-untracked", repo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
		t.Fatalf("start exit = %d", code)
	}

	// program show
	out.Reset()
	errBuf.Reset()
	if code := Run(context.Background(), []string{"program", "show", "my-prog", repo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
		t.Fatalf("program show exit = %d, stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	var showResp response
	if err := json.Unmarshal(out.Bytes(), &showResp); err != nil {
		t.Fatal(err)
	}
	drifts, ok := showResp.Data["drift"].([]any)
	if !ok || len(drifts) != 2 {
		t.Fatalf("show drift = %#v, want 2 drifts (done-no-evidence and untracked-run)", showResp.Data["drift"])
	}

	// program list
	out.Reset()
	errBuf.Reset()
	if code := Run(context.Background(), []string{"program", "list", repo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
		t.Fatalf("program list exit = %d, stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	var listResp response
	if err := json.Unmarshal(out.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	progs, ok := listResp.Data["programs"].([]any)
	if !ok || len(progs) != 1 {
		t.Fatalf("programs = %#v, want 1 program", listResp.Data["programs"])
	}
	p0 := progs[0].(map[string]any)
	if p0["feature_id"] != "my-prog" || p0["increment_count"] != float64(2) || p0["drift_count"] != float64(2) {
		t.Errorf("program summary = %#v", p0)
	}

	// program list on empty repo
	emptyRepo := testutil.NewRepository(t)
	out.Reset()
	Run(context.Background(), []string{"init", emptyRepo.Root, "--json"}, testDependencies(&out, &errBuf))
	out.Reset()
	if code := Run(context.Background(), []string{"program", "list", emptyRepo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
		t.Fatalf("empty program list exit = %d", code)
	}
	if err := json.Unmarshal(out.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	emptyProgs, ok := listResp.Data["programs"].([]any)
	if !ok || len(emptyProgs) != 0 {
		t.Errorf("empty programs = %#v, want []", listResp.Data["programs"])
	}

	// Ensure unused imports are referenced
	_ = filepath.Join
	_ = domain.FeatureKindProgram
}

func TestProgramWireCompatibilityEnvelope(t *testing.T) {
	t.Parallel()

	repo, projectID := initTestRepoWithProgram(t, "wire-prog", program.Plan{
		Increments: []program.Increment{
			{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: program.StatusReady},
		},
	})

	var out, errBuf bytes.Buffer
	deps := testDependencies(&out, &errBuf)

	// Start a program run and transition it to tracking/in_progress + release feat-01 so all 6 commands succeed.
	if code := Run(context.Background(), []string{"start", "wire-prog", repo.Root, "--kind", "program", "--json"}, deps); code != ExitOK {
		t.Fatalf("start wire-prog: exit=%d", code)
	}
	var started response
	if err := json.Unmarshal(out.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	runMap := started.Data["run"].(map[string]any)
	ctxMap := runMap["context"].(map[string]any)
	runID := ctxMap["run_id"].(string)

	store, _, err := state.Load(context.Background(), repo.Root)
	if err != nil {
		t.Fatal(err)
	}
	progCtx := domain.ContextRef{
		SchemaVersion: domain.ContextSchemaVersion,
		ProjectID:     projectID,
		FeatureID:     "wire-prog",
		RunID:         runID,
		Repository:    store.Repository().Target,
	}
	if _, err := store.UpdateRun(context.Background(), progCtx, func(r *domain.Run) error {
		r.Phase = domain.PhaseDesign
		r.Status = domain.StatusAwaitingApproval
		r.Revision++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateRun(context.Background(), progCtx, func(r *domain.Run) error {
		r.Phase = domain.PhaseTracking
		r.Status = domain.StatusInProgress
		r.Revision++
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	incRun, err := store.StartRun(context.Background(), "feat-01", deps.Now())
	if err != nil {
		t.Fatal(err)
	}
	markRunReleasedForTest(t, store, incRun.Context, strings.Repeat("a", 40))

	cases := []struct {
		wantCmd string
		args    []string
	}{
		{"program list", []string{"program", "list", repo.Root, "--json"}},
		{"program next", []string{"program", "next", "wire-prog", repo.Root, "--json"}},
		{"program show", []string{"program", "show", "wire-prog", repo.Root, "--json"}},
		{"program set-status", []string{"program", "set-status", "wire-prog", "inc-01", "in_progress", repo.Root, "--json"}},
		{"program sync", []string{"program", "sync", "wire-prog", repo.Root, "--json"}},
		{"program complete", []string{"program", "complete", "wire-prog", repo.Root, "--json"}},
	}

	for _, tc := range cases {
		out.Reset()
		errBuf.Reset()
		code := Run(context.Background(), tc.args, deps)
		if code != ExitOK {
			t.Fatalf("%s: exit=%d, want 0 (stdout=%s stderr=%s)", tc.wantCmd, code, out.String(), errBuf.String())
		}
		var raw map[string]any
		if err := json.Unmarshal(out.Bytes(), &raw); err != nil {
			t.Fatalf("%s: invalid JSON %q: %v", tc.wantCmd, out.String(), err)
		}
		if raw["ok"] != true {
			t.Errorf("%s: ok = %v, want true", tc.wantCmd, raw["ok"])
		}
		if raw["command"] != tc.wantCmd {
			t.Errorf("%s: command = %v, want %q", tc.wantCmd, raw["command"], tc.wantCmd)
		}
		if _, hasData := raw["data"].(map[string]any); !hasData {
			t.Errorf("%s: missing data object in envelope: %#v", tc.wantCmd, raw)
		}
	}
}

// TestStatusSurfacesPrograms covers the issue #19 status integration:
// `hermoso status --json` carries program summaries and the next ready
// increment so a fresh session orients in one call.
func TestStatusSurfacesPrograms(t *testing.T) {
	t.Parallel()

	t.Run("repo with a program surfaces programs and program_next", func(t *testing.T) {
		t.Parallel()
		repo, _ := initTestRepoWithProgram(t, "my-prog", program.Plan{
			Increments: []program.Increment{
				{ID: "inc-00", FeatureID: "feat-00", Title: "Zero", Status: program.StatusDone},
				{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: program.StatusReady, DependsOn: []string{"inc-00"}},
				{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: program.StatusReady},
			},
		})
		var out, errBuf bytes.Buffer
		code := Run(context.Background(), []string{"status", repo.Root, "--json"}, testDependencies(&out, &errBuf))
		if code != ExitOK {
			t.Fatalf("exit = %d, stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var resp response
		if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if _, exists := resp.Data["programs_error"]; exists {
			t.Errorf("unexpected programs_error: %v", resp.Data["programs_error"])
		}
		programs, ok := resp.Data["programs"].([]any)
		if !ok || len(programs) != 1 {
			t.Fatalf("programs = %#v, want one summary", resp.Data["programs"])
		}
		summary := programs[0].(map[string]any)
		if summary["feature_id"] != "my-prog" || summary["increment_count"] != float64(3) {
			t.Errorf("summary = %#v, want my-prog with 3 increments", summary)
		}
		next, ok := resp.Data["program_next"].(map[string]any)
		if !ok {
			t.Fatalf("program_next = %#v, want object", resp.Data["program_next"])
		}
		if next["increment_id"] != "inc-02" || next["feature_id"] != "feat-02" || next["program_slug"] != "my-prog" {
			t.Errorf("program_next = %#v, want inc-02/feat-02/my-prog", next)
		}
		if sc, _ := next["start_command"].(string); !strings.Contains(sc, "hermoso start feat-02") {
			t.Errorf("start_command = %q, want it to contain 'hermoso start feat-02'", sc)
		}
	})

	t.Run("repo without programs keeps additive keys empty", func(t *testing.T) {
		t.Parallel()
		repo := testutil.NewRepository(t)
		var out, errBuf bytes.Buffer
		if code := Run(context.Background(), []string{"init", repo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
			t.Fatalf("init exit = %d", code)
		}
		var statusOut, statusErr bytes.Buffer
		code := Run(context.Background(), []string{"status", repo.Root, "--json"}, testDependencies(&statusOut, &statusErr))
		if code != ExitOK {
			t.Fatalf("exit = %d, stdout=%s stderr=%s", code, statusOut.String(), statusErr.String())
		}
		var resp response
		if err := json.Unmarshal(statusOut.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		programs, ok := resp.Data["programs"].([]any)
		if !ok || len(programs) != 0 {
			t.Errorf("programs = %#v, want []", resp.Data["programs"])
		}
		next, exists := resp.Data["program_next"]
		if !exists || next != nil {
			t.Errorf("program_next = %#v (exists=%v), want null", next, exists)
		}
		if _, exists := resp.Data["programs_error"]; exists {
			t.Errorf("unexpected programs_error: %v", resp.Data["programs_error"])
		}
	})

	t.Run("malformed plan degrades to programs_error without failing status", func(t *testing.T) {
		t.Parallel()
		repo, _ := initTestRepoWithProgram(t, "my-prog", program.Plan{
			Increments: []program.Increment{
				{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: program.StatusReady},
			},
		})
		if err := os.WriteFile(program.PlanPath(repo.Root, "my-prog"), []byte(`{"schema_version":`), 0o644); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		code := Run(context.Background(), []string{"status", repo.Root, "--json"}, testDependencies(&out, &errBuf))
		if code != ExitOK {
			t.Fatalf("exit = %d, want 0 (status must not fail on a malformed plan); stdout=%s", code, out.String())
		}
		var resp response
		if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		msg, exists := resp.Data["programs_error"].(string)
		if !exists || msg == "" {
			t.Errorf("data = %#v, want non-empty programs_error", resp.Data)
		}
	})
}
