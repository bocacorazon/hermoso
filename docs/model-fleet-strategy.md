# Model Fleet Strategy

**Status:** Recommended implementation plan  
**Date:** 2026-09-30  
**Objective:** Maximize software quality while minimizing metered model cost.
Wall-clock time is secondary, except where parallel construction would otherwise
queue behind a single local inference slot.

## Decision

Use the local fleet for planning, architecture, diagnosis, and verification.
Use low-cost cloud coding models for bounded Kanban construction cards that can
run concurrently.

```text
local intent and design
        |
        v
local work-graph decomposition
        |
        v
bounded cloud construction cards in parallel
        |
        v
deterministic tests + local review and judgment
        |
        v
one bounded cloud remediation card, if needed
        |
        v
Copilot escalation only for unresolved ambiguity or repeated failure
```

This reverses the earlier "local generation, frontier verification" strategy.
That strategy optimized token price but ignored queueing: one local
`llama.cpp` slot serializes every ready construction card. Cloud workers buy
elastic concurrency, while local models provide the high-value reasoning that
does not benefit as much from parallel execution.

## Evidence

### Local quality

The existing `run-011-local-thinking` benchmark and a fresh 2026-09-30 rerun
show:

| Model | Host | Planning | Verification | Multi-turn | Result |
|---|---|---:|---:|---:|---:|
| Qwen 3.8 27B Q4_K_M | R9700 | 5/5 | 5/5 | 1/1 | **11/11** |
| GPT-OSS 120B MXFP4 | Strix Halo | 5/5 | 5/5 | 1/1 | **11/11** |
| Gemma 4 31B Q4_K_M | Mac Studio | 4/5 | 4/5 in the current partial rerun | pending | Secondary judge |

Qwen and GPT-OSS are strong enough for planning and judgment without a paid
frontier model. Gemma remains useful as a cross-family critic, but it should
not be the sole final judge.

GPT-OSS has one important constraint recorded in
`local-llm-manager/benchmarks/run-011-local-thinking/COMPARISON.md`: it is
reliable when the task and evidence are supplied in the prompt, but its
open-ended tool selection is weaker under the full Hermes harness. Use it as a
specified-task architect, critic, and judge, not as the primary controller or
Kanban worker.

### Local throughput

The R9700 serves one effective inference slot. Releasing multiple independent
cards at once does not increase throughput; it creates a serial queue and
increases latency roughly with queue depth. Qwen 3.8 is also a deliberate
thinking model, so it is especially poorly matched to a burst of independent
implementation cards.

The three hosts provide useful model-level concurrency only when each runs a
different reasoning or review task. They do not provide elastic construction
capacity comparable to a cloud provider.

### Cloud economics

Hermes session accounting shows that normal bounded construction is cheap, but
long-lived controller sessions are not:

- A representative DeepSeek V4.1 Flash Kanban worker completed in 8 API calls
  with about 93K uncached input tokens and 2.3K output tokens. Its estimated
  cost was under two cents.
- The largest observed cost event was a single session with more than 2,000
  API calls. It represented roughly two-thirds of all recorded OpenRouter
  spend.
- Other expensive sessions had hundreds of calls and repeatedly processed
  large conversation and skill contexts.

The cost failure is therefore unbounded session shape, not cloud construction
by itself. Switching every role to a cheaper model cannot fix an agent loop
that makes hundreds or thousands of calls.

At the 2026-09-30 OpenRouter rates:

| Model | Input / 1M | Output / 1M | Recommended use |
|---|---:|---:|---|
| `deepseek/deepseek-v4.1-flash` | $0.0198 | $0.396 | Default construction worker |
| `qwen/qwen3-coder-next` | $0.12 | $0.80 | Hard multi-file coding fallback |
| `openai/gpt-oss-120b` | $0.037 | $0.17 | Cloud fallback for a local GPT-OSS outage |

Prices must be checked periodically. Profiles must pin explicit model IDs and
must not use provider auto-routing.

## Fixed Fleet Assignment

Keep one model resident per host. Routine phase-based model swapping is not
worth the operational complexity or cold-start risk.

### R9700: Qwen 3.8 27B

**Endpoint:** `http://127.0.0.1:9292/v1`, alias `qwen38`

Use for:

- primary Hermoso controller;
- feature intent clarification;
- tool-heavy design sessions;
- work-graph decomposition;
- remediation diagnosis;
- primary verification orchestration and judgment;
- final synthesis when local reviewers disagree on minor issues.

Do not use for:

- a burst of parallel construction cards;
- simple edits that do not need extended reasoning;
- unrestricted long-running background work.

