# Bridge: remote MCP providers, first release

Status: implemented

Implementation note: the first release lives in `internal/app/proxy/mcpbridge`,
`internal/app/proxy/mcp.go` and `frontend/proxy/mcp-*`. The requirements below
record the original design; the [operator guide](../../docs-site/content/guides/credential-proxy.md#connect-a-remote-mcp-server)
describes the supported combination. Differences from the design:

- Schema 15 keeps drafts, metadata, distinct encrypted blobs and per-server
  review revisions in `mcp_servers`. `mcp_approvals` is separate from generic
  grants, not a companion to them. It checks the authority fingerprint, epoch,
  non-reusable approval ID and caller liveness directly. `mcp/start` advances
  the review revision so two tabs sharing browser cookies cannot swap candidates.
- Scope and issuer-response support are not destinations. Rediscovery keeps
  the reviewed request scopes and only strengthens issuer checking. Changed
  destinations require a new registration. Disconnect is local; revoke at the
  issuer separately. Bridge does not assume remote grant revocation is isolated.
- Compatibility was checked with disposable local TLS servers, a simulated
  authorization server, the Go MCP SDK and an independent HTTP client, not a
  live third-party account. The sessionless resources-only fixture uses
  2026-07-28 and form authentication. Stateful JSON/SSE fixtures use 2025-11-25
  and 2025-06-18 and Basic authentication. No standalone GET stream is needed
  for these clients. No claim of compatibility with every service or client.
- `make frontend` followed by `MCP_DEMO_CHROMIUM=1 scripts/gotest.sh
  ./internal/app/proxy -run '^TestMCPDemo' -count=1 -v` exercises the embedded
  UI with a disposable virtual passkey, gateway header and cookie login, using
  `CHROME_PATH` if Chromium isn't at the default location. See also
  `mcp_integration_test.go` and the forwarding, refresh and login tests.

**Decision:** one **Remote MCP server** choice in `term-llm serve proxy`. The
operator supplies a URL. A new compatible server must work without a release,
catalog entry, vendor-specific hostname rule, branded UI or tool mapping.
Use the protocol's metadata and negotiated capabilities, not a service's name,
to decide how to connect. Keep transport, upstream authentication and downstream
access independent. Do not infer identity or authorization from tool output.

For the first supported combination, Bridge is an OAuth client of the remote
service, **not** an authorization server for consuming applications. Each approved
application sends a Bridge bearer credential to one stable Streamable HTTP URL.
Bridge replaces that credential with its own upstream access token, never a
client secret, on MCP requests. No upstream credential goes to the consumer.

The upstream sees the authorizing user, not the person chatting. Anyone with a
client credential can exercise the **whole approved endpoint**, including future
tools and writes the account permits. Never present this as read-only or per-user
access.

| Boundary | Credential | Who can use it |
|---|---|---|
| Application registration | Client ID and write-only secret | Bridge, only at the approved OAuth endpoints |
| Upstream sign-in | Access and refresh tokens | Bridge, for this registration and resource only |
| Client access | Revocable Bridge token | An approved application, for its assigned routes only |

A secret relay alone would still require the consuming app to run OAuth and
hold the user tokens. A downstream OAuth server would add client registration,
consent and its own tokens. Neither is needed for clients that can send a
bearer token.

The design started as an offline walkthrough. The executable acceptance
fixtures now live alongside the implementation. No changes to the chat UI
or CLI are needed.

## First release and required evidence

- Support public HTTPS Streamable HTTP endpoints with discoverable OAuth metadata,
  pre-registered confidential apps, authorization code, PKCE S256 and refresh.
  This is a capability boundary, not a list of supported servers. Explain which
  requirement is missing before collecting secrets; never guess an alternative
  protocol or silently fall back. Require the existing HTTPS `--public-url` origin,
  database-managed mode and a single active owner of the MCP state directory.
  Show the unmet prerequisite instead of accepting credentials. Do not change
  the proxy's localhost default or weaken existing protections for other routes.
- No stdio or 2024 HTTP+SSE, protocol conversion, tool ingestion/filtering,
  subpaths, private networks, dynamic registration, downstream OAuth, arbitrary
  token exchange, per-user delegation, background login or YAML provisioning.
- **Before committing to the transport scope**, run an explicitly authorized
  non-production interoperability spike with independent servers and clients. Use a
  throwaway HTTPS harness outside the checkout with isolated temporary custody,
  no request logging and disposable test credentials. Revoke the grants and
  destroy the harness and state afterwards. Record only sanitized outcomes.
  No live sign-in or production credential is part of this design review.
    - Verify accepted callback paths and number of redirect URIs, metadata, PKCE,
      `resource`, `iss`, scopes and any standardized subject information. Check
      refresh lifetime/rotation, whether signing in twice invalidates the first
      grant, and how to revoke the grant.
    - Exercise at least two independent clients: path normalization, Origin, protocol
      version, initialization, sessions, GET/DELETE, JSON/SSE, listing and one safe
      read. Observe 401/403/503, dropped streams and session reinitialization on
      404 after a restart. Capture no customer data, secrets or OAuth parameters.
- Ship the POST profile below only if the tested clients work. If any requires a
  separate GET notification stream or resume, explicitly add a bounded,
  caller-isolated compatibility design and rerun the spike; don't advertise
  universal Streamable HTTP compatibility or silently downgrade.

## Operator experience

1. **Providers → Add provider → MCP.** Keep one entry point. Add an **MCP**
   family card to the existing searchable picker, not a separate button, page or
   Relay option. It has exactly one choice: **Remote MCP server**. Open a blank
   URL field in the existing inline composer with its navigation and one-time-token
   guards. Back restores the search; Cancel restores the previous provider and tab.
   Suggest an editable server ID and label from the URL for convenience only. The
   operator confirms the exact endpoint and unique ID before the ID becomes
   permanent. Show validation, discovery progress and actionable failures before
   requesting credentials. Check collisions with every existing route.
   **Check and save draft** persists the validated registration ID and pinned
   destinations before displaying the callback. The draft reserves the ID but
   has no secret, live mount, sign-in or access. Cancel before that point creates
   nothing; after that, **Finish later** returns to **Credentials needed**.
2. **Register the app.** Display the resource, issuer, authorization and token
   destinations, supported client authentication and exact callback with copy
   action. Tell the operator to register that callback with their authorization
   server. Resume from Connection after reload with the **same** callback.
   Enter the client ID and a write-only secret; clear inputs on
   submit or dismissal. Revalidate pins and revision on save. Saving creates
   **no access**. Credentials (`Secrets` internally) links to the sole owning
   provider; only its Connection panel can replace the secret. Never expose it
   in a relay header picker. Delete/recreate, even with the same server name,
   generates a new callback and authority. Never reuse an abandoned ID.
3. **Connection → Sign in.** Show the validated authorization destination.
   Open that page, not a Bridge password form. Show a waiting state, cancel, a
   same-browser continuation if a popup was blocked, and retry on denial or
   timeout. The callback creates a short-lived **candidate**, not a live grant.
   Compare current and proposed sign-ins and show who will be affected before
   committing.
4. **Review → Use sign-in / Replace / Discard.** OAuth alone does not establish a
   user or tenant. In v1 display **Account unverified** and an operator-entered
   account label, not a verified name, inferred email or synthetic scopes. Show
   granted scopes only when reported; otherwise say so. Never call a tool
   to infer identity or treat its output as proof. Replacing a grant
   clears **all** its client approvals, even if the label matches. Name affected
   clients and require explicit confirmation. Show those clients afterwards for
   individual reapproval with their existing tokens, never a bulk restore. Closing
   Review prompts to continue or discard. Reject a missing refresh token here.
   On 409 drop the stale candidate and offer a reload, never automatic resubmit.
   Discard, cancellation, timeout or restart leaves the prior local connection
   untouched. The provider could still list the discarded authorization or
   invalidate an older grant; never promise remote rollback.
5. **Access → Create dedicated client** is the default. Confirm the server,
   unverified account label, full authority and shared-app impact for *every*
   client. Use a separate token for each application. Existing clients are
   secondary: list their other approvals, never redisplay their tokens, and warn
   against using a broad token on a shared site.
   Removing one approval leaves the upstream account and other clients intact.
6. **Client config.** Show the server URL and the standard HTTP contract, not
   an application picker. A client with a bearer-token field takes the raw Bridge
   token. A client with a custom `Authorization` header takes `Bearer`, one space
   and that token. Offer both copy actions once, guard dismissal/navigation and
   never embed tokens in persistent snippets, URLs or browser storage. If lost,
   revoke the old client and create another. Test from the actual client.
7. **Test** runs an isolated, bounded protocol check with the active grant.
   Report negotiated version and capabilities. Only request `tools/list` when
   tools are advertised. Show a bounded preview and mark partial results. A
   server with no tools can be healthy. Never run `tools/call`. This is not a
   caller test. `GET /_proxy/client/v1/whoami` checks Bridge identity and route
   assignment, not upstream readiness. Show the last real client result and
   link to filtered Requests; no invented activity after a test.
8. **Settings** distinguishes pause (retain approvals and grant, deny dispatch),
   disconnect (drop grant and approvals, keep app), and delete (also remove route,
   secret and registration). Show affected clients before confirming. Resume a
   paused route only if its grant is still usable. Manual **Paused** is separate
   from **Reconnect needed** and **Repair secret**. Offer pause only if working;
   health failures while paused remain visible and repair never auto-resumes.
   Show status on the provider, Home attention summary, Clients and Access,
   including on mobile. Default to Connection when setup or recovery is needed.
   Explain how to remove access at the issuer if remote revocation is unavailable.

### Provider picker layout

- Apply masonry to **all** provider families in `frontend/proxy/route-presets.ts`
  and `proxy.css`. Keep each card intact and place the next card in the shortest
  available column. At two columns, Inference starts on the left; Classification,
  MCP and Search stack on the right without waiting for Inference to end.
- Keep one DOM and keyboard order. Repack when results, text size or available
  width change. Hide empty groups, preserve the existing Enter/Escape behavior
  and make `MCP`, `remote` and `Model Context Protocol` searchable. On narrow
  screens stack full-width family disclosures and expand search matches so MCP
  isn't buried behind every inference preset. Keep Custom endpoint separate.
- Use the existing composer in `routes.ts` to branch on the `mcp` family, as for
  Relay, not the generic API-key form. Return to the mixed Providers list with
  the new entry selected under MCP and Connection open after setup or Finish
  later. Keep file-managed mode read-only. No server-specific presets.

## Control plane and custody

- Keep provider metadata and the exact mount in the database configuration. Add
  private registration and connection tables via the proxy migration path. Store
  one registration and at most one active connection per provider. Key by random
  registration/connection IDs, **not URL, label or route name**. Persist a stable
  `mcp:` route fingerprint over the mount, exact resource, registration ID, public
  origin, pinned issuer/endpoints, client ID and auth method. An app-secret
  generation, connection epoch and token revision have different lifetimes.
  Version all approval changes, including remove-then-reapprove of the same client.
- Keep private registration secrets and rotating tokens separate. Use proxy-owned
  AEAD with distinct purposes and authenticated binding to the relevant IDs and
  revisions, following `secretbox` key handling and `claude_vault_store.go`'s binding
  pattern. No generic text secret, serialized OAuth config, raw token reply, CLI
  file, header/exchange reference or cleartext snapshot. A missing key or failed
  decrypt fails closed. Keep the key and DB together in secure backups.
- Each transition (reserve draft, finish registration, delete) commits its
  metadata, private rows, grant cleanup and configuration revision together;
  publish only after commit. Keep drafts outside the compiled route set, but
  reserve names and prefixes in all configuration writers and count drafts
  against provider limits. Disallow generic route edits, custom headers, usage
  taps, billing, profiles, arbitrary GET probes, defaults, rules, WebSocket
  and provider client-config injection.
  Omit MCP from `clientProviders` discovery (older consumers reject new families).
  Export portable non-MCP entries only with an omission notice. Reject incoming
  MCP YAML, collisions and replace-import that would drop any MCP provider or draft;
  merge unrelated changes safely. Refuse to start `--config` against MCP-bearing
  state before it can overwrite DB config. Never migrate by silently rebinding.
- The existing passkey lock is not universal. Add a state-directory reader/writer
  lease for **all proxy writers**, separate from passkey locking. Keep non-MCP
  writers compatible via shared leases; acquire exclusive ownership for a DB
  containing even one MCP draft, before recovery, file-config writes or first
  draft commit. Serialize startup and lease transitions under a short exclusive
  gate, re-read state under the gate, fail closed on contention and retain the
  lease through shutdown. An MCP-only lock acquired after opening is insufficient:
  an already running non-MCP writer could overwrite the configuration. No HA.
- Advance `proxy.db`'s schema marker via `migration.go`. Test v14 upgrade and
  refusal by the old binary before writes. Stop older writers before upgrade;
  downgrade by restoring a protected backup, not by lowering the marker.

### OAuth transaction

1. Explicitly discover without credentials. Use validated protected-resource and
   issuer metadata (RFC 9728, RFC 8414 or OIDC), exact resource/issuer matching,
   verified S256 and an unambiguous issuer. Resolve the issuer's endpoints from
   its metadata, not by appending paths to the MCP URL. The authorization server
   may have a different origin. Match advertised token authentication methods to
   the registration and supported set (`client_secret_basic`, `client_secret_post`);
   apply only standards-defined defaults for omitted metadata. Pin the method;
   do not probe alternatives with a secret. Show all destinations
   before save. Pin the exact authorization, token and optional revocation URLs.
   Recheck on interactive login, never retarget on a 401 or follow a redirect.
   Changed authority or public origin blocks use until reviewed and re-registered;
   never move the old secret. Ask for challenge/minimal scopes, not every AS scope.
2. Use a narrow Bridge-owned flow around `x/oauth2`/SDK primitives. Reuse or
   extract strict validation, PKCE, `resource` on authorization, exchange and
   refresh, and callback parsing from `internal/mcp/oauth` and `mcpweb`. Do not
   directly install `DefaultCoordinator`, `Start` or the SDK 401-driven handler:
   endpoint deduplication, fallback discovery, persisted client secret, scope
   union and refresh-under-store-lock are wrong for this host. Never change CLI
   defaults to make Bridge work. Use separate, bounded no-redirect HTTP clients;
   enforce public HTTPS:443 at URL and dial time (`oauth.LinkedTransport` pattern),
   disable ambient proxies and limit metadata/token sizes and time. Apply to all
   server-side fetches. The browser's approved authorization navigation is distinct.
3. Admin mutations use the existing authenticated Origin/CSRF-gated API. On start
   bind verifier, random state, registration generation, active epoch, exact callback
   and initiating owner in bounded server memory for at most 10 minutes. One flow
   per registration and browser; never share attempts. As in `device_setup.go`,
   bind the passkey principal or admin session hash and recheck liveness. In
   **all modes** set an additional random host-only, Secure, HttpOnly, Strict
   attempt cookie on `/_proxy/api/`. Require its hash and live admin auth on
   resume, poll, cancel and confirm; gateway bearer also needs the fresh header
   on every call. A second browser with the same header cannot see the candidate.
4. `tlp_admin` stays **SameSite=Strict**. Issue a separate random, host-only,
   Secure/HttpOnly, SameSite=Lax flow cookie scoped to the exact callback path. On
   the cross-site top-level GET verify configured Host, registration, cookie hash,
   single-use state, expiry, exact issuer if present/required, and exactly one
   code or error. Require `iss` when advertised and validate it even on errors.
   Dispatch the exact `/_proxy/mcp/<registration-id>/callback` before `admin`;
   it is not an admin session. Reject missing/duplicate/mismatched parameters.
   Atomically consume the callback state, clear the callback cookie and exchange
   once at the pinned endpoint with PKCE. Reject stale results after cancellation
   or logout. Store the candidate only in bounded memory for five minutes, never
   in the live store. Clear the attempt binding on confirm, discard or expiry.
5. Send a fixed, query-free 303 to a static completion page **requiring no
   Strict cookie**; the redirect chain is still cross-site. Apply no-store and
   no-referrer throughout. Suppress callback query strings in Bridge and require
   redaction on the TLS ingress. Do not accept a return URL or expose credentials
   to opener scripts. The original admin page polls; the completion page offers
   a fixed same-site link back to the admin app. On same-tab return the app can
   rediscover Review via the Strict attempt cookie; no state in browser storage.
6. Recheck owner, attempt, registration, connection epoch and reviewed approval
   set at commit; 409 on drift, reload and **never** replay. Replace the connection,
   advance epoch and delete grants atomically. Invalidate old handles and streams.
   Drop abandoned candidates promptly; don't remotely revoke a candidate if that
   could also revoke the active connection. Disconnect is local-first; attempt
   bounded upstream revocation only if supported and safe for the other grants.

### Approval and refresh boundaries

- `activeRoute.authority` is static. Pair the existing grant with a foreign-keyed
  MCP binding for `(caller, route, connection, epoch, unique approval ID)`. Verify
  **both** static authority and live binding at admission and again just before
  dispatch after waits. Check caller not revoked, current registration and grant
  usable. A revoke/reapprove cycle must not revive old handles. No `mcp:` row may
  rebind **to or from** another authority in `grants.go`. Use a fresh approval
  after a new login, permission change or replacement. Routine same-scope token
  rotation does not change the epoch. Reject approvals while paused or signed out.
- One revision-checked MCP approval path, including dedicated client creation.
  Guard `provider_approvals.go`, legacy grant arrays, `writeGrants`, management API,
  bulk edits and import, not just the Access UI. Other paths may revoke but must
  never create/restore MCP access or erase it on unrelated edits. Reflect only
  valid bindings in Clients and whoami; paused assignments are not live access.
- Per-connection single flight plus **durable pre-refresh fence** like
  `account_refresh.go`. Short transaction to mark refreshing, bounded network
  outside `s.mu` and SQLite's sole writer, then compare-and-swap the newest token
  pair against epoch, registration generation and revision. No stale result can
  dispatch or recreate a disconnected grant. Persist rotation even if the triggering
  client disconnects, provided the connection is unchanged. A client revocation
  blocks that caller, not refresh for remaining clients. Ambiguous consumption,
  crash after fencing or failed commit requires reconnect; never retry an uncertain
  rotating token. Drain refreshes on graceful shutdown before releasing custody.
  Retry only proven safe pre-send failures with bounded backoff.
- `invalid_grant` → reconnect. `invalid_client` → repair registration, retain
  grant encrypted but inactive. Do not reuse the CLI's combined rejection class.
  Replace secret only for the same registration, serialize with refresh, cancel
  obsolete login attempts, use the new secret on the next exchange. Require an
  explicit successful refresh check to lift a credential failure. Scope change
  blocks the old approvals pending fresh review. Reject access-only initial grants
  and unknown expiry without a safe lifetime policy. During refresh retain the
  current refresh token only when the provider omits the replacement per OAuth.

## Forwarding contract

- Reuse proxy admission, ledger and flush/cancellation primitives, not a generic
  prefix rewrite. Match `/mcp/<id>/` and `/mcp/<id>` directly, without redirect.
  Reject suffixes, encoded aliases, query strings, upgrades, absolute-form targets
  and duplicate credentials. Reject a present, non-matching Origin with 403;
  allow absent Origin for non-browser clients. Reserve the MCP prefix on first
  use, reject collisions in either direction and intercept it before native proxy
  discovery and prefix fallback. Never silently take over existing routes.
  Preserve the upstream URL's **exact** path; `forwardhttp.DestinationURL`
  would append `/` and copy a query.
- POST JSON-RPC, JSON/202 and unbuffered request-scoped SSE. Preserve required
  Accept, version and MCP metadata including `Mcp-Method`, `Mcp-Name` and
  `Mcp-Param-*`; never log these or use them for tool authorization. Honor
  cancellation. No version conversion. Limit the POST body even if chunked
  (initially min of `MaxBody` and 8 MiB); cap MCP parameter headers at 32 and
  8 KiB total. Reject overflow and strip `Last-Event-ID`. No separate GET stream,
  durable subscriptions or resume promise. Bound work by `RequestTimeout`, per
  caller/route and globally within `MaxConcurrent`. Reserve non-MCP capacity
  where possible and fail fast on saturation rather than queueing.
- Check Bridge auth and approval **before** 405. Allow POST only by default.
  Pass 2025-era initialize/initialized and sessionless operation. If the spike
  shows upstream sessions, require an opaque handle profile before shipping:
  translate each ID to a random handle bound to caller, registration, route,
  approval and connection epoch. Reject raw upstream IDs and collisions across
  bindings. Cap mappings per caller and globally; expire on idle or restart.
  Return 404 for unknown or retired handles. In this profile also allow DELETE
  with an owned handle: retire locally, best-effort terminate the exact upstream
  session under current authorization, then return 204. Advertise the applicable
  methods in `Allow`. Without this profile fail closed on unexpected session IDs.
- Cancel tracked work on revoke, pause, replacement, disconnect and shutdown,
  including requests waiting for headers. The current `livePolicyStream` does
  not cover ordinary non-account, usage-off MCP routes.
- Rebuild allowed outbound headers, stripping caller auth, cookies, identity and
  trailers, then inject the upstream bearer only on the pinned resource. Suppress
  upstream auth challenges, redirects, cookies, informational headers, unsafe
  content and trailers; apply relay-style sandbox/nosniff/no-store isolation.
  No debug payload capture, usage inspection, secrets, session IDs, arguments or
  results in telemetry. Keep only route/client, HTTP outcome, time, bytes and safe
  request ID. Tool output itself is untrusted; use only trusted upstreams.
- Missing/invalid Bridge token → **401** Bridge bearer challenge only. Valid but
  unapproved → **403**. Upstream 401 → invalidate the exact token revision used,
  **503** with sanitized reason, refresh before a subsequent request if possible.
  Expired grant or paused → **503** reconnect/paused; insufficient upstream scope
  → **403** `upstream_insufficient_scope` without a step-up challenge, distinct
  from Bridge denial; upstream protocol/transport failure → **502**. Once an
  SSE response is committed, close it on failure rather than rewriting status.
  Preserve ordinary MCP errors and 429 backoff. No implicit client OAuth, automatic
  tool replay or claims that already-dispatched writes were rolled back.

## Build sequence and acceptance gates

1. **Compatibility spike** above. Agree transport/identity limits before implementation.
2. **Configuration and storage:** isolated migration, restart, key failure, mixed
   catalogs, origin change, file-mode and import protections, two same-URL grants,
   concurrent startup/activation, durable draft and callback after reload, downgrade
   refusal, no secret exposure in snapshots/export or generic credential consumers.
3. **Browser login and recovery:** fake issuer with test-only dial seam, wrong
   resource/issuer/endpoint/redirect, absent PKCE, cookie/state replay, other browser,
   owner logout, concurrent attempts, expired/discarded candidate, stale confirmation.
   Exercise passkey, token-cookie and gateway bearer in real browser contexts,
   including same-tab return and two browsers behind the same gateway.
4. **Approval and dispatch:** race tests for 50 calls/one refresh, stale 401,
   secret replacement, interrupted rotation and revoke during refresh/SSE. Verify
   no authority transfer via any grant writer. Current and 2025 fixtures: aliases,
   exact upstream paths, JSON/SSE latency, session isolation, cancellation, no
   replay, capacity and redaction including opt-in debug, response headers and trailers.
5. **UI and client acceptance:** extend `frontend/proxy` provider groups, onboarding,
   detail, access, credentials and test panels. Guard one-time token navigation and
   reload conflicts. Verify keyboard and phone layouts with status and controls
   visible. Test both credential formats with independent clients against servers
   with different paths, issuer origins, token authentication methods and tool
   capabilities (including no tools). Changing fixture names and hosts must
   require no code changes. A mockup or successful admin probe is not
   end-to-end evidence.

## Sources

[Protected resource metadata](https://www.rfc-editor.org/rfc/rfc9728) ·
[Authorization server metadata](https://www.rfc-editor.org/rfc/rfc8414) ·
[MCP authorization](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization) ·
[Security requirements](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization/security-considerations) ·
[Streamable HTTP](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http) ·
[Earlier Streamable HTTP and sessions](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports).
