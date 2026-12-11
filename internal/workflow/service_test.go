package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bocacorazon/hermoso/internal/digest"
	"github.com/bocacorazon/hermoso/internal/dispatch"
	"github.com/bocacorazon/hermoso/internal/domain"
	"github.com/bocacorazon/hermoso/internal/program"
	"github.com/bocacorazon/hermoso/internal/repository"
	"github.com/bocacorazon/hermoso/internal/state"
	"github.com/bocacorazon/hermoso/internal/testutil"
)

var testTime = time.Date(2026, 8, 2, 15, 0, 0, 0, time.UTC)

func TestDesignConstructionFakeKanbanEndToEnd(t *testing.T) {
	t.Parallel()
	repo, service, execution, profile := setup(t, "feature-flow")
	board := newFakeKanban()
	design := testDesign(t, execution, 1, "Build flow")
	run, changed, err := service.PutDesign(context.Background(), execution, encode(t, design))
	if err != nil || !changed {
		t.Fatalf("put design: changed=%v err=%v", changed, err)
	}
	if _, changed, err := service.PutDesign(context.Background(), execution, encode(t, design)); err != nil || changed {
		t.Fatalf("idempotent design retry: changed=%v err=%v", changed, err)
	}
	run = putVerificationPackage(t, service, execution, run)
	run, changed, err = service.ApproveDesign(
		context.Background(), execution, run.Design.Revision, run.Design.PackageHash, "developer", "",
	)
	if err != nil || !changed || run.Phase != domain.PhaseConstruction {
		t.Fatalf("approve: run=%#v changed=%v err=%v", run, changed, err)
	}

	graph := testGraph(execution, []domain.WorkItem{
		testItem("join", []string{"left", "right"}),
		testItem("right", nil),
		testItem("left", nil),
	})
	if _, _, err := service.PutGraph(context.Background(), execution, encode(t, graph)); err != nil {
		t.Fatal(err)
	}
	run, plan, changed, err := service.Prepare(context.Background(), execution, profile)
	if err != nil || !changed || len(plan.Cards) != 3 {
		t.Fatalf("prepare: cards=%d changed=%v err=%v", len(plan.Cards), changed, err)
	}
	if _, _, changed, err := service.Prepare(context.Background(), execution, profile); err != nil || changed {
		t.Fatalf("interrupted prepare retry: changed=%v err=%v", changed, err)
	}
	ready, err := service.Ready(context.Background(), execution)
	if err != nil || !reflect.DeepEqual(cardIDs(ready), []string{"left", "right"}) {
		t.Fatalf("initial ready=%v err=%v", cardIDs(ready), err)
	}

	for _, card := range ready {
		id := card.Identity.WorkItemID
		taskID, created := board.Create(card)
		if !created || taskID != "task-"+id {
			t.Fatalf("create %s: task=%s created=%v", id, taskID, created)
		}
		if retryID, created := board.Create(card); created || retryID != taskID {
			t.Fatalf("idempotent Kanban create %s: task=%s created=%v", id, retryID, created)
		}
		if _, created, err := service.BindTask(context.Background(), execution, id, taskID); err != nil || !created {
			t.Fatalf("bind %s: created=%v err=%v", id, created, err)
		}
		if _, created, err := service.BindTask(context.Background(), execution, id, taskID); err != nil || created {
			t.Fatalf("orphan recovery bind %s: created=%v err=%v", id, created, err)
		}
		if _, _, err := service.StartWork(context.Background(), execution, id); err != nil {
			t.Fatal(err)
		}
		item := itemState(t, service, execution, id)
		gitAt(t, item.Workspace.Path, "commit", "--allow-empty", "-m", id)
		evidence := testEvidence(execution, "evidence-"+id)
		if _, _, err := service.FinishWork(context.Background(), execution, id, domain.WorkCompleted, evidence, ""); err != nil {
			t.Fatal(err)
		}
	}
	ready, err = service.Ready(context.Background(), execution)
	if err != nil || !reflect.DeepEqual(cardIDs(ready), []string{"join"}) {
		t.Fatalf("fan-in ready=%v err=%v", cardIDs(ready), err)
	}
	if got := []string{ready[0].Parents[0].TaskID, ready[0].Parents[1].TaskID}; !reflect.DeepEqual(got, []string{"task-left", "task-right"}) {
		t.Fatalf("parent task IDs=%v", got)
	}
	joinTask, created := board.Create(ready[0])
	if !created || joinTask != "task-join" {
		t.Fatalf("create join: task=%s created=%v", joinTask, created)
	}
	if _, _, err := service.BindTask(context.Background(), execution, "join", joinTask); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.StartWork(context.Background(), execution, "join"); err != nil {
		t.Fatal(err)
	}
	join := itemState(t, service, execution, "join")
	for _, name := range []string{"left", "right"} {
		if !gitAncestor(repo, "hermoso/run/"+execution.RunID+"/work/feature-flow/"+name, join.Workspace.Branch) {
			t.Errorf("%s was not synchronized into join", name)
		}
	}
	gitAt(t, join.Workspace.Path, "commit", "--allow-empty", "-m", "join")
	if _, _, err := service.FinishWork(context.Background(), execution, "join", domain.WorkCompleted, testEvidence(execution, "evidence-join"), ""); err != nil {
		t.Fatal(err)
	}
	run, integration, _, err := service.Integrate(context.Background(), execution, []string{"git status --porcelain"})
	construction := run.LatestConstruction()
	if err != nil || integration.Block != nil || construction.IntegratedAt == nil ||
		construction.IntegratedFeatureCommit == "" || len(construction.IntegratedLeaves) != 1 {
		t.Fatalf("integrate: result=%#v run=%#v err=%v", integration, run, err)
	}
	result := testResult(execution, domain.ResultCompleted, nil)
	run, _, err = service.PutResult(context.Background(), execution, encode(t, result))
	if err != nil || run.Status != domain.StatusAwaitingVerification {
		t.Fatalf("result: status=%s err=%v", run.Status, err)
	}
	if got := board.TaskIDs(); !reflect.DeepEqual(got, []string{"task-join", "task-left", "task-right"}) {
		t.Fatalf("fake Kanban tasks=%v", got)
	}
}

func TestConstructionDispatchDoesNotLeakVerificationContract(t *testing.T) {
	t.Parallel()
	_, service, execution, profile := setup(t, "feature-nondisclosure")
	run, _, err := service.PutDesign(
		context.Background(), execution, encode(t, testDesign(t, execution, 1, "Keep verifier assets hidden")),
	)
	if err != nil {
		t.Fatal(err)
	}
	run = putVerificationPackage(t, service, execution, run)
	if _, _, err := service.ApproveDesign(
		context.Background(), execution, run.Design.Revision, run.Design.PackageHash, "developer", "",
	); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.PutGraph(
		context.Background(), execution,
		encode(t, testGraph(execution, []domain.WorkItem{testItem("root", nil)})),
	); err != nil {
		t.Fatal(err)
	}
	run, plan, _, err := service.Prepare(context.Background(), execution, profile)
	if err != nil {
		t.Fatal(err)
	}
	projected, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{
		"scenario-feature",
		"judgment-feature",
		"hidden/features/feature.feature",
		"hermoso-hidden-verifier",
		strings.TrimPrefix(run.Design.VerificationHash, "sha256:"),
		strings.TrimPrefix(run.Design.ArtifactRootHash, "sha256:"),
	} {
		if strings.Contains(string(projected), hidden) {
			t.Errorf("construction projection leaked %q: %s", hidden, projected)
		}
	}
	for _, item := range run.LatestConstruction().Items {
		if _, err := os.Stat(filepath.Join(item.Workspace.Path, "hidden", "features", "feature.feature")); !os.IsNotExist(err) {
			t.Errorf("verification artifact exists in build worktree %q: %v", item.Workspace.Path, err)
		}
	}
}

