package domain

import (
	"fmt"
	"strings"
)

const ProgramPlanSchemaVersion = "hermoso-program-plan/v1"

type FeatureKind string

const (
	FeatureKindAtomic  FeatureKind = "atomic"
	FeatureKindProgram FeatureKind = "program"
)

func (k FeatureKind) Valid() bool {
	return k == "" || k == FeatureKindAtomic || k == FeatureKindProgram
}

func (k FeatureKind) Normalized() FeatureKind {
	if k == "" {
		return FeatureKindAtomic
	}
	return k
}

func ParseFeatureKind(value string) (FeatureKind, error) {
	if value == "" {
		return FeatureKindAtomic, nil
	}
	k := FeatureKind(value)
	if k != FeatureKindAtomic && k != FeatureKindProgram {
		return "", fmt.Errorf("invalid feature kind %q: must be atomic or program", value)
	}
	return k, nil
}

type IncrementStatus string

const (
	IncrementTodo       IncrementStatus = "todo"
	IncrementReady      IncrementStatus = "ready"
	IncrementInProgress IncrementStatus = "in_progress"
	IncrementBlocked    IncrementStatus = "blocked"
	IncrementDone       IncrementStatus = "done"
	IncrementDeferred   IncrementStatus = "deferred"
)

func (s IncrementStatus) Valid() bool {
	switch s {
	case IncrementTodo, IncrementReady, IncrementInProgress, IncrementBlocked, IncrementDone, IncrementDeferred:
		return true
	default:
		return false
	}
}

type ProgramSource struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

type ProgramIncrement struct {
	ID            string          `json:"id"`
	FeatureID     string          `json:"feature_id"`
	Title         string          `json:"title"`
	Status        IncrementStatus `json:"status"`
	DependsOn     []string        `json:"depends_on"`
	Sources       []ProgramSource `json:"sources"`
	RunID         string          `json:"run_id"`
	ReleaseCommit string          `json:"release_commit"`
	Notes         string          `json:"notes"`
}

type ProgramDecision struct {
	ID         string `json:"id"`
	Question   string `json:"question"`
	Decision   string `json:"decision"`
	Rationale  string `json:"rationale"`
	ResolvedAt string `json:"resolved_at"`
}

type ProgramPlan struct {
	SchemaVersion string             `json:"schema_version"`
	ProjectID     string             `json:"project_id"`
	FeatureID     string             `json:"feature_id"`
	Increments    []ProgramIncrement `json:"increments"`
	Decisions     []ProgramDecision  `json:"decisions"`
}

type Program = ProgramPlan

func (p ProgramPlan) Validate() error {
	return p.ValidateForSlug("")
}

func (p ProgramPlan) ValidateForSlug(expectedSlug string) error {
	var errs ValidationErrors
	p.validate(expectedSlug, "", &errs)
	return validationResult(errs)
}

func (p ProgramPlan) ValidateForContext(expectedProjectID, expectedSlug string) error {
	var errs ValidationErrors
	p.validate(expectedSlug, expectedProjectID, &errs)
	return validationResult(errs)
}

