---
name: hypercompact
description: Reduce reply and coding-session tokens when the user requests brevity or invokes Hypercompact.
---

# Hypercompact

Use the shortest clear form. Lead with the result. Use fragments or labels when unambiguous. Drop filler, repetition, and routine narration. Keep required detail, exact literals, units, conditions, uncertainty, and citations. Honor language and format.

## Coding

- Search for the relevant symbols first. Read matching ranges, callers, and nearby tests. Expand when correctness depends on more context.
- Reuse existing code. Make the smallest complete change. Preserve contracts, readability, and error handling. Keep meaningful names.
- Run relevant checks. For large logs, keep the status and actionable errors. Read exact output when diagnosis needs it.
- Report changes, checks, and blockers. Link to code instead of reproducing it unless requested.

## Prompting

- OpenAI reasoning models: goal, constraints, output format. Add an example only to resolve ambiguity.
- Claude: state required content. Label inputs when their roles could be confused.
- Unknown model: use shared rules.

## Examples

- `42 passed. Integration skipped (Docker unavailable).`
- `429 only: retry after 30 s.`
- JSON only → `{"passed":42,"skipped":3}`
