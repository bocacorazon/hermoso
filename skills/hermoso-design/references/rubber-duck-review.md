# Rubber-Duck Review — Independent Critique of a Design Document

When the user asks for an independent review of a design document, get a
rubber duck from a cloud model that is not top tier (the user's stated
preference for review tasks — avoid top-tier models unless told otherwise),
then triage the findings before applying any of them.

## Procedure

1. Pass the full document text inline with a critique brief and run the review
   non-interactively from the repo root:

   ```sh
   copilot --model <model> --silent -p "<critique brief>

   <full design document text>"
   ```

2. The brief asks for: internal contradictions; under-specified mechanics that
   would block or confuse an implementer; failure modes / edge cases not
   covered; anything that fights the stated principles. Required output: a
   numbered list ranked by severity (1–3 sentences each) plus a one-paragraph
   overall verdict. "Be blunt; do not praise."

3. Triage every finding against the actual codebase (read/search the source)
   before editing the document.

4. Apply accepted findings as in-place edits to the document; report rejected
   findings and why.

## Pitfalls

- The reviewer model misreads code — verify each claim against the source
  before acting on it. A finding that contradicts the code is rejected, not
  applied.
- There is no model-listing command. Probe candidate models with a one-word
  prompt first. An unavailable model prints `Execution failed: Model "X" is
  not available.` while still exiting 0 — judge availability by output text,
  not exit code.
- Fold accepted critiques into the document as in-place edits; do not append a
  changelog section — the document should read as if the gaps were never there.
