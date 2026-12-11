// Package program defines the program plan artifact and validation logic.
package program

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/bocacorazon/hermoso/internal/domain"
)

const SchemaVersion = domain.ProgramPlanSchemaVersion

type (
	Plan            = domain.ProgramPlan
	Increment       = domain.ProgramIncrement
	Decision        = domain.ProgramDecision
	Source          = domain.ProgramSource
	IncrementStatus = domain.IncrementStatus
)

const (
	StatusTodo       = domain.IncrementTodo
	StatusReady      = domain.IncrementReady
	StatusInProgress = domain.IncrementInProgress
	StatusBlocked    = domain.IncrementBlocked
	StatusDone       = domain.IncrementDone
	StatusDeferred   = domain.IncrementDeferred
)

var ErrNoProgram = errors.New("no program")

// PlanPath returns the canonical path for a program's plan artifact:
// <repoRoot>/docs/features/<slug>/plan/plan.json.
func PlanPath(repoRoot, slug string) string {
	return filepath.Join(repoRoot, "docs", "features", slug, "plan", "plan.json")
}

// ParsePlan decodes and validates a program plan JSON payload.
// If expectedSlug or expectedProjectID is non-empty, they must match the plan's fields.
func ParsePlan(data []byte, expectedSlug, expectedProjectID string) (Plan, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var plan Plan
	if err := decoder.Decode(&plan); err != nil {
		return Plan{}, fmt.Errorf("decode program plan: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			err = errors.New("multiple JSON values are not allowed")
		}
		return Plan{}, fmt.Errorf("decode program plan: %w", err)
	}
	if plan.Increments == nil {
		plan.Increments = []Increment{}
	}
	if plan.Decisions == nil {
		plan.Decisions = []Decision{}
	}
	for i := range plan.Increments {
		if plan.Increments[i].DependsOn == nil {
			plan.Increments[i].DependsOn = []string{}
		}
		if plan.Increments[i].Sources == nil {
			plan.Increments[i].Sources = []Source{}
		}
	}
	if err := plan.ValidateForContext(expectedProjectID, expectedSlug); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

// LoadPlan reads and validates docs/features/<slug>/plan/plan.json.
// If the file does not exist, it returns an error wrapping ErrNoProgram ("no program ...").
func LoadPlan(repoRoot, slug, expectedProjectID string) (Plan, error) {
	path := PlanPath(repoRoot, slug)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Plan{}, fmt.Errorf("%w %q: missing plan %s", ErrNoProgram, slug, path)
	}
	if err != nil {
		return Plan{}, fmt.Errorf("read program plan %q: %w", slug, err)
	}
	return ParsePlan(data, slug, expectedProjectID)
}

// ValidatePlan validates a Plan against the given program slug and project ID.
func ValidatePlan(plan Plan, expectedSlug, expectedProjectID string) error {
	return plan.ValidateForContext(expectedProjectID, expectedSlug)
}

// SavePlan validates the plan BEFORE any mutation, then atomically writes it to
// docs/features/<slug>/plan/plan.json.
func SavePlan(repoRoot, slug string, plan Plan) error {
	if err := plan.ValidateForContext(plan.ProjectID, slug); err != nil {
		return err
	}
	if plan.Increments == nil {
		plan.Increments = []Increment{}
	}
	if plan.Decisions == nil {
		plan.Decisions = []Decision{}
	}
	for i := range plan.Increments {
		if plan.Increments[i].DependsOn == nil {
			plan.Increments[i].DependsOn = []string{}
		}
		if plan.Increments[i].Sources == nil {
			plan.Increments[i].Sources = []Source{}
		}
	}
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return fmt.Errorf("encode program plan: %w", err)
	}
	data = append(data, '\n')

	path := PlanPath(repoRoot, slug)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create plan directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".plan-*")
	if err != nil {
		return fmt.Errorf("create temporary plan file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write plan file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync plan file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close plan file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace plan file: %w", err)
	}
	return nil
}
