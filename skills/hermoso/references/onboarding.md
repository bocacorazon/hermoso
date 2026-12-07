# Onboarding a Repository to Hermoso

Worked example from onboarding `gchat-second-brain` (2026-08-11), updated with
`DobONoMo` onboarding findings (2026-08-21).

Paths below were written on the original Linux onboarding machine
(`/home/marcos/Projects/hermoso`); substitute the actual Hermoso repo location
(`~/Projects/hermoso` on macOS).

## Prerequisites

- `hermoso` binary on PATH (build from the Hermoso repo: `cd /home/marcos/Projects/hermoso && go build -o /tmp/hermoso github.com/bocacorazon/hermoso/cmd/hermoso`, then symlink to `~/.local/bin/`). Use the full module path — the relative path `./cmd/hermoso` fails when `cd` is unreliable.
- `hermes` CLI available and gateway running
- Hermoso skills present in the Hermoso repo at `skills/`

## Step 1: Initialize the project

```sh
cd /path/to/target-repo
hermoso init .
```

Creates `.hermoso/project.json` (project ID, remote URL, default branch, kanban tenant) and `.hermoso/state.lock`.

## Step 2: Gitignore the control-plane state

Add to `.gitignore`:

```
# Hermoso control plane state (clone-local)
.hermoso/
```

`.hermoso/` is clone-local state — it must never be committed.

## Step 3: Register Hermoso skills with Hermes

The Hermoso skills (`hermoso`, `hermoso-design`, `hermoso-construction`, `hermoso-verification`, `hermoso-verification-author`) need to be visible to `hermes skills list`.

### Option A: External dirs (preferred)

```sh
hermes config set skills.external_dirs '["/path/to/hermoso/skills"]'
```

Verified working on Hermes 0.23.x: the JSON list parses as a list, the doctor accepts it, and the skills load into new sessions. Never hand-edit `~/.hermes/config.yaml` (standing hermes-agent rule). Confirm with `hermes skills list`.

### Option B: Symlinks (workaround when config editing is blocked)

Symlink each skill directory into the builtin skills location:

```sh
for skill in hermoso-design hermoso-construction hermoso-verification hermoso-verification-author; do
  src="/home/marcos/Projects/hermoso/skills/$skill"
  dst="$HOME/.hermes/skills/software-development/$skill"
  [ -d "$src" ] && [ ! -e "$dst" ] && ln -s "$src" "$dst"
done
```

Note: older Hermes builds stored `hermes config set` list values as JSON string literals that could not be parsed as lists. If `hermes skills list` shows no external skills after setting, inspect how the value is stored in `~/.hermes/config.yaml` and fall back to Option B.

## Step 4: Verify with doctor

```sh
sh /home/marcos/Projects/hermoso/scripts/hermoso-doctor.sh
```

Checks:
- Profile JSON structural validity
- `hermoso` executable on PATH
- `hermes` executable on PATH
- `skills.external_dirs` references the Hermoso skills path
- Hermes profiles referenced by the Hermoso profile exist
- Hermes Kanban CLI available
- Required skills visible (kanban-orchestrator, kanban-worker, test-driven-development, systematic-debugging, spike)
- Hermes gateway ready

**Expected doctor false positives with symlink setup (Option B):**

1. `error: add /home/marcos/Projects/hermoso/skills to skills.external_dirs` — the doctor checks for an `external_dirs` config entry, but symlinks don't use it. The skills ARE visible via `hermes skills list`. This is expected.

2. `error: required skill is not visible: kanban-orchestrator` / `kanban-worker` — on Hermes 0.23.x these skill files may not exist on disk at all; kanban guidance is auto-injected into worker sessions by the Hermes kanban system. The doctor's visibility check for them is stale on those versions. Expected drift — confirm a dispatch path works, then move on.

3. `error: required skill is not visible: <long-name>` (e.g. test-driven-development) — `hermes skills list` truncates long names in its table (e.g. `test-driven-developm…`), so the doctor's exact-string check can false-negative. Verify with a prefix grep or the skills index directly.

Missing Hermes profiles named in `profiles/default.yaml` are NOT false positives on a fresh machine — see Step 6. Everything else should pass; investigate any error beyond the above.

## Step 5: Verify project status

```sh
hermoso status .
```

Should show: `project <project-id>: 0 run(s)`

## Step 5b (Optional): Knowledge spine

Build and verify the project knowledge spine with `hermoso model build`,
`hermoso model status`, and `hermoso model query … orientation --budget 1024`
(see the Hermoso repo's usage docs for full argument order). `model query
--budget` must be an integer of at least 1024.

## Step 6 (Optional): Per-Phase Model Assignment

The Hermoso profile at `profiles/default.yaml` maps lifecycle phases to Hermes profile names. To use different models per phase:

1. Create Hermes profiles:
   ```sh
   hermes profile create local-coder --clone --description "Local LLM for code generation"
   hermes profile create code-reviewer --clone --description "Stronger model for review"
   ```

2. Set each profile's model via `hermes -p <name> config set` (never edit `~/.hermes/profiles/<name>/config.yaml` directly — the file tool blocks writes to Hermes config files):
   ```sh
   # Local OpenAI-compatible endpoint (e.g. llama-swap)
   hermes -p local-coder config set model.provider custom
   hermes -p local-coder config set model.base_url http://127.0.0.1:9292/v1
   hermes -p local-coder config set model.default qwen4-35b-a3b

   # Cloud/plugin provider (clear inherited base_url/api_mode if cloned from a custom profile)
   hermes -p code-reviewer config set model.provider copilot
   hermes -p code-reviewer config set model.default claude-sonnet-5.5
   hermes -p code-reviewer config unset model.base_url
   hermes -p code-reviewer config unset model.api_mode
   ```
   To update an existing profile's description later, use `hermes profile describe <name> --text "..."` (`--text` is required).

3. Edit the Hermoso profile (`profiles/default.yaml`) to map phases:
   ```json
   {
     "phases": {
       "construction": {
         "orchestrator_profile": "code-reviewer",
         "worker_profile": "local-coder"
       },
       "verification": {
         "profile": "code-reviewer"
       },
       "integration": {
         "profile": "code-reviewer"
       }
     }
   }
   ```

4. Run doctor again to verify all referenced profiles exist.

The kanban dispatch system automatically routes work cards to workers using the profile specified for each phase.

On a fresh machine the fleet profiles named in `profiles/default.yaml` will not exist yet; the doctor reports them as errors until you create or rebind them. Check `hermes profile list` first — an existing profile may already cover a needed model, in which case rebind the phase instead of creating a duplicate.
