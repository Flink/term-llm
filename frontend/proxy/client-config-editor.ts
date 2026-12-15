import './client-config-editor.css';
import {
  ProxyAPIError,
  type ProxyClient,
  type ProxyClientConfigSchema,
  type ProxyProviderClientConfig,
  type ProxyState,
} from '../src/api/proxy-client';
import {
  cloneConfig,
  deleteClientConfigDraft,
  getCachedClientConfigSchema,
  getClientConfigDraft,
  getClientConfigStoreEpoch,
  getOrCreateClientConfigDraft,
  hasStallGuardConfig,
  hasUnsafeInteger,
  loadClientConfigSchema,
  rebaseClientConfigDraft,
  reconcileClientConfigStore,
  resetClientConfigDraft,
  syncDraftDirty,
  touchClientConfigDraft,
  UNSAFE_INTEGER_YAML_REASON,
  type ClientConfigDraft,
  type ClientConfigError,
} from './client-config-draft';
import { clientConfigForm } from './client-config-form';
import { clientConfigPreview } from './client-config-preview';
import { button, el, field, type UIContext } from './dom';
import { providerName, type ProviderGroup } from './provider-groups';

const YAML_PLACEHOLDER = [
  'type: vllm',
  'model: deepseek-ai/DeepSeek-V4-Flash',
  'context_window: 200000',
  'max_output_tokens: 50000',
  'vllm_thinking_param: thinking',
].join('\n');

const YAML_HINT =
  'Served by GET /_proxy/client/v2/providers to approved clients. YAML comments and key order are not preserved. Paste a local term-llm block and use Clean pasted YAML to strip api_key, base_url and enabled. Non-secret headers are added by the proxy to every upstream request for this provider.';

const SCHEMA_UNAVAILABLE_REASON = 'Visual editor schema is unavailable; editing in YAML mode.';
const CLEAN_CONFLICT_MESSAGE =
  'Configuration changed on the proxy before this action completed. Reloaded the latest server configuration; review and try again.';

const activeEditors = new WeakMap<object, Map<string, symbol>>();

export interface ClientConfigEditorOptions {
  group: ProviderGroup;
  state: ProxyState;
  api: ProxyClient;
  context: UIContext;
  onSummaryChange?: (config?: ProxyProviderClientConfig) => void;
}

export interface ClientConfigEditorHandle {
  element: HTMLElement;
  activate: () => void;
}

interface UpdateResponse {
  revision: number;
  config?: ProxyProviderClientConfig;
  config_yaml?: string;
}

function formatError(error?: ClientConfigError): string {
  if (!error) return '';
  if (error.path && !error.message.includes(error.path)) {
    return `${error.path}: ${error.message}`;
  }
  return error.message;
}

function isValidateUnavailable(error: unknown): boolean {
  return error instanceof ProxyAPIError && [404, 405, 501].includes(error.status);
}

function scopeKey(context: UIContext): object {
  return context.sessionScope ?? context;
}

