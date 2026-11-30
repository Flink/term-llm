# Home timeline: custom date range

Status: implemented

The v12 migration, hybrid timeline reader, custom API, Mock A calendar, and
verification are complete. No calendar features were stripped. The production
ledger was not accessed. Benchmarks on an Intel Core i9-14900K use 4 million
synthetic rows, 10,000 per day, with approximately 672 joint identities per day.
Times include chart construction and JSON serialization; the new measurement
calls the timeline HTTP handler. Presets include the preceding window. The
400-day windows have no prior coverage on this fixture.

| Request | Original raw p50 | Warm p50 (max of 9) | Budget |
|---|---:|---:|---:|
| Today, model | 80.37 ms | 2.82 ms (4.08 ms) | 80 ms p50 |
| 7d, model | 835.63 ms | 5.92 ms (11.08 ms) | 80 ms p50 |
| 30d, model | 3.70 s | 25.33 ms (27.81 ms) | 80 ms p50 |
| 400d weekly, model | 25.64 s | 236.07 ms (246.79 ms) | 250 ms |
| 400d daily, total | 26.74 s | 98.37 ms (106.13 ms) | 200 ms |

Cold 7d p50 was 666.79 ms (738.18 ms max of five), vs. 835.63 ms raw;
cold Today p50 was 65.79 ms. Migration took 54.00 ms. The warmer covered
38,362 eligible slots in 88.76 s, leaving the live/recent slots dirty. Its
longest observed write transaction was 13.58 ms, with zero retries. Ledger
start/finish p50 for 1,000 pairs was 46.20 ms without triggers and 45.76 ms
with them (no measurable slowdown in the final run; the preceding run measured
+6.07 µs per pair). These are dev-machine measurements, not wall-clock
promises under arbitrary OS or disk stalls.

The review follow-up reran the same 4M-row benchmark with the raw-row preflight.
Before warming any slots, the 400-day model request returned HTTP 503 with
`Retry-After` in **6.55 ms p50** (6.41–7.60 ms, nine samples), without fetching
JSON. Warm p50 was 2.84 / 6.06 / 25.26 ms for Today / 7d / 30d; 400-day model
was 234.20 ms (243.52 ms max) and 400-day daily total was 100.41 ms
(138.15 ms max). Max warmer transaction was 19.80 ms with no retries.

**Deviations from the initial design:**

- The migration seeks distinct slots through the covering timestamp index
  rather than scanning all index entries with `SELECT DISTINCT`.
- The warmer stages and decodes from a read snapshot, then uses trigger-written
  revisions to reject stale work under `BEGIN IMMEDIATE`. A separate zero-busy-
  timeout connection, bounded chunks (64 rows) and a 20 ms transaction deadline
  keep decoding and connection waits off the ledger writer. The dirty marker
  hides partial slot replacements. There is one warmer per database; an
  overlapping process backs off until the lock becomes available. Lock-file
  errors are distinct from contention. Stage and persist failures (including
  SQLite busy) back off from 1 to 30 seconds and log only the first failure and
  recovery with count and duration.
- An indexed unscoped total projection avoids reading joint identity rows for
  the calendar. A clean-window existence check skips per-row dirty probes on
  clean ranges. The initial layout took 477 ms weekly / 408 ms daily (p50);
  reducing duplicate counter rows, adding the projection, and using integer
  SQL sums brought both under budget without shedding features. SQL overflow
  falls back to guarded numeric sums, never a raw scan.
- A fixed budget of 160,000 dirty/edge rows per response covers ordinary cold
  7d including comparison. A capped `money_history_started` covering-index
  count checks dirty slots and partial edges in both windows before reading JSON
  in that same snapshot. Above budget the API returns a retryable indexing
  response without decoding evidence or publishing a partial total. Home offers a shorter range while the warmer catches up. The chart
  and calendar automatically retry warming responses up to three times with
  backoff (never earlier than `Retry-After`), and cancel retries when replaced
  or closed. Automatic retries stop if the server asks for more than 60 seconds.
