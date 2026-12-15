import { describe, expect, it, vi } from 'vitest';
import {
  ProxyClient,
  type ProxyAdminRoute,
  type ProxyClientConfigSchema,
  type ProxyProviderClientConfig,
  type ProxyState,
} from '../src/api/proxy-client';
import {
  clearClientConfigStore,
  configsEqual,
  deleteClientConfigDraft,
  getCachedClientConfigSchema,
  getClientConfigDraft,
  getClientConfigStoreEpoch,
  getOrCreateClientConfigDraft,
  hasUnsafeInteger,
  loadClientConfigSchema,
  rebaseClientConfigDraft,
  reconcileClientConfigStore,
  resetClientConfigDraft,
  touchClientConfigDraft,
  UNSAFE_INTEGER_YAML_REASON,
} from './client-config-draft';
import type { UIContext } from './dom';
import type { ProviderGroup } from './provider-groups';

const sampleRoute: ProxyAdminRoute = {
  serves: [],
  profile: '',
  provider: 'cdck',
  name: 'cdck',
  local_prefix: '/cdck/',
  upstream: 'https://example.invalid/v1',
  enabled: true,
  allow_insecure_http: false,
  caller_auth: { header: 'Authorization', prefix: 'Bearer ' },
  set_headers: {},
  billing: 'local',
};

const sampleSchema: ProxyClientConfigSchema = {
  fields: [
    { path: 'type', scope: 'provider', kind: 'enum', category: 'Defaults', primary: true },
    { path: 'model', scope: 'provider', kind: 'string', category: 'Defaults', primary: true },
  ],
  limits: { models: 256, reasoning_efforts: 32, headers: 32 },
  effort_suggestions: ['none', 'low', 'medium', 'high', 'xhigh'],
  provider_types: ['vllm', 'openai'],
  own_loop_types: ['claude-bin'],
};

function makeContext(sessionScope?: object): UIContext {
  return {
    async run(action) {
      await action();
      return true;
    },
    refresh: vi.fn().mockResolvedValue(undefined),
    announce: vi.fn(),
    toast: vi.fn(),
    navigate: vi.fn(),
    protectToken: vi.fn(),
    ...(sessionScope ? { sessionScope } : {}),
  };
}

function makeGroup(config?: ProxyProviderClientConfig, configYAML = ''): ProviderGroup {
  return {
    id: 'cdck',
    label: 'Discourse AI',
    family: 'inference',
    status: 'green',
    reason: '',
    routes: [sampleRoute],
    ...(config ? { config } : {}),
    ...(configYAML ? { config_yaml: configYAML } : {}),
  };
}

function makeState(
  revision: number,
  config?: ProxyProviderClientConfig,
  configYAML = '',
): ProxyState {
  return {
    defaults: null,
    auth: 'bearer',
    mode: 'ui',
    revision,
    routes: [sampleRoute],
    providers: [
      {
        id: 'cdck',
        label: 'Discourse AI',
        family: 'inference',
        status: 'green',
        reason: '',
        routes: ['cdck'],
        ...(config ? { config } : {}),
        ...(configYAML ? { config_yaml: configYAML } : {}),
      },
    ],
    secrets: [],
    callers: [],
    admin_keys: [],
    csrf: 'csrf-token',
  };
}

