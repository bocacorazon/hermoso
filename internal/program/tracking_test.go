package program

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bocacorazon/hermoso/internal/domain"
)

func TestNextIncrementTopologicalAndTieBreak(t *testing.T) {
	t.Parallel()

	t.Run("topological rank beats declaration order", func(t *testing.T) {
		t.Parallel()
		// inc-01 (ready) depends on inc-00 (done) -> topological rank 1
		// inc-02 (ready) has no deps -> topological rank 0
		// Even though inc-01 is declared before inc-02, inc-02 has rank 0 < rank 1, so inc-02 wins.
		plan := Plan{
			SchemaVersion: SchemaVersion,
			ProjectID:     "project-1",
			FeatureID:     "prog-a",
			Increments: []Increment{
				{ID: "inc-00", FeatureID: "feat-00", Title: "Zero", Status: StatusDone},
				{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: StatusReady, DependsOn: []string{"inc-00"}},
				{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: StatusReady, DependsOn: []string{}},
			},
		}
		got, err := NextIncrement(plan, "/repo")
		if err != nil {
			t.Fatalf("NextIncrement: %v", err)
		}
		if got == nil {
			t.Fatal("NextIncrement = nil, want inc-02")
		}
		if got.IncrementID != "inc-02" || got.FeatureID != "feat-02" || got.Title != "Two" || got.ProgramSlug != "prog-a" {
			t.Errorf("NextIncrement = %#v, want inc-02", got)
		}
		if !strings.Contains(got.StartCommand, "hermoso start feat-02") {
			t.Errorf("StartCommand = %q, want 'hermoso start feat-02 ...'", got.StartCommand)
		}
	})

	t.Run("declaration order tie-break at same topological rank", func(t *testing.T) {
		t.Parallel()
		plan := Plan{
			SchemaVersion: SchemaVersion,
			ProjectID:     "project-1",
			FeatureID:     "prog-a",
			Increments: []Increment{
				{ID: "inc-b", FeatureID: "zeta", Title: "Zeta", Status: StatusReady},
				{ID: "inc-a", FeatureID: "alpha", Title: "Alpha", Status: StatusReady},
			},
		}
		got, err := NextIncrement(plan, "/repo")
		if err != nil {
			t.Fatalf("NextIncrement: %v", err)
		}
		if got == nil || got.IncrementID != "inc-b" {
			t.Fatalf("NextIncrement = %#v, want inc-b (declared first)", got)
		}
	})

	t.Run("only ready increments with all depends_on done are startable", func(t *testing.T) {
		t.Parallel()
		plan := Plan{
			SchemaVersion: SchemaVersion,
			ProjectID:     "project-1",
			FeatureID:     "prog-a",
			Increments: []Increment{
				{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: StatusInProgress},
				{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: StatusReady, DependsOn: []string{"inc-01"}},
				{ID: "inc-03", FeatureID: "feat-03", Title: "Three", Status: StatusDone},
				{ID: "inc-04", FeatureID: "feat-04", Title: "Four", Status: StatusReady, DependsOn: []string{"inc-03"}},
			},
		}
		got, err := NextIncrement(plan, "/repo")
		if err != nil {
			t.Fatalf("NextIncrement: %v", err)
		}
		if got == nil || got.IncrementID != "inc-04" {
			t.Fatalf("NextIncrement = %#v, want inc-04", got)
		}
	})

	t.Run("returns nil when nothing is startable", func(t *testing.T) {
		t.Parallel()
		plan := Plan{
			SchemaVersion: SchemaVersion,
			ProjectID:     "project-1",
			FeatureID:     "prog-a",
			Increments: []Increment{
				{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: StatusDone},
				{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: StatusInProgress},
				{ID: "inc-03", FeatureID: "feat-03", Title: "Three", Status: StatusBlocked},
				{ID: "inc-04", FeatureID: "feat-04", Title: "Four", Status: StatusDeferred},
				{ID: "inc-05", FeatureID: "feat-05", Title: "Five", Status: StatusReady, DependsOn: []string{"inc-02"}},
			},
		}
		got, err := NextIncrement(plan, "/repo")
		if err != nil {
			t.Fatalf("NextIncrement: %v", err)
		}
		if got != nil {
			t.Errorf("NextIncrement = %#v, want nil", got)
		}
	})

	t.Run("rejects dependency cycle with error", func(t *testing.T) {
		t.Parallel()
		plan := Plan{
			SchemaVersion: SchemaVersion,
			ProjectID:     "project-1",
			FeatureID:     "prog-a",
			Increments: []Increment{
				{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: StatusReady, DependsOn: []string{"inc-02"}},
				{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: StatusReady, DependsOn: []string{"inc-01"}},
			},
		}
		_, err := NextIncrement(plan, "/repo")
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "cycle") {
			t.Fatalf("NextIncrement on cycle = %v, want cycle error", err)
		}
	})

	t.Run("cross-program tie-break by program slug ascending", func(t *testing.T) {
		t.Parallel()
		plans := []Plan{
			{
				SchemaVersion: SchemaVersion,
				ProjectID:     "project-1",
				FeatureID:     "prog-z",
				Increments: []Increment{
					{ID: "inc-z1", FeatureID: "feat-z1", Title: "Z1", Status: StatusReady},
				},
			},
			{
				SchemaVersion: SchemaVersion,
				ProjectID:     "project-1",
				FeatureID:     "prog-a",
				Increments: []Increment{
					{ID: "inc-a1", FeatureID: "feat-a1", Title: "A1", Status: StatusReady},
				},
			},
		}
		got, err := NextAcrossPrograms(plans, "/repo")
		if err != nil {
			t.Fatalf("NextAcrossPrograms: %v", err)
		}
		if got == nil || got.ProgramSlug != "prog-a" || got.IncrementID != "inc-a1" {
			t.Fatalf("NextAcrossPrograms = %#v, want prog-a/inc-a1", got)
		}
	})
}

