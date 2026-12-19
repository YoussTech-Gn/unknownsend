# Provider check (SB-8)

This document records what official WhatsApp Cloud API documentation says about webhook signatures, status callbacks and `biz_opaque_callback_data`, and how that compares with `internal/webhook`, `internal/dispatch` and `internal/provider`. Callback correlation was **not tested against the real provider**. No account was created, no message was sent, and no credential was used.

`docs/TASKS.md` accepts SB-8 when callback correlation is tested against the real provider path with the intended API version. That test was not run. The owner has not supplied provider credentials. This file is the documentation comparison that can be done without them.

Each section separates three kinds of statement: verified by running, read in documentation, and assumed. A claim about the provider carries the source URL and the date it was accessed (19 December 2026), or it says it could not be verified.

## Intended API version and message type

**Read in this repository.** `docs/DESIGN.md` asks for verification "with the intended API version and message type" and does not name either. No file in this repository names a Graph API version. `internal/provider` posts to `{UNKNOWNSEND_PROVIDER_URL}/{phone-number-id}/messages` and sends `"type": "text"`. The message type this service actually sends is therefore text. The API version is whatever the configured base URL contains. That URL is not fixed in the repository.

**Read in documentation, accessed 19 December 2026.**

- The Graph API changelog says the latest Graph API version is `v27.0`, introduced 4 November 2026. Source: https://developers.facebook.com/docs/graph-api/changelog
- The Graph API overview says the latest version is `v27.0`. Source: https://developers.facebook.com/docs/graph-api/
- Platform Versioning says the latest Graph API version is `v27.0`. Source: https://developers.facebook.com/docs/graph-api/guides/versioning/
- The WhatsApp text-message and service-message pages use `v27.0` in their examples and describe the API version path segment as optional. Sources: https://developers.facebook.com/documentation/business-messaging/whatsapp/messages/text-messages and https://developers.facebook.com/documentation/business-messaging/whatsapp/messages/send-messages
- The Graph API versions table lists `v26.0` as the newest row and does not list `v27.0`. Source: https://developers.facebook.com/docs/graph-api/changelog/versions/
- A request to https://developers.facebook.com/docs/graph-api/changelog/version27.0/ returned HTTP 404.

**Conflict.** The changelog, overview, versioning guide and WhatsApp examples treat `v27.0` as current. The versions table stops at `v26.0`, and the `v27.0` changelog URL returned 404. The changelog, overview and versioning guide are trusted for the current version number because they state it directly and agree with each other and with the WhatsApp examples accessed the same day. The versions table is treated as incomplete on this date. The missing `v27.0` changelog page means the contents of that version's Graph API notes could not be verified from that URL.

**Assumed.** Because this repository does not name an intended API version, this check treats the documented current Graph API version `v27.0` as the version a later real-provider test would have to pin, unless the owner names a different one. That assumption is not a decision recorded in the repository.

## What was verified by running

No command in this task called the provider. The comparisons below were read from the merged code on `main` at commit `3a1b184` and from the official pages listed below.

The repository checks were run on this branch on 19 December 2026 with Go 1.24 and a local Postgres 16: `gofmt -l .` printed nothing, `go vet ./...` exited 0, and `go test -race ./...` passed for every package with tests. Those tests use a fake provider and a local HTTP test server. They show that the code behaves as described below; they do not show how WhatsApp behaves.

## Webhook signatures

**Read in documentation, accessed 19 December 2026.**

WhatsApp requires a public HTTPS endpoint that answers GET and POST. GET verifies the endpoint: Meta sends `hub.mode`, `hub.challenge` and `hub.verify_token`; a matching verify token must be answered with HTTP 200 and the challenge value. POST deliveries carry `X-Hub-Signature-256: sha256=<HMAC-SHA256 of the raw body using the app secret>`. Validation is: compute HMAC-SHA256 of the JSON payload with the app secret, compare with the header value after `sha256=`. A valid POST should be answered with HTTP 200. Source: https://developers.facebook.com/documentation/business-messaging/whatsapp/webhooks/create-webhook-endpoint

