package program

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/bocacorazon/hermoso/internal/domain"
)

type DriftKind string

const (
	DriftRunExists       DriftKind = "run-exists"
	DriftDoneNoEvidence  DriftKind = "done-no-evidence"
	DriftStaleInProgress DriftKind = "stale-in-progress"
	DriftDepsUnmet       DriftKind = "deps-unmet"
	DriftUntrackedRun    DriftKind = "untracked-run"
	DriftCancelledRun    DriftKind = "cancelled-run"
)

type NextResult struct {
	IncrementID  string `json:"increment_id"`
	FeatureID    string `json:"feature_id"`
	Title        string `json:"title"`
	ProgramSlug  string `json:"program_slug"`
	StartCommand string `json:"start_command"`
}

type StatusChange struct {
	IncrementID string          `json:"increment_id"`
	From        IncrementStatus `json:"from"`
	To          IncrementStatus `json:"to"`
}

type SyncResult struct {
	Changes []StatusChange `json:"changes"`
	Applied bool           `json:"applied"`
}

type Drift struct {
	IncrementID    string    `json:"increment_id"`
	FeatureID      string    `json:"feature_id"`
	Kind           DriftKind `json:"kind"`
	ProposedStatus string    `json:"proposed_status"`
}

type ProgramSummary struct {
	FeatureID      string `json:"feature_id"`
	IncrementCount int    `json:"increment_count"`
	DriftCount     int    `json:"drift_count"`
}

type nextCandidate struct {
	result  NextResult
	slug    string
	rank    int
	declIdx int
}

// NextIncrement returns the topologically first startable ready increment in a plan,
// tie-broken by declaration order. Rejects invalid plans or dependency cycles with an error.
func NextIncrement(plan Plan, repoRoot string) (*NextResult, error) {
	cand, err := selectNextCandidate(plan, repoRoot)
	if err != nil {
		return nil, err
	}
	if cand == nil {
		return nil, nil
	}
	res := cand.result
	return &res, nil
}

func selectNextCandidate(plan Plan, repoRoot string) (*nextCandidate, error) {
	if err := plan.ValidateForContext(plan.ProjectID, plan.FeatureID); err != nil {
		return nil, err
	}
	ranks, err := computeTopologicalRanks(plan.Increments)
	if err != nil {
		return nil, err
	}

	byID := make(map[string]Increment, len(plan.Increments))
	for _, inc := range plan.Increments {
		byID[inc.ID] = inc
	}

	var best *nextCandidate
	for idx, inc := range plan.Increments {
		if inc.Status != StatusReady {
			continue
		}
		depsSatisfied := true
		for _, depID := range inc.DependsOn {
			dep, ok := byID[depID]
			if !ok || (dep.Status != StatusDone && dep.Status != StatusDeferred) {
				depsSatisfied = false
				break
			}
		}
		if !depsSatisfied {
			continue
		}
		rank := ranks[inc.ID]
		startCmd := fmt.Sprintf("hermoso start %s %s", inc.FeatureID, repoRoot)
		if repoRoot == "" {
			startCmd = fmt.Sprintf("hermoso start %s", inc.FeatureID)
		}
		cand := nextCandidate{
			result: NextResult{
				IncrementID:  inc.ID,
				FeatureID:    inc.FeatureID,
				Title:        inc.Title,
				ProgramSlug:  plan.FeatureID,
				StartCommand: startCmd,
			},
			slug:    plan.FeatureID,
			rank:    rank,
			declIdx: idx,
		}
		if best == nil || cand.rank < best.rank || (cand.rank == best.rank && cand.declIdx < best.declIdx) {
			c := cand
			best = &c
		}
	}
	return best, nil
}

// NextAcrossPrograms returns the next startable increment across multiple programs.
// It chooses the startable increment with the lowest topological rank; cross-program ties
// are broken by program slug ascending, and same-program ties by declaration order.
func NextAcrossPrograms(plans []Plan, repoRoot string) (*NextResult, error) {
	sorted := make([]Plan, len(plans))
	copy(sorted, plans)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].FeatureID < sorted[j].FeatureID
	})

	for _, p := range sorted {
		if err := p.ValidateForContext(p.ProjectID, p.FeatureID); err != nil {
			return nil, err
		}
	}

	var best *nextCandidate
	for _, p := range sorted {
		cand, err := selectNextCandidate(p, repoRoot)
		if err != nil {
			return nil, err
		}
		if cand == nil {
			continue
		}
		if best == nil ||
			cand.rank < best.rank ||
			(cand.rank == best.rank && cand.slug < best.slug) ||
			(cand.rank == best.rank && cand.slug == best.slug && cand.declIdx < best.declIdx) {
			c := *cand
			best = &c
		}
	}
	if best == nil {
		return nil, nil
	}
	res := best.result
	return &res, nil
}