func TestReconcileDriftCases(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	mkRun := func(runID, featureID string, kind domain.FeatureKind, phase domain.Phase, status domain.RunStatus, releaseCommit string) domain.Run {
		return domain.Run{
			SchemaVersion: domain.SchemaVersion,
			Context: domain.ContextRef{
				SchemaVersion: domain.ContextSchemaVersion,
				ProjectID:     "project-1",
				FeatureID:     featureID,
				RunID:         runID,
			},
			Kind:          kind,
			Phase:         phase,
			Status:        status,
			Revision:      1,
			CreatedAt:     now,
			UpdatedAt:     now,
			ReleaseCommit: releaseCommit,
		}
	}

	plan := Plan{
		SchemaVersion: SchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "my-prog",
		Increments: []Increment{
			// 1. run-exists (active run) -> proposed_status: in_progress
			{ID: "inc-01", FeatureID: "feat-active", Title: "Active Run", Status: StatusReady},
			// 2. run-exists (released run) -> proposed_status: done
			{ID: "inc-02", FeatureID: "feat-released", Title: "Released Run", Status: StatusReady},
			// 3. done-no-evidence (no run at all) -> proposed_status: ready
			{ID: "inc-03", FeatureID: "feat-done-norun", Title: "Done No Run", Status: StatusDone},
			// 4. done-no-evidence (active run, not released) -> proposed_status: in_progress
			{ID: "inc-04", FeatureID: "feat-done-active", Title: "Done Active", Status: StatusDone},
			// 5. stale-in-progress (no active run) -> proposed_status: ready
			{ID: "inc-05", FeatureID: "feat-stale", Title: "Stale InProgress", Status: StatusInProgress},
			// 6. deps-unmet (ready, dep inc-05 is not done) -> proposed_status: ""
			{ID: "inc-06", FeatureID: "feat-deps-unmet", Title: "Deps Unmet", Status: StatusReady, DependsOn: []string{"inc-05"}},
			// 7. cancelled-run (run is cancelled) -> proposed_status: ""
			{ID: "inc-07", FeatureID: "feat-cancelled", Title: "Cancelled Run", Status: StatusInProgress},
		},
	}

	runs := []domain.Run{
		mkRun("run-prog", "my-prog", domain.FeatureKindProgram, domain.PhaseDesign, domain.StatusInProgress, ""),
		mkRun("run-1", "feat-active", domain.FeatureKindAtomic, domain.PhaseConstruction, domain.StatusInProgress, ""),
		mkRun("run-2", "feat-released", domain.FeatureKindAtomic, domain.PhaseRelease, domain.StatusReleased, "0123456789abcdef0123456789abcdef01234567"),
		mkRun("run-4", "feat-done-active", domain.FeatureKindAtomic, domain.PhaseDesign, domain.StatusInProgress, ""),
		mkRun("run-7", "feat-cancelled", domain.FeatureKindAtomic, domain.PhaseDesign, domain.StatusCancelled, ""),
		mkRun("run-untracked", "feat-untracked", domain.FeatureKindAtomic, domain.PhaseDesign, domain.StatusInProgress, ""),
	}

	drifts := Reconcile(plan, runs, nil)

	want := map[string]Drift{
		"inc-01:run-exists": {
			IncrementID:    "inc-01",
			FeatureID:      "feat-active",
			Kind:           DriftRunExists,
			ProposedStatus: string(StatusInProgress),
		},
		"inc-02:run-exists": {
			IncrementID:    "inc-02",
			FeatureID:      "feat-released",
			Kind:           DriftRunExists,
			ProposedStatus: string(StatusDone),
		},
		"inc-03:done-no-evidence": {
			IncrementID:    "inc-03",
			FeatureID:      "feat-done-norun",
			Kind:           DriftDoneNoEvidence,
			ProposedStatus: string(StatusReady),
		},
		"inc-04:done-no-evidence": {
			IncrementID:    "inc-04",
			FeatureID:      "feat-done-active",
			Kind:           DriftDoneNoEvidence,
			ProposedStatus: string(StatusInProgress),
		},
		"inc-05:stale-in-progress": {
			IncrementID:    "inc-05",
			FeatureID:      "feat-stale",
			Kind:           DriftStaleInProgress,
			ProposedStatus: string(StatusReady),
		},
		"inc-06:deps-unmet": {
			IncrementID:    "inc-06",
			FeatureID:      "feat-deps-unmet",
			Kind:           DriftDepsUnmet,
			ProposedStatus: string(StatusTodo),
		},
		"inc-07:cancelled-run": {
			IncrementID:    "inc-07",
			FeatureID:      "feat-cancelled",
			Kind:           DriftCancelledRun,
			ProposedStatus: "",
		},
		":untracked-run": {
			IncrementID:    "",
			FeatureID:      "feat-untracked",
			Kind:           DriftUntrackedRun,
			ProposedStatus: "",
		},
	}

	gotMap := make(map[string]Drift, len(drifts))
	for _, d := range drifts {
		key := d.IncrementID + ":" + string(d.Kind)
		gotMap[key] = d
	}

	for k, expected := range want {
		actual, ok := gotMap[k]
		if !ok {
			t.Errorf("missing expected drift %s (%#v); got %#v", k, expected, drifts)
			continue
		}
		if actual != expected {
			t.Errorf("drift %s = %#v, want %#v", k, actual, expected)
		}
	}
}