Pin Qwen 3.8 as the resident R9700 model. Keep other llama-swap aliases
available for maintenance and benchmarks, but do not let normal Hermoso
routing trigger model swaps.

### Strix Halo: GPT-OSS 120B

**Endpoint:** `http://192.168.10.89:8085/v1`, alias `gpt-oss-120b`

Use for specified, evidence-in-prompt tasks:

- architecture critique;
- Go, Rust, TypeScript, SQL, and DuckDB design review;
- verification-contract critique;
- concurrency and transaction review;
- review of high-risk diffs;
- independent qualitative judgment;
- root-cause analysis after a failed deterministic check.

Do not use as the primary Hermes controller or as an open-ended Kanban worker.
Keep prompts explicit, attach the relevant design or diff, and ask for a
structured judgment.

Keep the current 64K effective context unless a measured task requires more.
Large context should be assembled deliberately; it should not grow through a
long conversation.

### Mac Studio: Gemma 4 31B

**Endpoint:** `http://192.168.10.52:8080/v1`, alias `gemma-4-31b`

Use for:

- cross-family second opinions;
- concise design and diff critiques;
- TypeScript/UI review;
- documentation review;
- tie-breaking evidence for low- and medium-risk decisions;
- availability fallback when one primary local host is down.

Gemma should not be the sole final verifier for high-risk work. Its value is
model diversity and concise review, not superiority over Qwen or GPT-OSS.

## Cloud Construction Assignment

### Default: DeepSeek V4.1 Flash

Create a Hermes profile named `cloud-builder` pinned to:

```yaml
model:
  provider: openrouter
  model: deepseek/deepseek-v4.1-flash
  base_url: https://openrouter.ai/api/v1
  context_length: 131072
```

Use it for:

- scoped Go, Rust, TypeScript, and UI implementation;
- test-first bug fixes;
- SQL and DuckDB implementation after local architecture review;
- documentation coupled to a construction card;
- conflict-free integration and deterministic validation;
- one remediation attempt with a failing test and local reviewer feedback.

DeepSeek should receive exact files, acceptance criteria, commands, and
worktree identity. It should not receive the full controller conversation or
unrelated design artifacts.

### Hard-card fallback: Qwen3 Coder Next

Create `cloud-builder-hard` pinned to
`qwen/qwen3-coder-next`. Use it only when:

- a card spans several tightly coupled files;
- the default worker failed a valid card once;
- frontend work needs stronger repository-wide editing;
- a local reviewer identifies structural, rather than surgical, remediation.

Do not automatically escalate every failure. A failed validation may indicate
a bad card, stale worktree, or environment problem rather than insufficient
model capability.

### Copilot escalation

Use Copilot only when one of these conditions is true:

- requirements remain ambiguous after local intent analysis;
- Qwen and GPT-OSS disagree on a high-risk architecture decision;
- deterministic validation still fails after one bounded remediation;
- the feature crosses several components and the correct boundary remains a
  human judgment;
- security-sensitive work needs a frontier review.

Copilot is not a default Hermoso phase and should not execute routine Kanban
cards.

## Hermoso Routing

### Immediate profile mapping

Create or retain these Hermes profiles:

| Profile | Model | Purpose |
|---|---|---|
| `qwen38` | Local Qwen 3.8 27B | Controller, design, orchestration, verification |
| `gptoss-lean` | Local GPT-OSS 120B | Specified architecture and judgment tasks |
| `gemma4` | Local Gemma 4 31B | Cross-family second review |
| `cloud-builder` | DeepSeek V4.1 Flash | Default construction |
| `cloud-builder-hard` | Qwen3 Coder Next | Explicit hard-card fallback |

Change the default Hermoso routing intent to:

```json
{
  "phases": {
    "controller": {
      "profile": "qwen38"
    },
    "design": {
      "profile": "qwen38"
    },
    "verification_contract": {
      "profile": "qwen38"
    },
    "construction": {
      "orchestrator_profile": "qwen38",
      "worker_profile": "cloud-builder"
    },
    "integration": {
      "profile": "cloud-builder",
      "tier": "tier-1-cloud-builder"
    },
    "verification": {
      "profile": "qwen38"
    }
  }
}
```

The actual work-graph item remains authoritative. `domain.WorkItem.Worker`
already carries `profile`, `skills`, and `tier`, and dispatch copies those
fields into each card. The construction skill must therefore write:

