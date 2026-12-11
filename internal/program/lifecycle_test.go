package program

import (
	"strings"
	"testing"

	"github.com/bocacorazon/hermoso/internal/domain"
)

func TestUnreleasedIncrements(t *testing.T) {
	t.Parallel()

	plan := Plan{
		SchemaVersion: SchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "prog-1",
		Increments: []Increment{
			{ID: "inc-01", FeatureID: "feat-alpha", Title: "Alpha", Status: StatusDone},
			{ID: "inc-02", FeatureID: "feat-beta", Title: "Beta", Status: StatusInProgress},
			{ID: "inc-03", FeatureID: "feat-gamma", Title: "Gamma", Status: StatusReady},
		},
	}

	t.Run("all increments have released runs with non-empty release_commit", func(t *testing.T) {
		runs := []domain.Run{
			{
				Context:       domain.ContextRef{FeatureID: "feat-alpha"},
				Phase:         domain.PhaseRelease,
				Status:        domain.StatusReleased,
				ReleaseCommit: strings.Repeat("a", 40),
			},
			{
				Context:       domain.ContextRef{FeatureID: "feat-beta"},
				Phase:         domain.PhaseRelease,
				Status:        domain.StatusReleased,
				ReleaseCommit: strings.Repeat("b", 40),
			},
			{
				Context:       domain.ContextRef{FeatureID: "feat-gamma"},
				Phase:         domain.PhaseRelease,
				Status:        domain.StatusReleased,
				ReleaseCommit: strings.Repeat("c", 40),
			},
		}
		unreleased := UnreleasedIncrements(plan, runs)
		if len(unreleased) != 0 {
			t.Errorf("UnreleasedIncrements = %v, want empty", unreleased)
		}
	})

	t.Run("increments without released runs or without release_commit are returned in declaration order", func(t *testing.T) {
		runs := []domain.Run{
			{
				Context:       domain.ContextRef{FeatureID: "feat-alpha"},
				Phase:         domain.PhaseRelease,
				Status:        domain.StatusReleased,
				ReleaseCommit: strings.Repeat("a", 40),
			},
			{
				Context:       domain.ContextRef{FeatureID: "feat-beta"},
				Phase:         domain.PhaseConstruction,
				Status:        domain.StatusInProgress,
				ReleaseCommit: "",
			},
		}
		unreleased := UnreleasedIncrements(plan, runs)
		if len(unreleased) != 2 || unreleased[0] != "feat-beta" || unreleased[1] != "feat-gamma" {
			t.Errorf("UnreleasedIncrements = %v, want [feat-beta feat-gamma]", unreleased)
		}
	})

	t.Run("increment with release_commit in plan is considered released", func(t *testing.T) {
		planWithCommit := Plan{
			SchemaVersion: SchemaVersion,
			ProjectID:     "project-1",
			FeatureID:     "prog-1",
			Increments: []Increment{
				{ID: "inc-01", FeatureID: "feat-alpha", Title: "Alpha", Status: StatusDone, ReleaseCommit: strings.Repeat("a", 40)},
			},
		}
		unreleased := UnreleasedIncrements(planWithCommit, nil)
		if len(unreleased) != 0 {
			t.Errorf("UnreleasedIncrements = %v, want empty", unreleased)
		}
	})

	t.Run("deferred increments are waived from the completion gate", func(t *testing.T) {
		planWithDeferred := Plan{
			SchemaVersion: SchemaVersion,
			ProjectID:     "project-1",
			FeatureID:     "prog-1",
			Increments: []Increment{
				{ID: "inc-01", FeatureID: "feat-alpha", Title: "Alpha", Status: StatusDone, ReleaseCommit: strings.Repeat("a", 40)},
				{ID: "inc-02", FeatureID: "feat-beta", Title: "Beta", Status: StatusDeferred},
				{ID: "inc-03", FeatureID: "feat-gamma", Title: "Gamma", Status: StatusReady},
			},
		}
		runs := []domain.Run{
			{
				Context:       domain.ContextRef{FeatureID: "feat-alpha"},
				Phase:         domain.PhaseRelease,
				Status:        domain.StatusReleased,
				ReleaseCommit: strings.Repeat("a", 40),
			},
		}
		unreleased := UnreleasedIncrements(planWithDeferred, runs)
		if len(unreleased) != 1 || unreleased[0] != "feat-gamma" {
			t.Errorf("UnreleasedIncrements = %v, want [feat-gamma] (feat-beta is deferred)", unreleased)
		}
	})
}

func TestCheckCompletionGate(t *testing.T) {
	t.Parallel()

	programRun := domain.Run{
		Context: domain.ContextRef{
			SchemaVersion: domain.ContextSchemaVersion,
			ProjectID:     "project-1",
			FeatureID:     "prog-1",
			RunID:         "run-prog",
		},
		Kind:   domain.FeatureKindProgram,
		Phase:  domain.PhaseTracking,
		Status: domain.StatusInProgress,
	}
	plan := Plan{
		SchemaVersion: SchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "prog-1",
		Increments: []Increment{
			{ID: "inc-01", FeatureID: "feat-alpha", Title: "Alpha", Status: StatusDone, ReleaseCommit: strings.Repeat("a", 40)},
			{ID: "inc-02", FeatureID: "feat-beta", Title: "Beta", Status: StatusDeferred},
		},
	}

	if err := CheckCompletionGate(programRun, plan, nil); err != nil {
		t.Errorf("gate with released+deferred increments: %v, want nil", err)
	}

	planWithPending := Plan{
		SchemaVersion: SchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "prog-1",
		Increments: []Increment{
			{ID: "inc-01", FeatureID: "feat-alpha", Title: "Alpha", Status: StatusDone, ReleaseCommit: strings.Repeat("a", 40)},
			{ID: "inc-02", FeatureID: "feat-beta", Title: "Beta", Status: StatusReady},
		},
	}
	err := CheckCompletionGate(programRun, planWithPending, nil)
	if err == nil || !strings.Contains(err.Error(), "feat-beta") {
		t.Errorf("gate with unreleased increment: %v, want error naming feat-beta", err)
	}

	wrongPhase := programRun
	wrongPhase.Phase = domain.PhaseConstruction
	if err := CheckCompletionGate(wrongPhase, plan, nil); err == nil {
		t.Error("gate on non-tracking program: want error")
	}

	atomicRun := programRun
	atomicRun.Kind = domain.FeatureKindAtomic
	if err := CheckCompletionGate(atomicRun, plan, nil); err == nil {
		t.Error("gate on atomic run: want error")
	}
}
