# Fleet Verification

Prove the model fleet bound in `profiles/default.yaml` is live before
dispatching Hermoso work — required after any fleet change (new profiles,
model swaps, endpoint moves, Hermes updates). A profile can exist with its
gateway reporting "running" while the bound endpoint is down or serving a
different model ID; only an end-to-end probe proves the full chain.

## Layers, cheapest first

1. **Bindings** — read `profiles/default.yaml`; list every Hermes profile the
   phases reference (controller, design, verification_contract, construction
   orchestrator + worker, integration, verification).
2. **Profiles** — `hermes profile list`, then `hermes profile show <name>` for
   each bound profile (model, provider, gateway state). `hermes config get
   model` and `hermes config get providers` show the default model, aliases,
   and each provider's base_url and context lengths.
3. **Endpoint health** — `curl -s <base_url>/health` and
   `curl -s <base_url>/v1/models`. llama-server-style endpoints answer
   `/health` with `OK` even while a model is still loading (HTTP 503): grep
   the body, never trust the curl exit code. Compare the served model IDs
   against the names in the Hermes config.
4. **Raw completion** — one chat completion per model with a generous budget:

   ```sh
   curl -s <base_url>/v1/chat/completions -H "Content-Type: application/json" \
     -d '{"model":"<id>","messages":[{"role":"user","content":"reply with exactly: OK"}],"max_tokens":2000}'
   ```

   Check `choices[0].message.content`, `finish_reason`, and
   `usage.completion_tokens`.
5. **End-to-end through Hermes** — for each bound profile:
   `hermes -p <profile> chat -q "reply with exactly: OK"`. This exercises
   profile config → provider auth → endpoint → model in one shot; it is the
   only check that proves the whole chain.
6. **Structural checks** — re-run `scripts/hermoso-doctor.sh` from the Hermoso
   repo and triage each reported error before treating it as a blocker.

## Pitfalls

- Probe completions with `max_tokens` ≥ 2000 — reasoning models spend a small
  budget on hidden reasoning and return `content: ""` with
  `finish_reason: length`; an empty completion at a small budget is not
evidence the model is broken.
- Allow minutes for the first request after an endpoint restart — weights load
  on demand. Retry once with a generous timeout before declaring the endpoint
  down.
- Verify model IDs with an actual completion, not by eye: `/v1/models` may
  list IDs that differ cosmetically from the config alias (underscores vs
  hyphens, version suffixes), and servers vary in whether they accept both.
- Do not grep `hermes skills list` table output for exact full skill names —
  the table truncates long names, producing false negatives on visibility
  checks. Match a truncated prefix or read the skills index programmatically.
- A "required skill is not visible" doctor error can be a false positive
  (truncation, or a Hermes version that no longer ships the skill file);
  verify against the skills index before acting on it.
- The post-update gateway warning ("did not restart running gateways") is
  informational until the next restart, and restarting kills every running
  agent including the current session — schedule the restart, do not chase the
  warning mid-session.
- On macOS there is no `timeout(1)` binary; bound long probes with the
  terminal tool's timeout parameter instead of a `timeout <n>` wrapper.
- When assigning local models to Hermoso phases behind `llama-swap`, check the
  `llama-swap` group definitions (`exclusive: true` vs `exclusive: false`): bind
  high-turn orchestration phases (`controller`, `construction.orchestrator_profile`)
  to a non-exclusive co-resident MoE model and spec/contract phases (`design`,
  `verification_contract`) to the resident dense model, avoiding exclusive-group
  VRAM swaps mid-lifecycle.
- When cloning a Hermes profile (`hermes profile create <name> --clone`) from a
  `custom`-provider source and rebinding it to a cloud provider (such as
  `copilot`), unset `model.base_url` and `model.api_mode` (`hermes -p <name>
  config unset model.base_url` and `model.api_mode`) — otherwise the inherited
  local `base_url` overrides the cloud provider's endpoint.