```json
{
  "worker": {
    "profile": "cloud-builder",
    "tier": "tier-1-cloud-builder",
    "skills": [
      {"name": "hermoso-construction"},
      {"name": "test-driven-development"},
      {"name": "systematic-debugging"}
    ]
  }
}
```

Use `cloud-builder-hard` only on an explicitly classified hard card or after a
reviewed escalation. Never assign `qwen38` to several simultaneously ready
construction leaves.

### Current enforcement gap

`profiles/default.yaml` documents lifecycle routing, but the Go
`workflow.Profile` parser currently reads only the integration phase and
dispatch runtime settings. Construction routing is enforced indirectly through
the work graph and skill behavior, not by the Hermoso control plane.

This means the profile file is currently policy, not a complete deterministic
router. Implementation should either:

1. extend `workflow.Profile` to parse and validate all phase bindings, then
   expose the resolved binding through CLI JSON; or
2. explicitly keep phase routing in skills and add a validator that checks
   every work-graph worker against the selected Hermoso profile.

Option 1 is preferred because it makes one versioned profile the source of
truth and prevents a skill from silently reverting to a local worker.

## Card Design and Dispatch Policy

### Card boundaries

Each construction card should:

- implement one coherent behavior or one tightly coupled vertical slice;
- name exact acceptance criteria and validation commands;
- identify expected changed surfaces;
- include a failing test when correcting behavior;
- contain no broad request such as "finish the feature" or "fix all tests";
- avoid embedding the full design, full repository model, or prior chat;
- start a fresh worker session;
- terminate immediately after validation, commit, and handoff.

Architecture decisions must be settled locally before cloud dispatch. Cloud
workers may surface a blocker, but they must not invent a new architecture to
keep working.

### Parallelism

Dispatch all dependency-ready, non-overlapping cloud cards concurrently.
Start with a maximum of four simultaneous workers and raise it only if:

- worktrees and expected changed surfaces do not overlap;
- provider errors remain negligible;
- integration conflict rate stays low;
- spend and output quality remain within the acceptance thresholds below.

The cap protects integration quality, not model throughput. Local reasoning
tasks may run concurrently across the three physical hosts, but each host
should receive only one primary task at a time unless its server is explicitly
configured and measured for multiple slots.

### Review routing

After deterministic card validation:

| Risk | Local review |
|---|---|
| Routine edit, tests pass | Qwen review or no qualitative review |
| New package/API or DuckDB transaction logic | GPT-OSS architecture/diff review |
| TypeScript/UI behavior | Gemma review; GPT-OSS for state/data boundaries |
| Concurrency, persistence, migrations | GPT-OSS plus Qwen judgment |
| High-risk disagreement | Copilot escalation |

Review diffs and relevant interfaces, not entire repositories. If a reviewer
fails a card, its response must identify a concrete invariant, test, or code
location. General stylistic disagreement does not trigger remediation.

## Cost and Loop Controls

### Controls available immediately

1. Create a dedicated OpenRouter API key used only by `cloud-builder` profiles.
2. Set a provider-side monthly credit limit. Start at **$20/month** and adjust
   only after reviewing per-card data.
3. Pin an allowlist of `deepseek/deepseek-v4.1-flash`,
   `qwen/qwen3-coder-next`, and optional `openai/gpt-oss-120b`.
4. Disable automatic model fallback and provider auto-routing.
5. Set card runtime to 15 minutes by default and 30 minutes only for an
   explicitly hard card.
6. Run the Kanban daemon that actually enforces worker runtime and reaps dead
   workers.
7. Permit one remediation card. A second failure blocks for local diagnosis.

### Target per-card budget

| Metric | Soft target | Hard limit |
|---|---:|---:|
| API calls | 10 | 20 |
| Uncached input tokens | 150K | 300K |
| Output + reasoning tokens | 15K | 30K |
| Estimated cloud cost | $0.10 | $0.25 |
| Runtime | 10 minutes | 30 minutes |
| Remediation rounds | 0 | 1 |

Crossing a soft target adds a warning to the handoff. Crossing a hard limit
must cancel or block the worker rather than silently continuing.

### Required Hermoso changes

Hermoso currently models only `runtime_budget_seconds`. Add optional fields to
the work item and compiled card:

```json
{
  "max_api_calls": 20,
  "max_input_tokens": 300000,
  "max_output_tokens": 30000,
  "max_cost_usd": 0.25
}
```

Wire them through:

1. `internal/domain/work_graph.go`;
2. `internal/contracts/schema.go`;
3. `internal/dispatch/dispatch.go`;
4. profile defaults in `internal/workflow/service.go`;
5. card JSON and idempotency calculation;
6. Hermes Kanban worker launch or a watchdog that can cancel the session;
7. run evidence and the planned `hermoso usage` reporting surface.

