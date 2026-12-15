import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, getByLabelText, getByRole, waitFor } from '@testing-library/preact';
import {
  ProxyAPIError,
  ProxyClient,
  type ProxyAdminRoute,
  type ProxyClientConfigSchema,
  type ProxyProviderClientConfig,
  type ProxyState,
  type ProxyValidatedProviderConfig,
} from '../src/api/proxy-client';
import { clearClientConfigStore, getClientConfigDraft } from './client-config-draft';
import { clientConfigEditor } from './client-config-editor';
import type { UIContext } from './dom';
import type { ProviderGroup } from './provider-groups';
import { routesView } from './routes';

const cdckYAML = [
  'type: vllm',
  'model: CDCK/MoM',
  'models:',
  '  - id: CDCK/MoM',
  '    alias: qwen-flash-next',
  '    reasoning_efforts:',
  '      - none',
  '      - low',
  '      - medium',
  '      - xhigh',
  '    default_reasoning_effort: xhigh',
  'context_window: 300000',
  'max_output_tokens: 30000',
  'vllm_thinking_param: enable_thinking',
  'headers:',
  '  X-Discourse-AI-Site: sam',
].join('\n');

const cdckAdvertisedYAML = cdckYAML.replace('\nheaders:\n  X-Discourse-AI-Site: sam', '');

const cdckConfig: ProxyProviderClientConfig = {
  type: 'vllm',
  model: 'CDCK/MoM',
  models: [
    {
      id: 'CDCK/MoM',
      alias: 'qwen-flash-next',
      reasoning_efforts: ['none', 'low', 'medium', 'xhigh'],
      default_reasoning_effort: 'xhigh',
    },
  ],
  context_window: 300000,
  max_output_tokens: 30000,
  vllm_thinking_param: 'enable_thinking',
  headers: { 'X-Discourse-AI-Site': 'sam' },
};

const sampleSchema: ProxyClientConfigSchema = {
  fields: [
    { path: 'type', scope: 'provider', kind: 'enum', category: 'Defaults', primary: true },
    { path: 'model', scope: 'provider', kind: 'string', category: 'Defaults', primary: true },
    {
      path: 'context_window',
      scope: 'provider',
      kind: 'int',
      category: 'Defaults',
      primary: true,
      min: 0,
    },
    {
      path: 'max_output_tokens',
      scope: 'provider',
      kind: 'int',
      category: 'Defaults',
      primary: true,
      min: 0,
    },
    {
      path: 'vllm_thinking_param',
      scope: 'provider',
      kind: 'string',
      category: 'Reasoning',
    },
    {
      path: 'headers',
      scope: 'provider',
      kind: 'string_map',
      category: 'Headers',
      primary: true,
      proxy_only: true,
    },
    {
      path: 'stall_guard.enabled',
      scope: 'provider',
      kind: 'bool',
      category: 'Stall guard',
      primary: true,
      tristate: true,
    },
    {
      path: 'stall_guard.shadow',
      scope: 'provider',
      kind: 'bool',
      category: 'Stall guard',
      primary: true,
      tristate: true,
    },
    {
      path: 'stall_guard.threshold',
      scope: 'provider',
      kind: 'number',
      category: 'Stall guard',
      primary: true,
      min: 0,
      max: 1,
    },
    {
      path: 'stall_guard.max_nudges',
      scope: 'provider',
      kind: 'int',
      category: 'Stall guard',
      primary: true,
      min: 1,
      max: 3,
    },
    { path: 'fast_model', scope: 'provider', kind: 'string', category: 'Models & routing' },
    { path: 'id', scope: 'model', kind: 'string', category: 'Models', primary: true },
    { path: 'alias', scope: 'model', kind: 'string', category: 'Models', primary: true },
    {
      path: 'reasoning_efforts',
      scope: 'model',
      kind: 'string_list',
      category: 'Models',
      primary: true,
    },
    {
      path: 'default_reasoning_effort',
      scope: 'model',
      kind: 'string',
      category: 'Models',
      primary: true,
    },
    {
      path: 'context_window',
      scope: 'model',
      kind: 'int',
      category: 'Overrides',
      min: 0,
    },
    {
      path: 'max_output_tokens',
      scope: 'model',
      kind: 'int',
      category: 'Overrides',
      min: 0,
    },
    {
      path: 'stall_guard.enabled',
      scope: 'model',
      kind: 'bool',
      category: 'Stall guard',
      primary: true,
      tristate: true,
    },
  ],
  limits: { models: 256, reasoning_efforts: 32, headers: 32 },
  effort_suggestions: ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'],
  provider_types: ['vllm', 'openai', 'openai_compatible', 'anthropic'],
  own_loop_types: ['claude-bin', 'grok-bin', 'agy-bin'],
};

