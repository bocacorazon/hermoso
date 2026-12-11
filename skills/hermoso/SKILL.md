---
name: hermoso
description: "Use when running or maintaining a Hermoso feature or repo."
version: 1.2.0
author: Hermoso
license: MIT
platforms: [linux, macos, windows]
metadata:
  hermes:
    tags: [hermoso, tui, orchestration, design, construction, kanban]
    related_skills: [hermoso-design, hermoso-verification-author, hermoso-construction, hermoso-verification]
---

# Hermoso TUI Controller

## Overview

This is the user-facing controller for a Hermoso run. Keep the developer in the
Hermes TUI, use `hermoso` as the authority for contracts and durable lifecycle
state, and use Hermes Kanban only for dispatch and visibility.

Never edit `.hermoso/**` directly. Never infer project, feature, run, repository,
or lifecycle identity from cwd, chat, branches, worktrees, or Kanban. Every
operation starts from an explicit repository and run, refreshed with
`hermoso context <project-id> <feature-id> <run-id> <absolute-repository> --json`.

## When to Use

- Starting, inspecting, or resuming a Hermoso feature.
- Orienting a fresh session: reading program roadmap state and the next ready
  increment in one call.
- Landing small maintenance changes directly in the repo (see Direct
  Maintenance Path).
- Routing an approved design into construction.
- Presenting blockers, approval requests, construction progress, or
  verification reports.
- Verifying the model fleet (profile bindings → Hermes profiles → model
  endpoints) is live, before dispatch or after any fleet change.

Do not use this skill as a generic project manager or as permission to install
files into a target repository.

## Authority Order

1. `hermoso context <project-id> <feature-id> <run-id> <repository> --json` for canonical identity.
2. `hermoso status <repository> --json` for persisted project/run state.
3. `hermoso schema <kind> --json` for the live contract shape.
4. `hermoso validate <kind> <path> <project-id> <feature-id> <run-id> <repository> --json`.
5. Hermes Kanban for external task status and worker handoffs.
6. Conversation context only for objectives and human decisions not yet
   persisted.

If these disagree, stop and report the disagreement. Do not repair state by
editing JSON.

## Available CLI Calls

These commands exist now:

```sh
hermoso init /absolute/target/repository --json
hermoso start <feature-id> /absolute/target/repository --json
hermoso status /absolute/target/repository --json
hermoso program list [/absolute/target/repository] --json
hermoso program show <slug> [/absolute/target/repository] --json
hermoso program next [<slug>] [/absolute/target/repository] --json
hermoso program set-status <slug> <increment-id> <status> [/absolute/target/repository] --json
hermoso program sync [<slug>] [/absolute/target/repository] --json
hermoso program complete <slug> [/absolute/target/repository] --json
hermoso context <project-id> <feature-id> <run-id> /absolute/target/repository --json
hermoso schema feature-design --json
hermoso schema feature-verification-contract --json
hermoso schema work-graph --json
hermoso schema phase-result --json
hermoso validate feature-design <path> <project-id> <feature-id> <run-id> /absolute/target/repository --json
hermoso validate work-graph <path> <project-id> <feature-id> <run-id> /absolute/target/repository --json
hermoso validate phase-result <path> <project-id> <feature-id> <run-id> /absolute/target/repository --json
hermoso design begin <project-id> <feature-id> <run-id> /absolute/target/repository --json
hermoso design put <project-id> <feature-id> <run-id> /absolute/target/repository <path> --json
hermoso verification put <project-id> <feature-id> <run-id> /absolute/target/repository <path> --json
hermoso approve design <project-id> <feature-id> <run-id> /absolute/target/repository <package-revision> <package-hash> <actor> [comment] --json
hermoso graph put <project-id> <feature-id> <run-id> /absolute/target/repository <path> --json
hermoso construction prepare <project-id> <feature-id> <run-id> /absolute/target/repository <profile-path> --json
hermoso construction ready <project-id> <feature-id> <run-id> /absolute/target/repository --json
hermoso construction integrate <project-id> <feature-id> <run-id> /absolute/target/repository [check ...] --json
hermoso task bind <project-id> <feature-id> <run-id> /absolute/target/repository <work-item-id> <task-id> --json
hermoso work start <project-id> <feature-id> <run-id> /absolute/target/repository <work-item-id> --json
hermoso work complete <project-id> <feature-id> <run-id> /absolute/target/repository <work-item-id> <evidence-id> <summary> <command> --json
hermoso work block <project-id> <feature-id> <run-id> /absolute/target/repository <work-item-id> <evidence-id> <reason> <command> --json
hermoso result put <project-id> <feature-id> <run-id> /absolute/target/repository <path> --json
hermoso verification run <project-id> <feature-id> <run-id> /absolute/target/repository --json
hermoso resume <project-id> <feature-id> <run-id> /absolute/target/repository --json
```