Do not treat reporting as enforcement. A post-run usage report cannot stop a
loop. The worker runtime or watchdog must observe live session usage and
cancel at the hard limit.

## Context Controls

The full Hermes harness can suppress local tool agency and makes cloud calls
unnecessarily expensive. Apply these rules:

- controller, worker, and judge always use separate sessions;
- inject only the skills required for the role;
- workers receive visible card context, exact relevant files, and parent
  handoffs—not hidden verification assets or the controller transcript;
- judges receive the rubric, diff, deterministic evidence, and relevant
  interfaces;
- use function- or diff-level context instead of full-file rewrites;
- compact or terminate before 40K live conversation tokens;
- never use a million-token context limit as permission to accumulate history;
- record cache-read tokens separately from uncached input so apparent context
  efficiency is measurable.

## Availability and Fallback

Before starting a phase, probe its endpoint. Use these fallbacks:

| Failed role | First fallback | Second fallback |
|---|---|---|
| Qwen controller | GPT-OSS for bounded analysis | Copilot |
| Qwen verifier | GPT-OSS | Gemma plus human decision |
| GPT-OSS architect | Qwen | Copilot |
| Gemma cross-review | Qwen | Skip for low-risk work |
| DeepSeek worker | Qwen3 Coder Next | Block; do not serialize onto Qwen automatically |
| OpenRouter outage | One local emergency worker | Queue remaining cards |

Automatic fallback must preserve role semantics. In particular, a cloud
construction outage must not release several cards onto the single R9700 slot.

## Rollout

### Phase 1: Immediate configuration

1. Keep Qwen, GPT-OSS, and Gemma fixed on their current hosts.
2. Create the dedicated capped OpenRouter key.
3. Create `cloud-builder` and `cloud-builder-hard`.
4. Change the default construction worker from `qwen38` to `cloud-builder`.
5. Move the controller and construction orchestrator from the OpenRouter-backed
   `default` profile to `qwen38`.
6. Pin integration to `cloud-builder`.
7. Confirm every endpoint and profile with `hermes profile list` and a smoke
   completion.

### Phase 2: Skill policy

1. Update `hermoso-construction` to classify default versus hard cards.
2. Require bounded context and explicit validation in every cloud card.
3. Dispatch independent ready cards concurrently, initially up to four.
4. Route post-card reviews using the risk table above.
5. Block after one failed remediation.

### Phase 3: Deterministic enforcement

1. Parse and validate all phase bindings in the Go profile loader.
2. Add API-call, token, and cost budgets to work graphs and cards.
3. Add a live worker watchdog or native Kanban enforcement.
4. Complete model/phase usage tracking.
5. Add spend and loop diagnostics to `hermoso status` and `hermoso usage`.

### Phase 4: Controlled trial

Run one representative feature with:

- at least three independent Go/TypeScript/DuckDB construction cards;
- DeepSeek as the default worker;
- one GPT-OSS architecture review;
- Qwen final verification;
- Gemma cross-review on one UI card.

Compare the result with the most recent local-worker feature using the
acceptance metrics below. Do not change models during the trial.

## Acceptance Metrics

Adopt the routing strategy when a 30-day trial meets:

- at least 90% of cards pass their own deterministic validation on the first
  worker attempt;
- at least 95% of cards remain below 20 API calls;
- median worker cost is at most $0.10 and p95 is at most $0.25;
- no individual session exceeds $1 without an explicit approved escalation;
- no worker session exceeds 30 minutes;
- at least three independent construction cards can complete concurrently;
- no construction queue forms behind a local single-slot model;
- local verification catches all seeded benchmark defects;
- integration conflict and wrong-worktree rates do not increase;
- total OpenRouter spend remains within the dedicated key limit.

If quality misses the threshold, first improve card scope and context. Promote
specific hard cards to Qwen3 Coder Next only after ruling out card-design and
environment failures. Do not move the persistent controller back to
OpenRouter as a quality shortcut.

## Superseded Guidance

This document supersedes the generation assignment in
`docs/tiered-model-strategy.md`, specifically the default rule that local
models generate while frontier models verify. The granular role decomposition
in that document remains useful, but the placement changes to:

```text
local reasoning and verification
cloud bounded parallel generation
local deterministic and qualitative gates
```

The older local coding benchmarks remain valid descriptions of model
capability. They no longer determine the default deployment because fleet
throughput and session cost are now first-class constraints.
