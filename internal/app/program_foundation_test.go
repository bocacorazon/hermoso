package app

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bocacorazon/hermoso/internal/domain"
	"github.com/bocacorazon/hermoso/internal/state"
	"github.com/bocacorazon/hermoso/internal/testutil"
)

func TestRunStartWithKindFlag(t *testing.T) {
	t.Parallel()

	t.Run("default kind is atomic", func(t *testing.T) {
		t.Parallel()
		repo := testutil.NewRepository(t)
		var out, errBuf bytes.Buffer
		if code := Run(context.Background(), []string{"init", repo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
			t.Fatalf("init exit = %d", code)
		}
		out.Reset()
		if code := Run(context.Background(), []string{"start", "feat-atomic", repo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
			t.Fatalf("start exit = %d, stderr = %q", code, errBuf.String())
		}
		var started response
		if err := json.Unmarshal(out.Bytes(), &started); err != nil {
			t.Fatal(err)
		}
		runMap := started.Data["run"].(map[string]any)
		if runMap["kind"] != "atomic" {
			t.Errorf("run.kind = %v, want atomic", runMap["kind"])
		}
		_, st, err := state.Load(context.Background(), repo.Root)
		if err != nil {
			t.Fatal(err)
		}
		if len(st.Runs) != 1 {
			t.Fatalf("runs = %d, want 1", len(st.Runs))
		}
		if st.Runs[0].Kind != domain.FeatureKindAtomic {
			t.Errorf("persisted kind = %q, want atomic", st.Runs[0].Kind)
		}
	})

	t.Run("explicit --kind atomic", func(t *testing.T) {
		t.Parallel()
		repo := testutil.NewRepository(t)
		var out, errBuf bytes.Buffer
		Run(context.Background(), []string{"init", repo.Root, "--json"}, testDependencies(&out, &errBuf))
		out.Reset()
		if code := Run(context.Background(), []string{"start", "feat-atomic", repo.Root, "--kind", "atomic", "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
			t.Fatalf("start --kind atomic exit = %d", code)
		}
		_, st, err := state.Load(context.Background(), repo.Root)
		if err != nil {
			t.Fatal(err)
		}
		if st.Runs[0].Kind != domain.FeatureKindAtomic {
			t.Errorf("persisted kind = %q, want atomic", st.Runs[0].Kind)
		}
	})

	t.Run("explicit --kind program records program kind", func(t *testing.T) {
		t.Parallel()
		repo := testutil.NewRepository(t)
		var out, errBuf bytes.Buffer
		Run(context.Background(), []string{"init", repo.Root, "--json"}, testDependencies(&out, &errBuf))
		out.Reset()
		if code := Run(context.Background(), []string{"start", "my-program", repo.Root, "--kind", "program", "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
			t.Fatalf("start --kind program exit = %d, out=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var started response
		if err := json.Unmarshal(out.Bytes(), &started); err != nil {
			t.Fatal(err)
		}
		if !started.OK {
			t.Fatalf("expected ok=true, got %#v", started)
		}
		runMap := started.Data["run"].(map[string]any)
		if runMap["kind"] != "program" {
			t.Errorf("run.kind = %v, want program", runMap["kind"])
		}
		_, st, err := state.Load(context.Background(), repo.Root)
		if err != nil {
			t.Fatal(err)
		}
		if len(st.Runs) != 1 || st.Runs[0].Kind != domain.FeatureKindProgram {
			t.Errorf("persisted runs = %#v, want 1 run with kind=program", st.Runs)
		}
	})

	t.Run("invalid --kind value exits non-zero with ok=false and records nothing", func(t *testing.T) {
		t.Parallel()
		repo := testutil.NewRepository(t)
		var out, errBuf bytes.Buffer
		Run(context.Background(), []string{"init", repo.Root, "--json"}, testDependencies(&out, &errBuf))
		out.Reset()
		code := Run(context.Background(), []string{"start", "bad-kind", repo.Root, "--kind", "roadmap", "--json"}, testDependencies(&out, &errBuf))
		if code == ExitOK {
			t.Fatalf("expected non-zero exit code for invalid --kind, got %d", code)
		}
		var resp response
		if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
			t.Fatalf("decode error response: %v (stdout=%q)", err, out.String())
		}
		if resp.OK {
			t.Errorf("expected ok=false, got ok=true")
		}
		_, st, err := state.Load(context.Background(), repo.Root)
		if err != nil {
			t.Fatal(err)
		}
		if len(st.Runs) != 0 {
			t.Errorf("expected 0 recorded runs after invalid --kind, got %d", len(st.Runs))
		}
	})
}

func TestProgramRunGuardsRejectConstructionVerificationRelease(t *testing.T) {
	t.Parallel()

	repo := testutil.NewRepository(t)
	var out, errBuf bytes.Buffer
	if code := Run(context.Background(), []string{"init", repo.Root, "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
		t.Fatalf("init exit = %d", code)
	}
	out.Reset()
	if code := Run(context.Background(), []string{"start", "prog-1", repo.Root, "--kind", "program", "--json"}, testDependencies(&out, &errBuf)); code != ExitOK {
		t.Fatalf("start exit = %d", code)
	}
	var started response
	if err := json.Unmarshal(out.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	runMap := started.Data["run"].(map[string]any)
	ctxMap := runMap["context"].(map[string]any)
	projID := ctxMap["project_id"].(string)
	featID := ctxMap["feature_id"].(string)
	runID := ctxMap["run_id"].(string)

	_, beforeStatus, err := state.Load(context.Background(), repo.Root)
	if err != nil {
		t.Fatal(err)
	}
	beforeRun := beforeStatus.Runs[0]

	commands := [][]string{
		{"graph", "put", projID, featID, runID, repo.Root, "nonexistent.json", "--json"},
		{"construction", "prepare", projID, featID, runID, repo.Root, "--json"},
		{"construction", "ready", projID, featID, runID, repo.Root, "--json"},
		{"construction", "integrate", projID, featID, runID, repo.Root, "--json"},
		{"task", "bind", projID, featID, runID, repo.Root, "wi-1", "t_123", "--json"},
		{"work", "start", projID, featID, runID, repo.Root, "wi-1", "--json"},
		{"work", "complete", projID, featID, runID, repo.Root, "wi-1", "ev-1", "done", "go test", "--json"},
		{"work", "block", projID, featID, runID, repo.Root, "wi-1", "ev-1", "blocked", "go test", "--json"},
		{"result", "put", projID, featID, runID, repo.Root, "nonexistent.json", "--json"},
		{"verification", "run", projID, featID, runID, repo.Root, "--json"},
		{"verification", "judge", projID, featID, runID, repo.Root, "nonexistent.json", "--json"},
		{"verification", "resolve", projID, featID, runID, repo.Root, "nonexistent.json", "--json"},
		{"verification", "remediate", projID, featID, runID, repo.Root, "nonexistent.json", "--json"},
		{"verification", "amend", projID, featID, runID, repo.Root, "nonexistent.json", "--json"},
		{"release", projID, featID, runID, repo.Root, "--json"},
	}

	for _, cmdArgs := range commands {
		t.Run(strings.Join(cmdArgs[:2], "_"), func(t *testing.T) {
			var cmdOut, cmdErr bytes.Buffer
			code := Run(context.Background(), cmdArgs, testDependencies(&cmdOut, &cmdErr))
			if code != ExitFailure {
				t.Fatalf("command %v: exit code = %d, want %d (stdout=%s stderr=%s)", cmdArgs[:2], code, ExitFailure, cmdOut.String(), cmdErr.String())
			}
			var resp response
			if err := json.Unmarshal(cmdOut.Bytes(), &resp); err != nil {
				t.Fatalf("command %v: decode response: %v (stdout=%q)", cmdArgs[:2], err, cmdOut.String())
			}
			if resp.OK || resp.Error == nil {
				t.Fatalf("command %v: expected ok=false with error, got %#v", cmdArgs[:2], resp)
			}
			if !strings.Contains(strings.ToLower(resp.Error.Message), "program") {
				t.Errorf("command %v: error message %q does not contain 'program'", cmdArgs[:2], resp.Error.Message)
			}

			_, afterStatus, err := state.Load(context.Background(), repo.Root)
			if err != nil {
				t.Fatal(err)
			}
			afterRun := afterStatus.Runs[0]
			if afterRun.Phase != beforeRun.Phase || afterRun.Status != beforeRun.Status || afterRun.Revision != beforeRun.Revision {
				t.Errorf("command %v mutated run state: got (%s/%s rev %d), want (%s/%s rev %d)",
					cmdArgs[:2], afterRun.Phase, afterRun.Status, afterRun.Revision, beforeRun.Phase, beforeRun.Status, beforeRun.Revision)
			}
		})
	}
}
