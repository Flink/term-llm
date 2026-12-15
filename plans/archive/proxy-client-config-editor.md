# Proxy client config editor and centrally distributed stall guard

Status: implemented

The editor, capability-gated discovery and runtime policy shipped together. The
prototype informed layout only. Deviations: validation and merging are split
between `proxyprofile` and `app/proxy/providerplan`; the editor uses separate
form modules, several longer than the original 400-line target. The standalone
proxy asset budgets include the editor; Chat and Hub are unchanged. The existing
model matcher now shares its lookup with the policy resolver. A local
`classify.default_provider` supersedes the proxy default even if names match;
explicit local classifier consent uses `stall_guard.provider`. See also
[stall-guard.md](../stall-guard.md).

## Goal

The credential proxy's **Providers → Client config** tab is a YAML textarea. Operators
hand-write provider settings that every approved term-llm client then receives through
discovery. Replace the textarea with a visual editor that handles complex configs and
keeps a YAML mode, and let the operator turn the stall guard on per provider or model
from the same place, so clients need no local `stall_guard` configuration.

Two deliverables, shippable separately:

1. **Editor.** Visual and YAML modes over one draft, covering every field the backend
   allows, with a client preview.
2. **Stall guard distribution.** A `stall_guard` block in client config, advertised
   through discovery, merged on the client under explicit safety rules.

## Operator flow

1. Open an inference provider’s **Client config** tab. Edit defaults, expand a model
   or search **Advanced settings**. Use **Edit YAML** for a whole provider block.
2. Use **Client preview** to check what a compatible client would receive, including
   aliases and limits but excluding upstream headers. No simulation or live test.
3. Optionally open **Stall guard → Configure**, choose Shadow or On, check classifier
   access and override individual models. Return to the same unsaved draft.
4. Save once. Existing approvals do not change. Running clients pick up discovery
   settings after restart; proxy-side headers apply to subsequent upstream requests.

