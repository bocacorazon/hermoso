package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/bocacorazon/hermoso/internal/program"
	"github.com/bocacorazon/hermoso/internal/state"
)

func (a application) runProgram(ctx context.Context, args []string) int {
	progFlag, args, flagErr := takeProgramFlag(args)
	if flagErr != nil {
		return a.out.failure(ExitFailure, ErrorValidation, flagErr.Error())
	}
	applyFlag, args := takeApplyFlag(args)

	if len(args) == 0 {
		if progFlag != "" {
			return a.runProgramShow(ctx, []string{progFlag})
		}
		return a.runProgramList(ctx, nil)
	}

	switch args[0] {
	case "list":
		return a.runProgramList(ctx, args[1:])
	case "show":
		rest := args[1:]
		if progFlag != "" {
			rest = append(rest, progFlag)
		}
		return a.runProgramShow(ctx, rest)
	case "next":
		return a.runProgramNext(ctx, args[1:], progFlag)
	case "set-status":
		rest := args[1:]
		if progFlag != "" {
			rest = append([]string{progFlag}, rest...)
		}
		return a.runProgramSetStatus(ctx, rest)
	case "sync":
		rest := args[1:]
		if progFlag != "" {
			rest = append(rest, progFlag)
		}
		return a.runProgramSync(ctx, rest, applyFlag)
	case "complete":
		rest := args[1:]
		if progFlag != "" {
			rest = append(rest, progFlag)
		}
		return a.runProgramComplete(ctx, rest)
	default:
		if progFlag != "" {
			return a.runProgramShow(ctx, append(args, progFlag))
		}
		return a.runProgramList(ctx, args)
	}
}

func (a application) runProgramList(ctx context.Context, args []string) int {
	if len(args) > 1 {
		return a.out.usageError("program list accepts at most one repository path")
	}
	repoArg := "."
	if len(args) == 1 {
		repoArg = args[0]
	}
	store, status, err := state.Load(ctx, repoArg)
	if err != nil {
		return a.stateFailure(err)
	}
	repoRoot := store.Repository().Root
	summaries, err := program.ListPrograms(repoRoot, status.Project.ProjectID, status.Runs)
	if err != nil {
		return a.programFailure(err)
	}
	if summaries == nil {
		summaries = []program.ProgramSummary{}
	}
	return a.out.success("program list", map[string]any{
		"programs": summaries,
	}, fmt.Sprintf("%d program(s)\n", len(summaries)))
}

func (a application) runProgramShow(ctx context.Context, args []string) int {
	repoArg, slug, err := resolveRepoAndOneArg(ctx, args, "program show requires a program slug")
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
		return a.programFailure(err)
	}
	allPlans, _ := program.LoadAllPlans(repoRoot, status.Project.ProjectID, status.Runs)
	drifts := program.Reconcile(plan, status.Runs, allPlans)
	if drifts == nil {
		drifts = []program.Drift{}
	}
	return a.out.success("program show", map[string]any{
		"program":    plan,
		"drift":      drifts,
		"drifts":     drifts,
		"increments": plan.Increments,
		"decisions":  plan.Decisions,
	}, fmt.Sprintf("program %s: %d increment(s), %d drift(s)\n", plan.FeatureID, len(plan.Increments), len(drifts)))
}

func (a application) runProgramNext(ctx context.Context, args []string, progFlag string) int {
	var repoArg, slug string
	switch len(args) {
	case 0:
		repoArg = "."
		slug = progFlag
	case 1:
		if progFlag != "" {
			repoArg = args[0]
			slug = progFlag
		} else if isRepoCandidate(ctx, args[0]) {
			repoArg = args[0]
		} else {
			repoArg = "."
			slug = args[0]
		}
	case 2:
		var err error
		repoArg, slug, err = resolveRepoAndOneArg(ctx, args, "program next requires at most a repository and a program slug")
		if err != nil {
			return a.out.usageError(err.Error())
		}
	default:
		return a.out.usageError("program next accepts at most a repository and a program slug")
	}

	store, status, err := state.Load(ctx, repoArg)
	if err != nil {
		return a.stateFailure(err)
	}
	repoRoot := store.Repository().Root

	var next *program.NextResult
	if slug != "" {
		plan, err := program.LoadPlan(repoRoot, slug, status.Project.ProjectID)
		if err != nil {
			return a.programFailure(err)
		}
		next, err = program.NextIncrement(plan, repoRoot)
		if err != nil {
			return a.programFailure(err)
		}
	} else {
		plans, err := program.LoadAllPlans(repoRoot, status.Project.ProjectID, status.Runs)
		if err != nil {
			return a.programFailure(err)
		}
		if len(plans) == 0 {
			return a.programFailure(fmt.Errorf("%w: no program plans found in %s", program.ErrNoProgram, repoRoot))
		}
		next, err = program.NextAcrossPrograms(plans, repoRoot)
		if err != nil {
			return a.programFailure(err)
		}
	}

	if next == nil {
		return a.out.success("program next", map[string]any{
			"next": nil,
		}, "no startable increment\n")
	}
	return a.out.success("program next", map[string]any{
		"next":          next,
		"increment_id":  next.IncrementID,
		"feature_id":    next.FeatureID,
		"title":         next.Title,
		"program_slug":  next.ProgramSlug,
		"start_command": next.StartCommand,
	}, fmt.Sprintf("%s (%s): %s\n", next.IncrementID, next.FeatureID, next.StartCommand))
}

