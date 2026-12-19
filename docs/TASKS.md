# Tasks

Each task lists the paths it may touch and how it is accepted.

## SB-1 Inbound webhook
Paths: `internal/webhook`
Accepted when: signatures are verified and the same message delivered five times starts one workflow.

## SB-2 Workflow state
Paths: `internal/workflow`
Accepted when: every transition is persisted in Postgres, and a restart resumes each workflow where it stopped.

## SB-3 Inventory client
Paths: `internal/inventory`
Accepted when: a retried reservation command produces one business effect against a test server built from the contract.

## SB-3b Align the inventory client with the SaleFacts contract
Paths: `internal/inventory`
Accepted when: `internal/inventory/testdata/openapi.yaml` is an exact copy of SaleFacts `contract/openapi.yaml` at a named commit, and the client's outcomes and requests match it.

## SB-4 Dispatch with durable reference
Paths: `internal/dispatch`
Accepted when: the reference is stored before any network call, and attempt status moves only along allowed transitions.

## SB-5 Crash and callback tests
Paths: `internal/dispatch` (tests only)
Accepted when: crashes at the three points never cause an automatic duplicate send, and delayed, duplicated or missing callbacks leave the attempt in a correct state.

## SB-5b Single send under overlap and restart
Paths: `internal/dispatch`, `go.mod`, `go.sum`
Accepted when: concurrent sends for one order, from one or several processes, reach the provider once; no attempt is lost when several workers share the attempts file; a pending attempt found after a restart becomes unknown with evidence; a delivered callback resolves an attempt whose receipt was lost.

## SB-6 Staff view
Paths: `internal/staffview`
Accepted when: an uncertain attempt appears with its order reference and last evidence, and no action resends it without a staff decision.

## SB-7 Last-bag scenario
Paths: `test/scenario`
Accepted when: a buyer requests the last unit while a disconnected clerk takes payment for it; payment, reservation and fulfillment appear separately and the bot's reply follows the chosen policy.

## SB-7b Run the last-bag scenario in CI
Paths: `.github/workflows/ci.yml`, `README.md`
Accepted when: a CI job builds the SaleFacts server at a pinned commit and runs `go test -tags scenario ./test/scenario` against Postgres, and the README says when that job is skipped.

## SB-8 Real provider check
Paths: `docs/provider-check.md`
Accepted when: the callback correlation is tested against the real provider path with the intended API version, and differences from the simulation are written down.

## SB-9 Service wiring and provider client
Paths: `cmd/unknownsend`, `internal/app`, `internal/provider`
Accepted when: one process receives a webhook, creates a workflow, places the order through the inventory client and sends the reply through dispatch, tested end to end against a fake provider and a fake inventory server; configuration comes from environment variables; no secret is logged.

## DOC-1 README reflects what exists
Paths: `README.md`
Accepted when: every command in it was run and works, every claim matches merged code, and open limits are listed.

## SB-10 Provider endpoint verification
Paths: `internal/webhook`, `internal/app`, `docs/provider-check.md`, `README.md`
Accepted when: with `UNKNOWNSEND_VERIFY_TOKEN` set, `GET /webhook` with `hub.mode=subscribe` and the matching `hub.verify_token` answers HTTP 200 with `hub.challenge` as plain text; any other GET answers a status other than 200 and echoes nothing; without the variable GET stays refused; the token is never logged; signed POST handling is unchanged.
