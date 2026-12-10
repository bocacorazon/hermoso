package domain

import (
	"strings"
	"testing"
)

func TestFeatureKindValidateAndNormalize(t *testing.T) {
	t.Parallel()

	for _, valid := range []FeatureKind{"", FeatureKindAtomic, FeatureKindProgram} {
		if !valid.Valid() {
			t.Errorf("FeatureKind(%q).Valid() = false, want true", valid)
		}
	}
	if FeatureKind("").Normalized() != FeatureKindAtomic {
		t.Errorf("empty FeatureKind.Normalized() = %q, want %q", FeatureKind("").Normalized(), FeatureKindAtomic)
	}
	if FeatureKindProgram.Normalized() != FeatureKindProgram {
		t.Errorf("FeatureKindProgram.Normalized() = %q, want %q", FeatureKindProgram.Normalized(), FeatureKindProgram)
	}
	if FeatureKind("roadmap").Valid() {
		t.Errorf("FeatureKind(\"roadmap\").Valid() = true, want false")
	}

	run := Run{
		SchemaVersion: SchemaVersion,
		Context:       testContext(),
		Kind:          FeatureKind("invalid"),
		Phase:         PhaseDesign,
		Status:        StatusPending,
		Revision:      1,
		CreatedAt:     testTime,
		UpdatedAt:     testTime,
	}
	assertErrorContains(t, run.Validate(), "kind")
}

func TestProgramPlanValidate(t *testing.T) {
	t.Parallel()

	valid := ProgramPlan{
		SchemaVersion: ProgramPlanSchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "my-program",
		Increments: []ProgramIncrement{
			{
				ID:        "inc-01",
				FeatureID: "alpha",
				Title:     "Alpha increment",
				Status:    IncrementReady,
				DependsOn: []string{},
				Sources:   []ProgramSource{{Kind: "issue", Ref: "bocacorazon/hermoso#19"}},
			},
			{
				ID:        "inc-02",
				FeatureID: "beta",
				Title:     "Beta increment",
				Status:    IncrementInProgress,
				DependsOn: []string{"inc-01"},
			},
		},
		Decisions: []ProgramDecision{
			{
				ID:         "dec-01",
				Question:   "What name?",
				Decision:   "program",
				Rationale:  "Clear PM term",
				ResolvedAt: "2026-12-09T00:00:00Z",
			},
		},
	}

	if err := valid.ValidateForSlug("my-program"); err != nil {
		t.Fatalf("valid plan failed validation: %v", err)
	}

	t.Run("duplicate increment ids", func(t *testing.T) {
		p := valid
		p.Increments = []ProgramIncrement{
			{ID: "inc-01", FeatureID: "alpha", Title: "Alpha", Status: IncrementReady},
			{ID: "inc-01", FeatureID: "beta", Title: "Beta", Status: IncrementReady},
		}
		err := p.ValidateForSlug("my-program")
		assertErrorContains(t, err, "increments[1].id")
	})

	t.Run("duplicate feature_ids", func(t *testing.T) {
		p := valid
		p.Increments = []ProgramIncrement{
			{ID: "inc-01", FeatureID: "alpha", Title: "Alpha", Status: IncrementReady},
			{ID: "inc-02", FeatureID: "alpha", Title: "Alpha 2", Status: IncrementReady},
		}
		err := p.ValidateForSlug("my-program")
		assertErrorContains(t, err, "increments[1].feature_id")
	})

	t.Run("unknown depends_on target", func(t *testing.T) {
		p := valid
		p.Increments = []ProgramIncrement{
			{ID: "inc-01", FeatureID: "alpha", Title: "Alpha", Status: IncrementReady, DependsOn: []string{"inc-99"}},
		}
		err := p.ValidateForSlug("my-program")
		assertErrorContains(t, err, "depends_on[0]", "unknown")
	})

	t.Run("dependency cycle", func(t *testing.T) {
		p := valid
		p.Increments = []ProgramIncrement{
			{ID: "inc-01", FeatureID: "alpha", Title: "Alpha", Status: IncrementReady, DependsOn: []string{"inc-02"}},
			{ID: "inc-02", FeatureID: "beta", Title: "Beta", Status: IncrementReady, DependsOn: []string{"inc-01"}},
		}
		err := p.ValidateForSlug("my-program")
		assertErrorContains(t, err, "cycle")
	})

	t.Run("self dependency cycle", func(t *testing.T) {
		p := valid
		p.Increments = []ProgramIncrement{
			{ID: "inc-01", FeatureID: "alpha", Title: "Alpha", Status: IncrementReady, DependsOn: []string{"inc-01"}},
		}
		err := p.ValidateForSlug("my-program")
		if err == nil || (!strings.Contains(err.Error(), "cycle") && !strings.Contains(err.Error(), "itself")) {
			t.Fatalf("expected cycle or self-ref error, got %v", err)
		}
	})

	t.Run("invalid status", func(t *testing.T) {
		p := valid
		p.Increments = []ProgramIncrement{
			{ID: "inc-01", FeatureID: "alpha", Title: "Alpha", Status: IncrementStatus("pending")},
		}
		err := p.ValidateForSlug("my-program")
		assertErrorContains(t, err, "increments[0].status")
	})

	t.Run("slug violation on increment feature_id", func(t *testing.T) {
		p := valid
		p.Increments = []ProgramIncrement{
			{ID: "inc-01", FeatureID: "Invalid Slug!", Title: "Alpha", Status: IncrementReady},
		}
		err := p.ValidateForSlug("my-program")
		assertErrorContains(t, err, "increments[0].feature_id")
	})

	t.Run("feature_id mismatch with program slug", func(t *testing.T) {
		p := valid
		err := p.ValidateForSlug("other-program")
		assertErrorContains(t, err, "feature_id")
	})

	t.Run("all valid statuses accepted", func(t *testing.T) {
		statuses := []IncrementStatus{
			IncrementReady,
			IncrementInProgress,
			IncrementBlocked,
			IncrementDone,
			IncrementDeferred,
		}
		for _, st := range statuses {
			p := valid
			p.Increments = []ProgramIncrement{
				{ID: "inc-01", FeatureID: "alpha", Title: "Alpha", Status: st},
			}
			if err := p.ValidateForSlug("my-program"); err != nil {
				t.Errorf("status %q rejected: %v", st, err)
			}
		}
	})
}

