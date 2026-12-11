package program

import (
	"fmt"
	"strings"

	"github.com/bocacorazon/hermoso/internal/domain"
)

// CompleteResult is the wire payload returned by `hermoso program complete`.
type CompleteResult struct {
	FeatureID string           `json:"feature_id"`
	Phase     domain.Phase     `json:"phase"`
	Status    domain.RunStatus `json:"status"`
}

// UnreleasedIncrements returns the feature_id of each increment in plan that does
// not have a released run (non-empty release_commit) in runs or on the increment itself,
// preserving declaration order. Deferred increments are waived: an explicit human
// decision to keep the increment out of this program's completion.
func UnreleasedIncrements(plan Plan, runs []domain.Run) []string {
	releasedFeatures := make(map[string]bool)
	for _, r := range runs {
		if r.IsProgram() {
			continue
		}
		if r.ReleaseCommit != "" && (r.Status == domain.StatusReleased || r.Phase == domain.PhaseRelease || r.Status == "") {
			releasedFeatures[r.Context.FeatureID] = true
		}
	}

	var unreleased []string
	for _, inc := range plan.Increments {
		if inc.Status == StatusDeferred {
			continue
		}
		if inc.ReleaseCommit != "" || releasedFeatures[inc.FeatureID] {
			continue
		}
		unreleased = append(unreleased, inc.FeatureID)
	}
	return unreleased
}

// CheckCompletionGate verifies that the program run is in tracking/in_progress
// and every increment in plan has been released.
func CheckCompletionGate(programRun domain.Run, plan Plan, runs []domain.Run) error {
	if !programRun.IsProgram() {
		return fmt.Errorf("feature %q is not a program run", programRun.Context.FeatureID)
	}
	if programRun.Phase != domain.PhaseTracking || programRun.Status != domain.StatusInProgress {
		return fmt.Errorf("program %q is not in tracking/in_progress (current: %s/%s)", programRun.Context.FeatureID, programRun.Phase, programRun.Status)
	}
	unreleased := UnreleasedIncrements(plan, runs)
	if len(unreleased) > 0 {
		return fmt.Errorf("cannot complete program %q: unreleased increments: %s", programRun.Context.FeatureID, strings.Join(unreleased, ", "))
	}
	return nil
}