const cdckRoute: ProxyAdminRoute = {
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

const secondRoute: ProxyAdminRoute = {
  ...cdckRoute,
  provider: 'openai',
  name: 'openai',
  local_prefix: '/openai/',
};

function makeGroup(
  config: ProxyProviderClientConfig | undefined = cdckConfig,
  yaml = cdckYAML,
): ProviderGroup {
  return {
    id: 'cdck',
    label: 'Discourse AI',
    family: 'inference',
    status: 'green',
    reason: '',
    routes: [cdckRoute],
    ...(config ? { config: structuredClone(config) } : {}),
    ...(yaml ? { config_yaml: yaml } : {}),
  };
}

function makeState(
  revision = 4,
  config: ProxyProviderClientConfig | undefined = cdckConfig,
  yaml = cdckYAML,
): ProxyState {
  return {
    defaults: null,
    auth: 'bearer',
    mode: 'ui',
    revision,
    routes: [cdckRoute, secondRoute],
    providers: [
      {
        id: 'cdck',
        label: 'Discourse AI',
        family: 'inference',
        status: 'green',
        reason: '',
        routes: ['cdck'],
        ...(config ? { config: structuredClone(config) } : {}),
        ...(yaml ? { config_yaml: yaml } : {}),
      },
      {
        id: 'openai',
        label: 'OpenAI',
        family: 'inference',
        status: 'green',
        reason: '',
        routes: ['openai'],
      },
    ],
    secrets: [],
    callers: [],
    admin_keys: [],
    csrf: 'csrf-token',
  };
}

function makeContext(sessionScope: object = {}): {
  context: UIContext;
  refresh: ReturnType<typeof vi.fn>;
  announce: ReturnType<typeof vi.fn>;
} {
  const refresh = vi.fn().mockResolvedValue(undefined);
  const announce = vi.fn();
  const context: UIContext = {
    sessionScope,
    async run(action) {
      await action();
      return true;
    },
    refresh,
    announce,
    toast: vi.fn(),
    navigate: vi.fn(),
    protectToken: vi.fn(),
  };
  return { context, refresh, announce };
}

afterEach(() => {
  document.body.innerHTML = '';
  vi.restoreAllMocks();
});

describe('ProxyClient client config transport', () => {
  it('fetches schema, validates config, and surfaces curated error path on 400', async () => {
    const fetcher = vi.fn<typeof fetch>();
    fetcher.mockResolvedValueOnce(
      new Response(JSON.stringify(sampleSchema), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    fetcher.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          config: cdckConfig,
          config_yaml: cdckYAML,
          advertised: { ...cdckConfig, headers: undefined },
          advertised_yaml: cdckAdvertisedYAML,
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    fetcher.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          error: 'threshold must be between 0 and 1',
          path: 'stall_guard.threshold',
        }),
        { status: 400, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    const api = new ProxyClient(fetcher);
    const schema = await api.providerConfigSchema();
    expect(schema.provider_types).toContain('vllm');
    expect(fetcher.mock.calls[0][0]).toBe('/_proxy/api/provider-config/schema');

    const validated = await api.validateProviderConfig({ config: cdckConfig });
    expect(validated.config_yaml).toBe(cdckYAML);
    expect(fetcher.mock.calls[1][0]).toBe('/_proxy/api/provider-config/validate');
    expect(fetcher.mock.calls[1][1]?.method).toBe('POST');

    await expect(
      api.validateProviderConfig({ yaml: 'stall_guard:\n  threshold: 2' }),
    ).rejects.toMatchObject({
      status: 400,
      message: 'threshold must be between 0 and 1',
      path: 'stall_guard.threshold',
    });
  });
});

describe('client-config-editor', () => {
  it('renders CDCK/MoM fixture in visual mode and saves unedited canonical YAML', async () => {
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    vi.spyOn(api, 'providerConfigSchema').mockResolvedValue(sampleSchema);
    const validateSpy = vi.spyOn(api, 'validateProviderConfig').mockResolvedValue({
      config: structuredClone(cdckConfig),
      config_yaml: cdckYAML,
      advertised: { ...structuredClone(cdckConfig), headers: undefined },
      advertised_yaml: cdckAdvertisedYAML,
    });
    const saveSpy = vi.spyOn(api, 'updateProviderConfig').mockResolvedValue({
      revision: 5,
      config: structuredClone(cdckConfig),
      config_yaml: cdckYAML,
    });
    const { context, refresh, announce } = makeContext();

    const editor = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context,
    });
    document.body.append(editor.element);
    editor.activate();

    await waitFor(() => expect(editor.element.querySelector('.cc-form')).not.toBeNull());
    const basics = editor.element.querySelector<HTMLElement>('.cc-basics')!;
    expect((getByLabelText(basics, 'Provider type') as HTMLSelectElement).value).toBe('vllm');
    expect((getByLabelText(basics, 'Default model') as HTMLInputElement).value).toBe('CDCK/MoM');
    expect((getByLabelText(basics, 'Context window') as HTMLInputElement).value).toBe('300000');
    expect((getByLabelText(basics, 'Max output tokens') as HTMLInputElement).value).toBe('30000');
    expect(
      (getByLabelText(editor.element, 'vLLM thinking parameter') as HTMLInputElement).value,
    ).toBe('enable_thinking');
    expect(editor.element.textContent).toContain('qwen-flash-next');
    expect(editor.element.textContent).toContain('No unsaved changes');

    fireEvent.click(getByRole(editor.element, 'button', { name: 'Save client config' }));
    await waitFor(() => expect(saveSpy).toHaveBeenCalledWith(4, 'cdck', cdckYAML));
    expect(validateSpy).toHaveBeenCalledWith({ config: cdckConfig });
    expect(refresh).toHaveBeenCalledWith('route:cdck');
    expect(announce).toHaveBeenCalledWith(
      expect.stringContaining('Restart running clients to pick up discovery changes.'),
    );
  });

  it('switches between visual and YAML via validate, keeps YAML text on error, and preserves unknown fields', async () => {
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    vi.spyOn(api, 'providerConfigSchema').mockResolvedValue(sampleSchema);
    const validateSpy = vi.spyOn(api, 'validateProviderConfig');

    const configWithUnknown = {
      ...structuredClone(cdckConfig),
      future_flag: true,
    } as ProxyProviderClientConfig;
    const { context } = makeContext();

    const editor = clientConfigEditor({
      group: makeGroup(configWithUnknown),
      state: makeState(4, configWithUnknown),
      api,
      context,
    });
    document.body.append(editor.element);
    editor.activate();
    await waitFor(() => expect(editor.element.querySelector('.cc-form')).not.toBeNull());

    // Edit default model in visual mode; unknown field must survive into validate payload.
    const modelInput = getByLabelText(editor.element, 'Default model') as HTMLInputElement;
    fireEvent.input(modelInput, { target: { value: 'CDCK/MoM-v2' } });
    expect(editor.element.textContent).toContain('Unsaved changes');

    validateSpy.mockResolvedValueOnce({
      config: { ...configWithUnknown, model: 'CDCK/MoM-v2' },
      config_yaml: 'type: vllm\nmodel: CDCK/MoM-v2',
      advertised: { type: 'vllm', model: 'CDCK/MoM-v2' },
      advertised_yaml: 'type: vllm\nmodel: CDCK/MoM-v2',
    });
    fireEvent.click(getByRole(editor.element, 'button', { name: 'YAML' }));

    await waitFor(() =>
      expect((getByLabelText(editor.element, 'Provider YAML') as HTMLTextAreaElement).value).toBe(
        'type: vllm\nmodel: CDCK/MoM-v2',
      ),
    );
    expect(validateSpy).toHaveBeenLastCalledWith({
      config: expect.objectContaining({ model: 'CDCK/MoM-v2', future_flag: true }),
    });

    // Edit invalid YAML and try switching back to Visual -> error shown, text kept intact.
    const textarea = getByLabelText(editor.element, 'Provider YAML') as HTMLTextAreaElement;
    fireEvent.input(textarea, { target: { value: 'stall_guard:\n  threshold: 2' } });
    validateSpy.mockRejectedValueOnce(
      new ProxyAPIError(
        400,
        'threshold must be between 0 and 1',
        undefined,
        'stall_guard.threshold',
      ),
    );
    fireEvent.click(getByRole(editor.element, 'button', { name: 'Visual' }));

    await waitFor(() =>
      expect(editor.element.querySelector('.cc-editor-error')?.textContent).toContain(
        'stall_guard.threshold: threshold must be between 0 and 1',
      ),
    );
    expect((getByLabelText(editor.element, 'Provider YAML') as HTMLTextAreaElement).value).toBe(
      'stall_guard:\n  threshold: 2',
    );
  });

  it('requires YAML mode for unsafe integers and falls back to YAML when schema is unavailable', async () => {
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    const schemaSpy = vi.spyOn(api, 'providerConfigSchema').mockRejectedValue(new Error('offline'));

    // 1. Schema unavailable falls back to YAML, keeps Visual enabled to retry, and Cancel reloads.
    const { context: ctx1 } = makeContext();
    const editor1 = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context: ctx1,
    });
    document.body.append(editor1.element);
    editor1.activate();
    await waitFor(() =>
      expect(getByLabelText(editor1.element, 'Provider YAML')).toBeInstanceOf(HTMLTextAreaElement),
    );
    expect(getByRole(editor1.element, 'button', { name: 'Visual' })).not.toBeDisabled();
    expect(schemaSpy).toHaveBeenCalledTimes(1);

    // Cancel during fallback reloads and retries schema instead of stranding on Loading.
    schemaSpy.mockResolvedValueOnce(sampleSchema);
    fireEvent.click(getByRole(editor1.element, 'button', { name: 'Cancel' }));
    await waitFor(() => expect(editor1.element.querySelector('.cc-form')).not.toBeNull());
    expect(schemaSpy).toHaveBeenCalledTimes(2);

    // 1b. Clicking Visual after schema failure retries schema and switches to Visual once healthy.
    schemaSpy.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(sampleSchema);
    vi.spyOn(api, 'validateProviderConfig').mockResolvedValueOnce({
      config: structuredClone(cdckConfig),
      config_yaml: cdckYAML,
      advertised: { ...structuredClone(cdckConfig), headers: undefined },
      advertised_yaml: cdckAdvertisedYAML,
    });
    const { context: ctx1b } = makeContext();
    const editor1b = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context: ctx1b,
    });
    document.body.append(editor1b.element);
    editor1b.activate();
    await waitFor(() =>
      expect(getByLabelText(editor1b.element, 'Provider YAML')).toBeInstanceOf(HTMLTextAreaElement),
    );
    fireEvent.click(getByRole(editor1b.element, 'button', { name: 'Visual' }));
    await waitFor(() => expect(editor1b.element.querySelector('.cc-form')).not.toBeNull());

    // 2. Unsafe JS integer opens directly in YAML mode without calling schema.
    const { context: ctx2 } = makeContext();
    const unsafeCfg: ProxyProviderClientConfig = {
      file_upload: { max_native_bytes: 9007199254740992 },
    };
    const editor2 = clientConfigEditor({
      group: makeGroup(unsafeCfg, 'file_upload:\n  max_native_bytes: 9007199254740993'),
      state: makeState(4, unsafeCfg),
      api,
      context: ctx2,
    });
    document.body.append(editor2.element);
    editor2.activate();
    expect(getByLabelText(editor2.element, 'Provider YAML')).toBeInstanceOf(HTMLTextAreaElement);
    expect(getByRole(editor2.element, 'button', { name: 'Visual' })).toBeDisabled();
    expect(editor2.element.textContent).toContain('safe range');
  });

  it('discards stale validation responses when the draft changes mid-flight', async () => {
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    vi.spyOn(api, 'providerConfigSchema').mockResolvedValue(sampleSchema);
    let resolveValidate!: (value: ProxyValidatedProviderConfig) => void;
    vi.spyOn(api, 'validateProviderConfig').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveValidate = resolve;
        }),
    );
    const saveSpy = vi.spyOn(api, 'updateProviderConfig').mockResolvedValue({ revision: 5 });
    const { context } = makeContext();

    const editor = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context,
    });
    document.body.append(editor.element);
    editor.activate();
    await waitFor(() => expect(editor.element.querySelector('.cc-form')).not.toBeNull());

    fireEvent.click(getByRole(editor.element, 'button', { name: 'Save client config' }));
    // Mutate the draft before validate settles.
    const modelInput = getByLabelText(editor.element, 'Default model') as HTMLInputElement;
    fireEvent.input(modelInput, { target: { value: 'EDITED_DURING_SAVE' } });

    resolveValidate({
      config: cdckConfig,
      config_yaml: cdckYAML,
      advertised: cdckConfig,
      advertised_yaml: cdckAdvertisedYAML,
    });
    await Promise.resolve();
    await Promise.resolve();

    expect(saveSpy).not.toHaveBeenCalled();
  });

  it('preserves dirty draft on 409 conflict and supports explicit reapply or reload', async () => {
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    vi.spyOn(api, 'providerConfigSchema').mockResolvedValue(sampleSchema);
    vi.spyOn(api, 'validateProviderConfig').mockImplementation(async (input) => {
      const cfg = 'config' in input && input.config ? input.config : cdckConfig;
      return {
        config: cfg,
        config_yaml: `type: vllm\nmodel: ${cfg.model ?? ''}`,
        advertised: cfg,
        advertised_yaml: `type: vllm\nmodel: ${cfg.model ?? ''}`,
      };
    });
    const saveSpy = vi
      .spyOn(api, 'updateProviderConfig')
      .mockRejectedValueOnce(new ProxyAPIError(409, 'Conflict: configuration changed'))
      .mockResolvedValueOnce({ revision: 6 });

    const serverRev5 = makeState(
      5,
      { type: 'vllm', model: 'SERVER_MODEL' },
      'type: vllm\nmodel: SERVER_MODEL',
    );
    const { context, refresh } = makeContext();
    refresh.mockResolvedValueOnce(serverRev5).mockResolvedValueOnce(makeState(6));

    const editor = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context,
    });
    document.body.append(editor.element);
    editor.activate();
    await waitFor(() => expect(editor.element.querySelector('.cc-form')).not.toBeNull());

    const modelInput = getByLabelText(editor.element, 'Default model') as HTMLInputElement;
    fireEvent.input(modelInput, { target: { value: 'MY_LOCAL_MODEL' } });
    fireEvent.click(getByRole(editor.element, 'button', { name: 'Save client config' }));

    await waitFor(() => expect(editor.element.querySelector('.cc-conflict')).not.toBeNull());
    expect(saveSpy).toHaveBeenCalledTimes(1);
    expect(saveSpy).toHaveBeenCalledWith(4, 'cdck', 'type: vllm\nmodel: MY_LOCAL_MODEL');
    expect(editor.element.textContent).toContain('revision 4 → 5');
    expect(editor.element.textContent).toContain('View current server YAML');
    expect(getByRole(editor.element, 'button', { name: 'Save client config' })).toBeDisabled();
    expect((getByLabelText(editor.element, 'Default model') as HTMLInputElement).value).toBe(
      'MY_LOCAL_MODEL',
    );

    // Explicit reapply updates baseRevision to 5 while keeping local edit, then Save succeeds.
    fireEvent.click(getByRole(editor.element, 'button', { name: 'Reapply draft to revision 5' }));
    expect(editor.element.querySelector('.cc-conflict')).toBeNull();
    expect((getByLabelText(editor.element, 'Default model') as HTMLInputElement).value).toBe(
      'MY_LOCAL_MODEL',
    );
    fireEvent.click(getByRole(editor.element, 'button', { name: 'Save client config' }));
    await waitFor(() =>
      expect(saveSpy).toHaveBeenLastCalledWith(5, 'cdck', 'type: vllm\nmodel: MY_LOCAL_MODEL'),
    );
  });

  it('requires confirmation like Clear before saving an empty config', async () => {
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    vi.spyOn(api, 'providerConfigSchema').mockResolvedValue(sampleSchema);
    vi.spyOn(api, 'validateProviderConfig').mockResolvedValue({
      config: {},
      config_yaml: '',
      advertised: null,
      advertised_yaml: '',
    });
    const saveSpy = vi.spyOn(api, 'updateProviderConfig').mockResolvedValue({ revision: 5 });
    const confirmSpy = vi
      .spyOn(window, 'confirm')
      .mockReturnValueOnce(false)
      .mockReturnValueOnce(true);
    const { context } = makeContext();

    const editor = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context,
    });
    document.body.append(editor.element);
    editor.activate();
    await waitFor(() => expect(editor.element.querySelector('.cc-form')).not.toBeNull());

    fireEvent.click(getByRole(editor.element, 'button', { name: 'Save client config' }));
    await waitFor(() => expect(confirmSpy).toHaveBeenCalledTimes(1));
    expect(saveSpy).not.toHaveBeenCalled();

    fireEvent.click(getByRole(editor.element, 'button', { name: 'Save client config' }));
    await waitFor(() => expect(saveSpy).toHaveBeenCalledWith(4, 'cdck', ''));
  });

  it('loads schema lazily on Client config tab, survives provider switches/refreshes, and clears on sign-out', async () => {
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    const schemaSpy = vi.spyOn(api, 'providerConfigSchema').mockResolvedValue(sampleSchema);
    const scope = {};
    const { context } = makeContext(scope);
    const state = makeState(4);

    const view1 = routesView(state, api, context, 'route:cdck');
    document.body.append(view1);
    // Default tab is Access -> schema MUST NOT be fetched yet.
    expect(schemaSpy).not.toHaveBeenCalled();

    // Open Client config tab -> schema fetched lazily once.
    fireEvent.click(getByRole(view1, 'tab', { name: 'Client config' }));
    await waitFor(() => expect(view1.querySelector('.cc-form')).not.toBeNull());
    expect(schemaSpy).toHaveBeenCalledTimes(1);

    const modelInput = getByLabelText(view1, 'Default model') as HTMLInputElement;
    fireEvent.input(modelInput, { target: { value: 'KEPT_ACROSS_REFRESH' } });

    // Switch to another provider and back -> dirty draft preserved without refetching schema.
    const openaiButton = view1.querySelector<HTMLButtonElement>(
      '.provider-list-item[data-provider="openai"]',
    );
    expect(openaiButton).not.toBeNull();
    fireEvent.click(openaiButton!);
    const cdckButton = view1.querySelector<HTMLButtonElement>(
      '.provider-list-item[data-provider="cdck"]',
    );
    fireEvent.click(cdckButton!);
    expect((getByLabelText(view1, 'Default model') as HTMLInputElement).value).toBe(
      'KEPT_ACROSS_REFRESH',
    );
    expect(schemaSpy).toHaveBeenCalledTimes(1);

    // Refresh routesView with same revision -> dirty draft survives!
    view1.remove();
    const view2 = routesView(state, api, context);
    document.body.append(view2);
    expect((getByLabelText(view2, 'Default model') as HTMLInputElement).value).toBe(
      'KEPT_ACROSS_REFRESH',
    );

    // Sign-out / disposal clears drafts and cached schema.
    clearClientConfigStore(scope);
    view2.remove();
    const view3 = routesView(state, api, context);
    document.body.append(view3);
    await waitFor(() => expect(view3.querySelector('.cc-form')).not.toBeNull());
    expect((getByLabelText(view3, 'Default model') as HTMLInputElement).value).toBe('CDCK/MoM');
    expect(schemaSpy).toHaveBeenCalledTimes(2);
  });

  it('disables mutations while schema is loading and does not strand UI if Cancel is clicked mid-load', async () => {
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    let resolveSchema!: (schema: ProxyClientConfigSchema) => void;
    vi.spyOn(api, 'providerConfigSchema').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveSchema = resolve;
        }),
    );
    const { context } = makeContext();

    const editor = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context,
    });
    document.body.append(editor.element);
    editor.activate();

    expect(editor.element.textContent).toContain('Loading client config editor…');
    expect(getByRole(editor.element, 'button', { name: 'Visual' })).toBeDisabled();
    expect(getByRole(editor.element, 'button', { name: 'YAML' })).toBeDisabled();
    expect(getByRole(editor.element, 'button', { name: 'Client preview' })).toBeDisabled();
    expect(getByRole(editor.element, 'button', { name: 'Save client config' })).toBeDisabled();
    expect(getByRole(editor.element, 'button', { name: 'Clear' })).toBeDisabled();
    expect(getByRole(editor.element, 'button', { name: 'Cancel' })).not.toBeDisabled();

    // Cancel during in-flight schema fetch must not strand UI on Loading.
    fireEvent.click(getByRole(editor.element, 'button', { name: 'Cancel' }));
    resolveSchema(sampleSchema);

    await waitFor(() => expect(editor.element.querySelector('.cc-form')).not.toBeNull());
    expect(getByRole(editor.element, 'button', { name: 'Save client config' })).not.toBeDisabled();
  });

  it('ignores stale validation on a detached editor and never deletes a newer draft after a late save', async () => {
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    vi.spyOn(api, 'providerConfigSchema').mockResolvedValue(sampleSchema);
    let resolveValidate!: (value: ProxyValidatedProviderConfig) => void;
    vi.spyOn(api, 'validateProviderConfig').mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveValidate = resolve;
        }),
    );
    const scope = {};
    const { context } = makeContext(scope);

    // 1. Detached old editor ignores late validation result.
    const oldEditor = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context,
    });
    document.body.append(oldEditor.element);
    oldEditor.activate();
    await waitFor(() => expect(oldEditor.element.querySelector('.cc-form')).not.toBeNull());

    fireEvent.click(getByRole(oldEditor.element, 'button', { name: 'YAML' }));
    // Detach old editor and mount a replacement editor for the same provider.
    oldEditor.element.remove();
    const newEditor = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context,
    });
    document.body.append(newEditor.element);
    newEditor.activate();
    expect(newEditor.element.querySelector('.cc-form')).not.toBeNull();

    resolveValidate({
      config: cdckConfig,
      config_yaml: cdckYAML,
      advertised: cdckConfig,
      advertised_yaml: cdckAdvertisedYAML,
    });
    await Promise.resolve();
    await Promise.resolve();

    expect(getClientConfigDraft(context, 'cdck')?.mode).toBe('visual');
    expect(oldEditor.element.querySelector('textarea.provider-config-yaml')).toBeNull();

    // 2. Late save completing after a newer draft was created/edited must not delete the newer draft.
    vi.spyOn(api, 'validateProviderConfig').mockResolvedValueOnce({
      config: structuredClone(cdckConfig),
      config_yaml: cdckYAML,
      advertised: { ...structuredClone(cdckConfig), headers: undefined },
      advertised_yaml: cdckAdvertisedYAML,
    });
    let resolveSave!: (value: {
      revision: number;
      config?: ProxyProviderClientConfig;
      config_yaml?: string;
    }) => void;
    vi.spyOn(api, 'updateProviderConfig').mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveSave = resolve;
        }),
    );

    fireEvent.click(getByRole(newEditor.element, 'button', { name: 'Save client config' }));
    await waitFor(() => expect(resolveSave).toBeTypeOf('function'));

    // User edits draft while PUT is still in flight.
    fireEvent.input(getByLabelText(newEditor.element, 'Default model'), {
      target: { value: 'NEWER_LOCAL_EDIT' },
    });
    const newerDraft = getClientConfigDraft(context, 'cdck');
    resolveSave({ revision: 5, config: structuredClone(cdckConfig), config_yaml: cdckYAML });
    await Promise.resolve();
    await Promise.resolve();

    expect(getClientConfigDraft(context, 'cdck')).toBe(newerDraft);
    expect(getClientConfigDraft(context, 'cdck')?.config.model).toBe('NEWER_LOCAL_EDIT');
  });

  it('rebuilds in-place from refresh snapshot or update response when root remains mounted and refreshes summary', async () => {
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    vi.spyOn(api, 'providerConfigSchema').mockResolvedValue(sampleSchema);
    const updatedConfig: ProxyProviderClientConfig = { type: 'vllm', model: 'UPDATED_MODEL' };
    const updatedYAML = 'type: vllm\nmodel: UPDATED_MODEL';
    vi.spyOn(api, 'validateProviderConfig').mockResolvedValue({
      config: updatedConfig,
      config_yaml: updatedYAML,
      advertised: updatedConfig,
      advertised_yaml: updatedYAML,
    });
    const saveSpy = vi
      .spyOn(api, 'updateProviderConfig')
      .mockResolvedValueOnce({ revision: 5, config: updatedConfig, config_yaml: updatedYAML })
      .mockResolvedValueOnce({ revision: 6 });

    const onSummaryChange = vi.fn();
    const { context, refresh } = makeContext();
    // 1. Refresh returns latest ProxyState without unmounting root.
    refresh.mockResolvedValueOnce(makeState(5, updatedConfig, updatedYAML));

    const editor = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context,
      onSummaryChange,
    });
    document.body.append(editor.element);
    editor.activate();
    await waitFor(() => expect(editor.element.querySelector('.cc-form')).not.toBeNull());

    fireEvent.input(getByLabelText(editor.element, 'Default model'), {
      target: { value: 'UPDATED_MODEL' },
    });
    fireEvent.click(getByRole(editor.element, 'button', { name: 'Save client config' }));

    await waitFor(() => expect(editor.element.textContent).toContain('No unsaved changes'));
    expect((getByLabelText(editor.element, 'Default model') as HTMLInputElement).value).toBe(
      'UPDATED_MODEL',
    );
    expect(onSummaryChange).toHaveBeenLastCalledWith(updatedConfig);

    // 2. Clear where refresh returns undefined -> falls back to update response revision 6 & clears summary.
    refresh.mockResolvedValueOnce(undefined);
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    fireEvent.click(getByRole(editor.element, 'button', { name: 'Clear' }));

    await waitFor(() => expect(saveSpy).toHaveBeenLastCalledWith(5, 'cdck', ''));
    await waitFor(() => expect(onSummaryChange).toHaveBeenLastCalledWith(undefined));
    expect(editor.element.querySelector('button.danger')).toBeNull();
    expect((getByLabelText(editor.element, 'Default model') as HTMLInputElement).value).toBe('');
  });

  it('reloads clean drafts with an explanation on 409 and uses latest server state on Cancel during dirty conflict', async () => {
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    vi.spyOn(api, 'providerConfigSchema').mockResolvedValue(sampleSchema);
    vi.spyOn(api, 'validateProviderConfig').mockResolvedValue({
      config: structuredClone(cdckConfig),
      config_yaml: cdckYAML,
      advertised: { ...structuredClone(cdckConfig), headers: undefined },
      advertised_yaml: cdckAdvertisedYAML,
    });

    const serverConfig: ProxyProviderClientConfig = { type: 'vllm', model: 'FRESH_SERVER_MODEL' };
    const serverYAML = 'type: vllm\nmodel: FRESH_SERVER_MODEL';

    // 1. Clean 409 on Save reloads latest server config without marking dirty or offering stale reapplication.
    vi.spyOn(api, 'updateProviderConfig').mockRejectedValueOnce(
      new ProxyAPIError(409, 'Conflict: configuration changed'),
    );
    const onSummaryChange = vi.fn();
    const { context: ctxClean, refresh: refreshClean, announce: announceClean } = makeContext();
    refreshClean.mockResolvedValueOnce(makeState(5, serverConfig, serverYAML));

    const cleanEditor = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context: ctxClean,
      onSummaryChange,
    });
    document.body.append(cleanEditor.element);
    cleanEditor.activate();
    await waitFor(() => expect(cleanEditor.element.querySelector('.cc-form')).not.toBeNull());

    fireEvent.click(getByRole(cleanEditor.element, 'button', { name: 'Save client config' }));
    await waitFor(() =>
      expect((getByLabelText(cleanEditor.element, 'Default model') as HTMLInputElement).value).toBe(
        'FRESH_SERVER_MODEL',
      ),
    );
    expect(cleanEditor.element.querySelector('.cc-conflict')).toBeNull();
    expect(cleanEditor.element.textContent).toContain('No unsaved changes');
    expect(cleanEditor.element.querySelector('.cc-editor-error')?.textContent).toContain(
      'Reloaded the latest server configuration',
    );
    expect(announceClean).toHaveBeenCalledWith(
      expect.stringContaining('Reloaded the latest server configuration'),
    );
    expect(onSummaryChange).toHaveBeenLastCalledWith(serverConfig);

    // 2. Clean 409 on Clear also reloads latest without offering reapplication.
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    vi.spyOn(api, 'updateProviderConfig').mockRejectedValueOnce(
      new ProxyAPIError(409, 'Conflict: configuration changed'),
    );
    refreshClean.mockResolvedValueOnce(
      makeState(6, { type: 'vllm', model: 'REV6_MODEL' }, 'type: vllm\nmodel: REV6_MODEL'),
    );
    fireEvent.click(getByRole(cleanEditor.element, 'button', { name: 'Clear' }));
    await waitFor(() =>
      expect((getByLabelText(cleanEditor.element, 'Default model') as HTMLInputElement).value).toBe(
        'REV6_MODEL',
      ),
    );
    expect(cleanEditor.element.querySelector('.cc-conflict')).toBeNull();
    expect(cleanEditor.element.textContent).toContain('No unsaved changes');

    // 3. Dirty 409 preserves conflict, and Cancel during conflict reloads latest server state (rev 5).
    vi.spyOn(api, 'updateProviderConfig').mockRejectedValueOnce(
      new ProxyAPIError(409, 'Conflict: configuration changed'),
    );
    const { context: ctxDirty, refresh: refreshDirty } = makeContext();
    refreshDirty.mockResolvedValueOnce(makeState(5, serverConfig, serverYAML));

    const dirtyEditor = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context: ctxDirty,
    });
    document.body.append(dirtyEditor.element);
    dirtyEditor.activate();
    await waitFor(() => expect(dirtyEditor.element.querySelector('.cc-form')).not.toBeNull());

    fireEvent.input(getByLabelText(dirtyEditor.element, 'Default model'), {
      target: { value: 'DIRTY_EDIT' },
    });
    fireEvent.click(getByRole(dirtyEditor.element, 'button', { name: 'Save client config' }));
    await waitFor(() => expect(dirtyEditor.element.querySelector('.cc-conflict')).not.toBeNull());

    fireEvent.click(getByRole(dirtyEditor.element, 'button', { name: 'Cancel' }));
    expect(dirtyEditor.element.querySelector('.cc-conflict')).toBeNull();
    expect((getByLabelText(dirtyEditor.element, 'Default model') as HTMLInputElement).value).toBe(
      'FRESH_SERVER_MODEL',
    );
    expect(getClientConfigDraft(ctxDirty, 'cdck')?.baseRevision).toBe(5);
  });

  it('validates YAML save to catch semantic clears once and preserves fallback on older servers', async () => {
    const api = new ProxyClient(vi.fn() as unknown as typeof fetch);
    vi.spyOn(api, 'providerConfigSchema').mockResolvedValue(sampleSchema);
    const validateSpy = vi.spyOn(api, 'validateProviderConfig');
    const saveSpy = vi.spyOn(api, 'updateProviderConfig').mockResolvedValue({ revision: 5 });
    const confirmSpy = vi.spyOn(window, 'confirm');
    const { context, announce } = makeContext();

    const editor = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context,
    });
    document.body.append(editor.element);
    editor.activate();
    await waitFor(() => expect(editor.element.querySelector('.cc-form')).not.toBeNull());

    validateSpy.mockResolvedValueOnce({
      config: structuredClone(cdckConfig),
      config_yaml: cdckYAML,
      advertised: { ...structuredClone(cdckConfig), headers: undefined },
      advertised_yaml: cdckAdvertisedYAML,
    });
    fireEvent.click(getByRole(editor.element, 'button', { name: 'YAML' }));
    await waitFor(() =>
      expect(getByLabelText(editor.element, 'Provider YAML')).toBeInstanceOf(HTMLTextAreaElement),
    );

    // 1. Semantic clear `{}` validates first, confirms once, declines -> no PUT.
    const textarea = getByLabelText(editor.element, 'Provider YAML') as HTMLTextAreaElement;
    fireEvent.input(textarea, { target: { value: '{}' } });
    validateSpy.mockResolvedValueOnce({
      config: {},
      config_yaml: '',
      advertised: null,
      advertised_yaml: '',
    });
    confirmSpy.mockReturnValueOnce(false);
    fireEvent.click(getByRole(editor.element, 'button', { name: 'Save client config' }));
    await waitFor(() => expect(confirmSpy).toHaveBeenCalledTimes(1));
    expect(saveSpy).not.toHaveBeenCalled();

    // 2. Semantic clear `type: ''` confirms once and clears when accepted.
    fireEvent.input(textarea, { target: { value: "type: ''" } });
    validateSpy.mockResolvedValueOnce({
      config: {},
      config_yaml: '',
      advertised: null,
      advertised_yaml: '',
    });
    confirmSpy.mockReturnValueOnce(true);
    fireEvent.click(getByRole(editor.element, 'button', { name: 'Save client config' }));
    await waitFor(() => expect(saveSpy).toHaveBeenCalledWith(4, 'cdck', "type: ''"));
    expect(confirmSpy).toHaveBeenCalledTimes(2);
    expect(announce).toHaveBeenLastCalledWith(expect.stringContaining('Cleared client config for'));

    // 3. Older server without /provider-config/validate (404) falls back to direct YAML PUT.
    const { context: oldCtx } = makeContext();
    vi.spyOn(api, 'providerConfigSchema').mockRejectedValueOnce(
      new ProxyAPIError(404, 'Not found'),
    );
    const oldEditor = clientConfigEditor({
      group: makeGroup(),
      state: makeState(4),
      api,
      context: oldCtx,
    });
    document.body.append(oldEditor.element);
    oldEditor.activate();
    await waitFor(() =>
      expect(getByLabelText(oldEditor.element, 'Provider YAML')).toBeInstanceOf(
        HTMLTextAreaElement,
      ),
    );
    const oldArea = getByLabelText(oldEditor.element, 'Provider YAML') as HTMLTextAreaElement;
    fireEvent.input(oldArea, { target: { value: 'type: vllm\nmodel: LEGACY_SERVER' } });
    validateSpy.mockRejectedValueOnce(new ProxyAPIError(404, 'Not found'));
    saveSpy.mockResolvedValueOnce({
      revision: 5,
      config: { type: 'vllm', model: 'LEGACY_SERVER' },
      config_yaml: 'type: vllm\nmodel: LEGACY_SERVER',
    });

    fireEvent.click(getByRole(oldEditor.element, 'button', { name: 'Save client config' }));
    await waitFor(() =>
      expect(saveSpy).toHaveBeenLastCalledWith(4, 'cdck', 'type: vllm\nmodel: LEGACY_SERVER'),
    );
  });
});
