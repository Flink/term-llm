# `--mcp-config`: per-invocation MCP server definitions

Status: implemented

Implemented with the following minor design refinements:
- `PrepareSelection` accepts an optional trailing variadic `PrepareOptions{Overlay, SkipAutoSelect}` (and `RunnerOptions` / `MCPOptions` carry `MCPOverlay` / `Overlay` alongside `OverlayLoader`) so empty-overlay strict runs, fatal load errors, and chat session switches (catalogue-only without auto-select) work without changing existing 5-arg callers.
- `internal/mcp` exposes small helpers alongside the planned API (`OverlaySource`, `ConfigOverlay.ServerSource`, `Manager.HasConfigOverlay`, `Manager.OverlayServerSource`, `Manager.StripOverlaySelection`) for auth hints and durable session filtering in `internal/tui/chat`.
- `CheckMCPServerFailures` auth hints also include `--strict-mcp-config` when the manager is strict, and explicitly reject `linked_devices`/`linked_installer` in overlay entries (in addition to decoding through `overlayServer`).
- `cmd/mcp_auth.go` command logic (`login`/`status`/`logout`) was extracted to `internal/app/mcpauth` to follow `cmd/AGENTS.md` and keep package `cmd` within its size ratchet.
- Post-review fixes: chat `/new` and `/clear` carry the active overlay servers to the fresh session (`SessionSwitchRequest.CarryMCP` → `PrepareOptions.CarryOverlay`); resuming another session and `/handover` deliberately keep the overlay catalogue-only. Embedded `${VAR}` / `${VAR:-default}` in overlay `env`/`headers` values (e.g. `Bearer ${TOKEN}`) expand at parse time; whole-value deferred references keep connect-time resolution. `/mcp add` refuses names defined by `--mcp-config`. Strict runs keep the requested, unrepaired non-overlay selection as `Durable`, and the chat TUI stores that baseline for sessions it creates. An explicit `--mcp` naming only overlay servers stores an empty selection for a new session (the explicit override, minus overlay names).

Revision 2 incorporates a design review against the code (ManagerOption overwrite,
selection/persistence interactions, linked-device fields, SSE, Claude parity).

## Problem

MCP servers must be written to `~/.config/term-llm/mcp.json` (via `term-llm mcp add`)
before `--mcp <name>` can select them. Scripts, CI jobs, project checkouts and
wrappers that want a specific server for one run have to mutate the user's global
config. Claude Code solves this with `--mcp-config <file-or-json>...` and
`--strict-mcp-config`; term-llm should accept the same documents so a project's
`.mcp.json` can be reused unchanged.

## Behaviour

```sh
# all servers in .mcp.json are started for this run
term-llm ask --mcp-config ./.mcp.json "summarise open issues"

# repeat the flag for several documents; inline JSON works too
term-llm chat --mcp-config ./a.json --mcp-config '{"mcpServers":{"x":{"command":"x-mcp"}}}'

# pick a subset: --mcp selects from global + overlay servers
term-llm ask --mcp-config ./ci-mcp.json --mcp github "..."

# only the overlay exists for this run; global mcp.json is not read
term-llm exec --strict-mcp-config --mcp-config ./ci-mcp.json "..."
```

### Inputs

- `--mcp-config <value>` is repeatable (`StringArray`). A value whose trimmed form
  starts with `{` is inline JSON; anything else is a file path (relative to cwd).
  Claude's flag is variadic (`--mcp-config a.json b.json`); cobra is not, so the
  flag must be repeated. Document this.
- Accepted shapes: `{"mcpServers": {...}}` (Claude / `.mcp.json`) or
  `{"servers": {...}}` (term-llm `mcp.json`). Exactly one of the two keys must be
  present; other top-level keys (e.g. `$schema`) are ignored.
- Entries decode into a dedicated `overlayServer` struct, not `mcp.ServerConfig`,
  then convert. Allowed fields: `type`, `command`, `args`, `env`, `url`, `headers`,
  `oauth`, `always_load`, `sampling`. `linked_devices` / `linked_installer` are
  never accepted from an overlay (they switch OAuth stores and transports to a
  paired device). Other unknown per-server fields are ignored.
- `type` is whitelisted to `""`, `stdio`, `http`. `sse` is rejected: the client only
  implements Streamable HTTP (`internal/mcp/client.go`), and `TransportType()` would
  otherwise silently coerce unknown types.
- Claude expands `${VAR}` / `${VAR:-default}` in `command`, `args`, `url`, `env`,
  `headers`. To keep `.mcp.json` files working, the parser expands those forms in
  `command`, `args` and `url` at parse time (unset without default = error naming the
  variable). `env` / `headers` keep term-llm's existing connect-time deferred
  resolution (`${VAR}`, `op://`, `file://`, `$()`); confirm `${VAR:-default}` is
  supported there or add it.
