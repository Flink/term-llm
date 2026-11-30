# Active time in the web Activity sheet

Status: in-progress

Note: Phases 1a (no `ask_user` for model-spawned subagents), 2 (serve
stopwatch, durable timing, activity API) and 3 (Activity sheet) are
implemented. Phase 1b (delete the legacy delegated-question bridge, one release
later) and TUI timing parity remain. Plan revised after review by astra and
fable; implementation reviewed by astra and neon over two rounds, then by an
adversarial pass (fable) that drove a real server and browser. That pass fixed
the turn anchor for ordinary messages, which take `streamResponses` rather than
the branch-only `streamUIResponses`. Supersedes stage ASK of
`plans/subagent-drilldown-and-steering.md` (subagents asking the user).

## Problem

The Activity sheet shows what a chat and its subagents did, but not how long
they worked. Wall-clock time misleads: it includes time spent waiting for the
user and, for the chat, idle hours between turns. Transparency (PHILOSOPHY.md
§3) wants "how long did the agent work", beside the tokens the sheet shows.

The sheet also ignores theme tokens: `frontend/src/components/activity.css`
hard-codes 27 colour literals (white sheet, fixed greys and state colours) with
no dark override, and `ActivityMeter.tsx` sets the idle robot to `#8a919a`
inline. That violates §5 (neutral default, restyled through tokens).

## Definitions

- **Run**: one response run (`responseRun` in memory, one
  `serve_response_lifecycle` row). Started by `startResponseRun`, which has
  callers that are not user turns: agent wakes (`serve_agent_wake.go:149`),
  steering rush (`serve_steering_rush.go:267`), jobs notices
  (`serve_jobs_v2_notify.go:85`), skill admission
  (`serve_skills_admission.go:57`), live delegation
  (`serve_live_delegation_run.go:33`), reload (`serve_run_reload.go:323`) and
  child runs (`serve_child_runs.go:213`).
- **Turn**: what the user sees as one reply. It begins with a user-initiated run
  (`serve_ui_stream.go:54` carrying user input) and includes every run that
  follows until the next user-initiated run (wakes, rushes, notices).
- **Blocked**: a run has at least one pending interaction counted by
  `interactionStateLocked` (`ask_user` and every approval kind). Overlapping
  prompts form one interval (union, not sum).
- **Active time of a run**: time the run was executing and not blocked,
  measured with Go's monotonic clock. Downtime is never active.
- **Chat active total**: sum of active time of every timed run of the session.
- **This turn's active time**: chat active total minus the total recorded when
  the current turn began.
- **Subagent active total**: the same total on the child session, so
  `continue_agent` resumptions add up.
- Waiting on subagents (`spawn_agent` wait, `wait_agent`) is active for the
  parent. Approvals decided by auto mode never become pending interactions and
  count as active.

## Display

Approved mock: `tmp/activity-time-mock.html` (screenshots
`tmp/activity-time-{replying,paused,idle}.png`).

