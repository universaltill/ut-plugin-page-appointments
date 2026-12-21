# src/checkout and src/logbook: what is built

Pure logic (slices #7115, #7116). `src/adapter` (`Checkout`, `Desk`) wires the
store, the outbox and the manual completion by receipt (no screen uses it
since the picker page went, 2026-12-16; over `sales.receipts.v1`) on the plugin's own
database (ut-docs#7208). Binding rules of appointment-v1.md section 6: no
deposit logic, no client name on the basket line or the receipt. Locale keys
are in `locales/en.json` (English only; Weblate translates).

The checkout handoff (ut-docs#7115) is on by default since 2026-12-16 (setting
`checkout_handoff`). The overlay view `appointments.till`
offers the basket lines (core seam `sell.overlay`, ut-docs#7206); the manifest
hook `sale.completed` is routed by `app.onSaleCompleted` to
`Processor.HandleSaleCompleted`.

| Function | State |
|---|---|
| `BuildLines` (basket line spec, ref `appt:<id>:<i>`, no price, quote is display only) | Done: used by the till overlay (`src/calendar/overlay.go`, `src/calendar/tillpay.go`). Core prices the line from the catalogue. |
| `ParseRef`, `HandleSaleCompleted` (match by ref and `ref_plugin`, complete once, two-step checked_in -> in_service -> completed) | Done: only lines whose `ref_plugin` is `PluginID` count; only `sale_type` `sale` counts (a return, a missing or an unknown type completes nothing, fail closed) and a partial sale (a service line removed) completes nothing; redelivery is a no-op. A ref to a row that was moved or resized after Add to basket completes the live row of its chain (`adapter.Checkout.Appointment`, final review 2026-12-21 S5). |
| `Processor.Store` (`Commit`: appointment, events, outbox) | Done: `adapter.Checkout`. The host has no transaction, so the three writes are ordered (state, events, outbox) and `Pending` rebuilds the outbox row of a completed appointment a crash left out. |
| `Processor.Flush`, `Publisher` (publish, mark only on code 0, republish on next event) | Done: runs on every event and on the schedule tick. |
| `BuildPayload`, `EventName` | Done (name pinned to manifest.json by a test). |
| `CompleteByReceipt`, `ReceiptChecker` (manual path, B2) | Built, no screen since 2026-12-16 (picker page removed by the owner): a lost `sale.completed`, the setting off, or a sale rung on a replica has no manual completion until the "Mark as paid already" card. |
| `logbook.Parse`, `Consumer.Handle`, `EntryID` | Waits for a logbook plugin repo (#3700) with linked mode (#3702): it owns `EntryStore` and `StaffDirectory`. This package moves there. |
| "unmapped says so" (`KeyUnmapped`) and the mapping screen | #7116 UI and #7113 persistence of `logbook_staff_ref`. |

v1 limits: completion by ref works for sales rung on the main till (a replica
ignores `sale.completed`; the ref is not part of the sale sync). `min_pos_version`
is set at release to the first stable till with #7206 and #2811.

Deposit display ("already paid, not a tender") is not built: it is #7117,
gated by the legal card.