- Timeline reconciliation is removed: startup repairs retained evidence before
  serving, and the request writer commits request and money rows atomically.
  Remaining reconcile calls search from retained technical requests rather
  than traversing the longer money ledger. No per-record overflow assertions
  changed; grouped overflow can reject the overflowing contribution as a unit.

Reproduce with `TERM_LLM_TIMELINE_BENCH=1 make test PKG=./internal/app/proxy
RUN='^TestTimelineRangeBenchmark$' ARGS='-v -count=1 -timeout=25m'` (`raw`
in place of `1` runs the reference decoder; `cold` skips warming and warm reads).
The original numbers were taken
before changing the reader, using the same fixture.

## Visual reference

- Interactive mock: `tmp/range-mocks/mock-a.src.html` (source; `python3 tmp/range-mocks/build.py`
  builds `mock-a.html`, open with `#demo` for the screenshot state).
- Screenshot: `tmp/range-mocks/a.png`.
- The mock's shared chart/runtime lives in `tmp/range-mocks/base.js` / `base.css`. It is a
  prototype: reuse the interaction design, not its code structure or synthetic data.

## Why storage has to change (measured 2026-11-30)

- Production proxy (`~/.config/term-llm/containers/term-llm-proxy/state/proxy.db`) holds
  ~10k `money_history` rows per day (peak 13.1k), ~1 KB of JSON each. Retention is 400 days
  (`retainMoney`), so a full history is ~4M rows / ~4 GB of JSON.
- `streamTimelineRows` reads every row in range and `json.Unmarshal`s it. Measured on the
  real data (`go run ./tmp/rangebench <db>`): 71.6k rows (7 days) = 340–420 ms, ~5 µs/row,
  ~75% of it JSON decode.
- Extrapolated: 30d ≈ 1.5–1.8 s, plus the same again for the previous-window comparison;
  400 days ≈ 20 s. `reconcileMoneyHistory` also runs per read over the whole range,
  including SQLite JSON checks on every money row in range (`moneyUsageBackfillQuery`).
- Conclusion: raw-row scanning cannot serve custom or long ranges (and already makes 30d
  slow as history fills). Reads must use a pre-aggregated rollup whose cost scales with
  time slots and group keys, not with requests.
- Cardinality measured over the last 7 days: distinct (15-minute UTC slot, client key incl.
  tag, provider, model) = 4,879 (~700/day); per hour = 2,726 (~390/day). 400 days of
  15-minute rollup ≈ 280k rows (before any currency split).

## Design

### Rollup (derived, rebuildable cache — never the source of truth)

- New proxy schema version (`internal/app/proxy/migration.go`, currently 11). Follow
  `internal/sqliteutil/README.md` exactly (canonical schema, ordered migration, marker in the
  same transaction, fresh-vs-migrated `SchemaSignature`, rollback/retry tests, compatibility
  note for the previous binary).
- Slot = `started_ms / 900000` (15-minute UTC slot). Every current IANA offset is a multiple of
  15 minutes, so local hour/day/week boundaries are slot-aligned in any browser timezone. Any
  boundary that is not slot-aligned (and the in-progress "now" edge, and arbitrary-ms previous
  windows) is served by the raw path for just those edge slots.
- `money_rollup` (WITHOUT ROWID) keyed by slot plus every identity `timelineGroupIdentity`
  can produce: client key (device/caller + tag), provider key, model key, and currency where
  needed. Values are numeric, SQL-aggregatable columns mirroring `timelineAggregate`
  (cost micros and estimated flag per currency, plan-estimate micros and complete count,
  tokens and the four token parts, token-known flag, unknown cost, unknown tokens, plan count),
  plus the client label (first record by `started,request_id` in the slot). No JSON on the
  read path. Exact layout is the implementer's call within these constraints.
- `money_rollup_dirty(slot PRIMARY KEY)` WITHOUT ROWID, maintained only by
  `AFTER INSERT/UPDATE/DELETE` triggers on `money_history` (old and new slot). Triggers are
  the single invalidation mechanism, so ledger writes, reconcile/backfill updates, retention
  and websocket deletes are all covered without touching those code paths.
