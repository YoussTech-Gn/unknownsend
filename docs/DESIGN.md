# Design

## Goal

After a worker dies at any point around a send, the system never sends a duplicate automatically and never hides the uncertainty from staff.

## Decisions already taken

- Assign a durable dispatch reference before the external call.
- Statuses of an attempt: pending, accepted, delivered, failed, unknown. Unknown stays visible to staff with the order reference and the last evidence.
- No blind automatic resend of an uncertain attempt.
- Test crashes at three points: before sending, after provider acceptance but before the local receipt is stored, and after the receipt is stored. Also delay, duplicate and withhold status callbacks.

## To verify against the real provider

The provider's `biz_opaque_callback_data` field may carry the local dispatch reference into a status callback for supported message paths. Verify with the intended API version and message type before relying on it. A matching callback resolves one attempt; silence leaves the outcome open. Keep real-provider tests separate from simulated crash tests.

## Dependency

The inventory client is generated from the daftar-sync contract (DS-8). Until it exists, work against a copy of the contract file kept under `internal/inventory/testdata`.

## Open decision (owner)

What the bot may say to a customer before stock is confirmed. Under provisional orders it can acknowledge receipt of the request; it confirms stock only when the inventory policy gives a valid reservation across competing channels.