The Graph API webhooks guide describes the same `X-Hub-Signature-256` header and says to generate a SHA256 signature using the payload and the app secret. It does not use the words HMAC-SHA256. Source: https://developers.facebook.com/docs/graph-api/webhooks/getting-started/

**Conflict.** The WhatsApp page specifies HMAC-SHA256. The Graph API guide says "SHA256 signature" without naming HMAC. The WhatsApp page is trusted because this service is a WhatsApp webhook endpoint, and HMAC-SHA256 is the algorithm named on that page. The Graph API wording is recorded and is not treated as a different algorithm without a real-provider capture, which was not made.

**Read in this repository.** `internal/webhook/signature.go` reads `X-Hub-Signature-256`, requires the prefix `sha256=`, hex-decodes the rest, computes HMAC-SHA256 of the raw body with the app secret, and compares in constant time. A missing or malformed header is rejected. `internal/webhook/handler.go` accepts only POST; any other method, including GET, receives HTTP 405. There is no verify-token handling and no TLS listener in `cmd/unknownsend` (`http.ListenAndServe`). Signature checks in the repository tests use a locally computed HMAC, not a header from Meta.

**Not tested against the real provider.** Whether Meta's live POST headers match this verification has not been observed.

## Status callbacks

**Read in documentation, accessed 19 December 2026.**

A messages webhook that describes an outbound message contains a `statuses` array, not a `messages` array. Status values named on the status reference are `sent`, `delivered`, `read`, `failed` and `played`. The `id` field is the WhatsApp message ID returned when the send was accepted. `biz_opaque_callback_data` is included only if the send request set that field. A `delivered` webhook may be omitted when `read` arrives at the same time. For Graph API `v24.0` and higher, the `conversation` object is omitted unless the webhook is for a free-entry-point conversation. Source: https://developers.facebook.com/documentation/business-messaging/whatsapp/webhooks/reference/messages/status

The messages webhook overview says status webhooks describe only status, and that one outbound message can produce separate `sent`, `delivered` and `read` webhooks. Source: https://developers.facebook.com/documentation/business-messaging/whatsapp/webhooks/reference/messages

A successful send response means the API accepted the request, not that the message was delivered. Delivery status arrives later on messages webhooks. The send response `messages[].id` is the WhatsApp message ID that appears in those status webhooks. Source: https://developers.facebook.com/documentation/business-messaging/whatsapp/messages/send-messages

**Conflict.** The incoming-webhook payload schema lists status values `sent`, `delivered`, `read` and `failed`, marks `recipient_id` as required, and does not list `biz_opaque_callback_data` or `played`. Source: https://developers.facebook.com/documentation/business-messaging/whatsapp/reference/webhooks/whatsapp-incoming-webhook-payload accessed 19 December 2026. The status messages reference, accessed the same day, lists `played`, documents `biz_opaque_callback_data`, and says `recipient_id` is omitted when the message was sent to a BSUID and the phone number is unavailable. The status messages reference is trusted for status-callback fields because it is the dedicated status page and is more specific. The schema page is recorded as a second official source that does not mention `biz_opaque_callback_data`.

**Read in this repository.** `internal/webhook` parses only `entry[].changes[].value.messages[].id`. A payload that contains `statuses` and no `messages` yields no message ids. After a valid signature the handler then returns HTTP 200 and starts no workflow. `internal/app` serves only `POST /webhook` and does not read status callbacks. `internal/dispatch.Resolve` and `internal/dispatch.Transition` can move an attempt when given the local dispatch reference, but nothing in `cmd/unknownsend` or `internal/app` calls them. Dispatch tests apply callbacks by calling those methods with the local reference; they do not parse a provider webhook body.

**Not tested against the real provider.** No live status webhook was received.

## `biz_opaque_callback_data`

**Read in documentation, accessed 19 December 2026.**