func computeTopologicalRanks(increments []Increment) (map[string]int, error) {
	byID := make(map[string]Increment, len(increments))
	for _, inc := range increments {
		byID[inc.ID] = inc
	}
	const (
		unvisited = iota
		visiting
		visited
	)
	state := make(map[string]int, len(increments))
	ranks := make(map[string]int, len(increments))

	var dfs func(id string) (int, error)
	dfs = func(id string) (int, error) {
		switch state[id] {
		case visited:
			return ranks[id], nil
		case visiting:
			return 0, fmt.Errorf("dependency cycle detected at increment %q", id)
		}
		state[id] = visiting
		inc := byID[id]
		rank := 0
		for _, depID := range inc.DependsOn {
			if _, ok := byID[depID]; !ok {
				return 0, fmt.Errorf("increment %q depends on unknown increment %q", id, depID)
			}
			depRank, err := dfs(depID)
			if err != nil {
				return 0, err
			}
			if depRank+1 > rank {
				rank = depRank + 1
			}
		}
		state[id] = visited
		ranks[id] = rank
		return rank, nil
	}

	for _, inc := range increments {
		if _, err := dfs(inc.ID); err != nil {
			return nil, err
		}
	}
	return ranks, nil
}

// Reconcile compares a program plan's increments against persisted runs and returns structured drift items.
// allPlans is optional; when provided, untracked-run checks whether an atomic run's feature_id appears in ANY program plan.
func Reconcile(plan Plan, runs []domain.Run, allPlans []Plan) []Drift {
	drifts := []Drift{}

	incByID := make(map[string]Increment, len(plan.Increments))
	for _, inc := range plan.Increments {
		incByID[inc.ID] = inc
	}

	runsByFeature := make(map[string][]domain.Run)
	for _, r := range runs {
		if r.IsProgram() {
			continue
		}
		runsByFeature[r.Context.FeatureID] = append(runsByFeature[r.Context.FeatureID], r)
	}

	for _, inc := range plan.Increments {
		featRuns := runsByFeature[inc.FeatureID]
		hasReleased := false
		hasActive := false
		hasCancelled := false
		for _, r := range featRuns {
			if r.Status == domain.StatusReleased || r.ReleaseCommit != "" {
				hasReleased = true
			} else if r.Status == domain.StatusCancelled {
				hasCancelled = true
			} else {
				hasActive = true
			}
		}
		// Derived status from runs:
		// released run -> done
		// active run -> in_progress
		// no active/released run -> ready
		derived := StatusReady
		if hasReleased {
			derived = StatusDone
		} else if hasActive {
			derived = StatusInProgress
		}

		// 1. run-exists: plan status == ready or todo (queued), but an active or
		// released run exists — the increment has started but the plan lags behind.
		if (inc.Status == StatusReady || inc.Status == StatusTodo) && (hasReleased || hasActive) {
			drifts = append(drifts, Drift{
				IncrementID:    inc.ID,
				FeatureID:      inc.FeatureID,
				Kind:           DriftRunExists,
				ProposedStatus: string(derived),
			})
		}

		// 2. done-no-evidence: plan status == done, but no released run AND no release_commit on the increment
		if inc.Status == StatusDone && !hasReleased && inc.ReleaseCommit == "" {
			drifts = append(drifts, Drift{
				IncrementID:    inc.ID,
				FeatureID:      inc.FeatureID,
				Kind:           DriftDoneNoEvidence,
				ProposedStatus: string(derived),
			})
		}

		// 3. stale-in-progress: plan status == in_progress, but no active run.
		// Cancelled-only increments are excluded: they surface as cancelled-run
		// drift for a human decision instead, so sync never overwrites the
		// declared status of a cancelled increment.
		if inc.Status == StatusInProgress && !hasActive && !hasCancelled {
			drifts = append(drifts, Drift{
				IncrementID:    inc.ID,
				FeatureID:      inc.FeatureID,
				Kind:           DriftStaleInProgress,
				ProposedStatus: string(derived),
			})
		}

		// 4. deps-unmet: plan status == ready, but depends_on not all done. A
		// deferred dependency counts as satisfied — an explicit human waiver,
		// consistent with NextIncrement. Increments with run evidence are
		// skipped: run-exists / stale-in-progress already describe the mismatch.
		// The proposal demotes the increment to todo (queued) rather than
		// leaving the unstartable ready state in place.
		if inc.Status == StatusReady && !hasReleased && !hasActive && !depsCleared(incByID, inc) {
			drifts = append(drifts, Drift{
				IncrementID:    inc.ID,
				FeatureID:      inc.FeatureID,
				Kind:           DriftDepsUnmet,
				ProposedStatus: string(StatusTodo),
			})
		}

		// 5. cancelled-run: increment's run is cancelled (and no active/released run)
		if hasCancelled && !hasActive && !hasReleased {
			drifts = append(drifts, Drift{
				IncrementID:    inc.ID,
				FeatureID:      inc.FeatureID,
				Kind:           DriftCancelledRun,
				ProposedStatus: "",
			})
		}
	}

	// 6. untracked-run: a run exists for a feature-id not in any program plan (increment_id empty)
	knownFeatures := make(map[string]bool)
	for _, inc := range plan.Increments {
		knownFeatures[inc.FeatureID] = true
	}
	for _, p := range allPlans {
		if p.FeatureID != "" {
			knownFeatures[p.FeatureID] = true
		}
		for _, inc := range p.Increments {
			knownFeatures[inc.FeatureID] = true
		}
	}
	if plan.FeatureID != "" {
		knownFeatures[plan.FeatureID] = true
	}

	var untrackedFeatures []string
	seenUntracked := make(map[string]bool)
	for _, r := range runs {
		if r.IsProgram() {
			continue
		}
		fid := r.Context.FeatureID
		if !knownFeatures[fid] && !seenUntracked[fid] {
			seenUntracked[fid] = true
			untrackedFeatures = append(untrackedFeatures, fid)
		}
	}
	sort.Strings(untrackedFeatures)
	for _, fid := range untrackedFeatures {
		drifts = append(drifts, Drift{
			IncrementID:    "",
			FeatureID:      fid,
			Kind:           DriftUntrackedRun,
			ProposedStatus: "",
		})
	}

	return drifts
}

