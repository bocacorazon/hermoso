---
name: hermoso-verification
description: "Use when construction reaches awaiting_verification to run the approved hidden contract read-only, interpret its persisted report, apply qualitative rubric judgments for pending outcomes, author remediation specs for failed attempts, route one remediation round, and publish passing Gherkin."
version: 1.3.0
author: Hermoso
license: MIT
platforms: [linux, macos, windows]
metadata:
  hermes:
    tags: [hermoso, verification, bdd, evidence, remediation, rubric]
    related_skills: [hermoso, hermoso-verification-author, hermoso-construction]
---

# Hermoso Verification Lifecycle

## Entry and execution

Never infer identity from cwd, conversation, branches, or Kanban. Pass
explicit context (project-id, feature-id, run-id, repository) to every
`hermoso` command — the binary validates context against persisted state and
rejects mismatches. Call `hermoso context` to resolve the canonical tuple
when needed. Proceed only from
`construction/awaiting_verification` with the approved package unchanged.
Never edit `.hermoso/**` or materialize hidden assets in a build worktree.

### Phase 1 — Mechanical run

Run:

```sh
hermoso verification run <project-id> <feature-id> <run-id> <repository> --json
```

Hermoso then:

- verifies the exact integrated candidate commit and package hashes;
- creates an isolated verification worktree;
- materializes hash-locked assets outside construction worktrees;
- builds the candidate knowledge-spine snapshot and resolves planned surfaces;
- executes only approved argv commands with declared bounds;
- records command output, exit code, duration, seed, judge, and hashes;
- fingerprints the candidate before and after execution;
- persists a report even when setup or execution blocks.

The verdict from Phase 1 depends on the oracle type:

- **Gherkin oracle:** the BDD runner's exit code IS a deterministic oracle.
  Hermoso evaluates it mechanically and returns `pass` or `fail` immediately.
  No skill judgment is needed — proceed to Routing below.
- **Rubric oracle:** Hermoso records the evidence (command output, exit code,
  stdout/stderr) but does NOT evaluate quality. The outcome status is
  `judgment_pending` and the run transitions to `awaiting_judgment`.

### Derived contracts (small features)

For `complexity: small` features the sealed contract may be a *derived*
contract: its deterministic judgments were synthesized by Go from the work
graph's `validation_commands` (via `verification put --derive`) rather than
hand-authored. During execution, derived judgments are treated identically
to hand-authored ones — the same oracles, the same mechanical evaluation,
the same evidence recording, the same pass/fail aggregation. The only
difference is where the judgment text came from, not how it is executed.
A derived contract still carries its BDD Gherkin artifacts, so publication
on pass and the release regression suite run unchanged. The attempt cap
(`max_verification_attempts`, default 2) governs derived contracts exactly
as it governs hand-authored ones.

Do not translate an infrastructure failure into a passing result. A completed
pass/fail accounts for every required judgment.

### Phase 2 — Surface resolution and qualitative judgment

When Phase 1 returns `awaiting_judgment`, the run has pending items that require
skill judgment. There are two types of pending items:

1. **Pending surface resolutions** — planned surfaces that Go could not
   deterministically match to model nodes (no cooperative `surface_id`
   tagging). The skill must determine whether each planned surface was
   implemented by the candidate.

2. **Pending rubric judgments** — rubric oracle outcomes that require
   qualitative assessment against rubric criteria.

Both can be present in the same run. Resolve them in any order — the run stays
in `awaiting_judgment` until the verdict is no longer pending.

#### Surface resolution

1. Read the Phase 1 report. Pending surface resolutions have `status: "pending"`.

2. Find the candidate model nodes for each pending surface. Do NOT query by
   surface ID with `hermoso model query ... evidence <surface-id>` — pending
   surfaces exist precisely because they lack cooperative `surface_id`
   tagging, so the ID is not a node ID and the query returns
   "unknown model node". Read the snapshot directly instead:
   - take `report.candidate_model.snapshot_id` and open
     `.hermoso/model/snapshots/<snapshot-id>/nodes.jsonl`;
   - grep node IDs by the planned file paths / symbol names
     (`file:<path>`, `symbol:<path>#<kind>:<name>@<line>`, `test:<path>`);
   - verify content-level claims by reading the actual files at the candidate
     commit (`git show <candidate-commit>:<path>`) rather than trusting node
     titles alone — the planned description names concrete artifacts (types,
     functions, config keys); confirm each one exists before resolving;
   - `hermoso model query ... evidence <node-id>` works with real node IDs
     for spot checks, but the grep over `nodes.jsonl` is the primary tool.

