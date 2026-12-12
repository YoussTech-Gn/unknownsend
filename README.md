# sabar

A WhatsApp order workflow that stays honest after a crash. One inbound message starts one workflow, a retried order command has one business effect, and an outbound send whose outcome is uncertain is shown to staff instead of being sent again blindly.

Status: design. No behavior is implemented or verified yet.

## Three contracts

1. One inbound message starts one workflow.
2. A retried order command has one effect, because the receiving ledger stores the operation key and its outcome atomically with the mutation.
3. An outbound send has a recorded attempt and an observable status that can remain unknown. Provider acceptance and customer delivery are separate milestones; a local queue cannot settle either.

## Layout

| Path | Purpose |
| --- | --- |
| `internal/webhook` | receive, verify, deduplicate inbound messages |
| `internal/workflow` | persisted workflow state |
| `internal/dispatch` | outbound attempts and their status |
| `internal/inventory` | client for the daftar-sync inventory contract |
| `internal/staffview` | uncertain sends and order status for staff |

## Build

```
go test -race ./...
```
