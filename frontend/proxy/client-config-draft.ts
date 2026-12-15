import { pendingFields } from './client-config-pending';
import type {
  ProxyClient,
  ProxyClientConfigSchema,
  ProxyClientStallGuard,
  ProxyProviderClientConfig,
  ProxyProviderClientModel,
  ProxyState,
  ProxyValidatedProviderConfig,
} from '../src/api/proxy-client';
import type { UIContext } from './dom';
import type { ProviderGroup } from './provider-groups';

export type ClientConfigMode = 'visual' | 'yaml';
export type ClientConfigView = 'editor' | 'preview';

export interface ClientConfigError {
  message: string;
  path?: string;
}

export interface ClientConfigConflict {
  serverRevision: number;
  serverConfig?: ProxyProviderClientConfig;
  serverYAML: string;
  configChanged: boolean;
}

export interface ClientConfigDraft {
  providerId: string;
  baseRevision: number;
  originalConfig: ProxyProviderClientConfig;
  originalYAML: string;
  mode: ClientConfigMode;
  view: ClientConfigView;
  config: ProxyProviderClientConfig;
  yaml: string;
  dirty: boolean;
  generation: number;
  requiresYAML?: string;
  notice?: string;
  error?: ClientConfigError;
  conflict?: ClientConfigConflict;
  preview?: ProxyValidatedProviderConfig;
}

interface ClientConfigStore {
  epoch: number;
  drafts: Map<string, ClientConfigDraft>;
  schema?: ProxyClientConfigSchema;
  schemaPromise?: Promise<ProxyClientConfigSchema>;
}

export const UNSAFE_INTEGER_YAML_REASON =
  'This configuration contains an integer outside JavaScript’s safe range. Edit it in YAML mode to preserve exact values.';

const stores = new WeakMap<object, ClientConfigStore>();

function isPlainRecord(value: unknown): value is Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
  const proto = Object.getPrototypeOf(value);
  return proto === Object.prototype || proto === null;
}

export function cloneConfig(config?: ProxyProviderClientConfig): ProxyProviderClientConfig {
  return config ? structuredClone(config) : {};
}

/** Reports whether any integer value falls outside JS's exact safe integer range. */
export function hasUnsafeInteger(value: unknown): boolean {
  if (typeof value === 'number') {
    return Number.isFinite(value) && Number.isInteger(value) && !Number.isSafeInteger(value);
  }
  if (Array.isArray(value)) return value.some(hasUnsafeInteger);
  if (isPlainRecord(value)) {
    return Object.keys(value).some((key) => hasUnsafeInteger(value[key]));
  }
  return false;
}

export function hasStallGuardValues(guard?: ProxyClientStallGuard): boolean {
  if (!guard) return false;
  return (
    guard.enabled !== undefined ||
    guard.shadow !== undefined ||
    guard.threshold !== undefined ||
    guard.max_nudges !== undefined
  );
}

export function hasStallGuardConfig(config?: ProxyProviderClientConfig | null): boolean {
  if (!config) return false;
  if (hasStallGuardValues(config.stall_guard)) return true;
  return (config.models ?? []).some(
    (entry) =>
      typeof entry === 'object' && entry !== null && hasStallGuardValues(entry.stall_guard),
  );
}

function normalizeModelEntry(entry: ProxyProviderClientModel): unknown {
  if (typeof entry === 'string') return entry;
  const normalized = normalizeValue(entry);
  if (
    isPlainRecord(normalized) &&
    Object.keys(normalized).length === 1 &&
    typeof normalized.id === 'string' &&
    normalized.id.trim() !== ''
  ) {
    return normalized.id.trim();
  }
  return normalized;
}

function normalizeValue(value: unknown, key?: string): unknown {
  if (value === undefined) return undefined;
  if (Array.isArray(value)) {
    const items = (
      key === 'models'
        ? value.map((item) => normalizeModelEntry(item as ProxyProviderClientModel))
        : value.map((item) => normalizeValue(item))
    ).filter((item) => item !== undefined);
    return items.length ? items : undefined;
  }
  if (isPlainRecord(value)) {
    const out = Object.create(null) as Record<string, unknown>;
    let count = 0;
    for (const prop of Object.keys(value).sort()) {
      const normalized = normalizeValue(value[prop], prop);
      if (normalized !== undefined) {
        out[prop] = normalized;
        count++;
      }
    }
    return count ? out : undefined;
  }
  return value;
}

export function configsEqual(
  left?: ProxyProviderClientConfig,
  right?: ProxyProviderClientConfig,
): boolean {
  return (
    JSON.stringify(normalizeValue(left ?? {}) ?? {}) ===
    JSON.stringify(normalizeValue(right ?? {}) ?? {})
  );
}

function storeScope(contextOrScope: UIContext | object): object {
  return 'sessionScope' in contextOrScope && contextOrScope.sessionScope
    ? contextOrScope.sessionScope
    : contextOrScope;
}

function getStore(contextOrScope: UIContext | object): ClientConfigStore {
  const scope = storeScope(contextOrScope);
  let store = stores.get(scope);
  if (!store) {
    store = { epoch: 0, drafts: new Map() };
    stores.set(scope, store);
  }
  return store;
}

export function getClientConfigStoreEpoch(context: UIContext): number {
  return getStore(context).epoch;
}

/** Clears every draft and cached schema for an authenticated UI session. */
export function clearClientConfigStore(contextOrScope: UIContext | object): void {
  const store = stores.get(storeScope(contextOrScope));
  if (!store) return;
  store.epoch++;
  store.drafts.clear();
  store.schema = undefined;
  store.schemaPromise = undefined;
}