3. Determine whether the candidate implemented the planned surface. Write a
   `SurfaceResolution` entry for each pending surface:
   - `surface_id` — matches the pending resolution
   - `model_node_id` — the matching model node ID, or empty if unresolved
   - `status` — `"resolved"` if the surface was implemented, `"missing"` if not
   - `summary` — reasoned explanation of the match or non-match

4. Submit the resolutions:
   ```sh
   hermoso verification resolve <project-id> <feature-id> <run-id> <repository> <resolutions.json> --json
   ```

   When resubmitting an earlier resolution file after a new attempt (e.g. post-amend,
   which yields a new candidate model snapshot), first confirm every `model_node_id`
   still exists in the new snapshot's `nodes.jsonl` — file node IDs (`file:<path>`)
   are stable across snapshots as long as the file exists, so an unchanged file
   usually resubmits cleanly.

Go validates that all pending surfaces are resolved, applies the invariant
(unresolved surfaces fail linked judgments), and re-aggregates the verdict.

#### Qualitative judgment (rubric oracles only)

Steps:

1. Read the Phase 1 report from the JSON output. Each pending outcome has:
   - `judgment_id` — matches the verification contract's judgment definition
   - `evidence` — command output, exit code, stdout/stderr, hashes
   - `summary` — describes why the outcome is pending (rubric oracle)

2. For each pending outcome, apply the rubric criteria defined in the
   verification contract. Determine `pass` or `fail` and write reasoning.

3. Write a judgments JSON file with the following structure:

```json
[
  {
    "judgment_id": "<matches the pending outcome>",
    "status": "pass",
    "summary": "<one-line assessment>",
    "qualitative": {
      "judge": "rubric",
      "reasoning": "<detailed reasoning against rubric criteria>",
      "criteria": ["<criterion-id>", "..."]
    }
  }
]
```

4. Submit the judgments:

```sh
hermoso verification judge <project-id> <feature-id> <run-id> <repository> <judgments.json> --json
```

Hermoso then:

- validates that every pending outcome has a judgment with valid status;
- rejects any judgment that does not correspond to a pending outcome;
- applies the judgments, re-aggregates the verdict and coverage;
- transitions the run (pass → awaiting_release, fail → remediation or blocked).

Go enforces the contract (completeness, valid statuses, lifecycle transitions).
The skill provides the qualitative assessment (pass/fail, reasoning, criteria).

## Routing

- **Pass:** Hermoso publishes only approved Gherkin paths, commits them after
  proving the diff allowlist, refreshes the spine with stable scenario links,
  and transitions to `awaiting_release`.
- **Blocked publication after pass:** correct the external condition and run
  `hermoso resume ... --json`. Hermoso revalidates an existing publication
  commit before completing the spine refresh; do not rerun the behavioral
  judgments as a new attempt.
- **First fail:** Hermoso transitions to `construction/awaiting_remediation`.
  No remediation round is created yet — the skill must author it. Read the
  failed report from the JSON output (outcomes, evidence, summaries) and
  author a `SkillRemediation` spec with targeted needs and a work graph:

  1. For each failed outcome, write a `RemediationNeed` explaining what went
     wrong: `Expected` (what should have happened), `Actual` (what the
     evidence shows), and the affected requirement/criterion/surface IDs.
  2. Author a `WorkGraph` with work items that have specific, targeted prompts
     — not generic "fix the implementation" text. Include the correct worker
     profile and skill bindings. Set `Producer` to
     `{Skill: "hermoso-verification", Runtime: "agent"}`.
  3. Write the spec to a JSON file and submit:

  ```sh
  hermoso verification remediate <project-id> <feature-id> <run-id> <repository> <spec.json> --json
  ```

  Hermoso validates the spec structure, wraps it in a remediation round with
  deterministic fields (number, source hash, graph hash), and transitions to
  `construction/pending`. Then refresh `construction ready`, dispatch the
  visible cards, and follow `hermoso-construction`. The cards contain visible
  requirements, criteria, surfaces, and the skill-authored remediation
  guidance — not hidden scenarios or fixtures.