func TestPhaseTrackingLifecycle(t *testing.T) {
	t.Parallel()

	if !PhaseTracking.valid() {
		t.Fatalf("PhaseTracking.valid() = false, want true")
	}

	for _, allowed := range []RunStatus{
		StatusInProgress,
		StatusCompleted,
		StatusBlocked,
		StatusCancelled,
	} {
		if !statusAllowed(PhaseTracking, allowed) {
			t.Errorf("statusAllowed(%q, %q) = false, want true", PhaseTracking, allowed)
		}
	}

	for _, disallowed := range []RunStatus{
		StatusPending,
		StatusAwaitingApproval,
		StatusAwaitingVerification,
		StatusAwaitingRelease,
		StatusReleased,
	} {
		if statusAllowed(PhaseTracking, disallowed) {
			t.Errorf("statusAllowed(%q, %q) = true, want false", PhaseTracking, disallowed)
		}
	}

	legal := [][2]lifecycleState{
		{{PhaseDesign, StatusAwaitingApproval}, {PhaseTracking, StatusInProgress}},
		{{PhaseTracking, StatusInProgress}, {PhaseTracking, StatusBlocked}},
		{{PhaseTracking, StatusBlocked}, {PhaseTracking, StatusInProgress}},
		{{PhaseTracking, StatusInProgress}, {PhaseTracking, StatusCompleted}},
		{{PhaseTracking, StatusInProgress}, {PhaseTracking, StatusCancelled}},
		{{PhaseTracking, StatusBlocked}, {PhaseTracking, StatusCancelled}},
	}
	for _, pair := range legal {
		if err := ValidateTransition(pair[0].phase, pair[0].status, pair[1].phase, pair[1].status); err != nil {
			t.Errorf("ValidateTransition(%s/%s -> %s/%s) = %v, want nil", pair[0].phase, pair[0].status, pair[1].phase, pair[1].status, err)
		}
	}

	illegal := [][2]lifecycleState{
		{{PhaseTracking, StatusInProgress}, {PhaseConstruction, StatusPending}},
		{{PhaseTracking, StatusCompleted}, {PhaseTracking, StatusInProgress}},
		{{PhaseConstruction, StatusPending}, {PhaseTracking, StatusInProgress}},
	}
	for _, pair := range illegal {
		if err := ValidateTransition(pair[0].phase, pair[0].status, pair[1].phase, pair[1].status); err == nil {
			t.Errorf("ValidateTransition(%s/%s -> %s/%s) = nil, want error", pair[0].phase, pair[0].status, pair[1].phase, pair[1].status)
		}
	}

	run := Run{
		SchemaVersion: SchemaVersion,
		Context:       testContext(),
		Kind:          FeatureKindProgram,
		Phase:         PhaseTracking,
		Status:        StatusInProgress,
		Revision:      1,
		CreatedAt:     testTime,
		UpdatedAt:     testTime,
	}
	if err := run.Validate(); err != nil {
		t.Errorf("valid tracking run failed Validate(): %v", err)
	}
}