export function getClientConfigDraft(
  context: UIContext,
  providerId: string,
): ClientConfigDraft | undefined {
  return getStore(context).drafts.get(providerId);
}

export function deleteClientConfigDraft(context: UIContext, providerId: string): void {
  const store = getStore(context);
  const existing = store.drafts.get(providerId);
  if (existing) existing.generation++;
  store.drafts.delete(providerId);
}

function createDraft(group: ProviderGroup, state: ProxyState): ClientConfigDraft {
  const originalConfig = cloneConfig(group.config);
  const originalYAML = group.config_yaml ?? '';
  const unsafeInt = hasUnsafeInteger(group.config);
  return {
    providerId: group.id,
    baseRevision: state.revision,
    originalConfig,
    originalYAML,
    mode: unsafeInt ? 'yaml' : 'visual',
    view: 'editor',
    config: cloneConfig(group.config),
    yaml: originalYAML,
    dirty: false,
    generation: 1,
    ...(unsafeInt ? { requiresYAML: UNSAFE_INTEGER_YAML_REASON } : {}),
  };
}

export function getOrCreateClientConfigDraft(
  context: UIContext,
  group: ProviderGroup,
  state: ProxyState,
): ClientConfigDraft {
  const store = getStore(context);
  const existing = store.drafts.get(group.id);
  if (existing) return existing;
  const created = createDraft(group, state);
  store.drafts.set(group.id, created);
  return created;
}

export function resetClientConfigDraft(
  context: UIContext,
  group: ProviderGroup,
  state: ProxyState,
): ClientConfigDraft {
  deleteClientConfigDraft(context, group.id);
  return getOrCreateClientConfigDraft(context, group, state);
}

export function syncDraftDirty(draft: ClientConfigDraft): boolean {
  draft.dirty =
    draft.mode === 'yaml'
      ? draft.yaml !== draft.originalYAML
      : pendingFields(draft.config).size > 0 || !configsEqual(draft.config, draft.originalConfig);
  return draft.dirty;
}

export function touchClientConfigDraft(draft: ClientConfigDraft): void {
  draft.generation++;
  draft.error = undefined;
  draft.preview = undefined;
  draft.view = 'editor';
  syncDraftDirty(draft);
}

export function rebaseClientConfigDraft(
  draft: ClientConfigDraft,
  state: ProxyState,
  group: ProviderGroup,
): void {
  const conflict = draft.conflict;
  draft.baseRevision = conflict ? conflict.serverRevision : state.revision;
  draft.originalConfig = cloneConfig(conflict ? conflict.serverConfig : group.config);
  draft.originalYAML = conflict ? conflict.serverYAML : (group.config_yaml ?? '');
  draft.conflict = undefined;
  touchClientConfigDraft(draft);
}

/** Reconciles cached drafts against a refreshed ProxyState snapshot. */
export function reconcileClientConfigStore(context: UIContext, state: ProxyState): void {
  const store = getStore(context);
  const providersById = new Map(state.providers.map((provider) => [provider.id, provider]));
  for (const [providerId, draft] of store.drafts) {
    const provider = providersById.get(providerId);
    if (!provider || provider.family !== 'inference') {
      draft.generation++;
      store.drafts.delete(providerId);
      continue;
    }
    const serverYAML = provider.config_yaml ?? '';
    if (!draft.dirty) {
      const serverConfig = cloneConfig(provider.config);
      if (
        draft.baseRevision !== state.revision ||
        draft.originalYAML !== serverYAML ||
        !configsEqual(draft.originalConfig, serverConfig)
      ) {
        draft.baseRevision = state.revision;
        draft.originalConfig = serverConfig;
        draft.originalYAML = serverYAML;
        draft.config = cloneConfig(provider.config);
        draft.yaml = serverYAML;
        draft.conflict = undefined;
        draft.error = undefined;
        draft.notice = undefined;
        draft.preview = undefined;
        draft.view = 'editor';
        const unsafeInt = hasUnsafeInteger(provider.config);
        if (unsafeInt) {
          draft.mode = 'yaml';
          draft.requiresYAML = UNSAFE_INTEGER_YAML_REASON;
        } else if (draft.requiresYAML === UNSAFE_INTEGER_YAML_REASON) {
          draft.requiresYAML = undefined;
        }
        draft.generation++;
      }
      continue;
    }
    if (draft.baseRevision !== state.revision) {
      draft.conflict = {
        serverRevision: state.revision,
        serverConfig: provider.config ? cloneConfig(provider.config) : undefined,
        serverYAML,
        configChanged: serverYAML !== draft.originalYAML,
      };
    }
  }
}

export function getCachedClientConfigSchema(
  context: UIContext,
): ProxyClientConfigSchema | undefined {
  return getStore(context).schema;
}

/** Loads and caches the schema catalog for the lifetime of this UI session. */
export function loadClientConfigSchema(
  context: UIContext,
  api: ProxyClient,
): Promise<ProxyClientConfigSchema> {
  const store = getStore(context);
  if (store.schema) return Promise.resolve(store.schema);
  if (store.schemaPromise) return store.schemaPromise;
  const capturedEpoch = store.epoch;
  const promise = api
    .providerConfigSchema()
    .then((schema) => {
      if (store.epoch === capturedEpoch) store.schema = schema;
      return schema;
    })
    .finally(() => {
      if (store.schemaPromise === promise) store.schemaPromise = undefined;
    });
  store.schemaPromise = promise;
  return promise;
}