- **Second fail:** the run is blocked. Do not create a third round.
- **Test defect (amendment):** When verification failures are caused by bugs
  in the sealed test artifacts themselves — wrong API assumptions, incorrect
  mock patterns, wrong constructor signatures — not by defects in the
  construction code, author a corrected verification contract with the
  revision bumped and use:

  ```sh
  hermoso verification amend <project-id> <feature-id> <run-id> <repository> <contract-path> --json
  ```

  This re-seals the corrected artifacts, archives old attempts as incidents,
  resets the attempt counter, and transitions to `awaiting_verification`. No
  re-approval or re-construction is needed — the feature design is unchanged.
  After amending, run `verification run` for a fresh attempt. The new contract
  gets a fresh 2-attempt budget.

  Amendment mechanics: the CLI resolves `contract.artifacts[].path` relative
  to the contract FILE's directory — write the amended contract into the same
  staging directory as the sealed assets so `probes/…`/`fixtures/…` paths
  resolve. The contract `revision` must exceed the current one. Judgment
  objects are schema-closed (`additionalProperties: false`) — no notes or
  rationale field can be attached to a judgment; record the amendment
  rationale outside the contract (orchestration STATE, kanban comment).
  The amendment recomputes the design-package hash and updates the existing
  approval to it automatically.

  Corrected probe artifacts must carry refreshed `content_hash` values in
  `contract.artifacts[]` (`sha256:<hex>` of the new bytes — ValidateContract
  enforces hash↔bytes and rejects undeclared assets). Pre-test the corrected
  probes BEFORE amending: run each with CWD at the attempt worktree root (probes
  build the candidate binary from there via `find_repo_root()`); all must exit 0.
  This protects the fresh attempt budget. Pre-test failures mean the fix is wrong,
  not that the attempt budget is spent.

  Reaching amend from `awaiting_judgment`: amend is NOT directly reachable from
  `awaiting_judgment`. Route: resolve the pending surfaces first (forces verdict
  re-aggregation → `construction/awaiting_remediation`), then author the
  remediation round as a NO-OP confirmation — the work graph still requires ≥1
  item, so include a single "confirm build+test green, zero code changes" item,
  execute it in the item worktree, `construction integrate` (no new commits),
  author the round-2 phase-result, `result put` → `construction/awaiting_verification`,
  where amend is allowed. The remediation round is discarded on amend; round 0
  keeps its integrated result and phase-result file stays as the human record.
  Amend clears ALL verification history including surface resolutions — after the
  fresh `verification run`, re-resolve surfaces (reuse the earlier resolution
  file once node IDs are confirmed present in the new snapshot).

  Amendment is allowed from `verification/blocked` or
  `construction/awaiting_verification`. It does NOT consume a verification
  attempt — the old attempts tested a different (buggy) contract and are
  archived. To distinguish from remediation: remediation fixes the code,
  amendment fixes the tests.
- **Blocked/inconclusive:** surface the persisted findings for human action. If
  the external verifier condition is corrected, run `hermoso resume ... --json`
  and retry `verification run`; the incident report remains archived without
  consuming a semantic attempt. Contract defects or requirement changes return
  to redesign; do not mutate the approved contract during remediation.
- **Blocked with "verification mutated the candidate worktree" while every
  judgment passed:** the fingerprint walk counts gitignored files, which
  plain `git status` hides. Diagnose with `git status --ignored --short`
  inside the attempt worktree to surface the transient artifact (test
  run-output dirs, coverage files, caches) the candidate's own test suite
  wrote at the worktree root. If the write path is hardcoded in the repo's
  tests (no env/flag escape hatch), the sealed suite judgment can never pass
  against that repo — a contract defect, not a construction defect: amend
  with a judgment wrapper (single-line interpreter argv) that runs the suite,
  removes only that one transient dir afterward, and propagates the exit code
  unchanged, so any other mutation still trips the guard. Do NOT remediate
  the code (construction is green) and do NOT rerun as-is (the artifact
  reappears and blocks again).

  Second failure mode of the same finding — **stale artifacts in a reused worktree**: attempt
  worktrees can be reused across runs (check file mtimes: original checkout time means no fresh
  checkout). Gitignored artifacts left by an earlier attempt are then present in the BEFORE
  fingerprint; if a judgment wrapper deletes them mid-run, before≠after and the retry blocks again
  with the identical finding even though every judgment passed. Before retrying, inspect the attempt
  worktree with `git status --ignored --short` and remove stale gitignored artifacts so the run
  starts from a clean fingerprint. A blocked attempt does not consume the semantic attempt budget:
  correct the worktree, `hermoso resume`, and rerun `verification run`.

  Third failure mode of the same class — **stale candidate commit in a reused worktree**:
  a remediation round, even a no-op one, integrates a merge commit that advances the
  candidate, while the attempt worktree reused across runs is still checked out at the
  old commit and setup blocks with "verification workspace is not at the integrated
  candidate commit". The worktree is clean but behind: confirm `git status` is clean,
  fast-forward it to the candidate commit from the report (`git merge --ff-only
  <candidate-commit>`), run `hermoso resume ... --json`, and rerun `verification run`.
  As with every blocked attempt, the semantic attempt budget is untouched.