func TestSetIncrementStatusAndSync(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	plan := Plan{
		SchemaVersion: SchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "my-prog",
		Increments: []Increment{
			{ID: "inc-01", FeatureID: "alpha", Title: "Alpha", Status: StatusReady},
			{ID: "inc-02", FeatureID: "beta", Title: "Beta", Status: StatusInProgress},
		},
	}
	if err := SavePlan(dir, "my-prog", plan); err != nil {
		t.Fatal(err)
	}

	// Valid SetStatus
	change, err := SetStatus(dir, "my-prog", "project-1", "inc-01", StatusInProgress)
	if err != nil {
		t.Fatalf("SetStatus valid: %v", err)
	}
	if change.IncrementID != "inc-01" || change.From != StatusReady || change.To != StatusInProgress {
		t.Errorf("change = %#v", change)
	}

	// Invalid status leaves file untouched
	planPath := PlanPath(dir, "my-prog")
	before, _ := os.ReadFile(planPath)
	if _, err := SetStatus(dir, "my-prog", "project-1", "inc-01", IncrementStatus("bogus")); err == nil {
		t.Fatal("SetStatus with invalid status succeeded")
	}
	if _, err := SetStatus(dir, "my-prog", "project-1", "inc-unknown", StatusDone); err == nil {
		t.Fatal("SetStatus with unknown increment succeeded")
	}
	after, _ := os.ReadFile(planPath)
	if string(before) != string(after) {
		t.Errorf("failed SetStatus mutated plan file")
	}

	// Sync dry-run vs apply
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	runs := []domain.Run{
		{
			SchemaVersion: domain.SchemaVersion,
			Context: domain.ContextRef{
				SchemaVersion: domain.ContextSchemaVersion,
				ProjectID:     "project-1",
				FeatureID:     "alpha",
				RunID:         "run-alpha",
			},
			Kind:          domain.FeatureKindAtomic,
			Phase:         domain.PhaseRelease,
			Status:        domain.StatusReleased,
			Revision:      1,
			CreatedAt:     now,
			UpdatedAt:     now,
			ReleaseCommit: "0123456789abcdef0123456789abcdef01234567",
		},
	}

	// Dry run: inc-01 (in_progress -> done), inc-02 (in_progress -> ready because no run)
	syncDry, err := Sync(dir, "my-prog", "project-1", runs, false)
	if err != nil {
		t.Fatalf("Sync dry-run: %v", err)
	}
	if syncDry.Applied {
		t.Errorf("Sync dry-run Applied = true, want false")
	}
	if len(syncDry.Changes) != 2 {
		t.Fatalf("Sync dry-run changes = %#v, want 2 changes", syncDry.Changes)
	}
	afterDry, _ := os.ReadFile(planPath)
	if string(before) != string(afterDry) {
		t.Errorf("Sync dry-run mutated plan file")
	}

	// Apply: writes changes
	syncApp, err := Sync(dir, "my-prog", "project-1", runs, true)
	if err != nil {
		t.Fatalf("Sync apply: %v", err)
	}
	if !syncApp.Applied {
		t.Errorf("Sync apply Applied = false, want true")
	}
	reloaded, err := LoadPlan(dir, "my-prog", "project-1")
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Increments[0].Status != StatusDone || reloaded.Increments[1].Status != StatusReady {
		t.Errorf("reloaded statuses = %q, %q; want done, ready", reloaded.Increments[0].Status, reloaded.Increments[1].Status)
	}
}

