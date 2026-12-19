# sabar

A WhatsApp order workflow that stays honest after a crash. One inbound message starts one workflow, a retried order command has one business effect, and an outbound send whose outcome is uncertain is shown to staff instead of being sent again blindly.

## What exists

| Path | Purpose |
| --- | --- |
| `cmd/sabar` | one process that reads configuration from the environment and serves `POST /webhook` |
| `internal/webhook` | verify `X-Hub-Signature-256`, answer the provider's GET verification, and drop a repeated inbound message id |
| `internal/workflow` | workflow state in Postgres |
| `internal/inventory` | client for the daftar-sync inventory contract |
| `internal/provider` | send a text message to the configured provider URL |
| `internal/dispatch` | outbound attempts and their status, stored in a file |
| `internal/app` | wire webhook, workflow, inventory and dispatch |
| `internal/staffview` | staff page for uncertain attempts |
| `docs/provider-check.md` | documentation comparison with the WhatsApp Cloud API; not a live provider test |
| `test/scenario` | last-bag scenario; skipped unless the `scenario` build tag is set |

The process serves only `/webhook`. `GET /webhook` answers the provider's endpoint verification when `SABAR_VERIFY_TOKEN` is set, and is rejected otherwise. There is no TLS listener. The staff view is a package with tests; `cmd/sabar` does not serve it.

An inbound text of the form `order <item> <quantity>` places an order through the inventory client. A received order is acknowledged with the English text in `internal/app/text.go`. A refused order sends no reply.

## How to run it

`go.mod` requires Go 1.24. Tests that touch workflow state need Postgres. When `SABAR_DATABASE_URL` is unset, those tests start a throwaway Postgres with Docker.

```
gofmt -l .
go vet ./...
go test -race ./...
```

`gofmt -l .` prints nothing when every Go file is formatted.

The service needs these variables: `SABAR_DATABASE_URL`, `SABAR_APP_SECRET`, `SABAR_INVENTORY_URL`, `SABAR_PROVIDER_URL`, `SABAR_PROVIDER_TOKEN`, `SABAR_PROVIDER_PHONE_ID`. `SABAR_VERIFY_TOKEN` is optional: it is the verify token entered in the provider's webhook settings, and without it the provider cannot verify the endpoint. `SABAR_LISTEN` defaults to `127.0.0.1:8080`. `SABAR_DISPATCH_PATH` defaults to `attempts.json`.

```
go run ./cmd/sabar
```

With those variables unset, the process exits 1 and logs `configuration is incomplete`.

A local start with dummy inventory and provider URLs, and no call to WhatsApp. It needs a Postgres that matches the database URL below; one way is a throwaway container:

```
docker run -d --rm --name sabar-readme-pg -p 5432:5432 \
  -e POSTGRES_USER=sabar -e POSTGRES_PASSWORD=sabar -e POSTGRES_DB=sabar postgres:16
```

Then start the service:

```
SABAR_LISTEN=127.0.0.1:18081 \
SABAR_DATABASE_URL=postgres://sabar:sabar@127.0.0.1:5432/sabar?sslmode=disable \
SABAR_APP_SECRET=readme-check-secret \
SABAR_INVENTORY_URL=http://127.0.0.1:9 \
SABAR_PROVIDER_URL=http://127.0.0.1:9 \
SABAR_PROVIDER_TOKEN=readme-check-token \
SABAR_PROVIDER_PHONE_ID=readme-check-phone \
SABAR_DISPATCH_PATH=/tmp/sabar-readme-attempts.json \
go run ./cmd/sabar
```

The process logged `listening` with that address. Then:

```
curl -sS http://127.0.0.1:18081/webhook
curl -sS -X POST http://127.0.0.1:18081/webhook -d '{}'
curl -sS http://127.0.0.1:18081/
```

`GET /webhook` answered HTTP 405 and `method not allowed`. The unsigned POST answered HTTP 401 and `invalid signature`. `/` answered HTTP 404. `docker stop sabar-readme-pg` removes the container.

The last-bag scenario is not part of `go test ./...`. It needs a daftar-sync server binary, Postgres, `python3` and the `scenario` build tag, as written in `test/scenario/doc.go`:

```
DAFTAR_SYNC_BIN=/path/to/daftar-sync/target/debug/server \
SABAR_DATABASE_URL=postgres://sabar:sabar@127.0.0.1:5432/sabar?sslmode=disable \
go test -race -count=1 -tags scenario ./test/scenario
```

Run on 19 December 2026 against daftar-sync `56445ac` and Postgres 16, `TestLastBag` passed. The `last-bag-scenario` CI job runs the same command against that daftar-sync commit. It is skipped while this repository is private, because the workflow token cannot read the private daftar-sync repository.

## Open limits

- Not tested against the real provider. `docs/provider-check.md` records a documentation comparison. Callback correlation, live signatures, and status webhooks from WhatsApp were not observed.
- `docs/TASKS.md` still accepts SB-8 only when callback correlation is tested against the real provider path. That test was not run. The owner has not supplied provider credentials.
- The repository does not name an intended Graph API version. The provider URL is configuration.
- `GET` webhook verification is tested in the repository only, not against the provider. Without `SABAR_VERIFY_TOKEN` only `POST` is accepted.
- The process listens with `http.ListenAndServe`. It does not terminate TLS.
- `internal/staffview` is not mounted by `cmd/sabar`.
- Dispatch attempts are stored in a file, not in Postgres.
- `docs/DESIGN.md` still lists an open owner decision: what the bot may say before stock is confirmed. The current reply text acknowledges the request and does not promise stock.
- The last-bag scenario runs in CI only once the repositories are public. While they are private it runs only by hand.

## Verification

Verified by running, on 19 December 2026, from this repository, with Go 1.24.13 and a local Postgres 16:

- `gofmt -l .` printed nothing and exited 0.
- `go vet ./...` exited 0.
- `go test -race ./...` exited 0. Packages with tests: `internal/app`, `internal/dispatch`, `internal/inventory`, `internal/provider`, `internal/staffview`, `internal/webhook`, `internal/workflow`. `cmd/sabar` and `test/scenario` reported no test files.
- `go run ./cmd/sabar` with the required variables unset exited 1 and logged `configuration is incomplete`.
- The local start and the three `curl` commands above produced the results listed under How to run it. The dummy token and secret were local check values, not provider credentials.

Read in the repository: the package list, `cmd/sabar/main.go`, `internal/app/config.go`, `internal/app/app.go`, `internal/webhook/handler.go`, `docs/DESIGN.md`, `docs/TASKS.md`, `docs/provider-check.md`, and `test/scenario/doc.go`.

Assumed: nothing outside this repository. No live WhatsApp call and no live model call was made.

## License

Copyright 2026 YoussTech-Gn.

Licensed under the Apache License, Version 2.0 ([LICENSE](LICENSE) or <https://www.apache.org/licenses/LICENSE-2.0>).

Unless you explicitly state otherwise, any contribution intentionally submitted for inclusion in this work, as defined in the Apache-2.0 license, shall be licensed as above, without any additional terms or conditions.
