# Program Tracking — Design

> **Status:** DRAFT v3 — the two structural decisions are now **locked by the user (2026-12-09)**:
> the composite feature kind is named **program**, and its lifecycle is **(a)-lite** — the program
> has a run that authors the plan in design and then enters a **tracking** phase; completion is an
> explicit, deterministic gate. Remaining *(default)* decisions in *Clarifications* and *Open
> questions* stay vetoable at approval. A rubber-duck review pass (claude-haiku-4.5, 2026-12-09)
> tightened mutation boundaries, status ownership, validation timing, and tie-breaks. This
> supersedes the standalone-roadmap draft; that approach is preserved under *Alternatives
> considered → Overall model → B*. No implementation code or contracts exist yet (design-first
> per Constitution Principle VI).

## Feature summary

Hermoso operates at single-feature granularity today: `hermoso start <feature-id>` begins one
run, and `hermoso status <repository>` lists only the runs that already exist in the
clone-local `.hermoso/` store. When an initiative spans several ordered increments (as DobONoMo
did across its gap-closure and benchmarking plan), the plan lives only in chat, git history, or
ad-hoc files — and orienting a fresh session (what shipped, which decisions settled, which slug
is next) means searching transcripts and local state that is not shared across clones.

This feature introduces **composite features**. A feature is one of two kinds:

- an **atomic** feature — a single increment (today's behavior, unchanged); or
- a **program** — a composite that groups several ordered/dependent increments, each of which is
  itself a feature.

A program is a first-class feature: it has its own feature-id, its own `docs/features/<slug>/`
artifact directory, and a machine-readable **plan** enumerating its increments (stable ids,
`depends_on`, source specs / GitHub links) plus a resolved-decisions ledger. Each increment is
started and released as its own feature with its own run; the program's status is **derived** by
reconciling its plan against local `.hermoso/` run state. A CLI surface lets a session inspect a
program's plan, resolve dependencies, identify the next startable increment in a single `--json`
call, and surface drift between declared plan status and actual run state. The controller skill
uses it to orient a fresh session in one step and to keep plans current.

This **complements** (does not replace) the clone-local `.hermoso/` machine state: the plan is a
human-readable, git-tracked planning artifact kept separate from run state. It relates to #17
(feature docs never committed) — a program plan must have a defined commit path so it does not
repeat that trap.

## Naming (decided: `program`)

The composite feature kind is named **program** (decided by the user, 2026-12-09).

- **`program`** *(chosen)* — the precise PM term for "a coordinated group of related features
  managed as a unit"; reads naturally as a feature kind; best fits the DobONoMo example (a body
  of ordered work). Known caveat, accepted: Hermoso already uses **Project** for the repository,
  and in PM vocabulary "program" usually sits *above* project — inside Hermoso the hierarchy is
  explicit (Project → Feature(kind=program) → increments), so the inversion is harmless.
- `capability` *(rejected)* — outcome/domain-oriented ("what the product can do"); avoids the
  Project/Program collision but fits work-step groupings poorly ("benchmarking" is a work step,
  not a product capability).
- `roadmap` *(rejected as the kind name)* — most familiar and matches issue #19, but as a
  *feature kind* it is category-confused (a roadmap is a plan *about* features, not a feature),
  and connotes temporal sequencing more than dependencies. Kept as the colloquial/issue term.

Consequence: the feature slug is **`program-tracking`** (`docs/features/program-tracking/`).

## Lifecycle model (decided: (a)-lite)

An atomic feature runs design → construction → verification → release. A program builds nothing
itself — it *plans and tracks*. Decided model: **the program has a run with an aggregated
lifecycle**. Concretely, against the current state machine (`internal/domain/lifecycle.go`):

- The program's run passes through **PhaseDesign** like any feature: the design phase authors the
  plan (`plan/plan.json` + design narrative), and plan approval follows the normal
  `design/awaiting_approval` gate.
