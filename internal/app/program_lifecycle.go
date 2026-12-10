package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/bocacorazon/hermoso/internal/domain"
	"github.com/bocacorazon/hermoso/internal/program"
	"github.com/bocacorazon/hermoso/internal/state"
)

func (a application) runProgramComplete(ctx context.Context, args []string) int {
	progFlag, args, flagErr := takeProgramCompleteFlag(args)
	if flagErr != nil {
		return a.out.failure(ExitFailure, ErrorValidation, flagErr.Error())
	}
	if progFlag != "" {
		args = append(args, progFlag)
	}
	repoArg, slug, err := resolveProgramCompleteArgs(ctx, args)
	if err != nil {
		return a.out.usageError(err.Error())
	}

	store, status, err := state.Load(ctx, repoArg)
	if err != nil {
		return a.stateFailure(err)
	}
	repoRoot := store.Repository().Root

	plan, err := program.LoadPlan(repoRoot, slug, status.Project.ProjectID)
	if err != nil {
		return a.programCompleteFailure(err)
	}

	var progRun *domain.Run
	for i := range status.Runs {
		r := &status.Runs[i]
		if r.Context.FeatureID == slug && r.IsProgram() {
			if progRun == nil || r.Revision > progRun.Revision {
				progRun = r
			}
		}
	}
	if progRun == nil {
		return a.programCompleteFailure(fmt.Errorf("%w %q: no program run found", program.ErrNoProgram, slug))
	}

	if err := program.CheckCompletionGate(*progRun, plan, status.Runs); err != nil {
		return a.out.failure(ExitFailure, ErrorState, err.Error())
	}

	updated, err := store.UpdateRun(ctx, progRun.Context, func(r *domain.Run) error {
		if r.Phase != domain.PhaseTracking || r.Status != domain.StatusInProgress {
			return fmt.Errorf("program %q is not in tracking/in_progress (current: %s/%s)", slug, r.Phase, r.Status)
		}
		r.Phase = domain.PhaseTracking
		r.Status = domain.StatusCompleted
		r.Revision++
		r.UpdatedAt = a.deps.Now().UTC()
		return nil
	})
	if err != nil {
		return a.out.failure(ExitFailure, ErrorState, err.Error())
	}

	return a.out.success("program complete", map[string]any{
		"feature_id": updated.Context.FeatureID,
		"phase":      string(updated.Phase),
		"status":     string(updated.Status),
	}, fmt.Sprintf("program %s completed (%s/%s)\n", updated.Context.FeatureID, updated.Phase, updated.Status))
}

func (a application) programCompleteFailure(err error) int {
	var validationErrors domainValidationErrors
	if errors.As(err, &validationErrors) {
		return a.out.validationFailure(err.Error(), validationErrors)
	}
	code := ErrorValidation
	if errors.Is(err, program.ErrNoProgram) {
		code = ErrorState
	}
	return a.out.failure(ExitFailure, code, err.Error())
}

func takeProgramCompleteFlag(args []string) (string, []string, error) {
	filtered := make([]string, 0, len(args))
	var slug string
	for i := 0; i < len(args); i++ {
		if args[i] == "--program" {
			if i+1 >= len(args) {
				return "", nil, errors.New("--program requires a program slug")
			}
			slug = args[i+1]
			i++
			continue
		} else if strings.HasPrefix(args[i], "--program=") {
			slug = strings.TrimPrefix(args[i], "--program=")
			if slug == "" {
				return "", nil, errors.New("--program requires a program slug")
			}
			continue
		}
		filtered = append(filtered, args[i])
	}
	return slug, filtered, nil
}

func resolveProgramCompleteArgs(ctx context.Context, args []string) (string, string, error) {
	switch len(args) {
	case 1:
		return ".", args[0], nil
	case 2:
		firstIsRepo := isProgramCompleteRepoCandidate(ctx, args[0])
		secondIsRepo := isProgramCompleteRepoCandidate(ctx, args[1])
		if firstIsRepo && !secondIsRepo {
			return args[0], args[1], nil
		}
		if secondIsRepo && !firstIsRepo {
			return args[1], args[0], nil
		}
		if info, err := os.Stat(args[1]); err == nil && info.IsDir() {
			return args[1], args[0], nil
		}
		return args[0], args[1], nil
	default:
		return "", "", errors.New("program complete requires a program slug and optional repository")
	}
}

func isProgramCompleteRepoCandidate(ctx context.Context, arg string) bool {
	if arg == "" {
		return false
	}
	if arg == "." || arg == ".." || strings.ContainsRune(arg, os.PathSeparator) || strings.ContainsRune(arg, '/') {
		return true
	}
	info, err := os.Stat(arg)
	if err != nil || !info.IsDir() {
		return false
	}
	_, err = state.DiscoverRepository(ctx, arg)
	return err == nil
}