func (a application) runProgramSetStatus(ctx context.Context, args []string) int {
	repoArg, rest, err := splitRepoFromArgs(ctx, args, 3, "program set-status requires <slug> <increment-id> <status> [repository]")
	if err != nil {
		return a.out.usageError(err.Error())
	}
	slug, incID, statusStr := rest[0], rest[1], rest[2]

	store, status, err := state.Load(ctx, repoArg)
	if err != nil {
		return a.stateFailure(err)
	}
	repoRoot := store.Repository().Root

	change, err := program.SetStatus(repoRoot, slug, status.Project.ProjectID, incID, program.IncrementStatus(statusStr))
	if err != nil {
		return a.programFailure(err)
	}
	msg := "plan updated, uncommitted"
	return a.out.success("program set-status", map[string]any{
		"increment_id": change.IncrementID,
		"from":         change.From,
		"to":           change.To,
		"message":      msg,
	}, fmt.Sprintf("%s: %s -> %s (%s)\n", change.IncrementID, change.From, change.To, msg))
}

func (a application) runProgramSync(ctx context.Context, args []string, apply bool) int {
	repoArg, slug, err := resolveRepoAndOneArg(ctx, args, "program sync requires a program slug")
	if err != nil {
		return a.out.usageError(err.Error())
	}
	store, status, err := state.Load(ctx, repoArg)
	if err != nil {
		return a.stateFailure(err)
	}
	repoRoot := store.Repository().Root

	res, err := program.Sync(repoRoot, slug, status.Project.ProjectID, status.Runs, apply)
	if err != nil {
		return a.programFailure(err)
	}
	if res.Changes == nil {
		res.Changes = []program.StatusChange{}
	}
	data := map[string]any{
		"changes": res.Changes,
		"applied": res.Applied,
	}
	text := fmt.Sprintf("%d change(s) (applied=%t)\n", len(res.Changes), res.Applied)
	if res.Applied {
		data["message"] = "plan updated, uncommitted"
		text = fmt.Sprintf("%d change(s) applied (plan updated, uncommitted)\n", len(res.Changes))
	}
	return a.out.success("program sync", data, text)
}

func (a application) programFailure(err error) int {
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

func takeProgramFlag(args []string) (string, []string, error) {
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

func takeApplyFlag(args []string) (bool, []string) {
	filtered := make([]string, 0, len(args))
	apply := false
	for _, arg := range args {
		if arg == "--apply" {
			apply = true
			continue
		}
		filtered = append(filtered, arg)
	}
	return apply, filtered
}

func isRepoCandidate(ctx context.Context, arg string) bool {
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

func resolveRepoAndOneArg(ctx context.Context, args []string, usageMsg string) (string, string, error) {
	switch len(args) {
	case 1:
		return ".", args[0], nil
	case 2:
		if isRepoCandidate(ctx, args[0]) && !isRepoCandidate(ctx, args[1]) {
			return args[0], args[1], nil
		}
		if isRepoCandidate(ctx, args[1]) && !isRepoCandidate(ctx, args[0]) {
			return args[1], args[0], nil
		}
		// Default to <slug> <repo> if second is a dir, else <repo> <slug>
		if info, err := os.Stat(args[1]); err == nil && info.IsDir() {
			return args[1], args[0], nil
		}
		return args[0], args[1], nil
	default:
		return "", "", errors.New(usageMsg)
	}
}

func splitRepoFromArgs(ctx context.Context, args []string, wantPositional int, usageMsg string) (string, []string, error) {
	if len(args) == wantPositional {
		return ".", args, nil
	}
	if len(args) == wantPositional+1 {
		if isRepoCandidate(ctx, args[0]) && !isRepoCandidate(ctx, args[len(args)-1]) {
			return args[0], args[1:], nil
		}
		if isRepoCandidate(ctx, args[len(args)-1]) && !isRepoCandidate(ctx, args[0]) {
			return args[len(args)-1], args[:len(args)-1], nil
		}
		if info, err := os.Stat(args[len(args)-1]); err == nil && info.IsDir() {
			return args[len(args)-1], args[:len(args)-1], nil
		}
		return args[0], args[1:], nil
	}
	return "", nil, errors.New(usageMsg)
}