- On approval the run enters a new **tracking phase** instead of construction. Proposed minimal
  state-machine extension:
  - New `PhaseTracking Phase = "tracking"`; `statusAllowed` for it: `in_progress | completed`
    (`blocked` / `cancelled` are already permitted for any valid phase by the existing global
    branch).
  - New `legalTransitions` entries:
    - `design/awaiting_approval → tracking/in_progress` (plan approved; tracking begins)
    - `tracking/in_progress → tracking/blocked`
    - `tracking/blocked → tracking/in_progress`
    - `tracking/in_progress → tracking/completed`
    - `tracking/in_progress → tracking/cancelled`, `tracking/blocked → tracking/cancelled`
  - Program runs never enter construction/verification/release; the CLI phase commands
    (`construction prepare`, `verification run`, …) reject a program run deterministically.
- **Completion is explicit and deterministic.** `tracking/in_progress → tracking/completed` fires
  only when every increment's run has reached phase `release` / status `released` (an existing
  `RunStatus`) — a deterministic check, so it stays on
  the Go side of the Principle I boundary. It is applied via an explicit command
  (`hermoso program complete`, or accepted through `sync --apply`), never automatically as a side
  effect of a child's release — matching the explicit-update model.
- The kind is declared explicitly at start (`hermoso start --kind program <feature-id>`); nothing
  is inferred from directory contents or cwd (Principle I). `kind` lives on `FeatureIdentity`
  (`internal/domain/design.go`), which already carries feature identity; `FeatureSurface.Kind` is
  existing precedent for a string discriminator.

Rejected alternative **(b) plan-only container** — feature identity + plan artifact + derived
status with no run: less invasive, but the program would be a different kind of thing from an
atomic feature and invisible to run-listing surfaces (`hermoso status` lists runs). The tracking
phase is the smaller, more uniform cost: one new phase, a handful of transitions, one explicit
completion gate. See *Alternatives considered → Lifecycle model*.

## Complexity assessment

**Complex.** This extends the core feature model (a new `kind` discriminator and a
parent/child feature relationship — the first feature-level hierarchy in Hermoso), adds a plan
artifact and persistence, adds reconciliation logic that cross-references plan items against
`.hermoso/` run state, and extends the lifecycle state machine with a tracking phase (decided).
Cross-package (`internal/domain`, `internal/app`, `internal/state`, `skills/hermoso`), new
abstraction, multi-session. Per Constitution Principle II a `complex` feature keeps a
**hand-authored** verification contract, and per Principle VI it follows the full
design → verify → construct → release process.

## Clarifications

Resolved from issue #19, the in-chat review, and the composite-feature reframing.
**Decided** rows are locked by the user; *(default)* = recommended, vetoable at approval.