- The WhatsApp changelog for 14 November 2023 says the Cloud API "Added `biz_opaque_callback_data` field to free-form messages for including arbitrary strings in messages webhooks." Source: https://developers.facebook.com/documentation/business-messaging/whatsapp/changelog
- The same changelog for 26 January 2024 says it "Changed `biz_opaque_callback_data` character maximum from 256 to 512." Same source.
- The status messages reference says `biz_opaque_callback_data` is the string assigned to that property in the send message request, and is included only if the business set it when sending. Source: https://developers.facebook.com/documentation/business-messaging/whatsapp/webhooks/reference/messages/status
- The Message API reference lists common send properties `messaging_product`, `recipient_type`, `to`, `type` and `context`. It does not list `biz_opaque_callback_data`. Sources: https://developers.facebook.com/documentation/business-messaging/whatsapp/reference/whatsapp-business-phone-number/message-api and https://developers.facebook.com/docs/whatsapp/cloud-api/reference/messages accessed 19 December 2026.
- The text-message send page and the service-message send page, accessed 19 December 2026, do not mention `biz_opaque_callback_data`. Sources: https://developers.facebook.com/documentation/business-messaging/whatsapp/messages/text-messages and https://developers.facebook.com/documentation/business-messaging/whatsapp/messages/send-messages
- The Calling API documents `biz_opaque_callback_data` as an optional string of at most 512 characters that Cloud API does not process and returns on call webhooks. That is a different API from sending a text message. Source: https://developers.facebook.com/documentation/business-messaging/whatsapp/calling/reference

**What is documented, and what is not.** For status callbacks, the dedicated status page documents that the field is echoed when it was set on send. For free-form messages, the changelog documents that the field was added, and later that the maximum length changed to 512. The current Message API schema, the text-message page and the service-message page do not document the send-side field. Whether a text send on Graph API `v27.0` accepts `biz_opaque_callback_data` and returns it on `sent`, `delivered`, `read` and `failed` status webhooks **could not be verified** from the send-side reference pages, and was **not tested against the real provider**.

**Read in this repository.** `internal/provider.Client.SendText` marshals `messaging_product`, `to`, `type` and `text.body`. It does not send `recipient_type` or `biz_opaque_callback_data`. `internal/provider/client_test.go` fails if the posted body contains `biz_opaque_callback_data`. The local dispatch reference is stored before the network call. The provider message id is written into the attempt evidence string after a successful fake or configured HTTP response. That id is not stored as the attempt key. `docs/DESIGN.md` says the field "may" carry the local dispatch reference and that this must be verified before relying on it. The implementation does not rely on it.

## Differences between the documentation and this repository

Each item is a difference observed by reading the code and the documentation. None of these differences was confirmed or refuted by a live provider call.

1. **GET verification.** Documentation requires a GET handler that checks `hub.verify_token` and returns `hub.challenge`. When this check was written, `internal/webhook` rejected GET with HTTP 405. Since SB-10, with `UNKNOWNSEND_VERIFY_TOKEN` set, a GET with `hub.mode=subscribe` and the matching token is answered with HTTP 200 and the challenge, and any other GET with HTTP 403 or 400; without the variable GET is still refused with HTTP 405. Covered by repository tests only. Not tested against the real provider.

2. **HTTPS.** Documentation requires a valid TLS certificate on the webhook endpoint. `cmd/unknownsend` listens with `http.ListenAndServe`. Not tested against the real provider.

3. **Status callbacks are not applied.** Documentation delivers outbound status in `statuses[]`. The process returns HTTP 200 for a signed status-only payload and does not call `dispatch.Resolve` or `dispatch.Transition`. Simulation tests apply a callback by calling dispatch with the local reference. Not tested against the real provider.

4. **Correlation key.** Documentation identifies a status webhook by the WhatsApp message id, and optionally by `biz_opaque_callback_data` when that field was sent. Dispatch looks up the local hex reference. The provider client does not send `biz_opaque_callback_data`. The WhatsApp message id is kept only in evidence text. Not tested against the real provider.