export function clientConfigEditor(opts: ClientConfigEditorOptions): ClientConfigEditorHandle {
  const { api, context, onSummaryChange } = opts;
  let currentGroup: ProviderGroup = opts.group;
  let currentState: ProxyState = opts.state;
  const providerID = currentGroup.id;
  const focusKey = `route:${currentGroup.routes[0].name}`;
  const clearPrompt = `Clear term-llm client config for ${providerName(currentGroup)}? Routes and client approvals stay unchanged.`;
  const root = el('div');
  root.className = 'client-config-editor';
  const instanceToken = Symbol();

  let activated = false;
  let loadingSchema = false;
  let formHandle: { element: HTMLElement; validate: () => boolean } | undefined;
  let errorEl: HTMLElement | undefined;
  let statusEl: HTMLElement | undefined;

  const claimActive = () => {
    const key = scopeKey(context);
    let map = activeEditors.get(key);
    if (!map) {
      map = new Map();
      activeEditors.set(key, map);
    }
    map.set(providerID, instanceToken);
  };

  const isActiveInstance = (): boolean =>
    activeEditors.get(scopeKey(context))?.get(providerID) === instanceToken;

  const isAlive = (wasConnected: boolean): boolean =>
    isActiveInstance() && (!wasConnected || root.isConnected);

  const currentDraft = (): ClientConfigDraft =>
    getOrCreateClientConfigDraft(context, currentGroup, currentState);

  const isSameDraftVersion = (
    draft: ClientConfigDraft,
    epoch: number,
    generation: number,
  ): boolean =>
    getClientConfigStoreEpoch(context) === epoch &&
    getClientConfigDraft(context, providerID) === draft &&
    draft.generation === generation;

  const isCurrent = (
    draft: ClientConfigDraft,
    epoch: number,
    generation: number,
    wasConnected: boolean,
  ): boolean => isSameDraftVersion(draft, epoch, generation) && isAlive(wasConnected);

  const setDraftError = (draft: ClientConfigDraft, error?: ClientConfigError) => {
    draft.error = error;
    const text = formatError(error);
    if (errorEl) errorEl.textContent = text;
    if (text) context.announce(text);
  };

  const syncSummary = (draft: ClientConfigDraft) => {
    const config =
      draft.preview?.config ?? (draft.mode === 'visual' ? draft.config : draft.originalConfig);
    onSummaryChange?.(Object.keys(config).length ? config : undefined);
  };

  const syncStatus = (draft: ClientConfigDraft) => {
    if (statusEl) {
      statusEl.textContent = draft.dirty ? 'Unsaved changes' : 'No unsaved changes';
      statusEl.dataset.dirty = draft.dirty ? 'true' : 'false';
    }
    syncSummary(draft);
  };

  const syncFromLatest = (latest?: ProxyState, saved?: UpdateResponse) => {
    if (latest) {
      reconcileClientConfigStore(context, latest);
      currentState = latest;
      const provider = latest.providers.find((entry) => entry.id === providerID);
      if (provider) {
        currentGroup = {
          ...currentGroup,
          label: provider.label,
          status: provider.status,
          reason: provider.reason,
          config: provider.config ? cloneConfig(provider.config) : undefined,
          config_yaml: provider.config_yaml,
        };
      }
      return;
    }
    if (saved) {
      currentState = { ...currentState, revision: saved.revision };
      currentGroup = {
        ...currentGroup,
        config: saved.config ? cloneConfig(saved.config) : undefined,
        config_yaml: saved.config_yaml ?? '',
      };
    }
  };

  const handleConflict = async (
    draft: ClientConfigDraft,
    error: ProxyAPIError,
    epoch: number,
    generation: number,
    wasConnected: boolean,
    wasDirty: boolean,
  ) => {
    let latest: ProxyState | undefined;
    try {
      latest = await context.refresh(focusKey);
    } catch {
      // Preserve conflict feedback when refresh fails.
    }
    if (getClientConfigStoreEpoch(context) !== epoch) return;

    if (!wasDirty) {
      if (latest) {
        syncFromLatest(latest);
        if (isAlive(wasConnected)) {
          const reloaded = currentDraft();
          reloaded.error = { message: CLEAN_CONFLICT_MESSAGE };
          render();
        }
        context.announce(CLEAN_CONFLICT_MESSAGE);
        return;
      }
      if (isCurrent(draft, epoch, generation, wasConnected)) {
        setDraftError(draft, { message: error.message });
      } else {
        context.announce(error.message);
      }
      return;
    }

    if (latest) syncFromLatest(latest);
    if (isAlive(wasConnected)) {
      if (!draft.conflict) draft.error = { message: error.message };
      render();
    }
    context.announce(error.message);
  };

  const runAction = (
    draft: ClientConfigDraft,
    fn: (
      checkCurrent: () => boolean,
      meta: {
        epoch: number;
        generation: number;
        wasConnected: boolean;
        wasDirty: boolean;
      },
    ) => Promise<void>,
  ) => {
    const epoch = getClientConfigStoreEpoch(context);
    const generation = draft.generation;
    const wasConnected = root.isConnected;
    const wasDirty = draft.dirty;
    const checkCurrent = () => isCurrent(draft, epoch, generation, wasConnected);
    void context.run(async () => {
      try {
        await fn(checkCurrent, { epoch, generation, wasConnected, wasDirty });
      } catch (error) {
        if (error instanceof ProxyAPIError && error.status === 409) {
          await handleConflict(draft, error, epoch, generation, wasConnected, wasDirty);
          return;
        }
        if (error instanceof ProxyAPIError && error.status === 400) {
          if (checkCurrent()) setDraftError(draft, { message: error.message, path: error.path });
          return;
        }
        throw error;
      }
    }, root);
  };

  const ensureSchema = async (): Promise<ProxyClientConfigSchema | undefined> => {
    const cached = getCachedClientConfigSchema(context);
    if (cached) return cached;
    try {
      return await loadClientConfigSchema(context, api);
    } catch (error) {
      if (error instanceof ProxyAPIError && error.status === 401) {
        await context.run(() => Promise.reject(error));
      }
      return undefined;
    }
  };

  const beginSchemaLoad = () => {
    if (loadingSchema) {
      render();
      return;
    }
    loadingSchema = true;
    const epoch = getClientConfigStoreEpoch(context);
    const wasConnected = root.isConnected;
    render();
    void ensureSchema().then((schema) => {
      loadingSchema = false;
      if (getClientConfigStoreEpoch(context) !== epoch || !isAlive(wasConnected)) return;
      const active = currentDraft();
      if (!schema) {
        if (active.mode === 'visual') {
          active.mode = 'yaml';
          active.requiresYAML = SCHEMA_UNAVAILABLE_REASON;
        }
      } else if (active.requiresYAML === SCHEMA_UNAVAILABLE_REASON) {
        active.requiresYAML = undefined;
      }
      render();
    });
  };

  const reloadFromServer = (draft: ClientConfigDraft, announceText?: string) => {
    const conflict = draft.conflict;
    if (conflict) {
      currentGroup = {
        ...currentGroup,
        config: conflict.serverConfig ? cloneConfig(conflict.serverConfig) : undefined,
        config_yaml: conflict.serverYAML,
      };
      currentState = { ...currentState, revision: conflict.serverRevision };
    }
    const fresh = resetClientConfigDraft(context, currentGroup, currentState);
    if (fresh.mode === 'visual' && !getCachedClientConfigSchema(context)) {
      beginSchemaLoad();
    } else {
      render();
    }
    if (announceText) context.announce(announceText);
  };

  const switchToYAML = () => {
    if (loadingSchema) return;
    const draft = currentDraft();
    if (draft.mode === 'yaml' || (formHandle && !formHandle.validate())) return;
    const snapshot = cloneConfig(draft.config);
    runAction(draft, async (checkCurrent) => {
      const result = await api.validateProviderConfig({ config: snapshot });
      if (!checkCurrent()) return;
      draft.config = cloneConfig(result.config);
      draft.yaml = result.config_yaml;
      draft.preview = result;
      draft.mode = 'yaml';
      draft.error = undefined;
      draft.notice = undefined;
      syncDraftDirty(draft);
      render();
      root.querySelector<HTMLTextAreaElement>('textarea.provider-config-yaml')?.focus();
    });
  };

  const switchToVisual = () => {
    if (loadingSchema) return;
    const draft = currentDraft();
    if (draft.mode === 'visual') return;
    const yamlText = draft.yaml;
    runAction(draft, async (checkCurrent) => {
      const schema = await ensureSchema();
      if (!checkCurrent()) return;
      if (!schema) {
        draft.requiresYAML = SCHEMA_UNAVAILABLE_REASON;
        setDraftError(draft, { message: SCHEMA_UNAVAILABLE_REASON });
        return;
      }
      const result = await api.validateProviderConfig({ yaml: yamlText });
      if (!checkCurrent()) return;
      if (hasUnsafeInteger(result.config)) {
        draft.requiresYAML = UNSAFE_INTEGER_YAML_REASON;
        render();
        setDraftError(draft, { message: UNSAFE_INTEGER_YAML_REASON });
        return;
      }
      draft.requiresYAML = undefined;
      draft.config = cloneConfig(result.config);
      draft.preview = result;
      draft.mode = 'visual';
      draft.error = undefined;
      draft.notice = undefined;
      syncDraftDirty(draft);
      render();
      root.querySelector<HTMLButtonElement>('[data-mode="visual"]')?.focus();
    });
  };

  const openPreview = () => {
    if (loadingSchema) return;
    const draft = currentDraft();
    if (draft.mode === 'visual' && formHandle && !formHandle.validate()) return;
    const input =
      draft.mode === 'visual' ? { config: cloneConfig(draft.config) } : { yaml: draft.yaml };
    runAction(draft, async (checkCurrent) => {
      const result = await api.validateProviderConfig(input);
      if (!checkCurrent()) return;
      draft.preview = result;
      draft.view = 'preview';
      draft.error = undefined;
      render();
      root.querySelector<HTMLButtonElement>('.cc-preview button')?.focus();
    });
  };

  const cleanPastedYAML = () => {
    if (loadingSchema) return;
    const draft = currentDraft();
    if (!draft.yaml.trim()) {
      setDraftError(draft, { message: 'Paste a term-llm provider YAML block first.' });
      return;
    }
    const rawYAML = draft.yaml;
    runAction(draft, async (checkCurrent) => {
      const parsed = await api.parseProviderConfig(rawYAML);
      if (!checkCurrent()) return;
      draft.yaml = parsed.config_yaml;
      draft.config = cloneConfig(parsed.config);
      draft.generation++;
      draft.preview = undefined;
      draft.error = undefined;
      if (hasUnsafeInteger(parsed.config)) {
        draft.requiresYAML = UNSAFE_INTEGER_YAML_REASON;
      } else if (draft.requiresYAML === UNSAFE_INTEGER_YAML_REASON) {
        draft.requiresYAML = undefined;
      }
      syncDraftDirty(draft);
      const stripped = parsed.stripped?.length
        ? ` Stripped local-only fields: ${parsed.stripped.join(', ')}.`
        : '';
      const stallGuardNote = hasStallGuardConfig(parsed.config)
        ? ' Stall guard settings were kept and will be offered to compatible approved clients.'
        : '';
      draft.notice = `Validated YAML${parsed.name ? ` for ${parsed.name}` : ''}.${stripped}${stallGuardNote} Review and save below.`;
      const textarea = root.querySelector<HTMLTextAreaElement>('textarea.provider-config-yaml');
      const noticeNode = root.querySelector<HTMLElement>('.provider-config-notice');
      if (textarea && noticeNode && !draft.requiresYAML) {
        textarea.value = draft.yaml;
        noticeNode.textContent = draft.notice;
        noticeNode.hidden = false;
        if (errorEl) errorEl.textContent = '';
        syncStatus(draft);
      } else {
        render();
      }
      context.announce(draft.notice);
    });
  };

  const finalizeSaved = async (
    draft: ClientConfigDraft,
    saved: UpdateResponse,
    cleared: boolean,
    meta: { epoch: number; generation: number; wasConnected: boolean },
  ) => {
    if (isSameDraftVersion(draft, meta.epoch, meta.generation)) {
      deleteClientConfigDraft(context, providerID);
    }
    let latest: ProxyState | undefined;
    try {
      latest = await context.refresh(focusKey);
    } catch {
      // Fall back to the update response when refresh fails.
    }
    if (getClientConfigStoreEpoch(context) !== meta.epoch) return;
    if (isAlive(meta.wasConnected)) {
      syncFromLatest(latest, saved);
      const active = currentDraft();
      if (active.mode === 'visual' && !getCachedClientConfigSchema(context)) {
        beginSchemaLoad();
      } else {
        render();
      }
    }
    context.announce(
      cleared
        ? `Cleared client config for ${providerName(currentGroup)}. Existing client approvals are unchanged.`
        : `Saved client config for ${providerName(currentGroup)}. Existing client approvals are unchanged. Restart running clients to pick up discovery changes.`,
    );
  };

  const saveDraft = () => {
    if (loadingSchema) return;
    const draft = currentDraft();
    if (draft.conflict) return;
    if (draft.mode === 'visual' && formHandle && !formHandle.validate()) return;
    const hasSavedConfig = Boolean(currentGroup.config || draft.originalYAML.trim());
    const baseRevision = draft.baseRevision;
    const visualSnapshot = draft.mode === 'visual' ? cloneConfig(draft.config) : undefined;
    const yamlSnapshot = draft.mode === 'yaml' ? draft.yaml : '';
    const blankYAML = draft.mode === 'yaml' && !yamlSnapshot.trim();

    if (blankYAML && hasSavedConfig && !window.confirm(clearPrompt)) return;

    runAction(draft, async (checkCurrent, meta) => {
      let yamlToSave = yamlSnapshot;
      let isClearing = blankYAML;

      if (visualSnapshot) {
        const validated = await api.validateProviderConfig({ config: visualSnapshot });
        if (!checkCurrent()) return;
        yamlToSave = validated.config_yaml;
        isClearing = !yamlToSave.trim();
        if (isClearing && hasSavedConfig && !window.confirm(clearPrompt)) return;
      } else if (!blankYAML) {
        try {
          const validated = await api.validateProviderConfig({ yaml: yamlSnapshot });
          if (!checkCurrent()) return;
          isClearing = !validated.config_yaml.trim();
          if (isClearing && hasSavedConfig && !window.confirm(clearPrompt)) return;
        } catch (error) {
          if (!isValidateUnavailable(error)) throw error;
          // Older proxy without /provider-config/validate: fall back to direct YAML PUT.
        }
      }

      if (!checkCurrent()) return;
      const saved = await api.updateProviderConfig(baseRevision, providerID, yamlToSave);
      await finalizeSaved(draft, saved, isClearing, meta);
    });
  };

  const clearSavedConfig = () => {
    if (loadingSchema) return;
    const draft = currentDraft();
    if (draft.conflict || !window.confirm(clearPrompt)) return;
    const baseRevision = draft.baseRevision;
    runAction(draft, async (checkCurrent, meta) => {
      if (!checkCurrent()) return;
      const saved = await api.updateProviderConfig(baseRevision, providerID, '');
      await finalizeSaved(draft, saved, true, meta);
    });
  };

  const renderConflict = (draft: ClientConfigDraft): HTMLElement | undefined => {
    const conflict = draft.conflict;
    if (!conflict) return undefined;
    const message = conflict.configChanged
      ? `Configuration changed on the proxy (revision ${draft.baseRevision} → ${conflict.serverRevision}), including this provider’s client config. Review the current server config before reapplying or reloading.`
      : `Proxy configuration changed (revision ${draft.baseRevision} → ${conflict.serverRevision}). This provider’s client config did not change on the server. Reapply your draft to revision ${conflict.serverRevision} to save, or reload.`;
    const box = el('div', el('p', message));
    box.className = 'cc-conflict';
    box.role = 'alert';
    if (conflict.configChanged) {
      box.append(
        el(
          'details',
          el('summary', 'View current server YAML'),
          el('pre', el('code', conflict.serverYAML || '(empty)')),
        ),
      );
    }
    const reapply = button(`Reapply draft to revision ${conflict.serverRevision}`, () => {
      rebaseClientConfigDraft(draft, currentState, currentGroup);
      render();
      context.announce(
        `Reapplied draft to revision ${conflict.serverRevision}. Review and save when ready.`,
      );
    });
    const reload = button('Reload server config', () => {
      reloadFromServer(draft, 'Reloaded client config from server.');
    });
    const conflictActions = el('div', reapply, reload);
    conflictActions.className = 'actions';
    box.append(conflictActions);
    return box;
  };

  const render = () => {
    const draft = currentDraft();
    formHandle = undefined;
    errorEl = undefined;
    statusEl = undefined;

    syncSummary(draft);
    if (draft.view === 'preview' && draft.preview) {
      root.replaceChildren(
        clientConfigPreview({
          result: draft.preview,
          onBack: () => {
            draft.view = 'editor';
            render();
            root.querySelector<HTMLButtonElement>('[data-action="preview"]')?.focus();
          },
        }),
      );
      return;
    }

    const schema = getCachedClientConfigSchema(context);
    const awaitingSchema = loadingSchema && draft.mode === 'visual' && !schema;

    const visualBtn = button('Visual', switchToVisual);
    visualBtn.dataset.mode = 'visual';
    visualBtn.setAttribute('aria-pressed', draft.mode === 'visual' ? 'true' : 'false');
    if (awaitingSchema || draft.requiresYAML === UNSAFE_INTEGER_YAML_REASON) {
      visualBtn.disabled = true;
      if (draft.requiresYAML === UNSAFE_INTEGER_YAML_REASON) {
        visualBtn.title = draft.requiresYAML;
      }
    }

    const yamlBtn = button('YAML', switchToYAML);
    yamlBtn.dataset.mode = 'yaml';
    yamlBtn.setAttribute('aria-pressed', draft.mode === 'yaml' ? 'true' : 'false');
    if (awaitingSchema) yamlBtn.disabled = true;

    const modeSwitch = el('div', visualBtn, yamlBtn);
    modeSwitch.className = 'cc-mode-switch';
    modeSwitch.setAttribute('role', 'group');
    modeSwitch.setAttribute('aria-label', 'Editor mode');

    const previewBtn = button('Client preview', openPreview);
    previewBtn.dataset.action = 'preview';
    if (awaitingSchema) previewBtn.disabled = true;

    const controls = el('div', modeSwitch, previewBtn);
    controls.className = 'cc-head-controls';
    const head = el('div', controls);
    head.className = 'cc-head';

    const nodes: HTMLElement[] = [head];
    const conflictBox = renderConflict(draft);
    if (conflictBox) nodes.push(conflictBox);
    if (draft.requiresYAML) {
      const info = el('p', draft.requiresYAML);
      info.className = 'cc-info';
      nodes.push(info);
    }

    if (draft.mode === 'visual' && schema) {
      formHandle = clientConfigForm({
        config: draft.config,
        schema,
        state: currentState,
        group: currentGroup,
        context,
        changed: () => {
          touchClientConfigDraft(draft);
          if (errorEl) errorEl.textContent = '';
          syncStatus(draft);
        },
      });
      nodes.push(formHandle.element);
    } else if (draft.mode === 'visual') {
      const loading = el('p', 'Loading client config editor…');
      loading.className = 'provider-note';
      nodes.push(loading);
    } else {
      const textarea = el('textarea');
      textarea.className = 'provider-config-yaml';
      textarea.rows = Math.max(10, Math.min(24, draft.yaml.split('\n').length + 1));
      textarea.spellcheck = false;
      textarea.value = draft.yaml;
      textarea.placeholder = YAML_PLACEHOLDER;
      const notice = el('p', draft.notice ?? '');
      notice.className = 'provider-config-notice';
      notice.hidden = !draft.notice;
      textarea.addEventListener('input', () => {
        draft.yaml = textarea.value;
        draft.notice = undefined;
        notice.hidden = true;
        if (draft.requiresYAML === UNSAFE_INTEGER_YAML_REASON) {
          draft.requiresYAML = undefined;
          visualBtn.disabled = false;
          visualBtn.title = '';
        }
        touchClientConfigDraft(draft);
        if (errorEl) errorEl.textContent = '';
        syncStatus(draft);
      });
      nodes.push(field('Provider YAML', textarea, YAML_HINT), notice);
    }

    errorEl = el('p', formatError(draft.error));
    errorEl.className = 'cc-editor-error';
    errorEl.role = 'alert';
    nodes.push(errorEl);

    const saveBtn = button('Save client config', saveDraft);
    saveBtn.className = 'primary';
    if (draft.conflict || awaitingSchema) saveBtn.disabled = true;

    const cancelBtn = button('Cancel', () => {
      const wasDirty = draft.dirty;
      reloadFromServer(draft, wasDirty ? 'Discarded unsaved client config changes.' : undefined);
    });

    const footer = el('div', saveBtn);
    footer.className = 'cc-footer';
    if (draft.mode === 'yaml') footer.append(button('Clean pasted YAML', cleanPastedYAML));
    footer.append(cancelBtn);
    if (currentGroup.config || draft.originalYAML.trim()) {
      const clearBtn = button('Clear', clearSavedConfig);
      clearBtn.className = 'danger';
      if (draft.conflict || awaitingSchema) clearBtn.disabled = true;
      footer.append(clearBtn);
    }
    statusEl = el('span', draft.dirty ? 'Unsaved changes' : 'No unsaved changes');
    statusEl.className = 'cc-draft-status';
    statusEl.dataset.dirty = draft.dirty ? 'true' : 'false';
    footer.append(statusEl);

    nodes.push(footer);
    root.replaceChildren(...nodes);
  };

  const activate = () => {
    if (activated) return;
    activated = true;
    claimActive();
    const draft = currentDraft();
    if (draft.mode === 'visual' && !getCachedClientConfigSchema(context)) {
      beginSchemaLoad();
    } else {
      render();
    }
  };

  return { element: root, activate };
}
