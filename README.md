# sabar

**A WhatsApp order bot that stays honest when things break. One message makes one order, and a reply that may already have gone out is never sent again on a guess.**

## Why it exists

Shops that take orders over WhatsApp run into the same failures: the provider repeats a message, a server restarts in the middle of a reply, a network call times out. Most bots then create a second order or send the customer a second message, or silently drop the problem. sabar is built so that each of those moments has one safe outcome, and anything it cannot be sure about goes to a person.

## What it does

- **Checks every incoming message.** It verifies the provider's signature and ignores a message id it has already seen.
- **Places the order once.** A customer writes `order <item> <quantity>`. sabar asks the shop's stock service ([daftar-sync](https://github.com/YoussTech-Gn/daftar-sync)) with a key that makes a retry harmless.
- **Promises nothing it cannot keep.** The reply says `Request received. Awaiting confirmation.` It never says the item is reserved.
- **Writes before it sends.** Each outgoing reply gets a saved reference before any network call. After a crash, a reply whose fate is unknown is marked *unknown* for staff, not sent again.

## Quick start

You need Go 1.24 and Docker (for a local Postgres).

Run the checks:

```sh
go vet ./...
go test -race ./...
```

Tests that need Postgres start a throwaway one in Docker when `SABAR_DATABASE_URL` is not set.

Start the service locally, with placeholder addresses and no call to WhatsApp:

```sh
docker run -d --rm --name sabar-pg -p 5432:5432 \
  -e POSTGRES_USER=sabar -e POSTGRES_PASSWORD=sabar -e POSTGRES_DB=sabar postgres:16

SABAR_LISTEN=127.0.0.1:18081 \
SABAR_DATABASE_URL='postgres://sabar:sabar@127.0.0.1:5432/sabar?sslmode=disable' \
SABAR_APP_SECRET=local-secret \
SABAR_VERIFY_TOKEN=local-verify \
SABAR_INVENTORY_URL=http://127.0.0.1:9 \
SABAR_PROVIDER_URL=http://127.0.0.1:9 \
SABAR_PROVIDER_TOKEN=local-token \
SABAR_PROVIDER_PHONE_ID=local-phone \
SABAR_DISPATCH_PATH=/tmp/sabar-attempts.json \
go run ./cmd/sabar
```

In another terminal:

```sh
curl 'http://127.0.0.1:18081/webhook?hub.mode=subscribe&hub.verify_token=local-verify&hub.challenge=12345'
curl -X POST http://127.0.0.1:18081/webhook -d '{}'
```

The first answers `12345`, the way WhatsApp expects when you register a webhook. The second answers `invalid signature`, because the message is not signed. Stop Postgres with `docker stop sabar-pg`.

| Variable | Meaning |
| --- | --- |
| `SABAR_DATABASE_URL` | Postgres for order workflows (required) |
| `SABAR_APP_SECRET` | secret used to check message signatures (required) |
| `SABAR_INVENTORY_URL` | address of the daftar-sync server (required) |
| `SABAR_PROVIDER_URL`, `SABAR_PROVIDER_TOKEN`, `SABAR_PROVIDER_PHONE_ID` | where and how replies are sent (required) |
| `SABAR_VERIFY_TOKEN` | token for the provider's webhook check; without it `GET /webhook` is refused |
| `SABAR_LISTEN` | listen address, default `127.0.0.1:8080` |
| `SABAR_DISPATCH_PATH` | file for outgoing attempts, default `attempts.json` |

If a required variable is missing, the process logs `configuration is incomplete` and exits 1.

## Status

Early. The core paths work and are tested. It has never talked to the real WhatsApp service.

**Works today**

- Signed webhook, duplicate message filter, and the provider's webhook check.
- Order workflows stored in Postgres, and orders placed through the daftar-sync stock API.
- Outgoing replies tracked through `pending`, `accepted`, `delivered`, `failed` and `unknown`, with crash tests at each step.
- An end-to-end "last bag" test: a WhatsApp buyer and an offline shop clerk pay for the same last item, and both orders end up flagged for staff.

**Not yet**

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

The "last bag" test runs against a real daftar-sync server and needs the `scenario` build tag, Postgres and `python3`:

```sh
DAFTAR_SYNC_BIN=/path/to/daftar-sync/target/debug/server \
SABAR_DATABASE_URL='postgres://sabar:sabar@127.0.0.1:5432/sabar?sslmode=disable' \
go test -race -count=1 -tags scenario ./test/scenario
```

CI runs it against a pinned daftar-sync commit once both repositories are public. While they are private, run it by hand.

## Project layout

```text
cmd/sabar            the service: reads settings, serves POST and GET /webhook
internal/webhook     signature check, provider check, duplicate filter
internal/workflow    order workflow state in Postgres
internal/inventory   client for the daftar-sync stock API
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