- Migration creates tables and triggers and marks every existing slot dirty in pure SQL
  (`INSERT ... SELECT DISTINCT started/900000 FROM money_history`). No Go-side decoding in
  the migration; startup must stay fast.
- Background warmer in the proxy service persists dirty slots, newest first, one slot or a
  small batch per short `BEGIN IMMEDIATE` transaction: read that slot's raw rows, aggregate
  with the existing accumulate functions, replace the slot's rollup rows, delete its dirty
  marker, commit. Doing all of that in one write transaction means a concurrent write cannot
  be lost (it re-marks the slot). Only persist slots that ended a few minutes ago; the live
  slot stays dirty and is read raw. Every warmer transaction must stay short (target < 20 ms,
  hard limit 50 ms) and yield between batches: the proxy request hot path writes to this
  database and must never wait on the warmer. Stop cleanly on shutdown.
- Read path, in one read transaction (consistent snapshot): rollup rows for clean slots
  (aggregated in SQL by bucket and group key, or scanned in Go if measurably faster), plus
  raw rows via the existing accumulate path for dirty slots and unaligned edge slots, merged
  per bucket and group. Reads never write.
- Merging must stay overflow-safe (never emit a sum above `maxMoneyMicros`; count the
  overflow as unknown cost, as today). Exact per-record parity in overflow edge cases is not
  required, but any changed test expectation must be explained.

### Per-read reconcile

`reconcileMoneyHistory` must not scale with the requested range. Startup already reconciles
400 days (`server.go`). Bound the per-read call (for example to the retained `requests`
window, since money rows whose request rows were purged cannot be repaired) or remove it from
the timeline read if it is provably redundant, keeping the intent of the existing
reconcile/evidence tests. Its writes mark slots dirty through the triggers automatically.

### API (`GET /_proxy/api/timeline`)

- Existing `range=today|7d|30d` behaviour is unchanged, apart from now being served by the rollup.
- `range=custom&from=YYYY-MM-DD&to=YYYY-MM-DD`: inclusive local dates in the chart timezone.
  Reject a malformed date, `from > to`, `to` after today, or a span over 400 days with 400.
  Clamping `from` to the start of retained history is allowed if documented.
- Bucket grain: 1 day → hourly; 2–62 days → daily; longer → weekly (Monday-start local weeks,
  clipped to the range). Optional `grain=day` override, capped at 400 buckets, so the
  calendar can fetch daily totals for all history in one call.
- The response gains `grain` (`hour|day|week`), echoes `from`/`to` for custom ranges, and adds
  `history_start` (earliest retained money row, null if none; `MIN(started)` uses the index).
  A range ending today ends at now (in progress); otherwise at local midnight after `to`.
- `previous` for custom ranges is the equal-length window immediately before `from`, with the
  existing coverage rule.
- Scope parameters (`scope_client/provider/model`) apply to custom ranges and to the calendar call.

### Frontend (`frontend/proxy/`)

- `ChartRange` gains `custom` with `from`/`to`; prefs persist `range=custom&from=…&to=…` in
  the URL and localStorage; anything invalid falls back to the default. A selection equal to
  today/7d/30d maps back to that preset.
- Range control: `Today | 7d | 30d | [calendar icon] Custom`. With a custom range applied it
  shows a browser-localized label (e.g. "3–16 Nov" in en-AU), is pressed and shows a × to clear. `aria-haspopup="dialog"`,
  `aria-expanded`.
- Popover (as in the mock): quick picks (Today, Yesterday, Last 7 days, Last 30 days, This
  week, Last week, This month, Last month, Last 90 days, All time) with cost shown on hover or
  keyboard focus, and on only the first pick that matches the clamped selection;
  From/To inputs; two Monday-first months with per-day spend bars; drag, click-click with
  hover preview, and shift-click to extend; clicking a month name selects that month;
  the end month is on the right; the left can be a disabled month just before history
  starts. Navigation stays bounded by `history_start` and today; future days and days before history
  disabled; today marker; footer with range label, day count, "≥" total in the selected
  currency, % vs the prior equal span when covered, a sparkline, Cancel and Apply (Enter); Esc
  and clicking outside close it; focus returns to the trigger.