Quiet layout. Each row gains a right-hand time column: active time on top,
context underneath, tabular numerals, aligned between the chat row and other
rows (the chat row reserves the chevron's width). Row subtitles keep today's
`model · tokens`; only the elapsed time moves into the column.

| Row / state | Top line | Second line |
|---|---|---|
| Chat, turn running | this turn's active time, live, `--text` | `<total> total`, live |
| Chat, blocked on the user | this turn's active time, stopped, `--text` | `waiting for you`, `--accent-amber` |
| Chat, idle | chat active total | `total · N turns` |
| Chat, no timing data | no time column | — |
| Subagent, running | its active total, live, `--text` | `since HH:MM` (current run start) |
| Subagent, blocked | stopped, `--text` | `needs approval`, `--accent-amber` |
| Subagent, finished | its active total | relative end time |
| Subagent, no timing data | `~` wall time only when `approximate_times`, else wall time as today | relative end time |
| Job | wall time (jobs are not ours to pause), live while running | relative end time |

- **Grouping.** With a turn anchor (below): **This turn** (**Last turn** when
  idle) holds subagents that are live or ended at or after the turn began;
  **Earlier** holds the rest, 3 rows then "Show N more" (focus moves to the
  first revealed row). Jobs keep their own section after Earlier, with the same
  membership rule. Without an anchor, one "Subagents" section as today.
- Without a turn anchor, a live chat shows its active total instead of a turn
  duration. Omit the second-line total when it formats the same as the turn
  duration, and don't repeat equivalent spoken durations.
- Relative times: `just now`, `Nm ago`, `Nh ago`, then a date past 24 h.
  Recomputed on every render; the sheet re-renders on each poll and on the
  1 s tick while a displayed clock advances. Clamp a negative live delta
  (clock skew) to 0 without subtracting from recorded work.
- Header robot unchanged in shape; idle colour `var(--text-muted)` in CSS.
- Accessibility: the visible time is `aria-hidden`; each row carries a
  `.visually-hidden` sentence (existing pattern, `ActivitySheet.tsx:180`), e.g.
  "4 minutes of work, 9 minutes total". Spoken live values round to the minute
  so a focused row is not re-announced every second.

### Colour rules

Only tokens from `styles/base/tokens.css`; no literals in `activity.css`,
`ActivitySheet.tsx`, `ActivityMeter.tsx`, `ActivityJobDetailView.tsx`.

- Colour encodes state only, on the state icon: running `--accent-blue`,
  needs you `--accent-amber`, done `--accent-green`, failed `--danger`.
  "Waiting for you" / "needs approval" text is `--accent-amber`.
- Times are `--text` whether live or finished, matching the transcript;
  the spinning icon marks a live clock. Other text `--text-muted`.
- Sheet `--surface`; hover and icon chip `--surface-2`; hairlines `--border`;
  chip outline `--border-strong`; shadow `--shadow-strong`; focus ring
  `--state-current-border`.
- Secondary task text: `color-mix(in oklab, var(--text) 78%, var(--surface))`.

## Design

### 1. Remove `ask_user` from model-delegated runs

Subagents report ambiguity to the parent in their result instead of asking the
user. Independent of the timing work; ships first.

**1a. Stop offering the tool (release N).**

- Production child tools are built in `cmdRunner.Run` (`runner.go` ~333-400)
  via `newServeEngineWithToolsMode` → `SessionSettings.SetupToolManager`,
  which registers tools with the engine before returning (`session.go:463`).
  `SpawnAgentRunner.setupAgentToolsWithBudget` is a test-only path
  (`spawn_runner.go:866-873`) and is not the place.
- Add `SessionSettings.ExcludeTools []string`, honoured by `SetupToolManager`
  before registration (works for explicit lists and `all`). Set it to
  `ask_user` in `cmdRunner.Run` when `req.IsSubagent` and the run was spawned
  by a model (`spawn_agent` at any depth). See decision 1 for skill runs.
- Add one sentence to the delegated-run instructions: questions for the user go
  in the final result.
- Test through `spawn_agent` with `mockprovider`: the child's provider request
  has no `ask_user` tool spec; the parent's request still has it; works when
  the agent's tool list is `all`.

**1b. Delete the bridge (release N+1).** Kept one release so a reload with an
outstanding delegated prompt still resolves (PHILOSOPHY §2). Add that reload
test in 1a; delete in 1b:

- `childRunHandle.AskUser`, `AskUserAvailable`, `publishAskUserPrompt`,
  `pendingAsks` and the `subagent_question*` publishes
  (`serve_child_runs.go` ~58, 313-401, 484, 494).
- `spawnRunSink.AskUser`/`AskUserAvailable` (`spawn_runner.go` ~753-765);
  `childRunSession.AskUser`/`AskUserAvailable` (`child_run_observer.go:28-29`);
  the gate in `runner.go:451-455` and `run/types.go` ~183-195 if unused.
- `serveAskUserOrigin`, `prepareAskUserFrom`, origin parts of `aliasAskUser`,
  qualified `child:call` ids (`serve_ask_user.go`; grep
  `serve_ask_user_handler.go` and `stores/interaction-store.ts`).
- `ChildRunProjection.PendingAsks` (`sessionactivity/types.go:38`) and its use
  (`serve_children.go:246-253`); `make api-types`.
- Frontend: `AskUserOrigin`, `AskUserPrompt.origin` (`domain/types.ts`), origin
  parsing (`domain/response.ts`), delegated wording (`Modals.tsx` ~193-196),
  `child.pending_asks` (`session-activity.ts:154`).
- Tests and fixtures: delegated cases in `serve_ask_user_test.go`,
  `response.test.ts`, `session-activity.test.ts:77`,
  `ActivityMeter.test.tsx:163`.
- Update the note in `plans/subagent-drilldown-and-steering.md`.

### 2. Stopwatch on the run (in memory)

Fields on `responseRun`, guarded by `r.mu`:

- `activeMs int64`, `activeAnchor time.Time` (monotonic), `activeAsOf int64`
  (wall ms, for the browser), `blocked bool`.
- `activeSeq int64`, incremented on every fold (orders checkpoints).
- `timed bool` — set at admission by hosts that track time.
- `frozen *activeSample` — the terminal sample.

One helper, `foldActiveLocked(now)`: if not blocked, add `now.Sub(anchor)`;
set `anchor`, `activeAsOf`; recompute `blocked` from `r.recoveryEvents`;
`activeSeq++`. Called unconditionally (not from the optional projection
callback, `serve_response_run_stream.go:929-933`) after
`applyRecoveryEventLocked`, in `resolvePendingInteractionsLocked`, and in
`resolveRecoveryEvent` (`serve_response_run_recovery.go` ~77-117, 621-646).

**Terminal sample.** At terminalization, before pending interactions are
cleared, fold once and store `frozen`. Every terminal write attempt (including
retries) reuses `frozen`; time spent writing is never counted.

`activeMs`, `activeAsOf` and `blocked` change only at folds, so readers see
values that are stable between transitions.

### 3. Durable state

Migration 76 (`internal/sqliteutil/README.md`; `ColumnExists` + `ALTER TABLE
ADD COLUMN`; update canonical schema and target version):

- `serve_response_lifecycle.active_ms INTEGER` (NULL = untimed run)
- `serve_response_lifecycle.active_seq INTEGER NOT NULL DEFAULT 0`
- `sessions.active_ms INTEGER NOT NULL DEFAULT 0`
- `sessions.active_turns INTEGER NOT NULL DEFAULT 0`
- `sessions.turn_started_at INTEGER` (unix ms; NULL = no anchor)
- `sessions.turn_active_base_ms INTEGER NOT NULL DEFAULT 0`

Writes, all on existing statements or transactions:

- **Admission.** Timed hosts write `active_ms = 0`, `active_seq = 0`, so a run
  that dies before its first renewal is still timed. Untimed hosts (TUI until
  §6) leave `active_ms` NULL. For a user-initiated run, the same admission also
  sets `sessions.turn_started_at = now`, `turn_active_base_ms =
  sessions.active_ms`, `active_turns = active_turns + 1` (timed hosts only).
- **Lease renewal** (`serve_response_run_manager.go` ~510-552). The sweep
  already snapshots each run under `run.mu` (`TryLock`). Take the timing sample
  there too: `currentActiveMs(now)` and `activeSeq`. `RenewResponseRunLease`
  gains an optional checkpoint and writes it only if newer:
  `active_ms = CASE WHEN ? > active_seq THEN ? ELSE active_ms END`, same for
  `active_seq`. A stale sample still renews the lease but never overwrites
  newer timing. The interaction projection does not carry timing (one writer
  keeps ordering simple).
- **Finalize** (`FinalizeResponseRun`, one transaction, fenced on
  `state='running'` and ownership). Writes `frozen` into the row and, when the
  row is timed, `UPDATE sessions SET active_ms = active_ms + ?` in the same
  transaction. The fence makes the credit exactly-once.
- **Orphan recovery** (`RecoverExpiredResponseRuns`, transactional and fenced
  on `state='running'`). When timed, adds the row's last checkpointed
  `active_ms`. Recovery credits work up to the last successful checkpoint
  (normally within one 10 s sweep; renewals can be skipped or fail, so this is
  not a hard bound). It never uses `updated_at`, which recovery overwrites and
  other writes bump.
- **Clean handover** (SIGUSR2; `serve_run_reload.go` ~183-333,
  `restoreWebRun`). Fold at the suspension boundary and serialize `activeMs`,
  `activeSeq` and `timed` in the continuation. On restore, re-anchor at now
  and recompute `blocked`. A continuation from an older binary without timing
  seeds from the lifecycle row's checkpoint. A failed restore falls to orphan
  recovery, which credits the checkpoint. Exactly one credit either way.

Branches start at zero: branch creation (`branchtree/sql.go:30,52`) must not
copy the timing columns. Snapshot/metadata saves must not reset them
(`serve_runtime.go:1150-1151`). In-turn compaction is part of its run; manual
compaction (`serve_compaction_handler.go` ~39-85) is not a user turn.

Child runs get their own lifecycle rows (`serve_child_runs.go:213` →
`startResponseRun`), so subagent totals land on the child's `sessions.active_ms`
with no extra code. Lifecycle rows are pruned 30 days after they end
(`attention.go:513-519`); the totals live on `sessions`.

### 4. API

`SessionActivityResponse` (`sessionactivity/activity.go`), from the scoped
session row already loaded by `Store.Get`, plus the live run:

```
active?: {
  total_ms, turns,              // credited totals (sessions row)
  turn_started_at?, turn_base_ms,
  live?: { active_ms, active_as_of, blocked }   // one uncredited run sample
}
```

`ChildRunProjection` (`sessionactivity/types.go`): `active_ms`, plus `live?`
with the same shape. `List` returns `SessionSummary`; add the columns to the
list query and mapping. `Get` and `List` round-trip tests.

**No double counting.** Read the session row first, then the run under `r.mu`.
Include `live` only while the run has not started terminal crediting (set a
`crediting` flag under `r.mu` when `frozen` is taken, before the finalize
transaction). Worst case: one poll undercounts by the run's time; never
counted twice. The browser shows `total_ms + live.active_ms + (blocked ? 0 :
now - active_as_of)`; this turn = that minus `turn_base_ms`.

Absent `active` (untimed history) is distinct from `0`; generated types must
keep fields optional, not defaulted.

**ETag.** The body hash (`activity.go` ~93-104) covers metrics, cells, agents,
jobs and availability; those change for their own reasons. The guarantee is
narrower: the stopwatch alone never changes the body between transitions.

`make api-types` after the Go changes (`internal/tsgen/generate.go`).

### 5. Frontend

- `domain/session-activity.ts`: `activeDuration(row, now)`, grouping,
  fallbacks, relative-time formatting.
- `ActivitySheet.tsx`: time column, sections, "Show N more", and hidden spoken
  text. Keep the existing single `now` state and 1 s ticker
  (`ActivitySheet.tsx` ~96-106), active while a displayed clock advances;
  the list is capped at 100 agents.
- `activity.css`: every literal replaced per the colour rules.
  `ActivityMeter.tsx`: drop the inline colour.

### 6. TUI parity (follow-up)

The TUI admits, renews and finalizes lifecycle rows (`turn_lease.go` ~65-205)
but tracks no interaction state. Until it times blocked intervals around its
own `ask_user`/approval UI, it admits untimed (`active_ms` NULL), so its turns
add nothing to totals or `active_turns`. Totals stay honest: fewer turns
counted, never wait time. `term-llm ask` and Telegram are untimed.

## Performance

- Totals are O(1) columns on rows the endpoint already reads; no aggregation
  over `messages`.
- No new periodic writes: checkpoints ride the 10 s lease renewal; credits ride
  finalize and recovery transactions; anchors ride admission.
- The stopwatch does not churn the activity ETag.
- Browser work: one re-render per second only while the sheet is open, the tab
  visible and something live.
- Unchanged existing cost: one `GetMessages` per child for task summaries.

## Phases

1. 1a: strip `ask_user` from delegated runs; reload test for an outstanding
   delegated prompt.
2. Stopwatch, migration, admission/renewal/finalize/recovery/handover writes,
   API. Additive fields.
3. Frontend, including the token restyle.
4. 1b: delete the bridge (next release).
5. TUI parity.

## Tests

- Stopwatch: single prompt; overlapping prompts resolved in both orders;
  approval and `ask_user` both pause; bulk resolve; projection store
  unavailable (folding still happens); cancel and timeout while blocked;
  terminal retry reuses the frozen sample; monotonic clock (fake clock).
- Store: migration 76 on fixtures including a running untimed row; admission
  timed vs untimed; renewal with a stale sample after a newer one (both write
  orders, then immediate recovery); finalize credits once and a racing
  recovery adds nothing; untimed rows credit nothing; branch starts at zero;
  metadata save keeps totals; `Get`/`List` round-trip.
- Serve: death before first renewal is still credited; clean handover,
  aborted handover and failed restore each credit once with the same response
  ID; old continuation without timing; wake and rush runs add time but not
  turns and keep the turn anchor; child active total in `ChildRunProjection`;
  finalization between session read and run read never double counts (chat and
  child); ETag unchanged across a clock advance and a successful renewal, then
  changed by a non-timing input.
- Child approvals: establish which run's pending set a child approval lands on
  (children chain to the parent approval manager, `spawn_runner.go:893-897`,
  `runner.go:392-395`) and assert decision 2.
- Frontend: each table row of the display spec; ticking with fake timers;
  grouping incl. no-anchor fallback and jobs; absent vs zero timing; hidden
  spoken text; no colour literals in activity files; idle meter colour.
- `frontend/e2e/chat.spec.ts` activity spec (~2107-2156): extend the mocked
  payload and assert the time column.

Checks: `make check-changed`, `make complexity`, `make plans-lint`,
`make api-types` diff committed.

## Decisions (2026-11-30)

1. **Skill runs.** Isolated skill runs use the same child runner
   (`serve_skills.go:506`). Skill runs the user started directly keep
   `ask_user`; anything spawned by a model loses it.
2. **Child approvals.** A pending child approval pauses the child's clock and
   the parent's clock. Children chain to the parent's approval manager, so
   establish with a test where the prompt lands, then make both pause.
3. **Untimed history.** "total · N turns" counts timed turns only. Nothing
   claims to cover the whole chat.