Ship the editor independently first (phases 1–2). Add policy distribution only with
capability negotiation and the client privacy checks (phases 3–4). See the
[acceptance fixture](#acceptance-fixture) and [implementation phases](#phases).

## Current behaviour

- `proxyprofile.ClientProviderConfig` (`internal/proxyprofile/client_config.go`) is the
  strict allowlist of advertisable provider fields. `ParseClientProviderYAML` decodes
  with `KnownFields(true)`, rejects `forbiddenLocalProviderFields` (top-level keys
  only) and calls `Validate`. `MarshalClientProviderYAML` renders canonical 2-space
  YAML. `ImportTermLLMProviderYAML` cleans a pasted local block (strips secrets,
  `base_url`, `enabled`, credential headers; returns `name`, `upstream`, `stripped`).
- `headers` are literal non-secret upstream headers. The proxy injects them
  (`MergeUpstreamHeaders`) and `Advertised()` removes them before discovery
  (`client_headers.go`).
- Admin API (`internal/app/proxy/admin.go`, `provider_config.go`):
  `PUT /_proxy/api/provider-config` `{revision, provider, yaml}` and
  `POST /_proxy/api/provider-config/parse` `{yaml}`. Provider creation carries
  `config_yaml` in the draft (`providerplan.Draft.ConfigYAML`) and
  `provider_config_yaml` in the config commit. State exposes `config` and
  `config_yaml` per provider (`provider_status.go`).
- Storage: `Provider.Client` (`providerplan/types.go`) inside the JSON blob in
  `configuration.data` (`money_store.go`). YAML export/import carries it as
  `providers.<id>.client`.
- Discovery: `GET /_proxy/client/v2/providers` (`clientProviders`). Capabilities are
  negotiated with `X-Term-LLM-Proxy-Capabilities`
  (`proxyprofile.ClassificationDiscoveryHeader`); the response already sets `Vary`.
- Client: `internal/config/proxy_discovery.go` fetches once per process (no TTL),
  validates, and `mergeDiscoveredProviderConfig` copies each discovered field unless
  the local file sets it (`file.has("providers.<name>.<field>")`). `models` is replaced
  wholesale, and only when the local file does not declare `models`.
- Stall guard on the client: `internal/config/stall_guard.go`
  (`StallGuardOverride` on `ProviderConfig` and `ProviderModelConfig`, shared
  `StallGuardConfig`, `StallGuardForProviderModel`, `StallGuardEnabled`), wired in
  `internal/app/runtime/engine.go`; the classifier gate is built by
  `internal/stallguard/configured.New` from `stall_guard.provider` or the default
  classify provider. `ClientProviderConfig` has no `stall_guard` field today.
- Frontend: `frontend/proxy/provider-config.ts` (textarea, **Clean pasted YAML**,
  Save, Cancel, Clear, read-only `<pre>`), mounted as the `config` tab by
  `provider-detail.ts` for inference providers. `route-form.ts` (968 lines) has the
  create-time textarea and **Import pasted term-llm YAML**. The TypeScript type
  `ProxyProviderClientConfig` (`src/api/proxy-client.ts`) lists about half the Go
  fields. The proxy UI does not parse YAML in the browser.

Facts that constrain the design:

- `ClientModelEntry.UnmarshalJSON` uses `DisallowUnknownFields`. A released client
  that receives a model entry with an unknown key fails discovery, and discovery
  failure fails config load. Unknown keys at provider level are ignored
  (`json.Unmarshal` default).
- The proxy loads its stored configuration through the same strict model decoder.
- `internal/config/config.go` is pinned at its current length in
  `ledger/go-size-baseline.json`.

## Decisions

### D1. The Go struct is the only schema

The frontend never parses YAML or maintains a parallel allowlist. Dedicated controls
know their own paths; the backend describes the rest.

- **Draft shape.** The editor's draft is the JSON form of `ClientProviderConfig`,
  exactly as the backend emits it. The editor changes only the paths a control owns
  and leaves every other key untouched, so a field this frontend build does not know
  survives a visual edit.
- **Schema endpoint.** `GET /_proxy/api/provider-config/schema` returns a field
  catalog built by reflecting over `ClientProviderConfig`, `ClientModelEntry` and the
  nested structs, joined with a small metadata table in a new
  `internal/proxyprofile/client_schema.go`:

  ```json
  {
    "fields": [
      {"path": "responses.prompt_cache.ttl", "scope": "provider", "kind": "string",
       "category": "Responses"},
      {"path": "min_p", "scope": "provider", "kind": "number", "min": 0, "max": 1,
       "category": "Sampling & local models"},
      {"path": "parse_reasoning", "scope": "model", "kind": "bool", "tristate": true}
    ],
    "limits": {"models": 256, "reasoning_efforts": 32, "headers": 32},
    "effort_suggestions": ["none", "minimal", "low", "medium", "high", "xhigh", "max"]
  }
  ```

  Return eligible provider types from the existing profile registry, not a second
  list. Treat `models` as a repeatable group of model-scope fields, and `headers`
  and `model_map` as maps, not nested schema paths.
  `kind` is one of `string`, `enum` (with `values`), `bool`, `int`, `number`,
  `string_list`, `string_map`. `tristate` is derived from pointer-ness, never typed by
  hand. `primary: true` marks fields that have a dedicated control (D3) and are hidden
  from the advanced catalog. `proxy_only: true` marks `headers`.
- **Parity test.** A Go test walks the structs and fails when a JSON-tagged leaf has
  no catalog entry or a catalog entry has no field. Adding a field to the struct
  without metadata breaks the build, and the editor gains the control with no
  frontend change.
- **Validate endpoint.** `POST /_proxy/api/provider-config/validate` takes exactly one
  of `{yaml}` or `{config}` and returns
  `{config, config_yaml, advertised, advertised_yaml}` or `400 {error, path?}`. It
  mutates nothing, needs no revision, and makes no upstream request. It is the only
  YAML↔JSON bridge and the only source of the client preview. `advertised` is computed
  as for a client with every capability (D6).
- **Save.** Keep one mutation path: the existing revisioned YAML PUT. For visual
  saves, validate `{config}` and send the returned canonical `config_yaml` unchanged;
  YAML saves use the original text. The PUT always validates independently. Never
  use `/parse` for strict validation: cleaning can intentionally strip fields.
- The validate handler uses a new `ParseClientProviderJSON` for `{config}`. Require
  one mapping, exact allowlisted keys, no duplicate keys, no trailing data and the
  same `Validate` checks as YAML. Keep the admin request size cap and enforce the
  64 KiB limit on input YAML and canonical output, not JSON encoding overhead.
  Distinguish an empty mapping from missing/null input. Never log draft bodies or
  echo raw rejected values. Both endpoints are admin-only.
- **Field paths in errors.** `Validate` errors gain an optional path through a
  `FieldError{Path, Message}` type (`errors.As`); messages stay as they are. YAML
  syntax and unknown-field errors keep their line-based text with no path.
- `ProxyProviderClientConfig` in `proxy-client.ts` is completed to match the struct
  for the primary fields and gains a JSON-value type for the rest. If a Go integer
  cannot round-trip as a safe JS integer, require YAML mode for that draft rather
  than silently rounding it during a visual save.
- No YAML library is added to the frontend bundle.

### D2. One draft per provider

Scope drafts to the authenticated UI instance, keyed by provider ID, not a global
ID map. Keep base revision, original config, current mode, config, YAML text and
dirty state. Only one representation is authoritative at a time; preview is read-only.
Keep dirty drafts through tab switches and refreshes, not across sign-out, auth loss,
provider deletion or disposal. Drop on successful Save/Clear or explicit Cancel.
Never put drafts in URLs or browser storage: pasted YAML may contain credentials.

- Load the schema lazily on opening an editable panel, falling back to YAML if
  unavailable. Cache the catalog for this UI lifetime only.
- Bind async results to the provider and draft generation. Discard stale responses,
  keep failed edits intact and serialize save/clear with the existing operation
  guard. Do not let edits during validation save a different draft.
- **Visual → YAML:** call validate with `{config}` and show `config_yaml`. If the draft
  is invalid, show the error and stay in visual mode.
- **YAML → visual:** call validate with `{yaml}` and replace `config`. If it fails,
  stay in YAML mode with the error; the text is not lost.
- **Clean pasted YAML** stays in YAML mode and keeps today's behaviour and notice
  (name, stripped fields). The result becomes the draft.
- YAML comments and key order are not preserved; that is already true because the
  proxy stores the struct. The YAML mode hint says so.
- Use the draft's base revision for Save/Clear, not the latest page revision. On
  `409` or a refresh with a changed base, keep the draft, fetch current state and
  show a conflict. Offer reload/discard or explicit review and reapply against the
  new base. No automatic overwrite or silent retry.
- Show "Unsaved changes" beside Save. Confirm an empty save like Clear. Keep
  incomplete rows separate; detect duplicate keys before converting to an object.
  Only schema paths address properties. Treat map keys as opaque data, including
  dots, and use safe own-property operations.

### D3. Visual editor layout

Top to bottom inside the existing `provider-config` section, after the summary line:

1. **Mode switch** `Visual | YAML` and a **Client preview** button.
2. **Provider defaults.** Type (select from advertisable types), default model
   (select over model rows plus free text), context window, max output tokens. When the
   type is `vllm`, or `vllm_thinking_param` is set, that field appears here instead of
   under Advanced.
3. **Models.** One collapsible row per entry showing the display name (alias, else ID):
   - Model ID and Alias.
   - **Reasoning efforts** as removable chips with an add input (suggestions from the
     schema, free text allowed) and a **Default effort** select limited to the chips.
     Removing the chip that is the default clears the default and announces it.
     Duplicate chips (case-insensitive) and a 33rd chip are refused in the UI.
   - **Overrides** disclosure with every model-scope field from the schema
     (`context_window`, `max_output_tokens`, `thinking_param`, `parse_reasoning`,
     `include_reasoning`, `vision_via`); empty means "inherit" and shows the provider
     value as placeholder. A "configured" marker shows when any is set. New model
     fields without dedicated controls appear here automatically.
   - **Set as default** and **Remove model** (two-step confirm).
   - A string entry and an object entry with only `id` are the same thing; the backend
     canonicalises on save.
4. **Upstream headers**, tagged **Proxy only**: name/value rows, with the note "Added to
   upstream requests, never sent to clients. Store credentials in Connection." Backend
   messages for credential headers, expansions and duplicates surface inline.
5. **Stall guard** summary line with a mode badge and the count of model overrides,
   opening the subsection (D5).
6. **Advanced settings.** A disclosure with a count of set fields. Set fields render as
   rows with a remove button. A search box filters the remaining schema fields by path
   and category (`fast_model`, `prompt cache`, `vision`), grouped by category; choosing
   one adds its row and focuses it. Control per `kind`: text, enum select, number with
   `min`/`max`, tri-state select (`Default`, `On`, `Off`) for pointer booleans,
   checkbox for plain booleans, one-per-line textarea for lists, key/value rows for
   maps. Nested paths create and prune parent objects.
7. **Save client config**, **Cancel**, **Clear** (existing confirm).

The summary line (`providerConfigSummary`) additionally reports the stall guard mode
and header count.

### D4. Client preview

A view inside the same panel, reached from the editor and returning to it. It shows
what an approved client receives before local settings apply, from the validate
endpoint's `advertised` result for the current draft:

- **Model picker:** display names, default model preselected.
- **Reasoning effort:** the selected model's efforts with its default selected;
  disabled and labelled "Provider default" when it has none.
- **Limits:** model ID, context window and max output for the selected model (model
  override, else provider value, else "Auto").
- **Discovery payload:** `advertised_yaml`, with a line stating how many upstream
  headers stay on the proxy. Headers are never shown here.
- When the draft contains `stall_guard`: "Only clients that advertise stall guard
  support receive these settings. Restart running clients to refresh discovery."

Out of scope and not to be added: a stop simulator, a classifier playground, any view
of user sessions, and any call to an upstream, a classifier or a client.

### D5. Stall guard is a subsection of client config

Schema additions in `proxyprofile`:

```go
type ClientStallGuard struct {
    Enabled   *bool    `json:"enabled,omitempty" yaml:"enabled,omitempty"`
    Shadow    *bool    `json:"shadow,omitempty" yaml:"shadow,omitempty"`
    Threshold *float64 `json:"threshold,omitempty" yaml:"threshold,omitempty"`
    MaxNudges *int     `json:"max_nudges,omitempty" yaml:"max_nudges,omitempty"`
}
```

Add a `StallGuard *ClientStallGuard` field tagged `stall_guard,omitempty` for both
JSON and YAML at the end of `ClientProviderConfig`, `ClientModelEntry` and its object
twin `clientModelEntryObject`, so existing canonical YAML is unchanged.
`Validate` enforces a finite threshold in [0, 1] and max nudges 1–3. The bounds are declared in `proxyprofile`; a test in `internal/config`
asserts they equal `MaxStallGuardNudges` and the threshold range there (`config`
imports `proxyprofile`, not the reverse). `IsSimple` and `IsZero` account for the new
field; an empty block is dropped on marshal. The top-level `enabled` ban is unaffected
because it checks top-level keys only. Add `stall_guard` to `allowedProviderMappingKeys`
so clean import does not mistake a block containing only `stall_guard: {enabled: true}`
for a provider named `stall_guard`. Test bare and wrapped forms separately.

Not distributed, by design: the classifier choice (`stall_guard.provider`), the
timeout, and any global switch. There is no "enable for all providers" control.

Subsection UI ("Client config / Stall guard", **Back to editor**, **Done**):

- **Provider mode** segmented control `Off | Shadow | On` with a one-line description.
  Off writes `enabled: false` and clears `shadow`; Shadow writes `enabled: true, shadow: true`; On
  writes `enabled: true, shadow: false`. Show an absent mode as Off without writing
  anything. Preserve partial overrides (e.g. just `shadow: true`) on unrelated edits;
  do not materialise inherited fields.
- **Completion threshold** (0–1, placeholder 0.2) and **Max nudges per run** (1–3,
  placeholder 1). Empty means the client's own default.
- **Classifier** (read-only): the proxy's default classify route from
  `state.defaults.classify`, and "N of M clients with access to this provider can also
  use it", computed from grants in state. A warning tone when N < M. With no default:
  "No proxy default classifier. Clients run local empty-turn checks only, unless they
  chose a classifier for the stall guard themselves." A **Client defaults** link opens
  the existing defaults editor (`provider-defaults.ts`), labelled as a proxy-wide
  change. Count distinct non-revoked clients granted active inference routes and the
  selected classifier route. This is grant coverage, not proof of local use.
- **Privacy note**, always visible when the mode is Shadow or On, or any model is:
  "The classifier sees excerpts of the user's request and the model's reply. Shadow
  sends the same excerpts."
- **Model overrides** table, one row per model: mode select
  `Inherit · <provider mode> | Off | Shadow | On`, threshold, max nudges. Inherited
  values show as placeholders; clearing a field inherits again. Numeric inputs are
  disabled when the effective mode is Off. Model-level Off writes `enabled: false`.
- A note when the provider type runs its own tool loop (`claude-bin`, `grok-bin`,
  `agy-bin`): the guard has no effect there yet. The type list comes from the schema
  endpoint.

**Clean pasted YAML** keeps a `stall_guard` block from a pasted local config and the
notice says: "Stall guard settings were kept and will be offered to compatible approved clients."

### D6. Distribution through discovery

- New capability token `stall-guard` (`proxyprofile.StallGuardDiscoveryCapability`) in
  the existing capabilities header. The client sends it; the proxy strips every
  `stall_guard` block (provider and model) from the advertised config unless it is
  present. `Advertised()` becomes `AdvertisedFor(caps)`; a model entry left with only
  an ID marshals as a string again.
- **Older clients** never see the field, so their strict model decoder is not
  triggered, and they behave exactly as today. Project into a fresh copy, cloning
  the model slice before stripping fields. Never mutate shared snapshots or cached
  discovery catalogs. Return nil when projected config is empty. **Older proxies** ignore the unknown
  token and send no field.
- A comment on `ClientModelEntry` records the rule: any new model-entry field must be
  capability-gated.
- Discovery is cached for the life of the client process. A policy change reaches a
  client the next time it starts. The UI save notice says so.
- Client config, and therefore stall guard policy, exists only for inference
  providers; relays and other families are unchanged.

### D7. Client-side merge, matching and inheritance

All in `internal/config`, in a new `proxy_stall_guard.go` (not `config.go`).

Resolution order for each of `enabled`, `shadow`, `threshold`, `max_nudges`; the first
set value wins:

1. local `providers.<name>.models[].stall_guard`
2. local `providers.<name>.stall_guard`
3. discovered model entry `stall_guard`
4. discovered provider `stall_guard`
5. the client's shared `stall_guard` block (`enabled` defaults to false)

Rules:

- **Hard local opt-out.** If the local file sets
  `providers.<name>.stall_guard.enabled: false`, every discovered stall guard value for
  that provider, including model entries, is discarded. Existing explicit local model
  opt-ins still work. Local provider `shadow: true` likewise cannot be switched to
  active nudging by a discovered model.
- **Local model opt-out.** A local model entry with `stall_guard.enabled: false` wins
  for that model.
- **Not using the proxy** for a provider (`proxy.direct`, a `proxy.providers` list that
  omits it, or no grant) means nothing is discovered for it and nothing applies.
- **Model matching** uses the existing matcher (`ModelConfigForProviderModel`): exact
  ID or alias, then declared effort variants; built-in effort variants fall back to the
  base model as in `runtime/engine.go`. An unlisted model inherits the provider
  policy.
- Keep discovered provider and model policies **separate** from local fields, even
  when the local `models` list is absent. Attach an unexported runtime-only policy
  snapshot to a fresh provider `StallGuardOverride` (similar to `decodeErr`); do not
  copy discovered values into exported pointers where they look like local consent.
  Keep existing list replacement unchanged. When local `models` replaces the list,
  match a local alias to discovered policy via its upstream ID and effort, not an
  unrelated remote alias. Reuse the matcher for both lists; do not add picker rows.
- `StallGuardPolicy` gains `FromProxy`: true when the value that made `Enabled` true
  came from steps 3 or 4.
- `StallGuardEnabled()` also reports discovered enablement, so the engine is wired.
- Discovered policy is runtime state. It is never written back to the user's config
  file by any config save path. Keep the refusal in `proxy_save_test.go` intact.

### D8. Privacy: where excerpts may go

The proxy may supply a default policy, not permission to use an unrelated local
classifier or credential. Treat the classifier grant and inference grant separately.

When a policy is `FromProxy`, the classifier layer runs only if one of these holds:

- the resolved classifier is the approved and bound proxy `defaults.classify`
  route from the same discovery response. Retain the applicable default's identity
  from `bindDiscoveredProxy` / `resolveProxySlots`, not just a selector string. Check
  the managed binding and grant (`ProxyConnection`), never a URL prefix. No implicit
  fallback to a built-in or a classifier chosen for another purpose; or
- the local file sets `stall_guard.provider` explicitly and its normal resolution
  succeeds. A missing or revoked managed grant never falls back to a direct key.

Otherwise that policy runs deterministic rules only (empty-turn recovery and the
question check, which make no network call), and one info-level diagnostic line names
the reason. In particular, a locally configured classify provider with its own key, or
the built-in TypeSafe default with a local key, is never used on the strength of a
proxy policy alone.

Mechanics: `engine.StallGuardPolicy` gains `DeterministicOnly bool`; the engine skips
the gate when it is set. The policy closure in `runtime/engine.go` sets it from a new
`(*Config).StallGuardClassifierAllowedForProxy()`. Check per stop before building
classifier evidence. One engine may switch from a locally enabled model to a
proxy-enabled one: do not disable or allow the shared gate globally. Do not change
shared nudge budgets, restart behaviour, or stop detection.

Other properties:

- Policies carry no secrets, endpoints or classifier identity. No excerpts go to the
  admin UI or discovery API. A proxied classifier request uses existing ledger and
  payload-debug rules; no prompts, excerpts or credentials in policy diagnostics.
- Shadow mode sends the same excerpts; the UI and docs say so.
- Locally enabled policies (`FromProxy` false) behave exactly as today.

### D9. Compatibility of existing flows

- **Create** (`route-form.ts`): unchanged. YAML textarea, **Import pasted term-llm
  YAML**, `config_yaml` in the draft and `provider_config_yaml` in the commit. The
  file does not grow. After creation the operator uses the Client config tab.
- **Edit:** the new editor. Opens in visual mode; YAML mode gives today's textarea and
  **Clean pasted YAML**.
- **Read-only mode:** summary, a static model table (name, efforts, default, limits),
  header names with the Proxy only tag, the stall guard mode and overrides as text,
  and the canonical YAML. No controls, no schema or validate calls beyond state.
- **Relay providers** still reject client config.
- **Storage:** no migration. The new field is part of the stored JSON.
- **Export/import:** `providers.<id>.client.stall_guard` round-trips through
  `ExportYAML` and the import preview. Exercise both persisted UI state and file
  reload, including `false` and zero override values.
- **Health evidence:** changing only `stall_guard` must not change a route's
  `healthFingerprint`.

## Acceptance fixture

Use this exact config (CDCK/MoM on vLLM) end to end. In phase 1 add it as
`internal/proxyprofile/testdata/cdck_mom.yml` and reuse it in frontend tests:

```yaml
type: vllm
model: CDCK/MoM
models:
  - id: CDCK/MoM
    alias: qwen-flash-next
    reasoning_efforts:
      - none
      - low
      - medium
      - xhigh
    default_reasoning_effort: xhigh
context_window: 300000
max_output_tokens: 30000
vllm_thinking_param: enable_thinking
headers:
  X-Discourse-AI-Site: sam
```

Baseline checked during planning: the current Go parser, JSON round trip and YAML
marshaller preserve this fixture, and `Advertised()` drops its one header. The new
editor and endpoints must meet the following acceptance criteria:

- Parses, validates, and `MarshalClientProviderYAML` returns it byte for byte (without
  the trailing newline). JSON → YAML through the validate endpoint gives the same text.
- Visual mode shows: type `vllm`; default model `CDCK/MoM`; context window 300000; max
  output 30000; vLLM thinking param `enable_thinking` among provider defaults; one
  model row titled `qwen-flash-next` with ID `CDCK/MoM`, chips `none low medium xhigh`
  and default `xhigh`; one header `X-Discourse-AI-Site` = `sam` tagged Proxy only;
  stall guard Off; Advanced count 0.
- Opening visual mode and saving without edits stores an identical config.
- Client preview shows picker entry `qwen-flash-next`, effort `xhigh` selected of four,
  model ID `CDCK/MoM`, context 300,000, max output 30,000, "1 upstream header stays on
  the proxy", and a payload with no `headers` key.
- Setting stall guard to Shadow and the model row to On with threshold 0.35, then
  saving, adds only the two `stall_guard` blocks. A discovery request without the
  `stall-guard` capability returns the payload unchanged from before; with it, both
  blocks are present.

## Phases

Each phase ends with `gofmt` on changed Go files, `make check-changed`, `make complexity`, and the frontend
checks in `frontend/README.md` when `frontend/` changed.

### Phase 1: backend schema and strict draft validation

- `internal/proxyprofile/client_schema.go`: catalog types, metadata table, reflection
  walk, `ClientConfigSchema()`.
- `internal/proxyprofile/client_config.go`: `ParseClientProviderJSON`, `FieldError`.
- `internal/app/proxy/provider_config.go` and `admin.go`: schema and validate routes;
  keep the existing YAML PUT. Require admin auth, matching Origin and CSRF as
  applicable to the method. No new public endpoints.
- Tests: `client_schema_test.go` (parity both ways, tri-state derivation, every
  `kind` covered), `client_config_test.go` (fixture round trip, JSON strictness,
  forbidden fields in JSON, error paths), a new
  `internal/app/proxy/provider_config_api_test.go` (validate never changes revision;
  validation with `config`, with `yaml`, with both, with neither; auth/CSRF failures;
  canonical YAML through the existing PUT; relay rejection; read-only mode refuses
  the PUT as today).

### Phase 2: visual editor without stall guard

- New flat modules in `frontend/proxy/`, each well under 400 lines:
  `client-config-draft.ts` (draft store, path get/set/prune, dirty tracking),
  `client-config-editor.ts` (shell, mode switch, save/cancel/clear),
  `client-config-models.ts`, `client-config-headers.ts`,
  `client-config-advanced.ts`, `client-config-preview.ts`,
  `client-config-readonly.ts`, `client-config.css` (imported by the editor module, as
  `credentials.css` is).
- `provider-config.ts` keeps `providerConfigSummary` and `providerConfigSection` as
  the entry point and delegates. `src/api/proxy-client.ts` gains
  `providerConfigSchema()`, `validateProviderConfig()` and the completed type.
- Rendering follows the proxy UI rules: DOM helpers from `dom.ts`, text nodes only, no
  HTML insertion, no Preact.
- Accessibility: every control labelled; chips are buttons with "Remove <effort>"
  labels; mode switch and segmented controls use `aria-pressed`; focus moves to a newly
  added row and returns to the trigger on removal; errors are announced through
  `context.announce`; usable at 390 px width with the model overrides table stacking.
- Tests: `client-config-draft.test.ts`, `client-config-editor.test.ts` (fixture
  renders as specified; unedited save is identical; mode switches call validate and
  keep text on failure; unknown field in the draft survives a visual edit; 409 keeps
  the draft; stale responses, sign-out and provider changes), `client-config-models.test.ts` (chips, default clearing, limits),
  `client-config-advanced.test.ts` (search, every kind, nested prune),
  `client-config-preview.test.ts` (no headers in output), and the existing
  `provider-config.test.ts` updated for YAML mode and read-only. Extend
  `frontend/e2e/proxy-layout.spec.ts` with the Client config tab at desktop and mobile
  sizes.

### Phase 3: stall guard schema and editor subsection

- `ClientStallGuard`, validation, `IsSimple`/`IsZero`, schema metadata (marked primary;
  includes the own-loop type list), `AdvertisedFor(caps)` and the capability constant.
- `clientProviders` passes capabilities to `AdvertisedFor`.
- `frontend/proxy/client-config-stall-guard.ts` and its test (mode mapping in both
  directions, inheritance placeholders, classifier coverage count and warning, privacy
  note visibility, no global control present).
- Tests: `provider_headers_test.go` or a new `provider_stall_guard_test.go` (payload
  without the capability contains no `stall_guard` and decodes with the strict model
  decoder; payload with it contains both scopes; headers still absent; health
  fingerprint and grant authority unchanged; export/import round trip). Alternate
  capable and legacy requests against the same snapshot, including a model with
  only ID and guard. Verify `allowedProviderMappingKeys` and read back stored JSON
  after a restart. A missing capability must not drop the provider or its models.

Phases 1–3 change nothing on any client: no released or current client requests the
capability yet.

### Phase 4: client consumption

- `internal/config/proxy_discovery.go`: send the capability; call the policy merge in
  `proxy_stall_guard.go` separately from `convertDiscoveredModels` (D7). Capture
  applicable classifier provenance in `proxy_routes.go` / `proxy_slots.go`.
- `internal/config/stall_guard.go`: resolution order of D7, `FromProxy`,
  `StallGuardEnabled`, `StallGuardClassifierAllowedForProxy`.
- `internal/llm/engine/stall_guard.go`: `DeterministicOnly`.
- `internal/app/runtime/engine.go`: set it in the policy closure.
- `config.go` must not grow: no new field on `ProviderConfig` or `Config`.
- Tests in `internal/config/proxy_stall_guard_test.go` using the `fetchProxyProviders`
  seam from `proxy_discovery_test.go`: each resolution step independently for each
  field; hard local opt-out discards model-level discovered `enabled: true`; local
  model opt-out; alias, ID and effort-variant matching; unlisted model inherits;
  local `models` declared with discovered overrides; `proxy.direct` provider gets
  nothing; saving config does not persist discovered policy; classifier allowed for an applicable
  same-proxy default binding and for explicit local `stall_guard.provider`, refused for a
  local-key classify provider and for the built-in default. Engine test: a
  `DeterministicOnly` policy never calls the gate but still nudges an empty turn.
  Test a mixed local/proxy run, Shadow, missing grant, explicit direct exception,
  mismatched local selector, no default with TypeSafe granted and a named classifier.
  Extend `TestEndToEndClientDiscoversProviderFromLiveProxyService` in
  `internal/app/proxy/provider_config_test.go` with a scoped test token, actual
  v2 discovery and policy resolution, no live classifier or real credentials.

### Phase 5: documentation and rollout

- `docs-site/content/guides/credential-proxy.md`: Client config editor, proxy-only
  headers, stall guard subsection, capability and version note, the fixture as the
  worked example.
- `docs-site/content/reference/configuration.md` (Stall guard): precedence table from
  D7, the hard opt-out line, the classifier rule from D8.
- `docs-site/content/guides/classify.md` (Stall guard, Privacy): what a proxy-enabled
  policy may send and where.
- `frontend/README.md`: the two new admin endpoints and the "backend owns the schema"
  rule. `internal/proxyprofile` doc comment if its purpose line changes;
  `make docs`.
- Update the note in [stall-guard.md](../stall-guard.md) to mention central distribution.
- Rollout: ship Phases 1–3 in one proxy release; Phase 4 in the same or a later client
  release. Operators start with Shadow on one provider, read `would_nudge` lines in
  client diagnostics, then move to On.

## Edge cases

- Draft with zero models and a `model` set: valid; the preview picker shows the single
  default model.
- Model with alias only (no ID): allowed by the backend; row title is the alias and
  the ID input shows it as required-or-alias.
- Default model that matches no row: kept as free text; no row is invented.
- `allowed_models` rejects whitespace and wildcards; the list control shows the
  backend message.
- Plain booleans (`responses.multi_agent.enabled`) cannot express "explicitly false";
  the checkbox removes the key when off.
- Numeric fields cleared to empty remove the key; `0` for `context_window` is the same
  as unset.
- Clearing every field yields an empty config; Save then requires Clear confirmation.
- A config holding only headers advertises nothing (`Advertised` returns nil today);
  the preview says "Clients receive no settings for this provider."
- A provider-level threshold with mode Off is kept: it is the default for model rows
  set to On.
- Stall guard set on a model that is later removed disappears with the row.
- Two admins editing: revision conflict path in D2.
- 64 KiB YAML cap applies to YAML mode; the JSON path enforces the same cap on the
  marshalled YAML.

## Risks

- **Proxy downgrade.** A proxy binary from before Phase 3 cannot load a stored config
  whose model entries contain `stall_guard` (strict decoder). Before downgrading, clear
  stall guard settings or export, strip and re-import. Document in the release note.
- **Schema metadata drift.** Categories and bounds are hand-written; only presence is
  enforced by the parity test. Bounds are additionally exercised by a table test that
  feeds each catalog `min`/`max` edge through `Validate`.
- **Behaviour change at a distance.** An operator can change how clients' agent runs
  continue. Mitigations: off by default, per provider or model only, one-line local
  opt-out, budget of at most 3 nudges, change applies only on client restart, and
  Shadow as the first step.
- **Classifier rule is conservative.** A client with only a local classifier gets
  deterministic checks from a proxy policy and the operator may expect more. The
  coverage line in the subsection and the diagnostic line make this visible.
- **Uncalibrated threshold.** Still open in [stall-guard.md](../stall-guard.md); central
  distribution widens the audience for a guess. Shadow-first rollout is the mitigation.
- **Bundle and file size.** Several small modules instead of one; `route-form.ts` and
  `config.go` must not grow. `make complexity` guards the Go side.

## Decisions taken

- Clean pasted YAML keeps valid `stall_guard` settings and calls them out for review.
- An explicit local `stall_guard.provider` is sufficient if normally resolvable;
  missing managed grants still fail closed.
- Creation stays YAML. Use the visual editor on the saved provider.

## Verification

```sh
make test PKG='./internal/proxyprofile ./internal/app/proxy ./internal/config ./internal/llm/engine ./internal/app/runtime' ARGS=-count=1
(cd frontend && npx vitest run --config vite.proxy.config.ts)
npm --prefix frontend run format:check && npm --prefix frontend run lint && npm --prefix frontend run typecheck
npm --prefix frontend run test
make frontend
make docs
make plans-lint
make complexity
make check-changed
make check-changed ARGS=--all
```

Plus the Playwright proxy layout run described in `frontend/README.md`, and a manual
pass of the acceptance fixture against a local proxy with one current and one
pre-capability client.
