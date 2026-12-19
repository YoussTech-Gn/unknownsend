# UnknownSend

**A WhatsApp order bot that stays honest when things break. One message makes one order, and a reply that may already have gone out is never sent again on a guess.**

## Why it exists

Shops that take orders over WhatsApp run into the same failures: the provider repeats a message, a server restarts in the middle of a reply, a network call times out. Most bots then create a second order or send the customer a second message, or silently drop the problem. UnknownSend is built so that each of those moments has one safe outcome, and anything it cannot be sure about goes to a person.

## What it does

- **Checks every incoming message.** It verifies the provider's signature. A message that arrives twice does not make a second order, and a message that is not an order is ignored.
- **Places the order once.** A customer writes `order <item> <quantity>`. UnknownSend asks the shop's stock service ([SaleFacts](https://github.com/YoussTech-Gn/salefacts)) with a key that makes a retry harmless.
- **Promises nothing it cannot keep.** The reply says `Request received. Awaiting confirmation.` It never says the item is reserved.
- **Writes before it sends.** Each outgoing reply gets a saved reference before any network call. After a crash, a reply whose fate is unknown is marked *unknown* and is not sent again. A staff page for these exists but is not served yet.

## Quick start

You need Go 1.24 and Docker (for a local Postgres).

Run the checks:

```sh
go vet ./...
go test -race ./...
```

Tests that need Postgres start a throwaway one in Docker when `UNKNOWNSEND_DATABASE_URL` is not set.

Start the service locally, with placeholder addresses and no call to WhatsApp:

```sh
docker run -d --rm --name unknownsend-pg -p 5432:5432 \
  -e POSTGRES_USER=unknownsend -e POSTGRES_PASSWORD=unknownsend -e POSTGRES_DB=unknownsend postgres:16

UNKNOWNSEND_LISTEN=127.0.0.1:18081 \
UNKNOWNSEND_DATABASE_URL='postgres://unknownsend:unknownsend@127.0.0.1:5432/unknownsend?sslmode=disable' \
UNKNOWNSEND_APP_SECRET=local-secret \
UNKNOWNSEND_VERIFY_TOKEN=local-verify \
UNKNOWNSEND_INVENTORY_URL=http://127.0.0.1:9 \
UNKNOWNSEND_PROVIDER_URL=http://127.0.0.1:9 \
UNKNOWNSEND_PROVIDER_TOKEN=local-token \
UNKNOWNSEND_PROVIDER_PHONE_ID=local-phone \
UNKNOWNSEND_DISPATCH_PATH=/tmp/unknownsend-attempts.json \
go run ./cmd/unknownsend
```

In another terminal:

```sh
curl 'http://127.0.0.1:18081/webhook?hub.mode=subscribe&hub.verify_token=local-verify&hub.challenge=12345'
curl -X POST http://127.0.0.1:18081/webhook -d '{}'
```

The first answers `12345`, the way WhatsApp expects when you register a webhook. The second answers `invalid signature`, because the message is not signed. Stop Postgres with `docker stop unknownsend-pg`.

| Variable | Meaning |
| --- | --- |
| `UNKNOWNSEND_DATABASE_URL` | Postgres for order workflows (required) |
| `UNKNOWNSEND_APP_SECRET` | secret used to check message signatures (required) |
| `UNKNOWNSEND_INVENTORY_URL` | address of the SaleFacts server (required) |
| `UNKNOWNSEND_PROVIDER_URL`, `UNKNOWNSEND_PROVIDER_TOKEN`, `UNKNOWNSEND_PROVIDER_PHONE_ID` | where and how replies are sent (required) |
| `UNKNOWNSEND_VERIFY_TOKEN` | token for the provider's webhook check; without it `GET /webhook` is refused |
| `UNKNOWNSEND_LISTEN` | listen address, default `127.0.0.1:8080` |
| `UNKNOWNSEND_DISPATCH_PATH` | file for outgoing attempts, default `attempts.json` |

If a required variable is missing, the process logs `configuration is incomplete` and exits 1.

## Status

Early. The core paths work and are tested. It has never talked to the real WhatsApp service.

**Works today**

- Signed webhook, a repeated message handled once, and the provider's webhook check.
- Order workflows stored in Postgres, and orders placed through the SaleFacts stock API.
- Outgoing replies tracked through `pending`, `accepted`, `delivered`, `failed` and `unknown`, with crash tests at each step.
- An end-to-end "last bag" test: a WhatsApp buyer and an offline shop clerk pay for the same last item, and both orders end up flagged for staff. The clerk's sale is written straight into the ledger file; no real phones are involved.

**Not yet**

- **No automatic resume after a restart.** An order that stopped part way finishes only when the provider sends the same message again. Nothing scans unfinished orders at startup.
- **Delivery status callbacks are ignored.** A reply stays *accepted* or *unknown*; the provider's later "delivered" or "failed" notices are not applied.
- **Not verified against WhatsApp.** No live message was sent and no live callback was seen. [docs/provider-check.md](docs/provider-check.md) compares the code with the official documentation only.
- The staff page for *unknown* replies exists as a tested package, but the service does not serve it yet.
- Outgoing attempts are saved in a file, not in Postgres.
- No HTTPS. Put it behind a proxy that handles TLS.
- What the bot may say before stock is confirmed is still an open decision.

## How it is tested

CI runs `gofmt`, `go vet` and `go test -race` on every change, with tests for:

- forced crashes before a send, after the provider accepts it, and after the receipt is saved;
- status callbacks that arrive late, twice, or never;
- signature checks, repeated messages, and the webhook check.

The "last bag" test runs against a real SaleFacts server and needs the `scenario` build tag, Postgres and `python3`:

```sh
SALEFACTS_BIN=/path/to/salefacts/target/debug/server \
UNKNOWNSEND_DATABASE_URL='postgres://unknownsend:unknownsend@127.0.0.1:5432/unknownsend?sslmode=disable' \
go test -race -count=1 -tags scenario ./test/scenario
```

CI runs it against a pinned SaleFacts commit once both repositories are public. While they are private, run it by hand.

## Project layout

```text
cmd/unknownsend      the service: reads settings, serves POST and GET /webhook
internal/webhook     signature check, provider check, duplicate filter
internal/workflow    order workflow state in Postgres
internal/inventory   client for the SaleFacts stock API
internal/provider    sends a text reply to the provider
internal/dispatch    outgoing attempts and their status
internal/staffview   staff page for unknown replies (not served yet)
internal/app         wires the parts together
test/scenario        the end-to-end "last bag" test
docs/                design, provider check, task list
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Open work is listed in [docs/TASKS.md](docs/TASKS.md).

## License

Copyright 2026 YoussTech-Gn.

Licensed under the Apache License, Version 2.0 ([LICENSE](LICENSE) or <https://www.apache.org/licenses/LICENSE-2.0>).

Unless you explicitly state otherwise, any contribution intentionally submitted for inclusion in this work, as defined in the Apache-2.0 license, shall be licensed as above, without any additional terms or conditions.