describe('client-config-draft', () => {
  it('detects unsafe JS integers while accepting safe ints and floats', () => {
    expect(hasUnsafeInteger({ context_window: 300000, min_p: 0.15 })).toBe(false);
    expect(hasUnsafeInteger({ file_upload: { max_native_bytes: Number.MAX_SAFE_INTEGER } })).toBe(
      false,
    );
    expect(
      hasUnsafeInteger({ file_upload: { max_native_bytes: Number.MAX_SAFE_INTEGER + 1 } }),
    ).toBe(true);
    expect(hasUnsafeInteger({ models: [{ id: 'a', context_window: -(2 ** 53) }] })).toBe(true);
  });

  it('compares configs safely including string vs object models, unknown keys, and __proto__ map keys', () => {
    expect(
      configsEqual(
        { type: 'vllm', models: ['CDCK/MoM'] },
        { type: 'vllm', models: [{ id: 'CDCK/MoM' }], headers: {} },
      ),
    ).toBe(true);

    const withProtoA = {
      model_map: JSON.parse('{"__proto__":"upstream","a.b":"c"}') as Record<string, string>,
    };
    const withProtoB = {
      model_map: JSON.parse('{"a.b":"c","__proto__":"upstream"}') as Record<string, string>,
    };
    const withProtoC = {
      model_map: JSON.parse('{"__proto__":"other","a.b":"c"}') as Record<string, string>,
    };
    expect(configsEqual(withProtoA, withProtoB)).toBe(true);
    expect(configsEqual(withProtoA, withProtoC)).toBe(false);

    const unknownA = { type: 'vllm', future_flag: true } as ProxyProviderClientConfig;
    const unknownB = { type: 'vllm', future_flag: false } as ProxyProviderClientConfig;
    expect(configsEqual(unknownA, unknownB)).toBe(false);
  });

  it('scopes drafts to the UI sessionScope and clears them on sign-out/disposal', () => {
    const scopeA = {};
    const scopeB = {};
    const ctxA1 = makeContext(scopeA);
    const ctxA2 = makeContext(scopeA);
    const ctxB = makeContext(scopeB);
    const group = makeGroup({ type: 'vllm' }, 'type: vllm');
    const state = makeState(3, { type: 'vllm' }, 'type: vllm');

    const draft = getOrCreateClientConfigDraft(ctxA1, group, state);
    draft.config.model = 'CDCK/MoM';
    touchClientConfigDraft(draft);

    // Same sessionScope shares the dirty draft; another sessionScope is isolated.
    expect(getClientConfigDraft(ctxA2, 'cdck')).toBe(draft);
    expect(getClientConfigDraft(ctxB, 'cdck')).toBeUndefined();

    const epochBefore = getClientConfigStoreEpoch(ctxA1);
    clearClientConfigStore(scopeA);
    expect(getClientConfigStoreEpoch(ctxA1)).toBeGreaterThan(epochBefore);
    expect(getClientConfigDraft(ctxA1, 'cdck')).toBeUndefined();
  });

  it('starts in YAML mode when server config contains an unsafe integer', () => {
    const ctx = makeContext();
    const unsafeCfg: ProxyProviderClientConfig = {
      file_upload: { max_native_bytes: 9007199254740992 },
    };
    const draft = getOrCreateClientConfigDraft(
      ctx,
      makeGroup(unsafeCfg, 'file_upload:\n  max_native_bytes: 9007199254740993'),
      makeState(1, unsafeCfg),
    );
    expect(draft.mode).toBe('yaml');
    expect(draft.requiresYAML).toBe(UNSAFE_INTEGER_YAML_REASON);
  });

  it('reconciles refreshes: drops deleted providers, updates clean drafts, marks dirty conflicts', () => {
    const ctx = makeContext();
    const initialCfg: ProxyProviderClientConfig = { type: 'vllm', model: 'A' };
    const state1 = makeState(1, initialCfg, 'type: vllm\nmodel: A');
    const draft = getOrCreateClientConfigDraft(
      ctx,
      makeGroup(initialCfg, 'type: vllm\nmodel: A'),
      state1,
    );

    // A refresh invalidates both the payload and the previous preview view.
    draft.view = 'preview';
    draft.preview = {
      config: initialCfg,
      advertised: initialCfg,
      config_yaml: draft.yaml,
      advertised_yaml: draft.yaml,
    };
    const state2 = makeState(2, { type: 'vllm', model: 'B' }, 'type: vllm\nmodel: B');
    reconcileClientConfigStore(ctx, state2);
    expect(draft.view).toBe('editor');
    expect(draft.preview).toBeUndefined();
    expect(draft.baseRevision).toBe(2);
    expect(draft.config.model).toBe('B');
    expect(draft.conflict).toBeUndefined();

    // Dirty draft keeps its edits and baseRevision, recording conflict on revision 3.
    draft.config.model = 'LOCAL_EDIT';
    touchClientConfigDraft(draft);
    const state3 = makeState(3, { type: 'vllm', model: 'C' }, 'type: vllm\nmodel: C');
    reconcileClientConfigStore(ctx, state3);
    expect(draft.baseRevision).toBe(2);
    expect(draft.config.model).toBe('LOCAL_EDIT');
    expect(draft.conflict).toEqual({
      serverRevision: 3,
      serverConfig: { type: 'vllm', model: 'C' },
      serverYAML: 'type: vllm\nmodel: C',
      configChanged: true,
    });

    // Rebasing adopts revision 3 without losing the local edit.
    rebaseClientConfigDraft(
      draft,
      state3,
      makeGroup({ type: 'vllm', model: 'C' }, 'type: vllm\nmodel: C'),
    );
    expect(draft.baseRevision).toBe(3);
    expect(draft.conflict).toBeUndefined();
    expect(draft.config.model).toBe('LOCAL_EDIT');
    expect(draft.dirty).toBe(true);

    // Resetting restores the clean server state.
    const fresh = resetClientConfigDraft(
      ctx,
      makeGroup({ type: 'vllm', model: 'C' }, 'type: vllm\nmodel: C'),
      state3,
    );
    expect(fresh.dirty).toBe(false);
    expect(fresh.config.model).toBe('C');

    // Deleted provider drops its draft.
    reconcileClientConfigStore(ctx, { ...state3, providers: [] });
    expect(getClientConfigDraft(ctx, 'cdck')).toBeUndefined();
    deleteClientConfigDraft(ctx, 'cdck');
  });

  it('caches schema per session, deduplicates concurrent fetches, and discards stale loads after clear', async () => {
    const scope = {};
    const ctx = makeContext(scope);
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    let resolveSchema!: (schema: ProxyClientConfigSchema) => void;
    const spy = vi.spyOn(api, 'providerConfigSchema').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveSchema = resolve;
        }),
    );

    const p1 = loadClientConfigSchema(ctx, api);
    const p2 = loadClientConfigSchema(ctx, api);
    expect(spy).toHaveBeenCalledTimes(1);
    expect(p1).toBe(p2);

    // Clearing the store while in-flight prevents stale schema caching.
    clearClientConfigStore(scope);
    resolveSchema(sampleSchema);
    await p1;
    expect(getCachedClientConfigSchema(ctx)).toBeUndefined();

    // Subsequent load caches for the session lifetime.
    spy.mockResolvedValueOnce(sampleSchema);
    const loaded = await loadClientConfigSchema(ctx, api);
    expect(loaded).toEqual(sampleSchema);
    expect(getCachedClientConfigSchema(ctx)).toEqual(sampleSchema);
    await loadClientConfigSchema(ctx, api);
    expect(spy).toHaveBeenCalledTimes(2);
  });
});