The production verdict remains bound to the pre-publication candidate commit.
The later publication commit may contain only the approved Gherkin artifacts.

## Release Phase

After verification passes (and Gherkin is published for contracts that declare
Gherkin artifacts), the run is in `awaiting_release`. Deterministic-only contracts
have no publication step: `run.Publication` stays nil and the release proceeds
without a publication commit (Release only errors on a missing publication when
the contract declares Gherkin artifacts).

Before releasing, confirm the root checkout is on the default branch with a
clean tracked tree — the merge lands on the root's current branch, so a stale or
feature-branch checkout merges the feature into the wrong place. Then run:

```sh
hermoso release <project-id> <feature-id> <run-id> <repository> [check-commands...] --json
```

The release command:

- Transitions through `Release/Pending → Release/InProgress → Release/Released`
- Optionally runs check commands (e.g. `go test ./...`, `behave features/`) in the
  feature worktree. Pass them as trailing arguments:
  ```sh
  hermoso release proj feat run . "go test ./..." "behave features/" --json
  ```
- On check failure, transitions to `Release/Blocked`. Retry with `hermoso resume`.
- After checks pass (or if no checks are given), merges the feature branch into the
  repository's default branch (e.g. `main`) with `--no-ff` to preserve the feature
  topology. The resulting merge commit is recorded as `release_commit` on the run.
- If the merge conflicts, transitions to `Release/Blocked`. Resolve conflicts in
  the root repo and retry with `hermoso resume`.
- On success, transitions to `Release/Released`. The default branch now contains
  the feature.

Pre-flight on the root checkout (beyond branch + clean tree):

- Dirty tracked files (e.g. a design-doc refresh left uncommitted): stash them
  with a pathspec (`git stash push -m <note> -- <path>`) before releasing and
  pop after — the merge only touches paths in its diff, which
  `git diff --stat main...<feature-branch>` shows, so a stash is always safe
  for files outside that diff.
- Untracked-file collision: if the feature branch tracks a path that is
  untracked in the root, the merge aborts with "untracked working tree file
  would be overwritten". Check with
  `git ls-tree -r --name-only <feature-branch> -- docs/features/<feature-id>/`
  against `git status --short` before merging.
- Check commands must match what the repo actually has: if no `features/`
  BDD suite exists yet, pass only the language test commands
  (`go build ./...`, `go test ./...`) — a runner that does not exist blocks
  the release.

The release merge carries only committed feature-branch content: feature docs under
`docs/features/[feature-id]/` created by `hermoso start` in the root checkout stay
untracked — after `released`, commit them in the root as a separate docs commit.
The docs commit should mirror the previous feature's pattern: design docs, the
construction plan, plus `work-graph.json` and `construction-phase-result.json`
extracted from the run store (`construction_rounds[0].graph` and
`construction_rounds[0].result` in `run.json`).
Pushing the default branch to the remote is a separate user decision: present the
ahead count and ask; do not auto-push.

The BDD regression suite is the `features/` directory at the repo root, which
accumulates all published Gherkin from each feature via `publishPassingGherkin`.
At release, pass the BDD runner command as a check to catch regressions across
features — no separate copy of the `.feature` files is needed.

Feature artifacts (design, implementation notes, task notes) live in
`docs/features/[feature-id]/` in the target repo, created by `hermoso start`.
At release, `hermoso release` commits them to the default branch as a separate
`docs(features): artifacts for <feature-id>` commit right after the code merge,
so the full artifact trail is visible to clones and all developers. If the docs
commit fails after the code merge, the run lands in `release/blocked` — the code
is already merged; fix the cause and re-run the release.
