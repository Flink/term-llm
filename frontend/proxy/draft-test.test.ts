import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  fireEvent,
  getByLabelText,
  getByRole,
  queryByLabelText,
  queryByRole,
  waitFor,
} from '@testing-library/preact';
import {
  ProxyAPIError,
  ProxyClient,
  type ProxyAdminRoute,
  type ProxyPreset,
  type ProxyProviderCheck,
  type ProxyRouteRule,
  type ProxyState,
} from '../src/api/proxy-client';
import type { UIContext } from './dom';
import { suggestGetPath, validateGetPath } from './draft-test';
import { providerForm } from './provider-form';
import { relayForm } from './relay-form';
import { routeForm } from './route-form';

afterEach(() => {
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function makeFixture(overrides: Partial<ProxyState> = {}) {
  const api = new ProxyClient(vi.fn());
  const testDraft = vi.spyOn(api, 'testProviderDraft');
  const createProvider = vi.spyOn(api, 'createProvider').mockResolvedValue({ revision: 8 });
  const config = vi.spyOn(api, 'config').mockResolvedValue();
  const secret = vi.spyOn(api, 'secret').mockResolvedValue();
  const previewRelay = vi.spyOn(api, 'previewRelay');
  const errors: unknown[] = [];
  const context: UIContext = {
    toast: vi.fn(),
    announce: vi.fn(),
    refresh: vi.fn().mockResolvedValue(undefined),
    navigate: vi.fn(),
    protectToken: vi.fn(),
    async run(action) {
      try {
        await action();
        return true;
      } catch (error) {
        errors.push(error);
        return false;
      }
    },
  };
  const state: ProxyState = {
    auth: 'bearer',
    mode: 'ui',
    revision: 7,
    csrf: 'csrf',
    defaults: null,
    providers: [],
    routes: [],
    secrets: [],
    callers: [],
    admin_keys: [],
    ...overrides,
  };
  return {
    api,
    state,
    context,
    errors,
    testDraft,
    createProvider,
    config,
    secret,
    previewRelay,
  };
}

const openaiPreset: ProxyPreset = {
  family: 'inference',
  id: 'openai',
  label: 'OpenAI',
  upstream: 'https://api.openai.com/v1',
  auth: { header: 'Authorization', prefix: 'Bearer ' },
  billing: 'pay_as_you_go',
  usage: 'auto',
};

const typesafePreset: ProxyPreset = {
  family: 'classification',
  id: 'typesafe',
  label: 'TypeSafe',
  upstream: 'https://api.typesafe.ai',
  auth: { header: 'Authorization', prefix: 'Bearer ' },
  allow: ['POST =/v1/systemone', 'GET =/v1/models'],
};

const bravePreset: ProxyPreset = {
  family: 'search',
  id: 'brave',
  label: 'Brave Search',
  upstream: 'https://api.search.brave.com/res/v1',
  auth: { header: 'X-Subscription-Token', prefix: '' },
};

const voyagePreset: ProxyPreset = {
  family: 'embeddings',
  id: 'voyage',
  label: 'Voyage',
  upstream: 'https://api.voyageai.com/v1',
  auth: { header: 'Authorization', prefix: 'Bearer ' },
};

const elevenlabsPreset: ProxyPreset = {
  family: 'media',
  id: 'elevenlabs',
  label: 'ElevenLabs',
  upstream: 'https://api.elevenlabs.io',
  auth: { header: 'xi-api-key', prefix: '' },
};

const fluxPreset: ProxyPreset = {
  family: 'media',
  id: 'flux',
  label: 'Flux',
  upstream: 'https://api.bfl.ai',
  auth: { header: 'x-key', prefix: '' },
};

describe('GET path suggestion and validation', () => {
  it('prefers exact GET rules and derives placeholders for wildcards', () => {
    expect(suggestGetPath(['GET /t/*', 'POST =/posts.json', 'GET =/about.json'])).toEqual({
      suggested: '/about.json',
      placeholder: '/about.json',
      getRules: ['GET /t/*', 'GET =/about.json'],
      hasNonGetOnly: false,
    });
    expect(suggestGetPath(['GET /v1/models'])).toEqual({
      suggested: '/v1/models',
      placeholder: '/v1/models',
      getRules: ['GET /v1/models'],
      hasNonGetOnly: false,
    });
    expect(suggestGetPath(['GET /*'])).toEqual({
      suggested: '/',
      placeholder: '/',
      getRules: ['GET /*'],
      hasNonGetOnly: false,
    });
    expect(suggestGetPath(['GET /t/*'])).toEqual({
      suggested: '',
      placeholder: '/t/123',
      getRules: ['GET /t/*'],
      hasNonGetOnly: false,
    });
    expect(suggestGetPath(['POST =/v1/events'])).toEqual({
      suggested: '',
      placeholder: '/health',
      getRules: [],
      hasNonGetOnly: true,
    });
    expect(suggestGetPath(undefined)).toEqual({
      suggested: '',
      placeholder: '/health',
      getRules: [],
      hasNonGetOnly: false,
    });
  });

  it('accepts slash-rooted relative paths and rejects URLs, fragments, and spaces', () => {
    expect(validateGetPath(' /t/123?sort=date ')).toBe('/t/123?sort=date');
    expect(() => validateGetPath('')).toThrow('Enter a relative GET path');
    expect(() => validateGetPath('https://example.test/health')).toThrow('not a full URL');
    expect(() => validateGetPath('//example.test/health')).toThrow('not a full URL');
    expect(() => validateGetPath('/t/123#frag')).toThrow('# fragment');
    expect(() => validateGetPath('/t/1 2')).toThrow('without spaces');
  });
});

describe('providerForm draft testing', () => {
  it('tests before creating, keeps the key after failure, allows retries, and never auto-runs or saves', async () => {
    const { api, state, context, testDraft, createProvider, config, secret } = makeFixture();
    testDraft
      .mockResolvedValueOnce({
        ok: false,
        status: 401,
        message: 'The upstream rejected the key (HTTP 401)',
      })
      .mockResolvedValueOnce({
        ok: true,
        status: 200,
        models: 12,
        sample: ['gpt-4.1', 'o4-mini'],
        latency_ms: 185,
        message: 'Connected — 12 models available',
      });

    const view = providerForm(openaiPreset, state, api, context, vi.fn());
    document.body.append(view);

    expect(testDraft).not.toHaveBeenCalled();

    const testButton = getByRole(view, 'button', { name: 'Test connection' });
    const createButton = getByRole(view, 'button', { name: 'Create provider' });
    expect(
      testButton.compareDocumentPosition(createButton) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();

    const keyInput = getByLabelText(view, 'API key') as HTMLInputElement;
    const status = getByRole(view, 'status');
    expect(status).toBeEmptyDOMElement();

    // Validation matches save: empty key fails locally without calling API.
    fireEvent.click(testButton);
    expect(status).toHaveTextContent('Enter an API key.');
    expect(testDraft).not.toHaveBeenCalled();

    // Enter key and test -> rejected key; key stays intact for retry.
    fireEvent.input(keyInput, { target: { value: 'bad-key' } });
    expect(status).toBeEmptyDOMElement();
    fireEvent.click(testButton);

    await waitFor(() => expect(status).toHaveAttribute('data-state', 'failed'));
    expect(status).toHaveTextContent('The upstream rejected the key (HTTP 401)');
    expect(status).toHaveTextContent('Not saved.');
    expect(keyInput).toHaveValue('bad-key');
    expect(testDraft).toHaveBeenCalledWith(7, {
      create: { name: 'openai', label: 'OpenAI', preset: 'openai', value: 'bad-key' },
    });
    expect(createProvider).not.toHaveBeenCalled();
    expect(config).not.toHaveBeenCalled();
    expect(secret).not.toHaveBeenCalled();

    // Fix key -> previous result is invalidated; repeat test succeeds without creating.
    fireEvent.input(keyInput, { target: { value: 'good-key' } });
    expect(status).toHaveTextContent('Settings changed. Test again to check these values.');

    fireEvent.click(testButton);
    await waitFor(() => expect(status).toHaveAttribute('data-state', 'ok'));
    expect(status).toHaveTextContent('Connected — 12 models available');
    expect(status).toHaveTextContent('Not saved.');
    expect(keyInput).toHaveValue('good-key');
    expect(createProvider).not.toHaveBeenCalled();

    // Changing display label alone does NOT invalidate the connection test.
    fireEvent.input(getByLabelText(view, 'Label'), { target: { value: 'OpenAI Work' } });
    expect(status).toHaveAttribute('data-state', 'ok');

    // Explicitly clicking Create provider saves once and clears the key without re-testing.
    fireEvent.click(createButton);
    await waitFor(() => expect(createProvider).toHaveBeenCalledTimes(1));
    expect(createProvider).toHaveBeenCalledWith(7, {
      name: 'openai',
      label: 'OpenAI Work',
      preset: 'openai',
      value: 'good-key',
    });
    expect(keyInput).toHaveValue('');
    expect(testDraft).toHaveBeenCalledTimes(2);
  });

  it('invalidates and discards stale async results when connection fields change mid-flight', async () => {
    const { api, state, context, testDraft } = makeFixture();
    const first = deferred<ProxyProviderCheck>();
    const second = deferred<ProxyProviderCheck>();
    testDraft.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);

    const view = providerForm(openaiPreset, state, api, context, vi.fn());
    document.body.append(view);

    fireEvent.input(getByLabelText(view, 'API key'), { target: { value: 'key-1' } });
    const testButton = getByRole(view, 'button', { name: 'Test connection' });
    const status = getByRole(view, 'status');

    fireEvent.click(testButton);
    expect(testButton).toBeDisabled();
    expect(status).toHaveAttribute('data-state', 'running');

    // Change upstream URL while first request is still pending.
    fireEvent.input(getByLabelText(view, 'Upstream base URL'), {
      target: { value: 'https://custom.openai.example/v1' },
    });
    expect(testButton).not.toBeDisabled();
    expect(status).toHaveTextContent('Settings changed. Test again to check these values.');

    // Start second test immediately before first settles.
    fireEvent.click(testButton);
    expect(testDraft).toHaveBeenCalledTimes(2);
    expect(testDraft).toHaveBeenLastCalledWith(7, {
      create: {
        name: 'openai',
        label: 'OpenAI',
        preset: 'openai',
        value: 'key-1',
        routes: [
          {
            name: 'openai',
            profile: 'openai',
            upstream: 'https://custom.openai.example/v1',
          },
        ],
      },
    });

    // Stale first response resolves — must be ignored completely.
    first.resolve({ ok: false, status: 404, message: 'Stale 404 from old URL' });
    await Promise.resolve();
    expect(status).toHaveAttribute('data-state', 'running');
    expect(testButton).toBeDisabled();

    // Current second response resolves — displayed cleanly.
    second.resolve({ ok: true, status: 200, message: 'Connected — 5 models available' });
    await waitFor(() => expect(status).toHaveAttribute('data-state', 'ok'));
    expect(status).toHaveTextContent('Connected — 5 models available');
    expect(testButton).not.toBeDisabled();
  });

  it('shows cost notes and default samples on classification, search, and embeddings, and omits untestable presets', () => {
    const cases = [
      {
        preset: typesafePreset,
        button: 'Test classification',
        expectedText: ['My invoice is incorrect', 'Billing vs Technical', 'May use credits'],
      },
      {
        preset: bravePreset,
        button: 'Test search',
        expectedText: ['Go programming language', 'May use quota or credits'],
      },
      {
        preset: voyagePreset,
        button: 'Test embedding',
        expectedText: ['May use credits'],
      },
      {
        preset: elevenlabsPreset,
        button: 'Test voice access',
        expectedText: ['No audio is generated'],
      },
    ];

    for (const item of cases) {
      const { api, state, context } = makeFixture();
      const view = providerForm(item.preset, state, api, context, vi.fn());
      document.body.append(view);
      expect(getByRole(view, 'button', { name: item.button })).toBeVisible();
      for (const snippet of item.expectedText) {
        expect(view).toHaveTextContent(snippet);
      }
      view.remove();
    }

    const { api, state, context } = makeFixture();
    const untestable = providerForm(fluxPreset, state, api, context, vi.fn());
    document.body.append(untestable);
    expect(queryByRole(untestable, 'status')).toBeNull();
    expect(queryByRole(untestable, 'button', { name: /Test|Send GET/i })).toBeNull();
  });
});

describe('routeForm draft testing', () => {
  const savedOpenAI: ProxyAdminRoute = {
    name: 'openai',
    provider: 'openai',
    profile: 'openai',
    serves: ['openai'],
    local_prefix: '/openai/',
    upstream: 'https://api.openai.com/v1',
    enabled: true,
    allow_insecure_http: false,
    caller_auth: { header: 'Authorization', prefix: 'Bearer ' },
    set_headers: { Authorization: { secret: 'openai-key', prefix: 'Bearer ' } },
    billing: 'pay_as_you_go',
    usage: 'auto',
  };

  it('tests an edited route with replace set to original route name without calling config or secret save', async () => {
    const { api, state, context, testDraft, config, secret } = makeFixture({
      routes: [savedOpenAI],
      secrets: [{ name: 'openai-key', source: 'stored', routes: ['openai'] }],
    });
    testDraft.mockResolvedValue({
      ok: true,
      status: 200,
      latency_ms: 95,
      message: 'Connected — 3 models available',
    });

    const view = routeForm(state, api, context, vi.fn(), savedOpenAI, openaiPreset);
    document.body.append(view);

    const testButton = getByRole(view, 'button', { name: 'Test connection' });
    const saveButton = getByRole(view, 'button', { name: 'Save route' });
    expect(
      testButton.compareDocumentPosition(saveButton) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();

    fireEvent.input(getByLabelText(view, 'Upstream base URL'), {
      target: { value: 'https://proxy.example.test/v1' },
    });
    fireEvent.click(testButton);

    const status = getByRole(view, 'status');
    await waitFor(() => expect(status).toHaveAttribute('data-state', 'ok'));
    expect(status).toHaveTextContent('Connected — 3 models available');
    expect(testDraft).toHaveBeenCalledWith(7, {
      route: expect.objectContaining({
        name: 'openai',
        upstream: 'https://proxy.example.test/v1',
        set_headers: { Authorization: { secret: 'openai-key', prefix: 'Bearer ' } },
      }),
      replace: 'openai',
    });
    expect(config).not.toHaveBeenCalled();
    expect(secret).not.toHaveBeenCalled();

    // Billing metadata changes do not invalidate the connection result.
    fireEvent.change(getByLabelText(view, 'Billing'), { target: { value: 'plan' } });
    expect(status).toHaveAttribute('data-state', 'ok');

    // Connection change invalidates it.
    fireEvent.input(getByLabelText(view, 'Upstream base URL'), {
      target: { value: 'https://other.example.test/v1' },
    });
    expect(status).toHaveTextContent('Settings changed. Test again to check these values.');
  });

  it('reuses route validation and tests a custom endpoint via GET without replace', async () => {
    const { api, state, context, testDraft, config, secret } = makeFixture();
    testDraft.mockResolvedValue({
      ok: true,
      status: 200,
      latency_ms: 42,
      message: 'HTTP 200 OK',
    });

    const view = routeForm(state, api, context, vi.fn());
    document.body.append(view);

    fireEvent.input(getByLabelText(view, 'Name'), { target: { value: 'custom-api' } });
    fireEvent.input(getByLabelText(view, 'Upstream base URL'), {
      target: { value: 'http://insecure.example.test' },
    });
    fireEvent.input(getByLabelText(view, 'Allowed requests'), {
      target: { value: 'GET =/health' },
    });

    const pathInput = getByLabelText(view, 'Test GET path') as HTMLInputElement;
    expect(pathInput).toHaveValue('/health');

    const sendButton = getByRole(view, 'button', { name: 'Send GET' });
    const status = getByRole(view, 'status');

    // Same validation as save: HTTP upstream requires opting into insecure HTTP.
    fireEvent.click(sendButton);
    expect(status).toHaveAttribute('data-state', 'failed');
    expect(status).toHaveTextContent('Explicitly allow insecure HTTP');
    expect(testDraft).not.toHaveBeenCalled();

    fireEvent.input(getByLabelText(view, 'Upstream base URL'), {
      target: { value: 'https://custom.example.test' },
    });
    fireEvent.click(sendButton);

    await waitFor(() => expect(status).toHaveAttribute('data-state', 'ok'));
    expect(status).toHaveTextContent('HTTP 200 OK');
    const [rev, draftArg, optsArg] = testDraft.mock.calls[0];
    expect(rev).toBe(7);
    expect('replace' in draftArg).toBe(false);
    expect(draftArg).toEqual({
      route: expect.objectContaining({
        name: 'custom-api',
        local_prefix: '/custom-api/',
        upstream: 'https://custom.example.test',
        allow: ['GET =/health'],
      }),
    });
    expect(optsArg).toEqual({ path: '/health' });
    const yaml = 'type: vllm\nheaders:\n  X-Site: demo';
    fireEvent.input(getByLabelText(view, 'Provider YAML (optional)'), { target: { value: yaml } });
    expect(status).toHaveTextContent('Settings changed');
    fireEvent.click(sendButton);
    await waitFor(() => expect(testDraft).toHaveBeenCalledTimes(2));
    expect(testDraft.mock.calls[1][1]).toMatchObject({ config_yaml: yaml });
    expect(config).not.toHaveBeenCalled();
    expect(secret).not.toHaveBeenCalled();
  });

  it('tests an edited unified subpath route with updated subpath rules', async () => {
    const rules: ProxyRouteRule[] = [
      {
        path_prefix: '/',
        upstream: 'https://opencode.ai/zen/go/v1',
        caller_auth: { header: 'Authorization', prefix: 'Bearer ' },
        set_headers: { Authorization: { secret: 'opencode-key', prefix: 'Bearer ' } },
      },
    ];
    const unified: ProxyAdminRoute = {
      name: 'opencode-go',
      provider: 'opencode-go',
      profile: 'opencode-go',
      serves: [],
      local_prefix: '/opencode-go/',
      upstream: '',
      enabled: true,
      allow_insecure_http: false,
      caller_auth: { header: '', prefix: '' },
      set_headers: {},
      rules,
    };
    const { api, state, context, testDraft } = makeFixture({
      routes: [unified],
      secrets: [{ name: 'opencode-key', source: 'stored', routes: ['opencode-go'] }],
    });
    testDraft.mockResolvedValue({ ok: true, status: 200, message: 'Connected — 4 models' });

    const view = routeForm(state, api, context, vi.fn(), unified);
    document.body.append(view);

    fireEvent.click(getByRole(view, 'button', { name: 'Test connection' }));
    await waitFor(() => expect(testDraft).toHaveBeenCalledTimes(1));
    expect(testDraft).toHaveBeenCalledWith(7, {
      route: expect.objectContaining({
        name: 'opencode-go',
        rules: [expect.objectContaining({ upstream: 'https://opencode.ai/zen/go/v1' })],
      }),
      replace: 'opencode-go',
    });
  });
});

describe('relayForm draft testing', () => {
  const existingRelay: ProxyAdminRoute = {
    name: 'forum-route',
    provider: 'forum',
    profile: '',
    serves: [],
    upstream: 'https://forum.example.test/api',
    local_prefix: '/discuss/',
    enabled: true,
    allow_insecure_http: false,
    caller_auth: { header: 'Api-Key', prefix: 'Token ' },
    set_headers: {
      'Api-Key': { secret: 'forum-secret' },
      'X-Tenant': { value: 'example' },
    },
    allow: ['GET /t/*', 'GET =/about.json'],
    client_values: ['Api-Username'],
    rate_limit_per_minute: 30,
  };

  it('creates a relay draft with exact GET path suggestion, temporary client_values, and one-click Send GET without dry run or saving', async () => {
    const { api, state, context, testDraft, createProvider, config, secret, previewRelay } =
      makeFixture();
    testDraft
      .mockResolvedValueOnce({ ok: false, status: 403, message: 'Rejected (HTTP 403)' })
      .mockResolvedValueOnce({ ok: true, status: 200, latency_ms: 140, message: 'HTTP 200 OK' });

    const form = relayForm(state, api, context, vi.fn());
    document.body.append(form);

    const sendButton = getByRole(form, 'button', { name: 'Send GET' });
    const createButton = getByRole(form, 'button', { name: 'Create relay' });
    expect(
      sendButton.compareDocumentPosition(createButton) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();

    fireEvent.input(getByLabelText(form, 'Relay name'), { target: { value: 'forum-new' } });
    fireEvent.input(getByLabelText(form, 'Upstream base URL'), {
      target: { value: 'https://forum.example.test/api' },
    });
    fireEvent.input(getByLabelText(form, 'Upstream key value'), {
      target: { value: 'draft-relay-key' },
    });
    fireEvent.input(getByLabelText(form, 'Allow entries'), {
      target: { value: 'GET /t/*\nGET =/about.json' },
    });
    fireEvent.input(getByLabelText(form, 'Per-client header names'), {
      target: { value: 'Api-Username' },
    });

    // Exact GET rule is automatically selected and suggested.
    expect(getByLabelText(form, 'Test GET path')).toHaveValue('/about.json');
    expect(getByLabelText(form, 'GET rule')).toHaveValue('GET =/about.json');

    const tempSlot = getByLabelText(form, 'Test Api-Username') as HTMLInputElement;
    const status = getByRole(form, 'status');

    // Missing temporary client_values fails locally before calling API.
    fireEvent.click(sendButton);
    expect(status).toHaveAttribute('data-state', 'failed');
    expect(status).toHaveTextContent('Enter a temporary value for Api-Username');
    expect(testDraft).not.toHaveBeenCalled();

    // Fill temporary client value and press Enter -> runs Send GET, does NOT submit form.
    fireEvent.input(tempSlot, { target: { value: 'alice' } });
    fireEvent.keyDown(getByLabelText(form, 'Test GET path'), { key: 'Enter' });

    await waitFor(() => expect(status).toHaveAttribute('data-state', 'failed'));
    expect(status).toHaveTextContent('Rejected (HTTP 403)');
    expect(getByLabelText(form, 'Upstream key value')).toHaveValue('draft-relay-key');
    expect(createProvider).not.toHaveBeenCalled();
    expect(config).not.toHaveBeenCalled();
    expect(secret).not.toHaveBeenCalled();
    expect(previewRelay).not.toHaveBeenCalled();

    // Repeat Send GET succeeds with identical draft + temporary client_values.
    fireEvent.click(sendButton);
    await waitFor(() => expect(status).toHaveAttribute('data-state', 'ok'));
    expect(status).toHaveTextContent('HTTP 200 OK');
    expect(testDraft).toHaveBeenLastCalledWith(
      7,
      {
        create: {
          name: 'forum-new',
          label: 'forum-new',
          family: 'relay',
          value: 'draft-relay-key',
          route: expect.objectContaining({
            upstream: 'https://forum.example.test/api',
            local_prefix: '/forum-new/',
            allow: ['GET /t/*', 'GET =/about.json'],
            client_values: ['Api-Username'],
          }),
        },
      },
      { path: '/about.json', client_values: { 'Api-Username': 'alice' } },
    );

    // Switching GET rule updates placeholder/path and invalidates previous result.
    fireEvent.change(getByLabelText(form, 'GET rule'), { target: { value: 'GET /t/*' } });
    expect(getByLabelText(form, 'Test GET path')).toHaveValue('');
    expect(getByLabelText(form, 'Test GET path')).toHaveAttribute('placeholder', '/t/123');
    expect(status).toHaveTextContent('Settings changed. Test again to check these values.');

    // Removing per-client header names hides temporary inputs.
    fireEvent.input(getByLabelText(form, 'Per-client header names'), { target: { value: '' } });
    expect(queryByLabelText(form, 'Test Api-Username')).toBeNull();
  });

  it('tests an edited relay with replace and invalidates on fixed-header removal or stale response', async () => {
    const { api, state, context, testDraft, config, previewRelay } = makeFixture({
      routes: [existingRelay],
      secrets: [{ name: 'forum-secret', source: 'stored', routes: ['forum-route'] }],
    });
    const pending = deferred<ProxyProviderCheck>();
    testDraft
      .mockResolvedValueOnce({ ok: true, status: 200, message: 'HTTP 200 OK' })
      .mockReturnValueOnce(pending.promise);

    const form = relayForm(state, api, context, vi.fn(), existingRelay);
    document.body.append(form);

    expect(getByLabelText(form, 'Test GET path')).toHaveValue('/about.json');
    fireEvent.input(getByLabelText(form, 'Test Api-Username'), { target: { value: 'bob' } });

    const sendButton = getByRole(form, 'button', { name: 'Send GET' });
    const status = getByRole(form, 'status');

    fireEvent.click(sendButton);
    await waitFor(() => expect(status).toHaveAttribute('data-state', 'ok'));
    expect(testDraft).toHaveBeenCalledWith(
      7,
      {
        route: expect.objectContaining({
          name: 'forum-route',
          upstream: 'https://forum.example.test/api',
          client_values: ['Api-Username'],
        }),
        replace: 'forum-route',
      },
      { path: '/about.json', client_values: { 'Api-Username': 'bob' } },
    );
    expect(config).not.toHaveBeenCalled();
    expect(previewRelay).not.toHaveBeenCalled();

    // Removing a fixed header invalidates the test result.
    fireEvent.click(getByRole(form, 'button', { name: 'Remove' }));
    expect(status).toHaveTextContent('Settings changed. Test again to check these values.');

    // Rejecting a stale async request is silently ignored after a connection edit.
    fireEvent.click(sendButton);
    expect(status).toHaveAttribute('data-state', 'running');
    fireEvent.input(getByLabelText(form, 'Upstream base URL'), {
      target: { value: 'https://forum2.example.test/api' },
    });
    expect(status).toHaveTextContent('Settings changed. Test again to check these values.');
    pending.reject(new ProxyAPIError(500, 'Stale failure'));
    await Promise.resolve();
    expect(status).toHaveTextContent('Settings changed. Test again to check these values.');
  });

  it('surfaces non-401 API errors inline and delegates 401 session expiry to context.run', async () => {
    const { api, state, context, errors, testDraft } = makeFixture();
    testDraft
      .mockRejectedValueOnce(new ProxyAPIError(409, 'Revision mismatch'))
      .mockRejectedValueOnce(new ProxyAPIError(401, 'Session expired'));

    const view = providerForm(openaiPreset, state, api, context, vi.fn());
    document.body.append(view);
    fireEvent.input(getByLabelText(view, 'API key'), { target: { value: 'key-1' } });

    const testButton = getByRole(view, 'button', { name: 'Test connection' });
    const status = getByRole(view, 'status');

    fireEvent.click(testButton);
    await waitFor(() => expect(status).toHaveAttribute('data-state', 'failed'));
    expect(status).toHaveTextContent('Revision mismatch');
    expect(errors).toEqual([]);
    expect(getByLabelText(view, 'API key')).toHaveValue('key-1');

    fireEvent.click(testButton);
    await waitFor(() => expect(errors).toHaveLength(1));
    expect((errors[0] as ProxyAPIError).status).toBe(401);
    expect(status).toBeEmptyDOMElement();
  });
});