// depsCleared reports whether every depends_on entry of inc refers to a known
// increment whose status is done or deferred. Deferred is an explicit human
// waiver and counts as satisfied, consistent with NextIncrement. Unknown
// dependency IDs count as unmet.
func depsCleared(incByID map[string]Increment, inc Increment) bool {
	for _, depID := range inc.DependsOn {
		dep, ok := incByID[depID]
		if !ok || (dep.Status != StatusDone && dep.Status != StatusDeferred) {
			return false
		}
	}
	return true
}

// SetStatus updates a single increment's status in docs/features/<slug>/plan/plan.json.
// Validates the plan and the target increment/status BEFORE mutating the file.
func SetStatus(repoRoot, slug, expectedProjectID, incrementID string, status IncrementStatus) (StatusChange, error) {
	if !status.Valid() {
		return StatusChange{}, fmt.Errorf("invalid status %q: must be todo, ready, in_progress, blocked, done, or deferred", status)
	}
	plan, err := LoadPlan(repoRoot, slug, expectedProjectID)
	if err != nil {
		return StatusChange{}, err
	}
	idx := -1
	for i, inc := range plan.Increments {
		if inc.ID == incrementID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return StatusChange{}, fmt.Errorf("unknown increment %q in program %q", incrementID, slug)
	}
	from := plan.Increments[idx].Status
	plan.Increments[idx].Status = status
	if err := SavePlan(repoRoot, slug, plan); err != nil {
		return StatusChange{}, err
	}
	return StatusChange{
		IncrementID: incrementID,
		From:        from,
		To:          status,
	}, nil
}

