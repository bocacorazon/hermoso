# Construction Plan — program-tracking

Approved design package: revision 2, package_hash `sha256:efaf6952f7dfff69af4599c4bbef5334b5e6a0551e8c5481cdb75a64fd94e7d1`.
Complexity: `complex`. Feature kind: `program`. Context: project-6931050b88ce84ea7389cf01 / program-tracking / run-cca8f84a23f7f2f56307f749.

## 1. Decomposition strategy

The design delivers one cohesive CLI capability — a `program` command family plus a
`start --kind` flag, backed by a deterministic Go domain (plan parsing/validation,
topological selection, drift reconciliation, lifecycle transitions) over a committed
`plan.json` artifact. It is decomposed **by vertical slice with a dependency-ordered
foundation**, not by layer: each work item delivers an end-to-end, testable behavior
(CLI surface wired to domain logic with tests), because the approved verification
probes are black-box CLI tests and a layer-split item could not validate on its own.

Four items:

1. **program-foundation** (root) — the deterministic substrate everything else builds on:
   `start --kind atomic|program` with run-kind recording, the program run guards that
   reject increment-level phases, the `hermoso-program-plan/v1` plan schema as Go types,
   and full plan validation (duplicate ids/feature_ids, unknown `depends_on`, cycles,
   invalid statuses, slug violations, feature_id mismatch — each exit 1 before mutation).
2. **program-tracking** — the tracking command family wired to the foundation:
   `program next` (deterministic topological selection, declaration-order then
   slug-ascending tie-break, `{"next": null}` when exhausted, cycle rejection),
   `program set-status`, `program sync` (dry-run default / `--apply`), `program show`
   (six drift kinds with `proposed_status`), `program list`, and the "no program"
   missing-plan path.
3. **program-lifecycle** — the aggregate lifecycle: design approval of a program run
   reaches `tracking`/`in_progress`, and the explicit `program complete` gate (requires
   `tracking`/`in_progress` and every increment released; names unreleased increments by
   feature_id; success yields `tracking`/`completed`).
4. **program-integration** — fan-in of the two parallel leaves plus the cross-cutting
   wire-compatibility guarantee: the `--json` envelope is preserved on every program
   command, `--kind` defaults to atomic, and atomic-feature behavior is unchanged.

## 2. Dependency analysis

- `program-foundation` is the **root and critical path**: the plan schema, validation,
  and run-kind recording are prerequisites for every other item. Nothing can be built
  or validated without them.
- `program-tracking` **depends on** `program-foundation`: it loads and validates the plan
  (foundation's schema/validation) and reads the run kind (foundation's `--kind`).
- `program-lifecycle` **depends on** `program-foundation`: the tracking transition keys off
  the recorded program kind, and the completion gate reads the plan's increments
  (foundation's schema). It does **not** depend on `program-tracking` — the "all increments
  released" check reads run state, not the tracking commands.
- `program-integration` **depends on** both `program-tracking` and `program-lifecycle`:
  it merges their branches and verifies the combined surface preserves wire compatibility.

Critical path: `program-foundation → program-tracking → program-integration`.

## 3. Parallelization

After `program-foundation` completes, **`program-tracking` and `program-lifecycle` run in
parallel** (independent leaves, disjoint command surfaces: tracking owns
next/set-status/sync/show/list; lifecycle owns complete + the approval transition). Both
are assigned to the `cloud-builder` profile with TDD + systematic-debugging skills.
`program-integration` runs only after both leaves complete (real fan-in).

To keep the parallel lanes mergeable, each tracking/lifecycle worker wires only its own
subcommands (separate command handlers in `internal/app`) and adds its own domain logic
under a program package, minimizing cross-lane edits.

## 4. Integration points

Single fan-in: `program-integration` merges the `program-tracking` and
`program-lifecycle` branches into the managed feature worktree, runs the full Go suite,
and smoke-tests the delivered CLI (`start --kind program`, then each `program` subcommand)
to confirm the `--json` envelope and atomic-feature behavior are preserved. Driven by
`hermoso construction integrate`; on conflict it blocks rather than discarding edits.

## 5. Risk areas

- **program-tracking breadth** — five subcommands plus selection and reconciliation is the
  largest item. Mitigation: it is one coherent surface sharing plan-loading; if a lane
  overflows, it can be split during construction without changing the graph contract.
- **Deterministic ordering** — `program next` tie-breaks (declaration-order, then
  slug-ascending) and cycle rejection must be exact (Constitution I: no fuzzy matching).
  Mitigation: table-driven tests pinning order and cycle cases.
- **Lifecycle coupling** — the approval→tracking transition touches the shared
  `ApproveDesign` path that the atomic kind also uses. Mitigation: gate strictly on the
  recorded program kind so atomic behavior is provably unchanged (verified in integration).
- **Drift reconciliation semantics** — six drift kinds with correct `proposed_status`
  mapping. Mitigation: each kind gets an explicit fixture + assertion.
- **Wire compatibility regression** — adding commands must not alter the existing envelope
  or atomic behavior. Mitigation: integration item runs the atomic regression + envelope
  check across every program command.

## Constitution check

No principle is violated and no escape-hatch override is needed: Go implementation
(Principle III), stdlib `encoding/json` + git plumbing only (Principle V), deterministic
ordering with no fuzzy matching (Principle I), TDD via the `test-driven-development` skill
(Principle IV), hand-authored verification contract already sealed (Principle II), logged
status transitions for audit (Principle VII), no secrets (Principle VIII). No
`docs/spine/index.md` exists, so the spine check is a no-op.