func TestNextIncrementDeferredDependencyWaived(t *testing.T) {
	t.Parallel()

	// deferred is an explicit human waiver: an increment depending on a
	// deferred one is startable; a queued todo increment is not.
	plan := Plan{
		SchemaVersion: SchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "prog-waiver",
		Increments: []Increment{
			{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: StatusDeferred},
			{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: StatusReady, DependsOn: []string{"inc-01"}},
			{ID: "inc-03", FeatureID: "feat-03", Title: "Three", Status: StatusTodo, DependsOn: []string{"inc-01"}},
		},
	}
	got, err := NextIncrement(plan, "/repo")
	if err != nil {
		t.Fatalf("NextIncrement: %v", err)
	}
	if got == nil || got.FeatureID != "feat-02" {
		t.Fatalf("NextIncrement = %#v, want inc-02 (deferred dep waived, todo not startable)", got)
	}
}

func TestReconcileTodoQueue(t *testing.T) {
	t.Parallel()

	// A sequential chain with downstream increments queued as todo: todo with
	// unsatisfied dependencies is not drift — it is the queue.
	plan := Plan{
		SchemaVersion: SchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "prog-todo",
		Increments: []Increment{
			{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: StatusDone, ReleaseCommit: strings.Repeat("a", 40)},
			{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: StatusReady, DependsOn: []string{"inc-01"}},
			{ID: "inc-03", FeatureID: "feat-03", Title: "Three", Status: StatusTodo, DependsOn: []string{"inc-02"}},
			{ID: "inc-04", FeatureID: "feat-04", Title: "Four", Status: StatusTodo, DependsOn: []string{"inc-03"}},
		},
	}
	if drifts := Reconcile(plan, nil, nil); len(drifts) != 0 {
		t.Errorf("Reconcile(queued todo chain) = %#v, want no drift", drifts)
	}
}