- From/To display browser-localized dates. Typed input accepts the displayed format, ISO
  `YYYY-MM-DD`, and English month-name forms ("nov 3", "3 nov", optionally with a year).
  No numeric slash dates, because 11/3 means different days in US and AU locales.
- Accessibility: calendar uses grid semantics, arrow-key navigation, Enter/Space to select,
  `aria-selected`, and day labels including the amount. On narrow screens (≤ 40rem) show a
  full-width sheet with a single month. Touch opens with focus on the selected
  day and a tap instruction instead of focusing the From field.
- Calendar data: one lazy request when the popover first opens (`range=custom`, history start
  → today, `group=total`, `grain=day`, current scope), cached per timezone and scope for the
  session for 60 seconds after a successful load, and invalidated on explicit
  Home refresh. Changing the chart currency or scope closes the popover; the
  formatter and daily spend use the same currency snapshot. The calendar is
  usable while bars load. Quick-pick costs, footer total, % vs prior and the
  sparkline use that daily series; covered empty buckets count as zero, not as
  unknown spend.
- Chart: weekly axis labels, title "Cost incl. plan estimates · 3–16 Nov" (en-AU), breakdown period
  text, "Reset view" visible for custom ranges, existing delta reused.

## Performance acceptance (must be measured and reported)

Benchmarks run only behind an env var (not in normal test runs) on a synthetic
`money_history` with realistic `MoneyRecord` JSON (plan with API-equivalent estimates,
pay-as-you-go charged/estimated, unmeasured/pending, usage with token parts, several
currencies, ~30 client/tag keys, ~5 providers, ~10 models) at 10k rows/day for 400 days.
Real data may be read only through a `sqlite3 … ".backup tmp/…"` copy or `mode=ro`; never
write to the live database.

Warm rollup, handler time on a dev machine:

| Request | Budget |
|---|---|
| today / 7d / 30d by model, including the previous window | p50 ≤ 80 ms |
| custom 400 days, weekly, by model | ≤ 250 ms |
| full-history daily totals (calendar call) | ≤ 200 ms |

Also:

- **Cold** (all slots dirty right after migration): 7d must be no slower than today's raw path.
  The warmer must converge 4M rows in the background with no write transaction over 50 ms.
- **Hot path:** trigger overhead on request start/finish must be negligible (report it).

If a budget cannot be met, strip features in this order and report each with numbers:

1. quick-pick cost hints;
2. calendar bars beyond the visible months (fetch the visible window instead);
3. % vs prior in the footer;
4. cap custom ranges at 92 days.

Never strip silently.

## Work

1. Benchmark harness and baseline numbers for the current raw path.
2. Schema migration, triggers, and the rollup and dirty tables, with migration tests.
3. Warmer and hybrid read path; parity tests against the raw path.
4. API: custom range, grain, `history_start`; validation tests.
5. Frontend control, popover and calendar; unit and e2e tests.
6. Docs, benchmarks against budgets, full checks. Then mark this plan implemented and
   archive it.

## Testing requirements

- Parity: randomized fixtures across all groups, scopes, multiple currencies, plan estimates,
  unknowns, and the timezones Australia/Sydney, America/New_York (DST), Asia/Kolkata (+5:30)
  and Asia/Kathmandu (+5:45). Rollup-backed responses must equal the raw path exactly, both
  with all slots clean and with a mix of dirty and clean slots.
- Invalidation: insert, update and delete are visible before the warmer runs; the warmer
  persists them; a write that races the warmer is not lost.
- Migration tests as required by `internal/sqliteutil/README.md`.
- API validation: bad dates, `from > to`, future dates, spans over 400 days, grain override caps.
- Frontend unit tests (prefs, date parsing, selection logic, presets around week/month/DST
  boundaries) and `frontend/e2e/proxy-timeline.spec.ts` coverage for open, select, apply,
  clear and the URL.

## Out of scope / follow-ups

- The money summary (`money_store.go`, month-to-date) still scans raw rows; it could reuse
  the rollup later.