func TestVerificationPassPublishesGherkinAndRefreshesModel(t *testing.T) {
	t.Parallel()
	repo, service, execution, profile := setupVerificationRun(t, "verification-pass", false)
	run := completeVerificationCandidate(t, service, execution, profile)

	run, report, err := service.RunVerification(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	// Resolve pending surfaces before checking verdict.
	if report.Verdict == domain.VerificationPending {
		run, report, err = service.PutSurfaceResolutions(context.Background(), execution, []domain.SurfaceResolution{
			{SurfaceID: "surface-feature", Status: "resolved", Summary: "resolved by test"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if report.Verdict != domain.VerificationPass || run.Status != domain.StatusAwaitingRelease {
		t.Fatalf("verification report=%#v run=%#v", report, run)
	}
	if run.Publication == nil || run.Publication.VerifiedCommit != report.CandidateCommit ||
		run.Publication.PublicationCommit == report.CandidateCommit {
		t.Fatalf("publication=%#v report=%#v", run.Publication, report)
	}
	if data, err := os.ReadFile(
		filepath.Join(run.LatestConstruction().Feature.Path, "features", "feature.feature"),
	); err != nil || !strings.Contains(string(data), "@scenario:scenario-feature") {
		t.Fatalf("published Gherkin=%q err=%v", data, err)
	}
	_, snapshot, err := service.Store.CurrentModel(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	foundScenario := false
	for _, node := range snapshot.Nodes {
		if node.ID == "scenario:scenario-feature" && node.EpistemicStatus == "stable" {
			foundScenario = true
		}
	}
	if !foundScenario {
		t.Fatal("refreshed repository model has no stable published scenario")
	}
	if !gitAncestor(repo, report.CandidateCommit, run.Publication.PublicationCommit) {
		t.Fatal("publication commit does not descend from verified candidate")
	}
}

func TestResumeCompletesPartiallyRecordedGherkinPublication(t *testing.T) {
	t.Parallel()

	_, service, execution, profile := setupVerificationRun(t, "verification-publication-resume", false)
	completeVerificationCandidate(t, service, execution, profile)
	run, report, err := service.RunVerification(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	// Resolve pending surfaces before proceeding.
	if report.Verdict == domain.VerificationPending {
		run, report, err = service.PutSurfaceResolutions(context.Background(), execution, []domain.SurfaceResolution{
			{SurfaceID: "surface-feature", Status: "resolved", Summary: "resolved by test"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	publicationCommit := run.Publication.PublicationCommit
	run.Publication = nil
	run.Phase = domain.PhaseVerification
	run.Status = domain.StatusBlocked
	run.VerificationBlocker = "simulated failure after publication commit"
	run.Revision++
	run.UpdatedAt = service.Now().UTC()
	data, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	runPath := filepath.Join(
		service.Store.Repository().Root, ".hermoso", "runs", execution.RunID, "run.json",
	)
	if err := os.WriteFile(runPath, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if run.Publication != nil || run.Status != domain.StatusBlocked {
		t.Fatalf("partial publication state=%#v", run)
	}

	run, changed, err := service.Resume(context.Background(), execution)
	if err != nil || !changed {
		t.Fatalf("resume publication: changed=%v err=%v", changed, err)
	}
	if run.Status != domain.StatusAwaitingRelease || run.Publication == nil ||
		run.Publication.PublicationCommit != publicationCommit ||
		run.Publication.VerifiedCommit != report.CandidateCommit ||
		run.VerificationBlocker != "" {
		t.Fatalf("resumed publication run=%#v", run)
	}
}

func TestVerificationFailureTransitionsToAwaitingRemediation(t *testing.T) {
	t.Parallel()
	_, service, execution, profile := setupVerificationRun(t, "verification-remediation", true)
	completeVerificationCandidate(t, service, execution, profile)

	run, report, err := service.RunVerification(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	// Planned surfaces are now pending — verdict is pending until skill resolves them.
	if report.Verdict != domain.VerificationPending ||
		run.Status != domain.StatusAwaitingJudgment {
		t.Fatalf("expected pending→awaiting_judgment, got verdict=%s status=%s", report.Verdict, run.Status)
	}
	// Resolve surfaces to get final verdict.
	run, report, err = service.PutSurfaceResolutions(context.Background(), execution, []domain.SurfaceResolution{
		{SurfaceID: "surface-feature", Status: "resolved", Summary: "resolved by test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict != domain.VerificationFail || run.Phase != domain.PhaseConstruction ||
		run.Status != domain.StatusAwaitingRemediation || len(run.ConstructionRounds) != 1 {
		t.Fatalf("first failure report=%#v run=%#v", report, run)
	}
	// No remediation round should be created yet — skill must author it.
	if remediation := run.LatestConstruction(); remediation != nil && remediation.Kind == "remediation" {
		t.Fatalf("Go should not create remediation round: %#v", remediation)
	}
}

func TestVerificationFailureCreatesOneRemediationRound(t *testing.T) {
	t.Parallel()
	_, service, execution, profile := setupVerificationRun(t, "verification-remediation-full", true)
	completeVerificationCandidate(t, service, execution, profile)

	run, report, err := service.RunVerification(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	// Planned surfaces are now pending — resolve them first.
	if report.Verdict == domain.VerificationPending {
		run, report, err = service.PutSurfaceResolutions(context.Background(), execution, []domain.SurfaceResolution{
			{SurfaceID: "surface-feature", Status: "resolved", Summary: "resolved by test"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if report.Verdict != domain.VerificationFail ||
		run.Status != domain.StatusAwaitingRemediation {
		t.Fatalf("first failure report=%#v run=%#v", report, run)
	}

	// Skill authors remediation spec.
	run, err = putRemediationSpec(t, service, execution)
	if err != nil {
		t.Fatal(err)
	}
	if run.Phase != domain.PhaseConstruction || run.Status != domain.StatusPending {
		t.Fatalf("expected construction/pending after remediation, got %s/%s", run.Phase, run.Status)
	}
	remediation := run.LatestConstruction()
	if remediation == nil || remediation.Kind != "remediation" || remediation.Remediation == nil ||
		remediation.SourceHash != run.VerificationAttempts[0].ReportHash {
		t.Fatalf("remediation round=%#v", remediation)
	}
	projected, err := json.Marshal(remediation.Graph)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{"scenario-feature", "judgment-feature", "hidden/features/feature.feature"} {
		if strings.Contains(string(projected), hidden) {
			t.Errorf("remediation graph leaked %q: %s", hidden, projected)
		}
	}

	run, _, _, err = service.Prepare(context.Background(), execution, profile)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.BindTask(context.Background(), execution, "remediation-1", "task-remediation"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.StartWork(context.Background(), execution, "remediation-1"); err != nil {
		t.Fatal(err)
	}
	item := itemState(t, service, execution, "remediation-1")
	if err := os.WriteFile(filepath.Join(item.Workspace.Path, "fixed.txt"), []byte("fixed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitAt(t, item.Workspace.Path, "add", "fixed.txt")
	gitAt(t, item.Workspace.Path, "commit", "-m", "fix verified behavior")
	if _, _, err := service.FinishWork(
		context.Background(), execution, "remediation-1", domain.WorkCompleted,
		testEvidence(execution, "remediation-done"), "",
	); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := service.Integrate(context.Background(), execution, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.PutResult(
		context.Background(), execution,
		encode(t, testResult(execution, domain.ResultCompleted, nil)),
	); err != nil {
		t.Fatal(err)
	}
	run, report, err = service.RunVerification(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	// Resolve pending surfaces from second verification.
	if report.Verdict == domain.VerificationPending {
		run, report, err = service.PutSurfaceResolutions(context.Background(), execution, []domain.SurfaceResolution{
			{SurfaceID: "surface-feature", Status: "resolved", Summary: "resolved by test"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if report.Attempt != 2 || report.Verdict != domain.VerificationPass ||
		len(run.ConstructionRounds) != 2 || len(run.VerificationAttempts) != 2 ||
		run.Status != domain.StatusAwaitingRelease {
		t.Fatalf("second verification report=%#v run=%#v", report, run)
	}
}

func TestSecondVerificationFailureBlocksWithoutThirdRound(t *testing.T) {
	t.Parallel()
	_, service, execution, profile := setupVerificationRun(t, "verification-second-fail", true)
	completeVerificationCandidate(t, service, execution, profile)
	run, _, err := service.RunVerification(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	// Resolve pending surfaces first.
	run, err = resolvePendingSurfaces(t, service, execution)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != domain.StatusAwaitingRemediation {
		t.Fatalf("expected awaiting_remediation, got %s", run.Status)
	}
	run, err = putRemediationSpec(t, service, execution)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := service.Prepare(context.Background(), execution, profile); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.BindTask(context.Background(), execution, "remediation-1", "task-remediation"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.StartWork(context.Background(), execution, "remediation-1"); err != nil {
		t.Fatal(err)
	}
	item := itemState(t, service, execution, "remediation-1")
	gitAt(t, item.Workspace.Path, "commit", "--allow-empty", "-m", "ineffective remediation")
	if _, _, err := service.FinishWork(
		context.Background(), execution, "remediation-1", domain.WorkCompleted,
		testEvidence(execution, "ineffective-remediation"), "",
	); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := service.Integrate(context.Background(), execution, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.PutResult(
		context.Background(), execution,
		encode(t, testResult(execution, domain.ResultCompleted, nil)),
	); err != nil {
		t.Fatal(err)
	}
	run, report, err := service.RunVerification(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	// Resolve pending surfaces from second verification.
	if report.Verdict == domain.VerificationPending {
		run, report, err = service.PutSurfaceResolutions(context.Background(), execution, []domain.SurfaceResolution{
			{SurfaceID: "surface-feature", Status: "resolved", Summary: "resolved by test"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if report.Attempt != 2 || report.Verdict != domain.VerificationFail ||
		run.Status != domain.StatusBlocked || len(run.ConstructionRounds) != 2 {
		t.Fatalf("second failure report=%#v run=%#v prior=%#v", report, run, run)
	}
}

func TestVerificationBlocksWhenCommandMutatesCandidateWorktree(t *testing.T) {
	t.Parallel()
	repo, service, execution, profile := setupVerificationRun(t, "verification-mutation", false)
	repo.Write("api_test.go", `package verification

import (
	"os"
	"testing"
)

func TestFeature(t *testing.T) {
	FeatureHandler()
	if err := os.WriteFile("verification-mutated.txt", []byte("mutation"), 0o644); err != nil {
		t.Fatal(err)
	}
}
`)
	gitAt(t, repo.Root, "add", "api_test.go")
	gitAt(t, repo.Root, "commit", "-m", "add mutating verifier fixture")
	if _, _, err := service.Store.PutModelSnapshot(
		context.Background(), testutil.ModelSnapshot(t, execution),
	); err != nil {
		t.Fatal(err)
	}
	completeVerificationCandidate(t, service, execution, profile)

	run, report, err := service.RunVerification(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict != domain.VerificationBlocked || run.Status != domain.StatusBlocked ||
		len(run.ConstructionRounds) != 1 {
		t.Fatalf("mutation report=%#v run=%#v", report, run)
	}
	if !strings.Contains(strings.Join(report.Findings, " "), "mutated the candidate worktree") {
		t.Fatalf("mutation finding missing: %#v", report.Findings)
	}
	run, changed, err := service.Resume(context.Background(), execution)
	if err != nil || !changed {
		t.Fatalf("resume blocked verification: changed=%v err=%v", changed, err)
	}
	expectedReportHash, err := digest.JSON(report)
	if err != nil {
		t.Fatal(err)
	}
	if run.Phase != domain.PhaseConstruction || run.Status != domain.StatusAwaitingVerification ||
		len(run.VerificationAttempts) != 0 || len(run.VerificationIncidents) != 1 ||
		run.VerificationIncidents[0].ReportHash != expectedReportHash {
		t.Fatalf("resumed verification run=%#v", run)
	}
}

func TestApprovalHashInvalidationAndContextIsolation(t *testing.T) {
	t.Parallel()
	_, serviceA, contextA, _ := setup(t, "feature-a")
	_, serviceB, contextB, _ := setup(t, "feature-b")

	first := testDesign(t, contextA, 1, "First")
	run, _, err := serviceA.PutDesign(context.Background(), contextA, encode(t, first))
	if err != nil {
		t.Fatal(err)
	}
	run = putVerificationPackage(t, serviceA, contextA, run)

	if _, _, err := serviceA.ApproveDesign(context.Background(), contextA, 1, "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "dev", ""); err == nil {
		t.Fatal("stale hash approval accepted")
	}
	if _, _, err := serviceA.ApproveDesign(context.Background(), contextA, run.Design.Revision, run.Design.PackageHash, "dev", ""); err != nil {
		t.Fatal(err)
	}
	revised := testDesign(t, contextA, 2, "Revised")
	run, changed, err := serviceA.PutDesign(context.Background(), contextA, encode(t, revised))
	if err != nil || !changed || run.Design.Approval != nil || run.Status != domain.StatusAwaitingApproval {
		t.Fatalf("revision did not invalidate approval: run=%#v changed=%v err=%v", run, changed, err)
	}
	if _, _, err := serviceA.ApproveDesign(context.Background(), contextA, run.Design.Revision-1, run.Design.PackageHash, "dev", ""); err == nil {
		t.Fatal("old revision approval accepted after design change")
	}
	if _, _, err := serviceB.PutDesign(context.Background(), contextB, encode(t, first)); err == nil {
		t.Fatal("cross-project design context accepted")
	}
	mismatch := contextA
	mismatch.FeatureID = contextB.FeatureID
	if _, _, err := serviceA.PutDesign(context.Background(), mismatch, encode(t, first)); err == nil {
		t.Fatal("mismatched canonical context accepted")
	}
}

func TestPutDesignRejectsStaleRepositoryModelSnapshot(t *testing.T) {
	t.Parallel()
	repo, service, execution, _ := setup(t, "stale-model")
	design := testDesign(t, execution, 1, "Reject stale model")
	repo.Write("new-source.go", "package stale\n")
	gitAt(t, repo.Root, "add", "new-source.go")
	gitAt(t, repo.Root, "commit", "-m", "move repository head")

	if _, _, err := service.PutDesign(
		context.Background(), execution, encode(t, design),
	); err == nil || !strings.Contains(err.Error(), "repository model snapshot is stale") {
		t.Fatalf("stale model error=%v", err)
	}
}

func TestSameRepositoryFeatureAndRunContextsRemainIsolated(t *testing.T) {
	t.Parallel()
	repo := testutil.NewRepository(t)
	if _, _, err := state.Initialize(context.Background(), repo.Root, testTime); err != nil {
		t.Fatal(err)
	}
	store, _, err := state.Load(context.Background(), repo.Root)
	if err != nil {
		t.Fatal(err)
	}
	runA, err := store.StartRun(context.Background(), "feature-shared", testTime)
	if err != nil {
		t.Fatal(err)
	}
	runB, err := store.StartRun(context.Background(), "feature-shared", testTime.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	runC, err := store.StartRun(context.Background(), "feature-other", testTime.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.PutModelSnapshot(context.Background(), testutil.ModelSnapshot(t, runA.Context)); err != nil {
		t.Fatal(err)
	}
	manager, err := repository.NewManager(repo.Root, filepath.Join(repo.Root, ".hermoso", "worktrees"), "hermoso")
	if err != nil {
		t.Fatal(err)
	}
	service := Service{Store: store, Manager: manager, Now: func() time.Time { return testTime.Add(time.Minute) }}

	for _, execution := range []domain.ContextRef{runA.Context, runB.Context, runC.Context} {
		if _, _, err := service.PutDesign(context.Background(), execution, encode(t, testDesign(t, execution, 1, execution.RunID))); err != nil {
			t.Fatal(err)
		}
	}
	for _, execution := range []domain.ContextRef{runA.Context, runB.Context, runC.Context} {
		persisted, err := store.Run(context.Background(), execution)
		if err != nil {
			t.Fatal(err)
		}
		if persisted.Design.Feature.Feature.Objective != execution.RunID {
			t.Fatalf("context %s read another run's design: %#v", execution.RunID, persisted.Design.Feature)
		}
	}

	crossRun := testDesign(t, runA.Context, 2, "wrong run")
	crossRun.Context.RunID = runB.Context.RunID
	if _, _, err := service.PutDesign(context.Background(), runA.Context, encode(t, crossRun)); err == nil {
		t.Fatal("cross-run design accepted")
	}
	crossFeature := testDesign(t, runA.Context, 2, "wrong feature")
	crossFeature.Context.FeatureID = runC.Context.FeatureID
	if _, _, err := service.PutDesign(context.Background(), runA.Context, encode(t, crossFeature)); err == nil {
		t.Fatal("cross-feature design accepted")
	}
}

func TestBlockResumePreservesConflictResolution(t *testing.T) {
	t.Parallel()
	_, service, execution, profile := setup(t, "feature-conflict")
	run, _, err := service.PutDesign(context.Background(), execution, encode(t, testDesign(t, execution, 1, "Conflict")))
	if err != nil {
		t.Fatal(err)
	}
	run = putVerificationPackage(t, service, execution, run)
	if _, _, err := service.ApproveDesign(
		context.Background(), execution, run.Design.Revision, run.Design.PackageHash, "dev", "",
	); err != nil {
		t.Fatal(err)
	}
	graph := testGraph(execution, []domain.WorkItem{
		testItem("join", []string{"left", "right"}),
		testItem("left", nil), testItem("right", nil),
	})
	if _, _, err := service.PutGraph(context.Background(), execution, encode(t, graph)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := service.Prepare(context.Background(), execution, profile); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"left", "right"} {
		if _, _, err := service.BindTask(context.Background(), execution, id, "task-"+id); err != nil {
			t.Fatal(err)
		}
		if _, _, err := service.StartWork(context.Background(), execution, id); err != nil {
			t.Fatal(err)
		}
		item := itemState(t, service, execution, id)
		if err := os.WriteFile(filepath.Join(item.Workspace.Path, "README.md"), []byte(id+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitAt(t, item.Workspace.Path, "add", "README.md")
		gitAt(t, item.Workspace.Path, "commit", "-m", id)
		if _, _, err := service.FinishWork(context.Background(), execution, id, domain.WorkCompleted, testEvidence(execution, "ev-"+id), ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := service.BindTask(context.Background(), execution, "join", "task-join"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.StartWork(context.Background(), execution, "join"); !errors.Is(err, repository.ErrConflict) {
		t.Fatalf("start conflict error=%v", err)
	}
	run, err = service.Store.Run(context.Background(), execution)
	if err != nil || run.Status != domain.StatusBlocked {
		t.Fatalf("blocked run=%#v err=%v", run, err)
	}
	join := itemState(t, service, execution, "join")
	if err := os.WriteFile(filepath.Join(join.Workspace.Path, "README.md"), []byte("resolved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitAt(t, join.Workspace.Path, "add", "README.md")
	if _, changed, err := service.Resume(context.Background(), execution); err != nil || !changed {
		t.Fatalf("resume changed=%v err=%v", changed, err)
	}
	if _, _, err := service.StartWork(context.Background(), execution, "join"); err != nil {
		t.Fatalf("continued synchronized merge: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(join.Workspace.Path, "README.md"))
	if err != nil || string(data) != "resolved\n" {
		t.Fatalf("user resolution was reset: %q err=%v", data, err)
	}
}

func TestBlockedWorkResumesWithBindingAndCompletionRetryIntact(t *testing.T) {
	t.Parallel()
	_, service, execution, profile := setup(t, "feature-blocked")
	run, _, err := service.PutDesign(context.Background(), execution, encode(t, testDesign(t, execution, 1, "Blocked work")))
	if err != nil {
		t.Fatal(err)
	}
	run = putVerificationPackage(t, service, execution, run)
	if _, _, err := service.ApproveDesign(
		context.Background(), execution, run.Design.Revision, run.Design.PackageHash, "dev", "",
	); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.PutGraph(context.Background(), execution, encode(t, testGraph(execution, []domain.WorkItem{testItem("root", nil)}))); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := service.Prepare(context.Background(), execution, profile); err != nil {
		t.Fatal(err)
	}
	binding, created, err := service.BindTask(context.Background(), execution, "root", "task-root")
	if err != nil || !created {
		t.Fatalf("bind: %#v created=%v err=%v", binding, created, err)
	}
	if _, _, err := service.StartWork(context.Background(), execution, "root"); err != nil {
		t.Fatal(err)
	}
	blockedEvidence := testEvidence(execution, "blocked-root")
	if _, changed, err := service.FinishWork(context.Background(), execution, "root", domain.WorkBlocked, blockedEvidence, "dependency unavailable"); err != nil || !changed {
		t.Fatalf("block: changed=%v err=%v", changed, err)
	}
	if _, changed, err := service.Resume(context.Background(), execution); err != nil || !changed {
		t.Fatalf("resume: changed=%v err=%v", changed, err)
	}
	if _, changed, err := service.Resume(context.Background(), execution); err != nil || changed {
		t.Fatalf("idempotent resume: changed=%v err=%v", changed, err)
	}
	if ready, err := service.Ready(context.Background(), execution); err != nil || len(ready) != 0 {
		t.Fatalf("bound card was recreated after resume: ready=%v err=%v", ready, err)
	}
	if _, _, err := service.StartWork(context.Background(), execution, "root"); err != nil {
		t.Fatal(err)
	}
	item := itemState(t, service, execution, "root")
	gitAt(t, item.Workspace.Path, "commit", "--allow-empty", "-m", "root")
	completedEvidence := testEvidence(execution, "completed-root")
	if _, changed, err := service.FinishWork(context.Background(), execution, "root", domain.WorkCompleted, completedEvidence, ""); err != nil || !changed {
		t.Fatalf("complete: changed=%v err=%v", changed, err)
	}
	if _, changed, err := service.FinishWork(context.Background(), execution, "root", domain.WorkCompleted, completedEvidence, ""); err != nil || changed {
		t.Fatalf("idempotent completion: changed=%v err=%v", changed, err)
	}
}

func TestPreparePersistsCanonicalProfilePathAcrossWorkingDirectoryChanges(t *testing.T) {
	repo, service, execution, _ := setup(t, "profile-recovery")
	run, _, err := service.PutDesign(context.Background(), execution, encode(t, testDesign(t, execution, 1, "Profile recovery")))
	if err != nil {
		t.Fatal(err)
	}
	run = putVerificationPackage(t, service, execution, run)
	if _, _, err := service.ApproveDesign(
		context.Background(), execution, run.Design.Revision, run.Design.PackageHash, "dev", "",
	); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.PutGraph(context.Background(), execution, encode(t, testGraph(execution, []domain.WorkItem{testItem("root", nil)}))); err != nil {
		t.Fatal(err)
	}
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(original)
	if err := os.Chdir(repo.Root); err != nil {
		t.Fatal(err)
	}
	run, _, _, err = service.Prepare(context.Background(), execution, "profile.json")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(run.LatestConstruction().ProfilePath) {
		t.Fatalf("persisted profile path = %q, want absolute", run.LatestConstruction().ProfilePath)
	}
	if err := os.Chdir(filepath.Dir(repo.Root)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Ready(context.Background(), execution); err != nil {
		t.Fatalf("ready after cwd change: %v", err)
	}
}

func TestCompletedConstructionIsImmutable(t *testing.T) {
	_, service, execution, profile := setup(t, "immutable-construction")
	run := prepareCompletedLeaf(t, service, execution, profile)
	if _, _, _, err := service.Integrate(context.Background(), execution, nil); err != nil {
		t.Fatal(err)
	}
	result := testResult(execution, domain.ResultCompleted, nil)
	run, _, err := service.PutResult(context.Background(), execution, encode(t, result))
	if err != nil || run.Status != domain.StatusAwaitingVerification {
		t.Fatalf("put result: status=%s err=%v", run.Status, err)
	}

	graph := testGraph(execution, []domain.WorkItem{testItem("root", nil)})
	graph.Revision = 2
	for name, mutate := range map[string]func() error{
		"graph": func() error {
			_, _, err := service.PutGraph(context.Background(), execution, encode(t, graph))
			return err
		},
		"prepare": func() error {
			_, _, _, err := service.Prepare(context.Background(), execution, profile)
			return err
		},
		"bind": func() error {
			_, _, err := service.BindTask(context.Background(), execution, "root", "task-other")
			return err
		},
		"start": func() error {
			_, _, err := service.StartWork(context.Background(), execution, "root")
			return err
		},
		"finish": func() error {
			_, _, err := service.FinishWork(context.Background(), execution, "root", domain.WorkCompleted, testEvidence(execution, "late"), "")
			return err
		},
		"resume": func() error {
			_, _, err := service.Resume(context.Background(), execution)
			return err
		},
		"integrate": func() error {
			_, _, _, err := service.Integrate(context.Background(), execution, nil)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := mutate(); err == nil || !strings.Contains(err.Error(), "immutable") {
				t.Fatalf("mutation error = %v, want immutable rejection", err)
			}
		})
	}
}

func TestIntegrationAndResultRejectCommitDrift(t *testing.T) {
	tests := []struct {
		name  string
		drift func(domain.Run)
	}{
		{"leaf", func(run domain.Run) {
			gitAt(t, run.LatestConstruction().Items[0].Workspace.Path, "commit", "--allow-empty", "-m", "leaf drift")
		}},
		{"feature", func(run domain.Run) {
			gitAt(t, run.LatestConstruction().Feature.Path, "commit", "--allow-empty", "-m", "feature drift")
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, service, execution, profile := setup(t, "integration-drift-"+test.name)
			run := prepareCompletedLeaf(t, service, execution, profile)
			run, _, _, err := service.Integrate(context.Background(), execution, nil)
			if err != nil {
				t.Fatal(err)
			}
			test.drift(run)

			if _, _, _, err := service.Integrate(context.Background(), execution, nil); err == nil || !strings.Contains(err.Error(), "drifted") {
				t.Fatalf("reintegration drift error = %v", err)
			}
			if _, _, err := service.PutResult(context.Background(), execution, encode(t, testResult(execution, domain.ResultCompleted, nil))); err == nil || !strings.Contains(err.Error(), "drifted") {
				t.Fatalf("result drift error = %v", err)
			}
		})
	}
}

func prepareCompletedLeaf(t *testing.T, service Service, execution domain.ContextRef, profile string) domain.Run {
	t.Helper()
	run, _, err := service.PutDesign(context.Background(), execution, encode(t, testDesign(t, execution, 1, "Complete leaf")))
	if err != nil {
		t.Fatal(err)
	}
	run = putVerificationPackage(t, service, execution, run)
	if _, _, err := service.ApproveDesign(
		context.Background(), execution, run.Design.Revision, run.Design.PackageHash, "dev", "",
	); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.PutGraph(context.Background(), execution, encode(t, testGraph(execution, []domain.WorkItem{testItem("root", nil)}))); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := service.Prepare(context.Background(), execution, profile); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.BindTask(context.Background(), execution, "root", "task-root"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.StartWork(context.Background(), execution, "root"); err != nil {
		t.Fatal(err)
	}
	item := itemState(t, service, execution, "root")
	gitAt(t, item.Workspace.Path, "commit", "--allow-empty", "-m", "root")
	run, _, err = service.FinishWork(context.Background(), execution, "root", domain.WorkCompleted, testEvidence(execution, "root-done"), "")
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestReadyWithholdsChildWhenCompletedParentHasNoTaskBinding(t *testing.T) {
	t.Parallel()

	_, service, execution, profile := setup(t, "unbound-parent")
	design := testDesign(t, execution, 1, "Verify binding readiness")
	run, _, err := service.PutDesign(context.Background(), execution, encode(t, design))
	if err != nil {
		t.Fatal(err)
	}
	run = putVerificationPackage(t, service, execution, run)
	if _, _, err := service.ApproveDesign(
		context.Background(), execution, run.Design.Revision, run.Design.PackageHash, "developer", "",
	); err != nil {
		t.Fatal(err)
	}
	graph := testGraph(execution, []domain.WorkItem{
		testItem("parent", nil),
		testItem("child", []string{"parent"}),
	})
	if _, _, err := service.PutGraph(context.Background(), execution, encode(t, graph)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := service.Prepare(context.Background(), execution, profile); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.StartWork(context.Background(), execution, "parent"); err != nil {
		t.Fatal(err)
	}
	parent := itemState(t, service, execution, "parent")
	gitAt(t, parent.Workspace.Path, "commit", "--allow-empty", "-m", "parent")
	if _, _, err := service.FinishWork(context.Background(), execution, "parent", domain.WorkCompleted, testEvidence(execution, "parent-evidence"), ""); err != nil {
		t.Fatal(err)
	}

	ready, err := service.Ready(context.Background(), execution)
	if err != nil {
		t.Fatalf("ready with unbound completed parent: %v", err)
	}
	if len(ready) != 0 {
		t.Fatalf("ready cards = %v, want child withheld until parent task binding exists", cardIDs(ready))
	}
}

func setup(t *testing.T, feature string) (*testutil.Repository, Service, domain.ContextRef, string) {
	t.Helper()
	repo := testutil.NewRepository(t)
	if _, _, err := state.Initialize(context.Background(), repo.Root, testTime); err != nil {
		t.Fatal(err)
	}
	store, _, err := state.Load(context.Background(), repo.Root)
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.StartRun(context.Background(), feature, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.PutModelSnapshot(context.Background(), testutil.ModelSnapshot(t, run.Context)); err != nil {
		t.Fatal(err)
	}
	manager, err := repository.NewManager(repo.Root, filepath.Join(repo.Root, ".hermoso", "worktrees"), "hermoso")
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(repo.Root, "profile.json")
	repo.Write("profile.json", `{"phases":{"integration":{"profile":"default","skills":["hermoso-construction"],"goal_mode":"integration"}},"dispatch":{"priority":0,"default_runtime_budget_seconds":900}}`)
	return repo, Service{Store: store, Manager: manager, Now: func() time.Time { return testTime.Add(time.Minute) }}, run.Context, profile
}

func setupVerificationRun(
	t *testing.T,
	feature string,
	requireFix bool,
) (*testutil.Repository, Service, domain.ContextRef, string) {
	t.Helper()
	repo, service, execution, profile := setup(t, feature)
	repo.Write("go.mod", "module example.com/verification\n\ngo 1.25\n")
	repo.Write("api.go", "package verification\n\nfunc FeatureHandler() {}\n")
	testSource := "package verification\n\nimport \"testing\"\n\nfunc TestFeature(t *testing.T) { FeatureHandler() }\n"
	if requireFix {
		testSource = `package verification

import (
	"os"
	"testing"
)

func TestFeature(t *testing.T) {
	FeatureHandler()
	if _, err := os.Stat("fixed.txt"); err != nil {
		t.Fatal("visible behavior is not fixed")
	}
}
`
	}
	repo.Write("api_test.go", testSource)
	gitAt(t, repo.Root, "add", "go.mod", "api.go", "api_test.go")
	gitAt(t, repo.Root, "commit", "-m", "add verification fixture")
	if _, _, err := service.Store.PutModelSnapshot(
		context.Background(), testutil.ModelSnapshot(t, execution),
	); err != nil {
		t.Fatal(err)
	}
	return repo, service, execution, profile
}

func completeVerificationCandidate(
	t *testing.T,
	service Service,
	execution domain.ContextRef,
	profile string,
) domain.Run {
	t.Helper()
	design := testDesign(t, execution, 1, "Verify and publish behavior")
	design.Surfaces[0].Title = "FeatureHandler"
	run, _, err := service.PutDesign(context.Background(), execution, encode(t, design))
	if err != nil {
		t.Fatal(err)
	}
	run = putVerificationPackageWithCommand(t, service, execution, run, []string{"go", "test", "./..."})
	if _, _, err := service.ApproveDesign(
		context.Background(), execution, run.Design.Revision, run.Design.PackageHash, "developer", "",
	); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.PutGraph(
		context.Background(), execution,
		encode(t, testGraph(execution, []domain.WorkItem{testItem("root", nil)})),
	); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := service.Prepare(context.Background(), execution, profile); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.BindTask(context.Background(), execution, "root", "task-root"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.StartWork(context.Background(), execution, "root"); err != nil {
		t.Fatal(err)
	}
	item := itemState(t, service, execution, "root")
	gitAt(t, item.Workspace.Path, "commit", "--allow-empty", "-m", "complete candidate")
	if _, _, err := service.FinishWork(
		context.Background(), execution, "root", domain.WorkCompleted,
		testEvidence(execution, "candidate-done"), "",
	); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := service.Integrate(context.Background(), execution, nil); err != nil {
		t.Fatal(err)
	}
	run, _, err = service.PutResult(
		context.Background(), execution,
		encode(t, testResult(execution, domain.ResultCompleted, nil)),
	)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func resolvePendingSurfaces(
	t *testing.T,
	service Service,
	execution domain.ContextRef,
) (domain.Run, error) {
	t.Helper()
	run, err := service.Store.Run(context.Background(), execution)
	if err != nil {
		return run, err
	}
	if run.Status != domain.StatusAwaitingJudgment {
		return run, nil
	}
	attempt := run.VerificationAttempts[len(run.VerificationAttempts)-1]
	var resolutions []domain.SurfaceResolution
	for _, res := range attempt.Report.SurfaceResolutions {
		if res.Status == "pending" {
			resolutions = append(resolutions, domain.SurfaceResolution{
				SurfaceID:   res.SurfaceID,
				ModelNodeID: "",
				Status:      "resolved",
				Summary:     "resolved by test helper",
			})
		}
	}
	if len(resolutions) == 0 {
		return run, nil
	}
	run, _, err = service.PutSurfaceResolutions(context.Background(), execution, resolutions)
	return run, err
}

func putRemediationSpec(
	t *testing.T,
	service Service,
	execution domain.ContextRef,
) (domain.Run, error) {
	t.Helper()
	// First resolve any pending surfaces.
	run, err := resolvePendingSurfaces(t, service, execution)
	if err != nil {
		return run, err
	}
	spec := domain.SkillRemediation{
		Needs: []domain.RemediationNeed{{
			RequirementIDs:         []string{"req-feature"},
			AcceptanceCriterionIDs: []string{"ac-feature"},
			Expected:               "Works",
			Actual:                 "visible behavior is not fixed",
		}},
		Graph: domain.WorkGraph{
			SchemaVersion: domain.SchemaVersion,
			Context:       execution,
			Producer:      domain.Producer{Skill: "hermoso-verification", Runtime: "agent"},
			Revision:      1,
			Items: []domain.WorkItem{{
				ID:                 "remediation-1",
				Title:              "Remediate failed visible behavior",
				Prompt:             "Create fixed.txt in the workspace root to satisfy the failing test.",
				AcceptanceCriteria: []string{"Works"},
				RequirementIDs:     []string{"req-feature"},
				CriterionIDs:       []string{"ac-feature"},
				SurfaceIDs:         []string{"surface-feature"},
				Worker: domain.Worker{
					Profile: "default",
					Skills:  []domain.SkillBinding{{Name: "hermoso-construction"}},
				},
			}},
		},
	}
	run, _, err = service.PutRemediation(context.Background(), execution, encode(t, spec))
	return run, err
}

func testDesign(t *testing.T, ctx domain.ContextRef, revision uint64, objective string) domain.FeatureDesign {
	t.Helper()
	return domain.FeatureDesign{
		SchemaVersion: domain.SchemaVersion, Context: ctx,
		Producer: domain.Producer{Skill: "hermoso-design", Runtime: "test"}, Revision: revision,
		Feature:   domain.FeatureIdentity{ID: ctx.FeatureID, Title: "Feature", Objective: objective, TargetRepository: ctx.Repository},
		BaseModel: testutil.ModelReference(testutil.ModelSnapshot(t, ctx)),
		Requirements: []domain.Requirement{{
			ID: "req-feature", Title: "Feature works", Statement: "The feature works.",
			Kind: "functional", Priority: "must",
		}},
		AcceptanceCriteria: []domain.AcceptanceCriterion{{
			ID: "ac-feature", Statement: "Works", RequirementIDs: []string{"req-feature"},
		}},
		Surfaces: []domain.FeatureSurface{{
			ID: "surface-feature", Title: "Feature API", Kind: "api", Source: "planned",
			Description: "Feature interaction surface.",
		}},
		UnresolvedQuestions: []string{}, Complexity: domain.ComplexityStandard,
	}
}

func testGraph(ctx domain.ContextRef, items []domain.WorkItem) domain.WorkGraph {
	return domain.WorkGraph{
		SchemaVersion: domain.SchemaVersion, Context: ctx,
		Producer: domain.Producer{Skill: "hermoso-construction", Runtime: "test"},
		Revision: 1, Items: items,
	}
}

func testItem(id string, parents []string) domain.WorkItem {
	return domain.WorkItem{
		ID: id, Title: id, Prompt: "Implement " + id, Parents: parents,
		AcceptanceCriteria: []string{id + " works"},
		RequirementIDs:     []string{"req-feature"},
		CriterionIDs:       []string{"ac-feature"},
		SurfaceIDs:         []string{"surface-feature"},
		Worker:             domain.Worker{Profile: "default", Skills: []domain.SkillBinding{{Name: "hermoso-construction"}}},
	}
}

func putVerificationPackage(
	t *testing.T,
	service Service,
	execution domain.ContextRef,
	run domain.Run,
) domain.Run {
	return putVerificationPackageWithCommand(
		t, service, execution, run, []string{"hermoso-hidden-verifier"},
	)
}

func putVerificationPackageWithCommand(
	t *testing.T,
	service Service,
	execution domain.ContextRef,
	run domain.Run,
	command []string,
) domain.Run {
	t.Helper()
	feature := []byte(`@requirement:req-feature @criterion:ac-feature @surface:surface-feature
Feature: Verify the feature

  @scenario:scenario-feature @judgment:judgment-feature
  Scenario: Satisfy the visible feature contract
    Given the feature is available
    When the user exercises the feature
    Then the feature works
`)
	assets := map[string][]byte{"hidden/features/feature.feature": feature}
	contract := domain.FeatureVerificationContract{
		SchemaVersion: domain.SchemaVersion,
		Context:       execution,
		Producer: domain.Producer{
			Skill: "hermoso-verification-author", Runtime: "test",
		},
		Revision: 1,
		FeatureDesign: domain.ContractReference{
			Context: execution, Kind: "feature-design", Path: "design.json",
			Revision: run.Design.Feature.Revision, Hash: run.Design.FeatureHash,
		},
		BaseModel: run.Design.Feature.BaseModel,
		Artifacts: []domain.VerificationArtifact{{
			ID: "artifact-feature", Kind: "gherkin", Path: "hidden/features/feature.feature",
			ContentHash: digest.Bytes(feature), PublicationPath: "features/feature.feature",
		}},
		Judgments: []domain.VerificationJudgment{{
			ID: "judgment-feature", Title: "Feature works", Modality: "bdd",
			RequirementIDs:         []string{"req-feature"},
			AcceptanceCriterionIDs: []string{"ac-feature"},
			SurfaceIDs:             []string{"surface-feature"},
			ArtifactIDs:            []string{"artifact-feature"},
			ScenarioIDs:            []string{"scenario-feature"},
			Execution: domain.VerificationExecution{
				Command: command, TimeoutSeconds: 300,
			},
			Oracle:           domain.VerificationOracle{Type: "gherkin"},
			RequiredEvidence: []string{"scenario result", "command output"},
		}},
		Aggregation: domain.VerificationAggregation{Strategy: "all_required"},
	}
	persisted, changed, err := service.PutVerificationContract(
		context.Background(), execution, encode(t, contract), assets,
	)
	if err != nil || !changed {
		t.Fatalf("put verification package: changed=%v err=%v", changed, err)
	}
	return persisted
}

func testEvidence(ctx domain.ContextRef, id string) domain.Evidence {
	return domain.Evidence{Context: ctx, ID: id, Kind: "command", Command: "go test ./...", Summary: "passed", RecordedAt: testTime}
}

func testResult(ctx domain.ContextRef, status domain.ResultStatus, blockers []string) domain.PhaseResult {
	return domain.PhaseResult{
		SchemaVersion: domain.SchemaVersion, Context: ctx,
		Producer: domain.Producer{Skill: "hermoso-construction", Runtime: "test"},
		Phase:    domain.PhaseConstruction, Status: status, Summary: "construction done",
		Blockers: blockers, CompletedAt: testTime,
	}
}

func itemState(t *testing.T, service Service, ctx domain.ContextRef, id string) domain.WorkState {
	t.Helper()
	run, err := service.Store.Run(context.Background(), ctx)
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := findItem(run, id)
	if err != nil {
		t.Fatal(err)
	}
	return *item
}

func cardIDs(cards []dispatch.Card) []string {
	ids := make([]string, len(cards))
	for i := range cards {
		ids[i] = cards[i].Identity.WorkItemID
	}
	return ids
}

func encode(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func gitAncestor(repo *testutil.Repository, ancestor, descendant string) bool {
	cmd := exec.Command("git", "-C", repo.Root, "merge-base", "--is-ancestor", ancestor, descendant)
	return cmd.Run() == nil
}

func gitAt(t *testing.T, path string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", path}, args...)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
}

type fakeKanban struct {
	taskByKey  map[string]string
	cardByTask map[string]dispatch.Card
}

func newFakeKanban() *fakeKanban {
	return &fakeKanban{taskByKey: map[string]string{}, cardByTask: map[string]dispatch.Card{}}
}

func (f *fakeKanban) Create(card dispatch.Card) (string, bool) {
	if taskID, ok := f.taskByKey[card.IdempotencyKey]; ok {
		return taskID, false
	}
	taskID := "task-" + card.Identity.WorkItemID
	f.taskByKey[card.IdempotencyKey] = taskID
	f.cardByTask[taskID] = card
	return taskID, true
}

func (f *fakeKanban) TaskIDs() []string {
	ids := make([]string, 0, len(f.cardByTask))
	for id := range f.cardByTask {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func TestReleaseMergesFeatureToDefaultBranch(t *testing.T) {
	t.Parallel()
	repo, service, execution, profile := setupVerificationRun(t, "release-merge", false)
	run := completeVerificationCandidate(t, service, execution, profile)

	run, report, err := service.RunVerification(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict == domain.VerificationPending {
		run, report, err = service.PutSurfaceResolutions(context.Background(), execution, []domain.SurfaceResolution{
			{SurfaceID: "surface-feature", Status: "resolved", Summary: "resolved by test"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if report.Verdict != domain.VerificationPass || run.Status != domain.StatusAwaitingRelease {
		t.Fatalf("verification: verdict=%s status=%s", report.Verdict, run.Status)
	}

	// Release — the merge to the default branch is the critical operation.
	run, result, err := service.Release(context.Background(), execution, nil)
	if err != nil {
		t.Fatalf("release: err=%v result=%#v", err, result)
	}
	if run.Phase != domain.PhaseRelease || run.Status != domain.StatusReleased {
		t.Fatalf("release: phase=%s status=%s", run.Phase, run.Status)
	}
	if run.ReleaseCommit == "" {
		t.Fatal("release commit is empty")
	}

	// The default branch (main) must now contain the feature branch.
	featureBranch := run.CurrentConstruction().Feature.Branch
	if !gitAncestor(repo, featureBranch, run.ReleaseCommit) {
		t.Fatalf("feature branch %s is not an ancestor of release commit %s", featureBranch, run.ReleaseCommit)
	}

	// The merge must be --no-ff (two parents on the merge commit).
	parents := strings.Fields(repo.Git("rev-list", "--parents", "-n", "1", run.ReleaseCommit))
	if len(parents) < 3 { // commit + 2 parents
		t.Fatalf("expected --no-ff merge with 2 parents, got %d: %v", len(parents)-1, parents)
	}

	// HEAD of the root repo must be the release commit.
	head := repo.Git("rev-parse", "HEAD")
	if head != run.ReleaseCommit {
		t.Fatalf("root HEAD=%s, want release commit %s", head, run.ReleaseCommit)
	}

	// The root repo must be on the default branch.
	current := repo.Git("branch", "--show-current")
	if current != execution.Repository.DefaultBranch {
		t.Fatalf("root branch=%s, want %s", current, execution.Repository.DefaultBranch)
	}
}

func TestReleaseCommitsFeatureDocs(t *testing.T) {
	t.Parallel()
	repo, service, execution, profile := setupVerificationRun(t, "release-docs", false)
	// `hermoso start` leaves the feature's docs untracked in the root
	// checkout; release must commit them to the default branch with the code
	// (issue #17).
	repo.Write("docs/features/release-docs/design/design.md", "# Design\n")
	repo.Write("docs/features/release-docs/plan/plan.json", "{}\n")
	run := completeVerificationCandidate(t, service, execution, profile)

	run, report, err := service.RunVerification(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict == domain.VerificationPending {
		run, report, err = service.PutSurfaceResolutions(context.Background(), execution, []domain.SurfaceResolution{
			{SurfaceID: "surface-feature", Status: "resolved", Summary: "resolved by test"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if report.Verdict != domain.VerificationPass || run.Status != domain.StatusAwaitingRelease {
		t.Fatalf("verification: verdict=%s status=%s", report.Verdict, run.Status)
	}

	run, result, err := service.Release(context.Background(), execution, nil)
	if err != nil {
		t.Fatalf("release: err=%v result=%#v", err, result)
	}
	if result.DocsCommit == "" {
		t.Fatal("release did not produce a docs commit")
	}
	if !gitAncestor(repo, run.ReleaseCommit, result.DocsCommit) {
		t.Fatalf("docs commit %s does not descend from release commit %s", result.DocsCommit, run.ReleaseCommit)
	}
	if head := repo.Git("rev-parse", "HEAD"); head != result.DocsCommit {
		t.Fatalf("root HEAD=%s, want docs commit %s", head, result.DocsCommit)
	}
	tracked := repo.Git("ls-tree", "-r", "--name-only", "HEAD", "--", "docs/features/release-docs")
	for _, want := range []string{"docs/features/release-docs/design/design.md", "docs/features/release-docs/plan/plan.json"} {
		if !strings.Contains(tracked, want) {
			t.Fatalf("default branch HEAD is missing %s; ls-tree:\n%s", want, tracked)
		}
	}
	if status := repo.Git("status", "--porcelain", "--", "docs/features/release-docs"); status != "" {
		t.Fatalf("feature docs still dirty after release:\n%s", status)
	}
}

func TestBeginDesignTransitionsPendingToInProgress(t *testing.T) {
	t.Parallel()
	_, service, execution, _ := setup(t, "feature-begin")
	run, changed, err := service.BeginDesign(context.Background(), execution)
	if err != nil {
		t.Fatalf("begin design: %v", err)
	}
	if !changed {
		t.Fatal("expected changed=true")
	}
	if run.Phase != domain.PhaseDesign {
		t.Fatalf("phase = %s, want %s", run.Phase, domain.PhaseDesign)
	}
	if run.Status != domain.StatusInProgress {
		t.Fatalf("status = %s, want %s", run.Status, domain.StatusInProgress)
	}

	// Idempotent: calling again on in_progress is a no-op.
	run2, changed2, err := service.BeginDesign(context.Background(), execution)
	if err != nil {
		t.Fatalf("idempotent begin: %v", err)
	}
	if changed2 {
		t.Fatal("expected changed=false on second call")
	}
	if run2.Status != domain.StatusInProgress {
		t.Fatalf("status = %s, want %s", run2.Status, domain.StatusInProgress)
	}
}

func TestBeginDesignRejectsNonPending(t *testing.T) {
	t.Parallel()
	_, service, execution, _ := setup(t, "feature-begin-reject")
	// Move to awaiting_approval by putting a design.
	design := testDesign(t, execution, 1, "Begin reject")
	run, _, err := service.PutDesign(context.Background(), execution, encode(t, design))
	if err != nil {
		t.Fatalf("put design: %v", err)
	}
	if run.Status != domain.StatusAwaitingApproval {
		t.Fatalf("expected awaiting_approval, got %s", run.Status)
	}
	// Begin should fail — already past pending.
	_, _, err = service.BeginDesign(context.Background(), execution)
	if err == nil {
		t.Fatal("expected error when begin called from awaiting_approval")
	}
}

func TestBindTaskAllowsStartedItemAndRejectsCompletedOrConflictingRebind(t *testing.T) {
	t.Parallel()
	_, service, execution, profile := setup(t, "bind-started-race")
	run, _, err := service.PutDesign(context.Background(), execution, encode(t, testDesign(t, execution, 1, "Bind started race")))
	if err != nil {
		t.Fatal(err)
	}
	run = putVerificationPackage(t, service, execution, run)
	if _, _, err := service.ApproveDesign(
		context.Background(), execution, run.Design.Revision, run.Design.PackageHash, "dev", "",
	); err != nil {
		t.Fatal(err)
	}
	items := []domain.WorkItem{testItem("root", nil), testItem("leaf", nil)}
	if _, _, err := service.PutGraph(context.Background(), execution, encode(t, testGraph(execution, items))); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := service.Prepare(context.Background(), execution, profile); err != nil {
		t.Fatal(err)
	}

	// Simulate worker claiming and starting "root" before orchestrator calls BindTask.
	if _, changed, err := service.StartWork(context.Background(), execution, "root"); err != nil || !changed {
		t.Fatalf("start work: changed=%v err=%v", changed, err)
	}

	binding, created, err := service.BindTask(context.Background(), execution, "root", "task-root")
	if err != nil || !created || binding.TaskID != "task-root" {
		t.Fatalf("late bind on started item: binding=%#v created=%v err=%v", binding, created, err)
	}

	// Repeating the same binding while started remains idempotent.
	if _, created, err := service.BindTask(context.Background(), execution, "root", "task-root"); err != nil || created {
		t.Fatalf("idempotent bind on started item: created=%v err=%v", created, err)
	}

	// Binding a started item that is already bound to a different task is rejected.
	if _, _, err := service.BindTask(context.Background(), execution, "root", "task-other"); !errors.Is(err, state.ErrBindingConflict) {
		t.Fatalf("conflicting bind on started item: err=%v, want %v", err, state.ErrBindingConflict)
	}

	// Completed items remain unbindable.
	if _, _, err := service.StartWork(context.Background(), execution, "leaf"); err != nil {
		t.Fatal(err)
	}
	leaf := itemState(t, service, execution, "leaf")
	gitAt(t, leaf.Workspace.Path, "commit", "--allow-empty", "-m", "leaf")
	if _, _, err := service.FinishWork(context.Background(), execution, "leaf", domain.WorkCompleted, testEvidence(execution, "completed-leaf"), ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.BindTask(context.Background(), execution, "leaf", "task-leaf"); err == nil || !strings.Contains(err.Error(), "not bindable from completed") {
		t.Fatalf("bind on completed item: err=%v, want not bindable from completed", err)
	}
}

func TestApproveDesignTransitionsProgramRunToTrackingInProgress(t *testing.T) {
	t.Parallel()
	repo := testutil.NewRepository(t)
	if _, _, err := state.Initialize(context.Background(), repo.Root, testTime); err != nil {
		t.Fatal(err)
	}
	store, _, err := state.Load(context.Background(), repo.Root)
	if err != nil {
		t.Fatal(err)
	}
	progRun, err := store.StartRunWithOptions(context.Background(), "my-program", "", domain.FeatureKindProgram, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.PutModelSnapshot(context.Background(), testutil.ModelSnapshot(t, progRun.Context)); err != nil {
		t.Fatal(err)
	}
	manager, err := repository.NewManager(repo.Root, filepath.Join(repo.Root, ".hermoso", "worktrees"), "hermoso")
	if err != nil {
		t.Fatal(err)
	}
	service := Service{Store: store, Manager: manager, Now: func() time.Time { return testTime.Add(time.Minute) }}

	// Program runs carry no verification contract: the plan at
	// docs/features/<slug>/plan/plan.json is the verified artifact.
	plan := program.Plan{
		SchemaVersion: program.SchemaVersion,
		ProjectID:     progRun.Context.ProjectID,
		FeatureID:     "my-program",
		Increments: []program.Increment{
			{ID: "inc-01", FeatureID: "feat-one", Title: "One", Status: program.StatusReady},
		},
	}
	if err := program.SavePlan(repo.Root, "my-program", plan); err != nil {
		t.Fatal(err)
	}

	design := testDesign(t, progRun.Context, 1, "Program objective")
	run, changed, err := service.PutDesign(context.Background(), progRun.Context, encode(t, design))
	if err != nil || !changed {
		t.Fatalf("put design: changed=%v err=%v", changed, err)
	}
	if run.Design.PackageHash == "" {
		t.Fatal("program design put must synthesize a package hash without a verification contract")
	}
	if run.Design.Verification != nil {
		t.Fatal("program design put must not carry a verification contract")
	}

	approved, changed, err := service.ApproveDesign(
		context.Background(), progRun.Context, run.Design.Revision, run.Design.PackageHash, "developer", "approved program",
	)
	if err != nil || !changed {
		t.Fatalf("approve program design: changed=%v err=%v", changed, err)
	}
	if approved.Phase != domain.PhaseTracking {
		t.Errorf("approved program phase = %q, want %q", approved.Phase, domain.PhaseTracking)
	}
	if approved.Status != domain.StatusInProgress {
		t.Errorf("approved program status = %q, want %q", approved.Status, domain.StatusInProgress)
	}

	// Verify atomic run behavior is unchanged (reaches construction/pending).
	atomicRun, err := store.StartRunWithOptions(context.Background(), "my-atomic", "", domain.FeatureKindAtomic, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.PutModelSnapshot(context.Background(), testutil.ModelSnapshot(t, atomicRun.Context)); err != nil {
		t.Fatal(err)
	}
	atomicDesign := testDesign(t, atomicRun.Context, 1, "Atomic objective")
	atomicRun, _, err = service.PutDesign(context.Background(), atomicRun.Context, encode(t, atomicDesign))
	if err != nil {
		t.Fatal(err)
	}
	atomicRun = putVerificationPackage(t, service, atomicRun.Context, atomicRun)
	approvedAtomic, changed, err := service.ApproveDesign(
		context.Background(), atomicRun.Context, atomicRun.Design.Revision, atomicRun.Design.PackageHash, "developer", "approved atomic",
	)
	if err != nil || !changed {
		t.Fatalf("approve atomic design: changed=%v err=%v", changed, err)
	}
	if approvedAtomic.Phase != domain.PhaseConstruction || approvedAtomic.Status != domain.StatusPending {
		t.Errorf("approved atomic phase/status = %s/%s, want construction/pending", approvedAtomic.Phase, approvedAtomic.Status)
	}
}

func setupProgramRun(t *testing.T, featureID string) (*testutil.Repository, Service, domain.ContextRef) {
	t.Helper()
	repo := testutil.NewRepository(t)
	if _, _, err := state.Initialize(context.Background(), repo.Root, testTime); err != nil {
		t.Fatal(err)
	}
	store, _, err := state.Load(context.Background(), repo.Root)
	if err != nil {
		t.Fatal(err)
	}
	progRun, err := store.StartRunWithOptions(context.Background(), featureID, "", domain.FeatureKindProgram, testTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.PutModelSnapshot(context.Background(), testutil.ModelSnapshot(t, progRun.Context)); err != nil {
		t.Fatal(err)
	}
	manager, err := repository.NewManager(repo.Root, filepath.Join(repo.Root, ".hermoso", "worktrees"), "hermoso")
	if err != nil {
		t.Fatal(err)
	}
	service := Service{Store: store, Manager: manager, Now: func() time.Time { return testTime.Add(time.Minute) }}
	return repo, service, progRun.Context
}

func saveProgramPlan(t *testing.T, repoRoot, featureID, projectID string) {
	t.Helper()
	plan := program.Plan{
		SchemaVersion: program.SchemaVersion,
		ProjectID:     projectID,
		FeatureID:     featureID,
		Increments: []program.Increment{
			{ID: "inc-01", FeatureID: "feat-one", Title: "One", Status: program.StatusReady},
		},
	}
	if err := program.SavePlan(repoRoot, featureID, plan); err != nil {
		t.Fatal(err)
	}
}

func TestPutDesignProgramRequiresPlan(t *testing.T) {
	t.Parallel()
	repo, service, execution := setupProgramRun(t, "my-program")

	// No plan.json on disk: the design put must fail natively (issue #20 —
	// the plan replaces the verification contract for program runs).
	design := testDesign(t, execution, 1, "Program objective")
	_, _, err := service.PutDesign(context.Background(), execution, encode(t, design))
	if err == nil || !strings.Contains(err.Error(), "plan") {
		t.Fatalf("put design without plan: err=%v, want plan validation error", err)
	}

	// With a valid plan the put succeeds and synthesizes the package hash.
	saveProgramPlan(t, repo.Root, "my-program", execution.ProjectID)
	run, changed, err := service.PutDesign(context.Background(), execution, encode(t, design))
	if err != nil || !changed {
		t.Fatalf("put design with plan: changed=%v err=%v", changed, err)
	}
	if run.Design.PackageHash == "" {
		t.Fatal("program design package hash is empty; put must synthesize it")
	}
	if run.Design.Verification != nil {
		t.Fatal("program design must not carry a verification contract")
	}
}

func TestApproveDesignProgramRevalidatesPlan(t *testing.T) {
	t.Parallel()
	repo, service, execution := setupProgramRun(t, "my-program")
	saveProgramPlan(t, repo.Root, "my-program", execution.ProjectID)

	design := testDesign(t, execution, 1, "Program objective")
	run, _, err := service.PutDesign(context.Background(), execution, encode(t, design))
	if err != nil {
		t.Fatalf("put design: %v", err)
	}

	// The plan disappears between put and approve: approval must fail rather
	// than certify a package whose verified artifact is gone.
	if err := os.Remove(program.PlanPath(repo.Root, "my-program")); err != nil {
		t.Fatal(err)
	}
	_, _, err = service.ApproveDesign(context.Background(), execution, run.Design.Revision, run.Design.PackageHash, "developer", "approved")
	if err == nil || !strings.Contains(err.Error(), "plan") {
		t.Fatalf("approve without plan: err=%v, want plan validation error", err)
	}
}
