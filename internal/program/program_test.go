package program

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bocacorazon/hermoso/internal/domain"
)

func TestPlanPath(t *testing.T) {
	t.Parallel()
	got := PlanPath("/repo", "my-prog")
	want := filepath.Join("/repo", "docs", "features", "my-prog", "plan", "plan.json")
	if got != want {
		t.Errorf("PlanPath = %q, want %q", got, want)
	}
}

func TestLoadAndSavePlan(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	plan := Plan{
		SchemaVersion: SchemaVersion,
		ProjectID:     "project-1",
		FeatureID:     "my-prog",
		Increments: []Increment{
			{
				ID:            "inc-01",
				FeatureID:     "alpha",
				Title:         "Alpha increment",
				Status:        StatusReady,
				DependsOn:     []string{},
				Sources:       []Source{{Kind: "issue", Ref: "bocacorazon/hermoso#19"}},
				RunID:         "",
				ReleaseCommit: "",
				Notes:         "",
			},
		},
		Decisions: []Decision{
			{
				ID:         "dec-01",
				Question:   "Which kind?",
				Decision:   "program",
				Rationale:  "Clear name",
				ResolvedAt: "2026-12-09T00:00:00Z",
			},
		},
	}

	if err := SavePlan(dir, "my-prog", plan); err != nil {
		t.Fatalf("SavePlan valid: %v", err)
	}

	loaded, err := LoadPlan(dir, "my-prog", "project-1")
	if err != nil {
		t.Fatalf("LoadPlan valid: %v", err)
	}
	if loaded.FeatureID != "my-prog" || len(loaded.Increments) != 1 || loaded.Increments[0].ID != "inc-01" {
		t.Errorf("loaded = %#v", loaded)
	}

	// Verify SavePlan rejects invalid plan BEFORE any mutation
	planPath := PlanPath(dir, "my-prog")
	beforeBytes, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}

	invalid := plan
	invalid.Increments = []Increment{
		{ID: "inc-01", FeatureID: "alpha", Title: "A", Status: StatusReady},
		{ID: "inc-01", FeatureID: "beta", Title: "B", Status: StatusReady},
	}
	if err := SavePlan(dir, "my-prog", invalid); err == nil {
		t.Fatal("SavePlan with duplicate increment IDs succeeded")
	}

	afterBytes, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(beforeBytes) != string(afterBytes) {
		t.Errorf("SavePlan mutated file on validation failure")
	}

	// Missing plan returns error containing "no program"
	_, err = LoadPlan(dir, "nonexistent", "project-1")
	if err == nil || !strings.Contains(err.Error(), "no program") {
		t.Errorf("LoadPlan missing = %v, want error containing 'no program'", err)
	}

	// Unknown JSON field rejected
	badPath := PlanPath(dir, "bad-prog")
	if err := os.MkdirAll(filepath.Dir(badPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badPath, []byte(`{"schema_version":"hermoso-program-plan/v1","project_id":"project-1","feature_id":"bad-prog","increments":[],"decisions":[],"extra":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPlan(dir, "bad-prog", "project-1"); err == nil {
		t.Errorf("LoadPlan accepted unknown field")
	}

	// Ensure type alias compatibility with domain
	var _ domain.ProgramPlan = loaded
}