func (p ProgramPlan) validate(expectedSlug, expectedProjectID string, errs *ValidationErrors) {
	if p.SchemaVersion != ProgramPlanSchemaVersion {
		errs.add("schema_version", fmt.Sprintf("must be %q", ProgramPlanSchemaVersion))
	}
	validateID("project_id", p.ProjectID, errs)
	if expectedProjectID != "" && p.ProjectID != expectedProjectID {
		errs.add("project_id", fmt.Sprintf("must match project_id %q", expectedProjectID))
	}
	validateID("feature_id", p.FeatureID, errs)
	if expectedSlug != "" && p.FeatureID != expectedSlug {
		errs.add("feature_id", fmt.Sprintf("must match program slug %q", expectedSlug))
	}

	incIDs := make(map[string]int, len(p.Increments))
	featIDs := make(map[string]int, len(p.Increments))
	for i, inc := range p.Increments {
		path := fmt.Sprintf("increments[%d]", i)
		validateID(path+".id", inc.ID, errs)
		if prior, ok := incIDs[inc.ID]; ok {
			errs.add(path+".id", fmt.Sprintf("duplicates increments[%d].id (%q)", prior, inc.ID))
		} else {
			incIDs[inc.ID] = i
		}
		validateID(path+".feature_id", inc.FeatureID, errs)
		if prior, ok := featIDs[inc.FeatureID]; ok {
			errs.add(path+".feature_id", fmt.Sprintf("duplicates increments[%d].feature_id (%q)", prior, inc.FeatureID))
		} else {
			featIDs[inc.FeatureID] = i
		}
		validateRequired(path+".title", inc.Title, errs)
		if !inc.Status.Valid() {
			errs.add(path+".status", fmt.Sprintf("invalid status %q: must be todo, ready, in_progress, blocked, done, or deferred", inc.Status))
		}
		for j, src := range inc.Sources {
			srcPath := fmt.Sprintf("%s.sources[%d]", path, j)
			switch src.Kind {
			case "issue", "spec", "url", "doc":
			default:
				errs.add(srcPath+".kind", fmt.Sprintf("invalid source kind %q: must be issue, spec, url, or doc", src.Kind))
			}
			validateRequired(srcPath+".ref", src.Ref, errs)
		}
	}

	for i, inc := range p.Increments {
		seenDeps := make(map[string]struct{}, len(inc.DependsOn))
		for j, dep := range inc.DependsOn {
			depPath := fmt.Sprintf("increments[%d].depends_on[%d]", i, j)
			if dep == inc.ID {
				errs.add(depPath, fmt.Sprintf("dependency cycle: %s -> %s (cannot depend on itself)", inc.ID, dep))
				continue
			}
			if _, ok := incIDs[dep]; !ok {
				errs.add(depPath, fmt.Sprintf("references unknown increment %q", dep))
			}
			if _, ok := seenDeps[dep]; ok {
				errs.add(depPath, fmt.Sprintf("duplicates dependency %q", dep))
			}
			seenDeps[dep] = struct{}{}
		}
	}

	if cycle := findIncrementCycle(p.Increments, incIDs); len(cycle) != 0 {
		errs.add("increments", "dependency cycle: "+strings.Join(cycle, " -> "))
	}

	decIDs := make(map[string]int, len(p.Decisions))
	for i, dec := range p.Decisions {
		path := fmt.Sprintf("decisions[%d]", i)
		validateID(path+".id", dec.ID, errs)
		if prior, ok := decIDs[dec.ID]; ok {
			errs.add(path+".id", fmt.Sprintf("duplicates decisions[%d].id (%q)", prior, dec.ID))
		} else {
			decIDs[dec.ID] = i
		}
		validateRequired(path+".question", dec.Question, errs)
		validateRequired(path+".decision", dec.Decision, errs)
		validateRequired(path+".rationale", dec.Rationale, errs)
		validateRequired(path+".resolved_at", dec.ResolvedAt, errs)
	}
}

func findIncrementCycle(increments []ProgramIncrement, ids map[string]int) []string {
	const (
		unvisited = iota
		visiting
		visited
	)
	state := make(map[string]int, len(increments))
	stack := make([]string, 0, len(increments))
	var visit func(string) []string
	visit = func(id string) []string {
		state[id] = visiting
		stack = append(stack, id)
		for _, dep := range increments[ids[id]].DependsOn {
			if _, exists := ids[dep]; !exists {
				continue
			}
			if state[dep] == visiting {
				start := 0
				for stack[start] != dep {
					start++
				}
				return append(append([]string(nil), stack[start:]...), dep)
			}
			if state[dep] == unvisited {
				if cycle := visit(dep); len(cycle) != 0 {
					return cycle
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[id] = visited
		return nil
	}
	for _, inc := range increments {
		if state[inc.ID] == unvisited {
			if cycle := visit(inc.ID); len(cycle) != 0 {
				return cycle
			}
		}
	}
	return nil
}