| Question | Decision |
|---|---|
| What is a composite feature? | A feature of `kind: program` grouping several ordered/dependent increments; each increment is itself a feature (atomic). **Decided.** |
| Name of the composite kind? | **`program`** (user, 2026-12-09); `capability` and `roadmap` rejected as the kind name. Feature slug: `program-tracking`. **Decided.** |
| Lifecycle model? | **(a)-lite** (user, 2026-12-09): the program has a run; design authors the plan; a tracking phase follows; completion is explicit and deterministic. **Decided.** |
| How is the kind declared? | Explicitly at start (`hermoso start --kind program <feature-id>`); stored on `FeatureIdentity`. No inference (Principle I). *(default)* |
| Who may mutate the plan? | The skill only *proposes*; mutations happen exclusively through explicit CLI commands the user directed (`set-status`, `sync --apply`, `complete`). The agent never mutates without user approval — "agents propose / user disposes." *(default)* |
| Which status is canonical — declared or derived? | The derived status (from runs) wins in reconciliation. The plan's declared status is annotation: `sync` proposes aligning declared → derived; `done` requires a released run as evidence; `deferred` is an explicit human override, never auto-derived. *(default)* |
| Does adding an increment to a plan create a run? | No. Runs come only from an explicit `hermoso start`; `program next` is advisory. *(default)* |
| When does plan validation run? | Every command that reads the plan validates it first (unique ids, deps exist, no cycles, valid statuses); an invalid plan fails the command before any mutation. *(default)* |
| Can a feature belong to multiple programs? | No — in v1 a feature is either atomic (standalone) or grouped into at most one program. *(default)* |
| Can programs nest (program of programs)? | Not in v1; increments are atomic features. Nesting is a possible future extension. *(default)* |
| Where does the plan live? | `docs/features/<program-slug>/` — the plan is a feature artifact (machine-readable `plan.json` + human-readable design). No repo-wide `docs/roadmap/`. *(default)* |
| Auto-update or explicit update? | **Explicit.** Reconciliation *reports* drift; mutations are user-initiated CLI commands. Nothing auto-edits the committed plan. *(default)* |
| Does `hermoso start` / release mutate the plan? | No — report drift only. Updates stay explicit. *(default)* |
| How are increments added or changed after the fact? | Hand-edit `plan.json` (a committed artifact) and validate; status changes go through `set-status` / `sync --apply`. A dedicated add-increment verb is a possible follow-up. *(default)* |
| Increment statuses? | `ready` / `in_progress` / `blocked` / `done` / `deferred` (as filed in #19); derived from runs, with explicit overrides stored in the plan. |
| How are increments keyed? | Exact `feature-id` slug (matches `Run.Context.FeatureID`) for reconciliation, plus a stable plan-local id for `depends_on`. |
| "Next ready increment" semantics? | Deterministic topological order over `depends_on`; startable = `ready` and all deps `done`; ties broken by declaration order — no fuzzy matching (Principle I). *(default)* |
| Relationship to #17? | Companion. The plan needs its own commit path; the systemic fix for feature docs is tracked in #17. *(default)* |
| Multiple programs per repo? | Yes — a repo can have several programs (initiatives); each is a feature. *(default)* |

## Alternatives considered

**Overall model**

- **A (chosen): composite feature (program).** A feature is atomic or a program; a program groups
  increments (child features). Unifies the model (one concept, two shapes), reuses feature
  identity / artifact / lifecycle machinery, and makes reconciliation natural (parent ↔ child).
  Cost: extends the core feature model and the lifecycle state machine (tracking phase).
- **B: standalone roadmap artifact** *(the previous draft, set aside).* A repo-wide
  `docs/roadmap/roadmap.json` source of truth (items keyed by stable id + exact feature-id slug,
  with status, `depends_on`, sources, run/release links, and a decisions ledger) plus a
  `hermoso roadmap` CLI family (`list` / `next` / `show` / `set-status` / `bind` / `sync
  [--apply]`), reconciled against `.hermoso/` runs by feature-id. Simpler — it does not touch the
  core feature model — and self-contained. Rejected as the primary direction because it keeps two
  parallel vocabularies (feature vs. roadmap), a parallel artifact/CLI/status vocabulary, and
  reconciliation via a cross-referencing table rather than parent ↔ child. **It remains a viable
  fallback** if the composite model proves too invasive; the reconciliation, next-increment, and
  drift logic below carry over to it nearly unchanged.
- **C: work-graph reuse.** Model increments as work items in the program's work-graph. Rejected —
  work items are construction-level units *within* a feature, not full features with their own
  runs; this conflates levels and contradicts "increments are features."

**Lifecycle model**

- **A (chosen): program has a run with an aggregated lifecycle ((a)-lite).** The program gets a
  run that passes through design (authoring the plan), then a tracking phase; completion is an
  explicit, deterministic gate. Consistent with "a program is a type of feature" and visible to
  `hermoso status`. Cost: one new phase + a handful of transitions in
  `internal/domain/lifecycle.go`.
- **B: plan-only container.** Feature identity + plan artifact + derived status, no run of its
  own. Less invasive (no state-machine change), but the program becomes a different kind of thing
  from an atomic feature and run-listing surfaces would need additions to show it. Rejected for
  uniformity.

**Update model**

- **A (chosen): explicit, propose/dispose.** The CLI prints a drift report; `--apply` writes;
  explicit single-item mutations. Aligns with Principle I and the operator's "agents propose /
  user disposes" rule.
- **B: auto-sync.** `hermoso start` / release updates the plan automatically. Convenient but
  mutates a committed file implicitly → surprising diffs and cross-clone merge conflicts, and it
  violates the never-silently-mutate philosophy. Rejected.
- **C: read-only.** The plan is hand-edited; the CLI only reads. Safest but drops the "structured
  updates at feature start / release" the issue asks for. Rejected as too thin.

## Design overview

### Feature kind and hierarchy

Extend the feature model with a `kind` discriminator:

- `kind: atomic` (default) — a single increment; today's behavior unchanged.
- `kind: program` — a composite grouping increments.

A program references its increments by `feature-id` slug. Increments are atomic features (v1, no
nesting). The relationship is a hierarchy: `Project → Feature (atomic | program) →` (if program)
`child features (atomic increments)`.

This is the first feature-level hierarchy in Hermoso (the model is flat today:
`Project → Feature → Run → WorkGraph → WorkItems`). It mirrors the work-graph's DAG shape (which
already models `WorkItem.Parents`, cycle detection, and fan-out/fan-in) one level up.