func TestReconcileTodoWithRun(t *testing.T) {
	t.Parallel()

	// A todo increment with an active run has started but the plan lags:
	// run-exists drift surfaces it instead of silently leaving it todo.
	plan := Plan{
		SchemaVersion: SchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "prog-todo-run",
		Increments: []Increment{
			{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: StatusTodo},
		},
	}
	runs := []domain.Run{{
		Context: domain.ContextRef{
			SchemaVersion: domain.ContextSchemaVersion,
			ProjectID:     "project-1",
			FeatureID:     "feat-01",
			RunID:         "run-01",
		},
		Kind:   domain.FeatureKindAtomic,
		Status: domain.StatusInProgress,
	}}
	drifts := Reconcile(plan, runs, nil)
	if len(drifts) != 1 {
		t.Fatalf("Reconcile = %#v, want exactly 1 drift", drifts)
	}
	if drifts[0].Kind != DriftRunExists || drifts[0].ProposedStatus != string(StatusInProgress) {
		t.Errorf("drift = %#v, want run-exists proposing in_progress", drifts[0])
	}
}

func TestReconcileDeferredDependencySatisfied(t *testing.T) {
	t.Parallel()

	// deferred counts as an explicit human waiver: a ready increment whose
	// dependency is deferred is startable and must not surface as deps-unmet.
	plan := Plan{
		SchemaVersion: SchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "prog-deferred",
		Increments: []Increment{
			{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: StatusDeferred},
			{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: StatusReady, DependsOn: []string{"inc-01"}},
		},
	}
	if drifts := Reconcile(plan, nil, nil); len(drifts) != 0 {
		t.Errorf("Reconcile(deferred dep) = %#v, want no drift", drifts)
	}
}

