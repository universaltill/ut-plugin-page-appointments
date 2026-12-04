# Review: cashier receipt picker (ut-docs#7267)

Date: 2026-12-04. Independent review (Opus 5.5; code by a Sonnet Dev agent).
Full record: ut-docs `code-reviews/2026-12-04-cashier-receipt-picker-7267.md`.

## What shipped

- `locales/en.json` `appt.cal.err.receipts_denied`: the denial names the
  plugin's own `view:sales` consent (any role sees it), not the sign-in.
- `src/calendar/desk.go`: `ErrReceiptsDenied` comment corrected (host
  refusal for missing consent/`views_used`, every role).
- Tests: cashier completes from the picker (stored `sale_ref`, actor
  `u-cash`); cashier still refused for unknown id, return and empty form;
  picker capped at 30 rows with no aggregate; every `sales.receipts.v1` call
  sends `days_ago: 0`; the denial notice for manager and cashier; the locale
  text.

## Findings

1. Minor, fixed: notice said "in the plugin's settings". The till's real
   path is Plugins page → plugin's Settings → Permissions → Grant
   `view:sales` (`GET /plugins/{id}/settings`, `plugin_management`, manager
   or admin). New text: "Receipts can't be looked up: this plugin's access
   to sales is off. A manager can grant view:sales under Plugins,
   Appointments, Settings, Permissions." `TestReceiptsDeniedNamesPluginConsent_7267`
   now checks the path; mutation-checked (the old text fails it).
2. Security: the picker (today, 30 rows, per-receipt time/number/total,
   returns dropped) is narrower than the till's `/journal`, which a cashier
   opens unconditionally; the manifest reads no aggregate sales view. OK.

## Extra verification

`scripts/verify.sh`: verify OK. Tester's mutation checks accepted.

## Verdict

Approve.

## Deferred

None.

Pre-flight: review record added; ut-docs contract updated; locale meta n/a
(no meta file/guard in this repo); README n/a (not stale); manifest
unchanged.