- Every server passes `ValidateServerName` and `ServerConfig.Validate`. Errors abort
  before the provider or any server starts and name the source:
  `--mcp-config #2 (./a.json): server "x": stdio transport requires command`.
- Later documents override earlier ones on duplicate names.

### Merge with global config

- Non-strict: overlay servers are added to the global `mcp.json` catalogue. A name
  that already exists in `mcp.json` is an error ("--mcp-config server %q conflicts
  with configured server; rename it or use --strict-mcp-config"). Shadowing is
  refused because the session persists names, and a shadowed name would silently
  reconnect to the global definition on resume and inherit its policy allow-list.
- `--strict-mcp-config`: `mcp.json` is not read at all (a malformed global file
  cannot break a strict run). Without any `--mcp-config` it means "no MCP servers",
  matching Claude, so wrappers can pass it unconditionally.

### Selection

- No `--mcp`: the run's selection is the overlay's server names plus whatever the
  agent default / restored session would normally select (repaired as today).
- `--mcp` given: it is the explicit selection as today and may name overlay or
  global servers; overlay servers not named are in the catalogue (chat `/mcp` can
  enable them) but not started.
- Failure handling follows intent:
  - Servers auto-selected from `--mcp-config` are best effort, like Claude: a server
    that is policy-denied, fails to start, needs sign-in or exposes no tools is
    skipped with a loud stderr warning (`warning: MCP server "x" from --mcp-config
    skipped: ...`) and the run continues. If none of the run's selected servers come
    up, the run fails as today ("no tools available").
  - Servers named in `--mcp` stay required (fail closed), whether they come from the
    overlay or `mcp.json`. Scripts that need a server guaranteed name it:
    `--mcp-config ./ci.json --mcp github`.
  - Parse/validation errors in a `--mcp-config` document are always fatal.
- Access policy (`mcp.servers.<name>.agents`) applies by name, unchanged.

### Persistence and resume

- Nothing is written to `mcp.json`. Overlay definitions are never stored in the
  session, job records, or logs.
- The session's stored `MCP` selection excludes overlay names (they cannot be
  resolved later). Non-strict runs persist the non-overlay part as today.
- Strict runs never rewrite the stored selection: the global names it holds are
  merely unavailable for this run, not removed.
- Resuming without the flag therefore restores exactly the pre-overlay selection.

### Commands

`ask`, `chat`, `exec`, `loop`, `edit` (all reach `PrepareSelection` /
`EnableMCPServersWithFeedback`; `exec` via the serve runner), plus
`mcp login` / `mcp logout` so an overlay HTTP server needing OAuth can be signed in
(`term-llm mcp login --mcp-config ./a.json name`); tokens are keyed by server name,
and non-strict collisions are already refused. Not `serve` / web sessions (needs a
separate per-session design). Registered via a new `CommonMCPConfig` bit, not
`CommonMCP`, so `serve` does not inherit it. Command-local, not pre-command.

- Sub-agents (`spawn_agent`) and jobs build their own runners/managers and do not
  inherit the overlay.
- Chat rebuilds runtimes on session switch / handover (`internal/app/chat/run.go`,
  `once.go`). The overlay comes from `r.opts` on every build so it stays in the
  catalogue. Auto-selection applies only to the launch session; a switched-to
  session keeps its own selection.
- SIGUSR2 reload re-execs with the original argv, so files are re-read (same cwd).
  A file that became invalid fails the reload through the normal rollback path.
- Chat `/mcp add` writes the global file. In a strict session it is refused with a
  message, since the reloaded manager would not read `mcp.json`.

## Design

### `internal/mcp` — new `overlay.go`

```go
// ConfigOverlay holds per-invocation server definitions.
type ConfigOverlay struct {
    Servers map[string]ServerConfig
    Strict  bool
}

func ParseConfigOverlay(values []string, strict bool) (*ConfigOverlay, error)
func (o *ConfigOverlay) Names() []string        // sorted; nil-safe
func (m *Manager) SetConfigOverlay(o *ConfigOverlay)
func (m *Manager) OverlayNames() []string
func (m *Manager) StrictConfig() bool
```

`Manager.LoadConfig` reads `mcp.json` unless the overlay is strict, rejects name
collisions in non-strict mode, then adds overlay servers. Because it is the manager's
own reload path, `/mcp add`'s `m.mcpManager.LoadConfig()` keeps the overlay.

Do not add a `WithConfigOverlay` `ManagerOption`: `NewUnloadedManager` assigns
`policy.identity` from every option, so a second option resets the identity to `""`
(`internal/mcp/manager_unloaded.go`). The loader seam below avoids that. (Fixing the
option loop is still worthwhile but is a separate change.)

### `internal/app/runtime/mcpstart`