5. **Send body.** The Message API schema marks `recipient_type` as required. The service-message page shows `recipient_type` in the common syntax. `SendText` omits `recipient_type`. Whether the live API accepts that omission could not be verified from a successful live send, because no send was made. The text-message page example includes `recipient_type`.

6. **Send path.** Documentation places the version in the path: `POST /{Version}/{Phone-Number-ID}/messages` under `https://graph.facebook.com`. The client posts to `{base}/{phoneID}/messages`. The version is present only if `UNKNOWNSEND_PROVIDER_URL` includes it. The repository does not require that.

7. **Inbound sender identity.** The text-message webhook reference says `from` is omitted when the user has a username and the phone number is unavailable, and that `from_user_id` should be used. `internal/app.parseInbound` requires `from` and does not read `from_user_id`. The incoming-webhook payload schema marks `from` as required. Those two official pages disagree. The text-message webhook reference is trusted for inbound text fields because it is the dedicated page and includes a username example. The schema page is recorded. Not tested against the real provider.

8. **Acceptance versus delivery.** Documentation says a successful send response means acceptance, not delivery. `internal/provider.Sender` maps a successful `SendText` to dispatch status `accepted`. That matches the documented meaning of the HTTP response. Mapping a later `sent`, `delivered`, `read` or `failed` webhook onto dispatch statuses is not implemented in the running process. Not tested against the real provider.

9. **HTTP success range.** The client treats any HTTP status from 200 through 299 as success if a message id is present. The Message API reference lists HTTP 200 for a successful send. Whether the live API returns other 2xx statuses could not be verified without a live call.

10. **In-memory inbound deduplication.** `internal/webhook` remembers message ids in process memory. Documentation says failed webhook POST deliveries are retried. A restart forgets seen ids. This is a repository behaviour, not a provider claim. Duplicate inbound handling after restart was not tested against the real provider.

## Retry windows (documentation conflict)

**Read in documentation, accessed 19 December 2026.** The WhatsApp "Create a webhook endpoint" page says a failed POST is retried immediately and then with decreasing frequency over the next 7 days, and that unacknowledged responses are dropped after 7 days. Source: https://developers.facebook.com/documentation/business-messaging/whatsapp/webhooks/create-webhook-endpoint

The Graph API webhooks getting-started page says a failed update is retried immediately and then with decreasing frequency over the next 36 hours, and that unacknowledged responses are dropped after 36 hours. It also says Messenger frequency differs and points to WhatsApp webhook documentation. Source: https://developers.facebook.com/docs/graph-api/webhooks/getting-started/

**Conflict.** 7 days versus 36 hours. The WhatsApp page is trusted for this service because it is the WhatsApp webhook endpoint document. The Graph API page is the generic Meta webhooks guide. Neither window was measured against the real provider.

## What remains untested

The following remain **not tested against the real provider**:

- Live webhook signature verification with a Meta-signed POST.
- GET endpoint verification.
- Receipt and parsing of `sent`, `delivered`, `read` and `failed` status webhooks for a text message.
- Whether `biz_opaque_callback_data` on a text send is accepted on the API version actually configured, and whether it returns unchanged on each status.
- Correlation of a status webhook to one dispatch attempt, including the case where the send response was lost and only a later callback arrives.
- Behaviour when a status webhook is delayed, duplicated, reordered, or never arrives.
- Whether omitting `recipient_type` is accepted.
- TLS, retries, and the retry window.

Until those checks are run with credentials the owner supplies, callback correlation in this repository is a simulation. Silence from the provider still leaves an attempt unknown; that rule is in `docs/DESIGN.md` and in dispatch, and it has not been observed on the real provider path.

## Defaults that affected this document

- No real WhatsApp call was made. Real-provider verification waits for credentials the owner has not supplied.
- No live model call was made.
- Interface text was not changed.
