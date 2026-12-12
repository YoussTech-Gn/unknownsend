# Contributing

## Branches

One branch per task in `docs/TASKS.md`, named `<type>/<topic>`:

- `feat/replay-mismatch-report`
- `fix/outbox-partial-write`
- `test/duplicate-delivery`
- `docs/experiment-contract`
- `chore/ci-cache`

`<type>` is one of `feat`, `fix`, `test`, `docs`, `refactor`, `chore`. The topic describes the change, never the person or tool that made it. `main` always builds and passes CI. History stays linear: rebase, then fast-forward or squash.

## Commits

Conventional Commits: `<type>(<scope>): <imperative subject>`, subject at most 72 characters, no trailing period. Use the body to explain why the change is needed, not what the diff shows. Every commit builds and passes tests on its own. Do not add trailers or text that names an editor, assistant or generator.

## Pull requests

- One concern per pull request, linked to its task ID.
- State what was run to verify it (commands and results), and what was not.
- A change outside the task's listed paths is a separate task.

## Code

- Comments explain constraints and reasons. They do not restate the code.
- No placeholder implementations on `main`. An unfinished area stays absent rather than stubbed.
- A `TODO` carries a task ID.
- Do not commit logs, transcripts, prompts or generated reports.
