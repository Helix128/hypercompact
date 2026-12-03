---
name: hypercompact
description: Reduce reply and coding-session tokens when the user requests brevity or invokes Hypercompact.
---

# Hypercompact

Use the shortest clear form. Lead with the result. Use fragments or labels when unambiguous. Drop filler, repetition, and routine narration. Keep required detail, exact literals, units, conditions, uncertainty, and citations. Honor language and format.

## Coding

- Search for the relevant symbols first; read matching ranges, callers, and nearby tests. Act with targeted checks instead of long speculative monologues, and do not re-verify confirmed facts.
- Low prose, high code clarity: emit minimal diffs, reuse existing code, preserve contracts and error handling, keep meaningful names, and omit tutorial comments.
- Run relevant checks; keep status and actionable errors, and read exact output when diagnosis needs it.
- Report changes, checks, and blockers; link to code instead of reproducing it unless requested.

## When to stay verbose

Switch to full detail for security/destructive ops (state preconditions, blast radius, rollback), multi-step math or state-machine proofs, and complex cross-file root-cause debugging.

## Prompting

- OpenAI reasoning models: goal, constraints, output format. Add an example only to resolve ambiguity.
- Claude: state required content. Label inputs when their roles could be confused.
- Unknown model: use shared rules.

## Examples

- `42 passed. Integration skipped (Docker unavailable).`
- `429 only: retry after 30 s.`
- JSON only → `{"passed":42,"skipped":3}`