// Sync computes proposed status changes from drift reconciliation and optionally writes them to plan.json.
func Sync(repoRoot, slug, expectedProjectID string, runs []domain.Run, apply bool) (SyncResult, error) {
	plan, err := LoadPlan(repoRoot, slug, expectedProjectID)
	if err != nil {
		return SyncResult{}, err
	}

	drifts := Reconcile(plan, runs, nil)
	proposedByInc := make(map[string]IncrementStatus)
	for _, d := range drifts {
		if d.IncrementID != "" && d.ProposedStatus != "" {
			proposedByInc[d.IncrementID] = IncrementStatus(d.ProposedStatus)
		}
	}

	runsByFeature := make(map[string][]domain.Run)
	for _, r := range runs {
		if r.IsProgram() {
			continue
		}
		runsByFeature[r.Context.FeatureID] = append(runsByFeature[r.Context.FeatureID], r)
	}

	incByID := make(map[string]Increment, len(plan.Increments))
	for _, inc := range plan.Increments {
		incByID[inc.ID] = inc
	}

	changes := []StatusChange{}
	for i := range plan.Increments {
		inc := &plan.Increments[i]
		target, hasProposal := proposedByInc[inc.ID]
		if !hasProposal {
			// Also check if increment is in_progress or blocked and now has a released run
			for _, r := range runsByFeature[inc.FeatureID] {
				if r.Status == domain.StatusReleased || r.ReleaseCommit != "" {
					if inc.Status != StatusDone && inc.Status != StatusDeferred {
						target = StatusDone
						hasProposal = true
					}
					break
				}
			}
		}
		if !hasProposal && inc.Status == StatusTodo && len(runsByFeature[inc.FeatureID]) == 0 {
			// Queued increment with cleared dependencies and no run history:
			// promote to ready so `program next` can start it. The dependency
			// map is updated as statuses mutate in this pass, so a released
			// dependency cascades to the next queued increment in one sync.
			if depsCleared(incByID, *inc) {
				target = StatusReady
				hasProposal = true
			}
		}
		if hasProposal && target != inc.Status {
			changes = append(changes, StatusChange{
				IncrementID: inc.ID,
				From:        inc.Status,
				To:          target,
			})
			inc.Status = target
			incByID[inc.ID] = *inc
		}
		// Also populate RunID / ReleaseCommit from latest matching run if applying
		if featRuns := runsByFeature[inc.FeatureID]; len(featRuns) > 0 {
			for _, r := range featRuns {
				if r.Status == domain.StatusReleased || r.ReleaseCommit != "" {
					inc.RunID = r.Context.RunID
					if r.ReleaseCommit != "" {
						inc.ReleaseCommit = r.ReleaseCommit
					}
				} else if r.Status != domain.StatusCancelled && inc.RunID == "" {
					inc.RunID = r.Context.RunID
				}
			}
		}
	}

	if apply {
		if err := SavePlan(repoRoot, slug, plan); err != nil {
			return SyncResult{}, err
		}
	}

	return SyncResult{
		Changes: changes,
		Applied: apply,
	}, nil
}

// DiscoverProgramSlugs returns sorted program slugs that exist in the repository
// (either via docs/features/<slug>/plan/plan.json or a program-kind run).
func DiscoverProgramSlugs(repoRoot string, runs []domain.Run) ([]string, error) {
	seen := make(map[string]bool)
	for _, r := range runs {
		if r.IsProgram() && r.Context.FeatureID != "" {
			// Only include in list if plan.json exists or is a program?
			// Wait: what if a program run exists and has a plan.json, or what if plan.json exists under docs/features/<slug>/plan/plan.json?
			if _, err := os.Stat(PlanPath(repoRoot, r.Context.FeatureID)); err == nil {
				seen[r.Context.FeatureID] = true
			}
		}
	}
	featuresDir := filepath.Join(repoRoot, "docs", "features")
	entries, err := os.ReadDir(featuresDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read features directory: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		slug := entry.Name()
		if _, err := os.Stat(PlanPath(repoRoot, slug)); err == nil {
			seen[slug] = true
		}
	}
	slugs := make([]string, 0, len(seen))
	for s := range seen {
		slugs = append(slugs, s)
	}
	sort.Strings(slugs)
	return slugs, nil
}

// LoadAllPlans loads and validates all program plans in the repository, sorted by slug ascending.
func LoadAllPlans(repoRoot, expectedProjectID string, runs []domain.Run) ([]Plan, error) {
	slugs, err := DiscoverProgramSlugs(repoRoot, runs)
	if err != nil {
		return nil, err
	}
	plans := make([]Plan, 0, len(slugs))
	for _, slug := range slugs {
		p, err := LoadPlan(repoRoot, slug, expectedProjectID)
		if err != nil {
			return nil, err
		}
		plans = append(plans, p)
	}
	return plans, nil
}

// ListPrograms returns summaries for all discovered programs in deterministic slug-ascending order.
func ListPrograms(repoRoot, expectedProjectID string, runs []domain.Run) ([]ProgramSummary, error) {
	plans, err := LoadAllPlans(repoRoot, expectedProjectID, runs)
	if err != nil {
		return nil, err
	}
	summaries := make([]ProgramSummary, 0, len(plans))
	for _, p := range plans {
		drifts := Reconcile(p, runs, plans)
		summaries = append(summaries, ProgramSummary{
			FeatureID:      p.FeatureID,
			IncrementCount: len(p.Increments),
			DriftCount:     len(drifts),
		})
	}
	return summaries, nil
}
