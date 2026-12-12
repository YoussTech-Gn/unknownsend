# Working agreement

Read `README.md`, `docs/DESIGN.md` and the task in `docs/TASKS.md` before changing anything.

## Scope

- Work on one task at a time and stay inside its listed paths. A change outside them is a separate task.
- Do not edit another task's tests to make yours pass.

## Commands

```
gofmt -l .
go vet ./...
go test -race ./...
```

## Rules

- Branch and commit rules are in `CONTRIBUTING.md`.
- Do not merge placeholder implementations (functions that return nil without doing the work). Leave unfinished areas absent.
- Handle errors; do not discard them to make a test pass.
- State only what you ran. A pull request lists the commands and their results.
- Open questions in `docs/DESIGN.md` belong to the owner. Do not decide them in code.