func TestSyncRepairsLegacyReadyChain(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	plan := Plan{
		SchemaVersion: SchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "prog-chain",
		Increments: []Increment{
			{ID: "inc-01", FeatureID: "feat-01", Title: "One", Status: StatusReady},
			{ID: "inc-02", FeatureID: "feat-02", Title: "Two", Status: StatusReady, DependsOn: []string{"inc-01"}},
			{ID: "inc-03", FeatureID: "feat-03", Title: "Three", Status: StatusReady, DependsOn: []string{"inc-02"}},
		},
	}
	if err := SavePlan(dir, "prog-chain", plan); err != nil {
		t.Fatal(err)
	}

	// No runs released yet: inc-02 and inc-03 are not startable, so sync
	// demotes them to todo (the pre-todo plan shape was all-ready).
	dry, err := Sync(dir, "prog-chain", "project-1", nil, false)
	if err != nil {
		t.Fatalf("Sync dry-run: %v", err)
	}
	if len(dry.Changes) != 2 {
		t.Fatalf("dry-run changes = %#v, want 2 (inc-02, inc-03 demoted to todo)", dry.Changes)
	}

	applied, err := Sync(dir, "prog-chain", "project-1", nil, true)
	if err != nil {
		t.Fatalf("Sync apply: %v", err)
	}
	if !applied.Applied {
		t.Fatal("Sync apply Applied = false")
	}
	reloaded, err := LoadPlan(dir, "prog-chain", "project-1")
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Increments[0].Status != StatusReady ||
		reloaded.Increments[1].Status != StatusTodo ||
		reloaded.Increments[2].Status != StatusTodo {
		t.Errorf("statuses = %q %q %q; want ready todo todo",
			reloaded.Increments[0].Status, reloaded.Increments[1].Status, reloaded.Increments[2].Status)
	}

	// A second sync is clean: the repaired queue is stable.
	again, err := Sync(dir, "prog-chain", "project-1", nil, false)
	if err != nil {
		t.Fatalf("second Sync: %v", err)
	}
	if len(again.Changes) != 0 {
		t.Errorf("second sync changes = %#v, want none", again.Changes)
	}
}

func TestSyncPromotesTodoWhenDepsCleared(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	plan := Plan{
		SchemaVersion: SchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "prog-cascade",
		Increments: []Increment{
			{ID: "inc-01", FeatureID: "alpha", Title: "Alpha", Status: StatusInProgress},
			{ID: "inc-02", FeatureID: "beta", Title: "Beta", Status: StatusTodo, DependsOn: []string{"inc-01"}},
			{ID: "inc-03", FeatureID: "gamma", Title: "Gamma", Status: StatusTodo, DependsOn: []string{"inc-02"}},
		},
	}
	if err := SavePlan(dir, "prog-cascade", plan); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	runs := []domain.Run{{
		SchemaVersion: domain.SchemaVersion,
		Context: domain.ContextRef{
			SchemaVersion: domain.ContextSchemaVersion,
			ProjectID:     "project-1",
			FeatureID:     "alpha",
			RunID:         "run-alpha",
		},
		Kind:          domain.FeatureKindAtomic,
		Phase:         domain.PhaseRelease,
		Status:        domain.StatusReleased,
		Revision:      1,
		CreatedAt:     now,
		UpdatedAt:     now,
		ReleaseCommit: "0123456789abcdef0123456789abcdef01234567",
	}}

	// One pass cascades: alpha's released run marks inc-01 done, which clears
	// inc-02's dependency and promotes it to ready. inc-03 stays queued
	// because inc-02 is only ready, not done.
	dry, err := Sync(dir, "prog-cascade", "project-1", runs, false)
	if err != nil {
		t.Fatalf("Sync dry-run: %v", err)
	}
	if len(dry.Changes) != 2 {
		t.Fatalf("dry-run changes = %#v, want 2 (inc-01 done, inc-02 ready)", dry.Changes)
	}

	applied, err := Sync(dir, "prog-cascade", "project-1", runs, true)
	if err != nil {
		t.Fatalf("Sync apply: %v", err)
	}
	if !applied.Applied {
		t.Fatal("Sync apply Applied = false")
	}
	reloaded, err := LoadPlan(dir, "prog-cascade", "project-1")
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Increments[0].Status != StatusDone ||
		reloaded.Increments[1].Status != StatusReady ||
		reloaded.Increments[2].Status != StatusTodo {
		t.Errorf("statuses = %q %q %q; want done ready todo",
			reloaded.Increments[0].Status, reloaded.Increments[1].Status, reloaded.Increments[2].Status)
	}

	// A second sync is clean: the cascade settled.
	again, err := Sync(dir, "prog-cascade", "project-1", runs, false)
	if err != nil {
		t.Fatalf("second Sync: %v", err)
	}
	if len(again.Changes) != 0 {
		t.Errorf("second sync changes = %#v, want none", again.Changes)
	}
}
