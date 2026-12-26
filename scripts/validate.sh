#!/usr/bin/env bash
# Validates the page-plugin manifest: marketplace-required fields
# (id/name/semver/permissions/locales), ADR-0001 runtime, type page, and the
# rules of this plugin: the permission set is exactly the declared one, no
# net:* permission, the db block points at shipped migrations, the schedule
# and published event names carry the plugin id, every entry label and the
# retention reason are keys of locales/en.json, and the migrations are
# numbered 1..N; the online booking declarations (ut-docs#8637): the one
# cloud_records snapshot, its switch setting and the two cloud event hooks.
# The till itself re-validates all of it at install; the
# real-host test (scripts/realhost.sh) runs that validator.
set -euo pipefail
cd "$(dirname "$0")/.."
python3 - <<'PY'
import json, os, re, sys
m = json.load(open("manifest.json"))
errs = []
if not re.match(r'^[a-z0-9]+([.-][a-z0-9]+)*$', m.get("id","")): errs.append("bad id")
if not m.get("name"): errs.append("missing name")
if not re.match(r'^\d+\.\d+\.\d+', m.get("version","")): errs.append("bad version")
if not m.get("permissions"): errs.append("missing permissions")
if not m.get("locales"): errs.append("missing locales")
if m.get("runtime") not in ("none", "wasm"): errs.append("runtime must be 'none' or 'wasm' (ADR-0001)")
if m.get("runtime") == "wasm":
    ep = (m.get("entrypoint") or "").lstrip("./")
    if not ep.endswith(".wasm"): errs.append("wasm runtime needs a .wasm entrypoint")
    elif not os.path.isfile(ep): errs.append(f"module not found: {ep} (run scripts/build.sh)")
if m.get("device_arch") != "any": errs.append("device_arch must be 'any'")
# min_pos_version: universal-till v0.46.0, the first release with the
# snapshot upload, its delete at switch-off and the plugin event directive
# online booking needs (ut-docs#8637; v0.45.1 shipped without them); core compares parts numerically.
mpv = m.get("min_pos_version", "")
if not re.match(r'^\d+\.\d+\.\d+$', mpv) or tuple(int(x) for x in mpv.split(".")) < (0, 46, 0):
    errs.append("min_pos_version must be a version >= 0.46.0 (cloud snapshot upload and plugin event directive)")
if m.get("canonical_type") != "page": errs.append("canonical_type must be 'page'")
want = ["events:receive", "ui:page", "db:own", "schedule", "view:sales", "view:inventory", "view:shop", "view:users", "records:sync", "customers:pick", "cloud:records", "cloud:directive"]  # view:users: sign-in links (0.5.0+); customers:pick: booking customers (0.5.0+); cloud:*: online booking (0.6.0+)
if sorted(m.get("permissions", [])) != sorted(want): errs.append(f"permissions must be exactly {want}")
if any(str(p).startswith("net:") for p in m.get("permissions", [])): errs.append("no net:* permission")
if sorted(m.get("views_used", [])) != ["catalog.items.v1", "sales.receipts.v1", "shop.context.v2", "users.list.v1"]: errs.append("views_used mismatch")
if (m.get("records_forward") or {}) != {"snapshots": ["calendar"]}: errs.append("records_forward must be exactly snapshots [calendar] (design 7207)")
# Online booking (ut-docs#8637, ADR-0270): exactly one function snapshot,
# gated by the online_booking capability and the shop's own switch, which is
# a bool setting that is off by default. Feed P carries staff data and, since
# ut-docs#8692, the cloud's own booking ids of online visits cancelled on the
# till (client_ref, ADR-0267 section 4); never a client's name or contact
# (client is not declared). A wider declaration needs a new review.
want_cloud = {"snapshots": [{"name": "availability", "max_bytes": 262144, "purpose": "function", "personal": ["staff", "client_ref"],
                             "requires_cap": "online_booking", "requires_setting": "online_booking_enabled"}]}
if (m.get("cloud_records") or {}) != want_cloud: errs.append(f"cloud_records must be exactly {want_cloud}")
settings = {s.get("key"): s for s in m.get("settings", [])}
if sorted(settings) != ["online_booking_enabled", "online_booking_mode"]: errs.append("settings must be exactly online_booking_enabled and online_booking_mode")
sw = settings.get("online_booking_enabled") or {}
if sw.get("type") != "bool" or sw.get("default_value") is not False: errs.append("online_booking_enabled must be a bool setting, off by default")
mode = settings.get("online_booking_mode") or {}
if mode.get("type") != "choice" or mode.get("default_value") != "request" or [o.get("value") for o in mode.get("options", [])] != ["request", "instant", "pause"]:
    errs.append("online_booking_mode must be a choice of request (default), instant, pause")
pid = m.get("id", "")
for s in m.get("schedules", []):
    if not s.get("event", "").startswith(pid + "."): errs.append("schedule event must start with the plugin id")
    if s.get("every_s", 0) < 30: errs.append("schedule every_s < 30")
db = m.get("db") or {}
mig = db.get("migrations", "")
if not mig or mig.startswith("/") or ".." in mig: errs.append("db.migrations must be a relative dir inside the plugin")
ret = m.get("retention") or {}
if not isinstance(ret.get("keep_years"), int) or ret["keep_years"] < 0: errs.append("retention.keep_years must be an int >= 0")
en = json.load(open("locales/en.json"))
if ret.get("reason_key") not in en: errs.append("retention.reason_key is not a key of locales/en.json")
for st in m.get("settings", []):
    for key in [st.get("label"), st.get("help")] + [o.get("label") for o in st.get("options", [])]:
        if key not in en: errs.append(f"setting {st.get('key')}: {key!r} is not a key of locales/en.json")
for e in m.get("entries", []):
    if e.get("label") not in en: errs.append(f"entry {e.get('key')}: label {e.get('label')!r} is not a key of locales/en.json")
    if e.get("type") == "page" and not str(e.get("route", "")).startswith("/plugin/"): errs.append(f"page {e.get('key')}: route must start with /plugin/")
hooks = {h.get("event") for h in m.get("hooks", [])}
if not {"ui.view.ask", "ui.action.ask", "sale.completed"} <= hooks: errs.append("hooks must include ui.view.ask, ui.action.ask and sale.completed (checkout handoff, ut-docs#7115)")
for name in ("booking.created", "online.page", "availability.wanted", "booking.cancelled", "booking.move", "booking.move_undone"):
    if pid + "." + name not in hooks: errs.append(f"hooks must include {pid}.{name} (online booking, ut-docs#8637)")
if "customer.erased" not in hooks: errs.append("hooks must include customer.erased (booking customers lose their link on erasure, 0.9.0+)")
page_views = {e.get("view") for e in m.get("entries", []) if e.get("type") == "page"}
for e in m.get("entries", []):
    if e.get("type") == "button" and e.get("opens_view") not in page_views:
        errs.append(f"button {e.get('key')}: opens_view {e.get('opens_view')!r} is not the view of a page entry")
btn = [e for e in m.get("entries", []) if e.get("key") == "open-today"]
if not btn or btn[0].get("opens_view") != "appointments.till": errs.append("the overlay button must open appointments.till (suggestions are valid only in the overlay)")
files = sorted(f for f in os.listdir("src/store/migrations") if f.endswith(".sql"))
for i, f in enumerate(files, 1):
    if not f.startswith("%04d_" % i): errs.append(f"migrations must be numbered 1..N: {f}")
if errs:
    print("FAIL: " + "; ".join(errs)); sys.exit(1)
print(f"ok {m['id']} v{m['version']}")
PY