`--json` is the skill-facing interface. Check `ok`; never scrape text output.

`hermoso status <repo> --json` carries additive orientation fields: `programs`
(one summary per program plan — `feature_id`, `increment_count`,
`drift_count`) and `program_next` (the topologically first startable ready
increment across all programs, including its ready-to-run `start_command`;
`null` when nothing is startable). A `programs_error` key means a plan failed
to load; status still exits 0 — report the error, never guess past it.

The `program` commands take a repository path and optionally a program slug —
not the full project/feature/run context tuple. Statuses are `todo`,
`ready`, `in_progress`, `blocked`, `done`, and `deferred`. `todo` is the
queued state for increments whose dependencies are not done yet; `program
sync` promotes `todo` → `ready` automatically once dependencies clear, and
`program next` never returns a `todo` increment.

Subcommand `--help` does not work — identity is required for every invocation,
so a bare `--help` errors with incompatible state. When syntax is unclear,
re-read the list above or the usage strings in the hermoso repo's
`internal/app/app.go`; positional order matters (`task bind` takes
`<work-item-id> <task-id>` as trailing positionals — there is no `--card-id`
flag). The full worked dispatch sequence is in
`references/construction-dispatch-playbook.md`.

## Controller Flow

1. Run `hermoso status <repo> --json`. For a fresh session this single call is
   the orientation step: `runs` shows persisted lifecycle state, `programs`
   and `program_next` show the multi-feature roadmap and the next startable
   increment (see Cross-Session Orientation below).
2. If uninitialized, explain the clone-local state boundary, then run the
   available `hermoso init <repo> --json`.
3. If no matching run exists, run the available
   `hermoso start <feature-id> <repo> --json`.
4. Resolve `hermoso context <project-id> <feature-id> <run-id> <repository> --json` for canonical identity. Pass these explicit values to every subsequent command — the binary validates the context against persisted state and rejects mismatches.
5. Invoke `hermoso-design` with the complete context, absolute workspace,
   objective, and `profiles/default.yaml` bindings. The design skill is now a
   multi-phase interactive process: it calls `hermoso design begin` to signal
   active design work, asks clarifying questions, proposes alternatives,
   adapts depth to complexity (DDD for complex features), authors contracts,
   writes a design doc to `docs/features/[slug]/design/design.md`, and
   presents the package for approval.
6. Invoke `hermoso-verification-author` to create and ingest the hidden contract
   and sealed assets before any work graph is authored.
7. Present the visible design plus verification coverage/modalities/exclusions
   and exact package revision/hash. The design skill may present two approval
   options: approve now or stand down for review. If the user stands down, the
   run stays at `awaiting_approval` — resume when the user returns by refreshing
   state, reading the design doc, and calling `hermoso approve design`.
8. Require an explicit user approval of that exact package. Silence,
   earlier approval, approval of a summary, or "continue" before review is not
   approval. Deferred approval is valid — the user may review the design doc
   and approve in a later session.
9. If changes are requested, revise and validate again. The previous approval
   is stale.
10. Invoke `hermoso-construction` only after exact-package approval is durably
   recorded by `hermoso approve design`.
11. At `awaiting_verification`, invoke `hermoso-verification`. Route its one
   automatic remediation round through construction, or surface a second
   failure/block. A pass publishes approved Gherkin and reaches
   `awaiting_release`.
12. Refresh `hermoso status --json` after every persisted transition and before
   declaring completion. Pass explicit context to every command — the binary
   rejects mismatches against persisted state.

## Cross-Session Orientation

A fresh session orients from persisted state alone, in one call:

1. `hermoso status <repo> --json` — read `runs` for lifecycle state and
   `program_next` for the next startable roadmap increment.
2. If `program_next` is non-null, run `hermoso program show <program_slug>
   <repo> --json` for the full plan (increments, dependencies, decisions,
   drift) before proposing work. Its `start_command` is the exact invocation
   to start that increment.
3. If `programs_error` is present, report it verbatim and stop — do not
   interpret a degraded roadmap as an empty one.
4. To create a composite program run, pass `--kind program` to `hermoso start`.
   Program runs author `plan/plan.json` plus their design package (`design put`
   validates the plan natively — no verification contract), then `approve design`
   transitions directly to `tracking/in_progress` without entering construction,
   verification, or release.
5. Keep the roadmap current as work lands: `hermoso program set-status` for
   manual status changes, `hermoso program sync` to reconcile plan increments
   against run state, `hermoso program complete` when a program's increments
   are all done.

Never infer roadmap state from branches, Kanban, or conversation when the plan
file and `status` disagree — the plan is the committed source of truth and
`sync` reports the drift.

## Direct Maintenance Path

Small residual work on already-shipped features — additive wire-format fields,
docs, test guards, single-file fixes — does not need a lifecycle run. Take it
straight to the default branch:

1. Implement with tests. Verify with `go vet`, `gofmt -l` scoped to touched
   files only (pre-existing unformatted files are not yours to fix in passing —
   mention them instead), and the full `go test ./... -count=1`.
2. Commit as one logical commit and push to the default branch.
3. Deploy: merge-to-main IS deploy for this repo — there is no CI or staging.
   Rebuild and install the binary (`go build -o <scratch>/hermoso ./cmd/hermoso`,
   then move it to `~/.local/bin/hermoso`) and smoke-test the changed CLI
   surface with a real invocation before reporting done.
4. Close the linked GitHub issue only after the push lands, with a comment
   mapping each ask in the issue to what shipped and in which commit. Never
   close while any asked-for scope is unshipped — split the remainder into a
   follow-up issue instead.

When documenting new CLI surface in a skill, extend the label guard
(`TestCommandLabelsMatchCurrentCLI` in `skills/skills_test.go`) in the same
commit so the docs cannot silently drift.

Additive wire-format rule: extending a shipped `--json` command means adding
keys — normalize empty collections to `[]` and absent values to `null` — and
never fail a read-only command because a sub-resource degraded; surface the
degradation in a visible error key and keep exit 0.

## Explicit Approval Gate

Persist and approve only through the CLI:

```sh
hermoso design put <project-id> <feature-id> <run-id> <repository> <feature-design-path> --json
hermoso verification put <project-id> <feature-id> <run-id> <repository> <verification-contract-path> --json
hermoso approve design <project-id> <feature-id> <run-id> <repository> <package-revision> <package-hash> <actor> [comment] --json
```

The implementation rejects approval until both package parts cross-validate,
and rejects any revision/hash or context mismatch. The `<package-hash>` is the
design package's `package_hash` field — the hash of the whole package (design
+ verification contract) as exposed in the run's design state — NOT the
`feature_hash` of the design document alone; both live side by side in the run
state and approve checks the package one.

## Right-Sized Design

- One construction item is valid and preferred for a cohesive small change.
- Add an optional spike only for a real uncertainty that cannot be resolved by
  reading code or documentation.
- Use a DAG only when work is genuinely parallel or one item truly consumes
  another's output.
- Do not create planner, reviewer, integration, or ceremony cards by default.
- Add integration work only when multiple leaves must be combined or validated
  together.

## Blocking and Completion

When spawned on a Kanban card, follow `kanban-worker`:

- use `kanban_comment` for durable context;
- call `kanban_block` for unresolved human, environment, approval, merge, or
  validation blockers;
- call `kanban_complete` only when the card's acceptance criteria are actually
  satisfied;
- never complete a parent controller card while required child cards are
  blocked, failed, running, or unbound.

For a blocked Hermoso phase, author a valid `phase-result` with
`status: "blocked"` and at least one concrete `unresolved_blockers` entry, then
validate it, then persist it with `hermoso result put` using the full context.

## Common Pitfalls

1. Editing `.hermoso/runs/*/run.json` to advance a phase.
2. Treating `hermoso validate` as persistence or approval.
3. Dispatching after conversational approval that was not recorded.
4. Creating a multi-card DAG for a one-item change.
5. Inventing profile names instead of using the selected profile file and
   `hermes profile list`.
6. Copying these skills into the target repository.
7. Dispatching before proving the bound fleet is live — a profile can exist
   with its gateway reporting "running" while the bound endpoint is down or
   serving a different model ID. After any fleet change, run the layered
   check in `references/fleet-verification.md` before the first dispatch.
8. Assuming declaration order drives `program next` — selection ranks by lowest
   `depends_on` topological depth first and only tie-breaks by declaration order;
   chain sequential increments in `depends_on` so independent queued items do
   not jump ahead.
9. Leaving prior released runs out of a program plan or putting speculative
   ideas inside `plan.json` — reconciliation flags unindexed runs as
   `untracked-run` drift, and the completion gate rejects `program complete`
   whenever any listed increment lacks a released run. `deferred` is the
   explicit human waiver: a deferred increment (and anything depending only
   on deferred/done increments) does not block completion, so use it for
   increments consciously kept out of this program — not as a parking lot
   for speculative work, which belongs in domain/backlog docs. Include
   completed predecessors as `done` (with run ID and release commit).

## Verification Checklist

- [ ] Status was read through `hermoso status --json`.
- [ ] Contracts came from the live `schema` command.
- [ ] Authored contracts passed the live `validate` command.
- [ ] No `.hermoso` file was edited directly.
- [ ] Exact complete design-package approval is durable before dispatch.
- [ ] Hidden verifier content was not sent to build agents.
- [ ] Every verification attempt produced a persisted report.
- [ ] Kanban blockers and completions reflect reality.
- [ ] Delivered commands were invoked with the complete canonical context.