- `OverlayLoader(o *mcp.ConfigOverlay, base ConfigLoader) ConfigLoader` sets the
  overlay, then calls `base` (or `Manager.LoadConfig`). This seam is already
  threaded through every start site: `ask/run.go`, `ask/mcp_policy.go`,
  `chat/session.go` (both `PrepareSelection` calls and the catalogue fallback),
  `serve/runner.go` via `RunnerOptions.LoadMCPConfig` (`exec`, and `ask` runs handed
  to the runner), and `MCPOptions.LoadConfig` (`loop`, `edit`).
- `PreparedSelection` gains `bestEffort []string` (auto-selected overlay names not
  named in `--mcp`):
  - `PrepareSelection` takes the overlay's auto-select names (new trailing argument
    or a small options struct) and unions them before the empty-selection early
    return, so an overlay-only run still constructs a manager.
  - A load error is fatal whenever an overlay is present, even for implicit
    selections (today it becomes a warning and the overlay would be silently
    skipped; the non-strict collision check also needs `mcp.json`).
  - Best-effort names go through the implicit repair path (`CleanSelection(explicit=false)`
    drops policy-denied ones with a warning), in both `PrepareSelection` and `Enable`.
    Explicit `--mcp` names keep `ValidateSelection`.
  - Startup: `CheckMCPServerFailures` splits failures into required and best-effort;
    best-effort failures are stopped, warned and removed from `Active`; required
    failures still error. The existing "no tools available" error applies to the
    servers that remain.
  - `Durable` excludes overlay names; for strict overlays `CanPersist()` is false so
    the stored selection is left alone.
- `Changed.MCP` / `MCPExplicit` are *not* forced true by an overlay (that would make
  overlay-only runs drop agent defaults and overwrite the stored selection on resume).
- `CheckMCPServerFailures` auth hint for overlay servers includes the
  `--mcp-config` arguments: `term-llm mcp login --mcp-config <path> <name>` (omit for
  inline JSON and say so).

### CLI

- `cmd/flags.go`: `CommonMCPConfig` bit; bindings `MCPConfigs *[]string`,
  `StrictMCPConfig *bool`; `AddMCPConfigFlags` registers both with JSON-file
  completion.
- Commands parse once with `mcp.ParseConfigOverlay` before provider construction and
  pass the loader/overlay into their options (`ask.Options`, `chat` options,
  `RunnerOptions`, `MCPOptions`).
- `--mcp` completion is unchanged (global names only).

### Docs

- `docs-site/content/guides/mcp-servers.md`: "One-off servers with `--mcp-config`"
  covering the examples, accepted shapes, the repeat-the-flag difference from Claude,
  strict mode, best-effort vs `--mcp`-required behaviour, persistence/resume,
  sub-agents, and a trust note: a `--mcp-config` document has exactly the power of
  `mcp.json` (stdio commands, `$()`, `op://`, `file://` in env/headers) and is trusted
  because you passed it. Prefer files or `${VAR}` over inline JSON with literal tokens
  (argv is visible in `ps` and shell history).
- `make docs` for the CLI reference.

## Tests

- `internal/mcp/overlay_test.go` (table-driven): file vs inline; both shapes; both /
  neither key rejected; extra top-level key ignored; `linked_*` dropped/rejected;
  `type: sse` and unknown type rejected; invalid/reserved names; stdio w/o command;
  http w/o url; `${VAR}`, `${VAR:-d}`, unset var error in command/args/url; later doc
  wins; non-strict collision with `mcp.json` errors; strict skips a malformed
  `mcp.json`; `LoadConfig` twice keeps overlay; `SetConfigOverlay` keeps identity.
- `mcpstart`: overlay names auto-selected alongside an implicit default; `--mcp`
  subset not auto-selecting the rest; auto-selected overlay server that is
  policy-denied or fails to start is skipped with a warning while the others run;
  the same server named in `--mcp` fails the run; all selected servers failing
  errors; implicit names still repaired; load error fatal with overlay;
  `Durable` excludes overlay names; strict `CanPersist()` false; temp
  `XDG_CONFIG_HOME/term-llm/mcp.json` unchanged.
- `ask` with `internal/testutil/mcptest`: overlay starts the shared test server and
  exposes its tools; resume without the flag restores the prior selection with no
  overlay names; `exec` through the runner picks up the overlay.
- `cmd`: flags absent on `serve`; `--strict-mcp-config` alone yields no servers;
  `mcp login --mcp-config` resolves an overlay server.
- chat: `/mcp add` refused in strict mode.

## Out of scope

- `serve` / web overlays; job definitions referencing overlay files.
- Automatic discovery of project `.mcp.json` (Claude's project scope); can reuse
  `ParseConfigOverlay` later behind an explicit opt-in.
