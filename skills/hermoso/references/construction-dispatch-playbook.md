# Construction Dispatch Playbook

Full worked sequence from approved design package to `awaiting_verification`.
Every step below was exercised end-to-end. Variables used here:

- `P` = project id, `F` = feature id, `R` = run id, `REPO` = absolute repository path
- `PROFILE` = path to the bound fleet profile file (`profiles/default.yaml`)

## 0. Entry gate

```sh
hermoso status $REPO --json            # run exists; design package approved (revision + hash)
hermoso context $P $F $R $REPO --json  # canonical identity — echo these values into every command
```

## 1. Work graph

```sh
hermoso schema work-graph --json       # live shape; never guess field names
```

Author the graph OUTSIDE `.hermoso/**` (e.g. `docs/features/<slug>/work-graph.json`):
`schema_version: "2"`, `revision`, the context block, and `items[]` with
`id`, `title`, `prompt`, `acceptance_criteria` (array of STRINGS),
`requirement_ids`, `acceptance_criterion_ids`, `surface_ids`,
`expected_changed_surfaces`, `validation_commands`, `runtime_budget_seconds`,
and `worker: {profile, skills: [{name}]}` (skills are objects, not strings).

```sh
hermoso validate work-graph <graph-path> $P $F $R $REPO --json
hermoso graph put $P $F $R $REPO <graph-path> --json
```

## 2. Prepare + compile

```sh
hermoso construction prepare $P $F $R $REPO $PROFILE --json
```

Creates the managed worktrees (`.hermoso/worktrees/<run>/items/<item>` and
`.hermoso/worktrees/<run>/feature`) from the canonical base commit and binds
the profile to the run.

```sh
hermoso construction ready $P $F $R $REPO --json > /tmp/ready.json
```

Compiled cards carry the exact kanban fields: title, body (execution-context
header + prompt + lifecycle commands), tenant, workspace kind/path,
assigned profile, forced skills, runtime budget, priority, idempotency key.
The lifecycle commands embed a `test "$PWD" = '<managed worktree>'` guard.

## 3. Create + bind

Create the card (kanban_create tool or `hermes kanban create`) with the EXACT
compiled fields — never a placeholder body: a live dispatcher can claim a
ready card within seconds of creation, before any later `kanban edit --body`
lands.

```sh
hermoso task bind $P $F $R $REPO <work-item-id> <task-id> --json
```

`task bind` takes two trailing positionals; there is no `--card-id` flag.
`task bind` accepts `pending`, `blocked`, and `started` items (so a worker
calling `work start` before `task bind` does not block binding), while
rejecting conflicting rebinds and `completed` items.

To stop a dispatch loop at any point: `hermes kanban block <task-id>` —
reclaim alone will not stop it (the daemon re-dispatches immediately).

## 4. Worker execution + watching

The worker runs `work start` → edits in its assigned workspace → the card's
validation commands → `work complete`/`work block`. The orchestrator does not
call `work start`.

Watch with a background poll of `hermes kanban show <task-id> --json` every
30s until the status leaves `running`/`ready`. In zsh polling loops, never use
`status` as a variable name (read-only — the watcher dies at first assignment);
use `st`. A run recorded `crashed` ("worker exited cleanly (rc=0) without
kanban_complete...") is auto-redispatched by the daemon into the same worktree
with uncommitted changes intact — designed recovery; watch, don't reclaim.

## 5. Verify + salvage (claims are not evidence)

On completion check ALL of: the kanban worktree (`.worktrees/<task-id>`), the
managed item worktree, and the main checkout (`git status` + `git log` in
each — no stray writes to the main checkout). Run the card's validation
commands yourself, BARE, not through pipes (pipes mask exit codes).

If the worker committed on `wt/<task-id>`, bring the commits into the managed
worktree (the canonical lane record) and re-run the suite there:

```sh
cd <managed-item-worktree> && git cherry-pick <sha>...   # empty pick = already landed
```

If output is partial or uncommitted: fix the defects, commit with an honest
message naming what was salvaged vs worker-authored, then proceed.

## 6. Complete + integrate + result

```sh
hermoso construction ready $P $F $R $REPO --json   # next wave; null once all bound/done
hermoso construction integrate $P $F $R $REPO --json
```

`work complete` is called by the worker in the normal path, or by the
orchestrator during salvage with truthful evidence of what was verified.
Author a phase-result (`hermoso schema phase-result --json` for the shape),
validate it, then persist:

```sh
hermoso result put $P $F $R $REPO <phase-result-path> --json
```

Expect the run to reach `awaiting_verification`; hand off to the
`hermoso-verification` skill. Release only after verification passes: the
root checkout MUST be on the default branch first, and release does NOT push.