### Plan artifact

The program's plan lives under `docs/features/<program-slug>/`:

- `plan/plan.json` — machine-readable source of truth: increments (id, feature-id slug, title,
  declared status, `depends_on`, sources, run/release links) and the resolved-decisions ledger.
- `design/design.md` — human-readable program design narrative (what it delivers, why these
  increments, in what order).

The plan is distinct from `.hermoso/` (clone-local machine state) and from each increment's own
work-graph (construction-level). Validation: unique increment ids; unique feature-ids; every
`depends_on` references an existing increment; no dependency cycles; status ∈ the five values;
feature-id slug format matches existing slug rules.

### Domain model

New/extended types in `internal/domain`:

- `FeatureIdentity.Kind` (`atomic` (default) | `program`) — carried in the feature design
  artifact; set explicitly via `hermoso start --kind program`.
- `Program` (plan root) — `SchemaVersion`, `ProjectID`, `FeatureID` (the program's slug),
  `Increments []ProgramIncrement`, `Decisions []ProgramDecision`.
- `ProgramIncrement` — `ID` (plan-local, e.g. `inc-01`), `FeatureID` (slug), `Title`, `Status`
  (`ready|in_progress|blocked|done|deferred`), `DependsOn []ID`, `Sources []Source` (spec / issue
  URLs or IDs), `RunID` (optional, last known), `ReleaseCommit` (optional), `Notes` (free-form
  human/skill annotation, committed with the plan).
- `ProgramDecision` — resolved-decisions ledger entry: `ID`, `Question`, `Decision`, `Rationale`,
  `ResolvedAt`.
- Lifecycle: `PhaseTracking` + `statusAllowed` case + `legalTransitions` entries (see *Lifecycle
  model*). Program runs are ordinary `Run` values with phase `tracking`; `Run` / `ContextRef`
  shapes are unchanged.

### CLI surface (`internal/app`)

Follows the existing `<command> <repository>` convention; all support `--json`. The shape
(lifecycle decided):

- `hermoso start <feature-id> --kind program` — starts a program run (design phase authors the
  plan). Atomic starts are unchanged; `--kind` defaults to `atomic`.
- `hermoso program <repository> [--program <slug>]` — list programs, or one program's plan +
  derived status + drift summary.
- `hermoso program next <repository> [--program <slug>]` — the next startable increment
  (deterministic topological order); prints the `hermoso start <feature-id>` command to run.
- `hermoso program show <repository> <program-slug>` — one program's plan + run reconciliation.
- `hermoso program set-status <repository> <program-slug> <increment-id> <status>` — explicit
  single-increment status mutation (writes the plan; surfaces if uncommitted).
- `hermoso program sync <repository> <program-slug> [--apply]` — reconciliation. Without
  `--apply`: print proposed status changes (drift report), no mutation. With `--apply`: write
  accepted changes.
- `hermoso program complete <repository> <program-slug>` — deterministic gate: every increment's
  run `status = released` → transition the run `tracking/in_progress → tracking/completed`;
  otherwise print the unreleased increments and fail. Explicit; never automatic.
- `hermoso status <repository> --json` is optionally enriched with a program drift summary when
  programs exist (additive, backward compatible). *(default)*

### Reconciliation

Cross-references plan increments ↔ `.hermoso/` runs by `feature_id` (via `state.Load`). Drift
cases surfaced:

- Plan `ready` but a run exists (active or released) → "already has a run."
- Plan `done` but no released run / no `ReleaseCommit` → "claimed done without evidence."
- Plan `in_progress` but no active run → "stale in_progress."
- Plan `ready` but `depends_on` not all `done` → "deps unmet."
- A run exists for a feature-id not in any program plan → "untracked run" (report-only in v1;
  adding it to a plan is an explicit hand-edit or a future verb — never automatic).
- An increment's run is `cancelled` → the increment keeps its declared status; `sync` flags it for
  a human decision (`set-status deferred` or a plan edit).

Output is a structured drift report (proposed transitions), never an auto-fix. Plans are
single-writer in v1: commands re-validate on write; concurrent edits across clones are resolved by
git at commit time, not by the CLI.

### "Next ready increment"

Deterministic: filter increments where `status == ready` and all `depends_on` are `done`; order by
topological rank, then declaration order; return the first. Cycles → error. No fuzzy matching
(Principle I). `next` scopes to one program with `--program`; across programs it orders by
program slug (alphabetical), then topological rank, then declaration order — fully deterministic.

### Pinned wire formats (design package)

These shapes are pinned for the design package: construction implements them and the hidden
verification probes (verification contract) assert them exactly. Changing a shape here is a design
change.

**Plan file** — `docs/features/<program-slug>/plan/plan.json`:

```json
{
  "schema_version": "hermoso-program-plan/v1",
  "project_id": "<project-id>",
  "feature_id": "<program-slug>",
  "increments": [
    {
      "id": "inc-01",
      "feature_id": "alpha",
      "title": "Alpha increment",
      "status": "ready",
      "depends_on": [],
      "sources": [{"kind": "issue", "ref": "bocacorazon/hermoso#19"}],
      "run_id": "",
      "release_commit": "",
      "notes": ""
    }
  ],
  "decisions": [
    {"id": "dec-01", "question": "…", "decision": "…", "rationale": "…", "resolved_at": "2026-12-09T00:00:00Z"}
  ]
}
```

- `schema_version` MUST be exactly `hermoso-program-plan/v1`.
- `project_id` / `feature_id` MUST match the program run's context (mismatch → validation error).
- Increment `status` ∈ `ready | in_progress | blocked | done | deferred` (the five values).
- `sources[]` entries are `{"kind": "issue|spec|url|doc", "ref": "<non-empty>"}`.
- Validation runs before any command mutates state: unique increment `id`s; unique increment
  `feature_id`s; every `depends_on` id exists; no dependency cycles; statuses in the enum;
  `feature_id` slugs match the existing slug rule (`validateID` in `internal/domain`);
  `plan.feature_id` equals the program slug.

**CLI wire shapes** — all commands keep the existing `--json` envelope
(`{"ok":…,"command":…,"data":…}` / `{"ok":false,"error":{…}}`; exit 0 ok, non-zero failure):

| Command | `data` on success | Failure behavior |
|---|---|---|
| `start <feature-id> <repo> --kind program` | unchanged envelope; the run records kind `program` | invalid `--kind` value → non-zero exit, `ok=false` |
| `program <repo>` (list) | `{"programs": [{"feature_id", "increment_count", "drift_count"}]}` (empty list when none) | — |
| `program <repo> --program <slug>` ≡ `program show <repo> <slug>` | `{"program": <plan>, "drift": [{"increment_id", "feature_id", "kind", "proposed_status"}]}` | unknown slug or missing plan → exit 1, `ok=false`, message contains `no program` (never a crash) |
| `program next <repo> [--program <slug>]` | `{"next": null}` or `{"next": {"increment_id", "feature_id", "title", "program_slug", "start_command"}}` | cycle in a scanned plan → exit 1 |
| `program set-status <repo> <slug> <inc-id> <status>` | `{"increment_id", "from", "to"}`; message `plan updated, uncommitted` | invalid status or unknown increment → exit 1, no mutation |
| `program sync <repo> <slug> [--apply]` | `{"changes": [{"increment_id", "from", "to"}], "applied": false}`; `--apply` writes the plan and sets `"applied": true` (same `plan updated, uncommitted` message) | invalid plan → exit 1 before any mutation |
| `program complete <repo> <slug>` | `{"feature_id", "phase": "tracking", "status": "completed"}`; run → `tracking/completed` | some increment lacks a released run → exit 1, message names them by `feature_id`; run not `tracking/in_progress` → exit 1 |
| construction / verification / release on a program run | — | exit 1, `ok=false`, message contains `program`; run state unchanged |

Drift `kind` values: `run-exists` (plan `ready`, run exists), `done-no-evidence` (`done` claimed,
no released run), `stale-in-progress` (`in_progress`, no active run), `deps-unmet` (`ready`, deps
not all `done`), `untracked-run` (run for a feature-id in no plan; `increment_id` empty),
`cancelled-run` (increment's run cancelled; flagged for human decision). `proposed_status` is the
derived status — `in_progress` (active run), `done` (released run), `ready` (no run) — or `""` for
informational kinds (`deps-unmet`, `untracked-run`, `cancelled-run`).

`program` read/write commands work in any phase of the program run; `complete` requires
`tracking/in_progress`. The `--kind` flag accepts `atomic` (default) or `program`; atomic behavior
is unchanged.

### Skill integration (`skills/hermoso`)

- Fresh-session orientation: read the program plan(s) (`hermoso program <repo> --json`) and
  `hermoso status <repo> --json` in one step to orient.
- On feature release: keep the plan current via explicit `set-status` / `sync` (propose → user
  disposes).
- The skill owns the reasoning (which increment to prioritize, what decisions to record); Go
  provides deterministic read / write / verify (Principle I).

### Constitution compliance

- **I (Skill/Go boundary):** reasoning stays in the skill; Go is a deterministic shell
  (topological sort, drift report, JSON I/O). No fuzzy matching or tie-breaking in Go. The plan is
  a committed artifact, not `.hermoso` state, so the `.hermoso`-only mutation rule is unaffected.
- **II (Verification gate):** complex → hand-authored verification contract at design time.
- **III (Go):** all new components in Go.
- **IV (TDD):** RED-GREEN-REFACTOR; tests before implementation.
- **V (Minimal deps):** JSON + git; stdlib only. No new dependencies.
- **VI (Design process):** this document follows classify → clarify → alternatives → author; no
  code before approval.
- **VII (Audit trail):** plan status transitions are logged (increment id, from → to, timestamp).
- **VIII (No secrets):** the plan is committed and must not contain secrets; increments reference
  issues/specs by URL/ID only.

## Verification approach

BDD scenarios (hand-authored contract — complex feature):

1. `hermoso program next` returns the correct startable increment given a dependency graph
   (topological, deterministic tie-break by declaration order).
2. A dependency cycle is rejected with a clear error.
3. Reconciliation flags each drift case: ready + released run, done without release, in_progress
   without run, deps unmet, untracked run.
4. `sync --json` prints proposed changes without mutating the plan; `sync --apply` writes them.
5. `set-status` updates the plan deterministically and validates the status value.
6. Missing plan → a clear "no program" response (not a crash).
7. Plan validation rejects duplicate ids, unknown deps, invalid statuses, and cycles.
8. A program run tracks correctly: plan approval moves the run `design/awaiting_approval →
   tracking/in_progress`; construction/verification/release commands are rejected for program
   runs; `program complete` succeeds only when every increment's run is `released` (and otherwise
   fails naming the unreleased increments).

Deterministic judgments (exit code / JSON shape) cover the CLI surface; reconciliation correctness
is verified by table-driven scenarios. No model-judged surface is needed for v1 (the skill's
prioritization reasoning is out of scope here).

## Open questions

1. **Plan commit path.** Who commits `docs/features/<program-slug>/plan/plan.json`? For v1 the
   explicit commands write the file but do **not** commit — they surface "plan updated,
   uncommitted." The systemic fix is #17. *(default: write + surface-uncommitted)*
2. **`status --json` enrichment.** Should `hermoso status` include program drift by default, or
   only via `hermoso program`? *(Leaning: additive drift summary when programs exist.)* *(default)*
3. **Nesting.** Can a program's increments be programs (program of programs)? Not in v1; revisit
   if needed. *(default: no)*
4. **Feature in multiple programs.** A feature belongs to at most one program in v1; revisit if
   needed. *(default: no)*