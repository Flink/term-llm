import { afterEach, expect, it, vi } from 'vitest';
import {
  fireEvent,
  getByLabelText,
  getByRole,
  queryByRole,
  waitFor,
} from '@testing-library/preact';
import {
  ProxyClient,
  type ProxyAdminRoute,
  type ProxyProvider,
  type ProxyState,
} from '../src/api/proxy-client';
import type { UIContext } from './dom';
import { providerDotStatus } from './provider-list';
import { openProvider } from './provider-test-helpers';
import { routesView } from './routes';

const auth = { header: 'Authorization', prefix: 'Bearer ' };

function makeRoute(overrides: Partial<ProxyAdminRoute> & { name: string }): ProxyAdminRoute {
  return {
    serves: [],
    profile: overrides.name,
    provider: overrides.name,
    local_prefix: `/${overrides.name}/`,
    upstream: `https://api.${overrides.name}.test/v1`,
    caller_auth: auth,
    enabled: true,
    allow_insecure_http: false,
    set_headers: { Authorization: { secret: overrides.name, prefix: 'Bearer ' } },
    ...overrides,
  };
}

function makeProvider(overrides: Partial<ProxyProvider> & { id: string }): ProxyProvider {
  return {
    label: overrides.id,
    family: 'inference',
    status: 'grey',
    reason: '',
    routes: [overrides.id],
    testable: true,
    ...overrides,
  };
}

function setup(routes: ProxyAdminRoute[], providers: ProxyProvider[]) {
  const api = new ProxyClient(vi.fn());
  const state: ProxyState = {
    defaults: null,
    auth: 'bearer',
    mode: 'ui',
    revision: 3,
    csrf: 'csrf',
    admin_keys: [],
    accounts: [],
    secrets: routes.map((r) => ({ name: r.name, source: 'stored' as const, routes: [r.name] })),
    routes,
    providers,
    callers: [],
  };
  const context: UIContext = {
    run: async (action) => {
      await action();
      return true;
    },
    refresh: vi.fn().mockResolvedValue(undefined),
    announce: vi.fn(),
    toast: vi.fn(),
    navigate: vi.fn(),
    protectToken: vi.fn(),
  };
  const root = routesView(state, api, context);
  document.body.append(root);
  return { root, api, state, context };
}

afterEach(() => {
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

it('applies server-authoritative health on test results, recovers on retry, and ignores local denials without health', async () => {
  const now = Date.now();
  const route = makeRoute({
    name: 'openai',
    profile: 'openai',
    upstream: 'https://api.openai.com/v1',
  });
  const provider = makeProvider({ id: 'openai', label: 'OpenAI', status: 'grey', reason: '' });
  const { root, api, context } = setup([route], [provider]);
  const test = vi
    .spyOn(api, 'testProvider')
    .mockResolvedValueOnce({
      ok: false,
      status: 401,
      latency_ms: 95,
      message: 'The upstream rejected the proxy’s credentials (HTTP 401)',
      health: {
        status: 'red',
        reason: 'Credentials rejected',
        last_test_ms: now,
        last_test_ok: false,
      },
    })
    .mockResolvedValueOnce({
      ok: true,
      status: 200,
      models: 42,
      sample: ['gpt-4.1', 'o4-mini'],
      latency_ms: 215,
      message: 'Connected — 42 models available',
      health: {
        status: 'green',
        reason: '',
        last_success_ms: now + 1000,
        last_success_source: 'test',
        last_test_ms: now + 1000,
        last_test_ok: true,
      },
    })
    .mockResolvedValueOnce({
      ok: false,
      message: 'This route’s access policy does not allow listing models',
    });

  // Initial dot is neutral grey with "Not tested" tooltip.
  const detailDot = root.querySelector<HTMLElement>('.provider-detail-title .provider-dot')!;
  const listItem = root.querySelector<HTMLElement>('.provider-list-item')!;
  const listDot = listItem.querySelector<HTMLElement>('.provider-dot')!;
  expect(detailDot).toHaveClass('provider-dot-grey');
  expect(detailDot).toHaveAttribute('title', 'Not tested');
  expect(listDot).toHaveAttribute('title', 'Not tested');

  // Opening Test tab never auto-runs a test.
  openProvider(root, 'openai', 'test');
  const panel = getByRole(root, 'tabpanel', { name: 'Test' });
  expect(test).not.toHaveBeenCalled();
  expect(panel).toHaveTextContent('GET api.openai.com/v1/models');

  // A 401 with server health turns dots red and adds the reason pill/note while keeping the manual result.
  fireEvent.click(getByRole(panel, 'button', { name: 'Test connection for openai' }));
  await waitFor(() => expect(getByRole(panel, 'status')).toHaveAttribute('data-state', 'failed'));
  expect(test).toHaveBeenCalledWith('openai', {});
  expect(context.refresh).not.toHaveBeenCalled();
  expect(detailDot).toHaveClass('provider-dot-red');
  expect(listDot).toHaveClass('provider-dot-red');
  expect(root.querySelector('.providers-intro')).toHaveTextContent('1 needs attention');
  expect(root.querySelector('[data-tab=connection] .provider-tab-mark-down')).not.toBeNull();
  expect(root.querySelector('.provider-detail-title .provider-status')).toHaveTextContent(
    'Credentials rejected',
  );
  expect(listItem.querySelector('.provider-list-note')).toHaveTextContent('Credentials rejected');

  // Retrying and succeeding recovers immediately to green, clears stale reason pill/note, and keeps result.
  fireEvent.click(getByRole(panel, 'button', { name: 'Test connection for openai' }));
  await waitFor(() => expect(getByRole(panel, 'status')).toHaveAttribute('data-state', 'ok'));
  expect(getByRole(panel, 'status')).toHaveTextContent('✓ Connected — 42 models available');
  expect(getByRole(panel, 'status')).toHaveTextContent('HTTP 200 · 215 ms');
  expect(getByRole(panel, 'status')).toHaveTextContent('Model listing only');
  expect(detailDot).toHaveClass('provider-dot-green');
  expect(listDot).toHaveClass('provider-dot-green');
  expect(root.querySelector('.providers-intro')).not.toHaveTextContent('needs attention');
  expect(root.querySelector('.provider-tab-mark')).toBeNull();
  expect(detailDot.title).toMatch(/^Last test passed · /);
  expect(listDot.title).toMatch(/^Last test passed · /);
  expect(root.querySelector('.provider-detail-title .provider-status')).toBeNull();
  expect(listItem.querySelector('.provider-list-note')).toHaveTextContent('OpenAI');

  // A local policy denial omits `health`, so existing green status and timestamps are untouched.
  fireEvent.click(getByRole(panel, 'button', { name: 'Test connection for openai' }));
  await waitFor(() => expect(getByRole(panel, 'status')).toHaveAttribute('data-state', 'failed'));
  expect(detailDot).toHaveClass('provider-dot-green');
  expect(listDot).toHaveClass('provider-dot-green');
  expect(detailDot.title).toMatch(/^Last test passed · /);
  expect(root.querySelector('.provider-detail-title .provider-status')).toBeNull();

  // Review connection action on a failed test switches tabs.
  test.mockResolvedValueOnce({
    ok: false,
    status: 401,
    message: 'Rejected (HTTP 401)',
    health: {
      status: 'red',
      reason: 'Credentials rejected',
      last_test_ms: now + 2000,
      last_test_ok: false,
    },
  });
  fireEvent.click(getByRole(panel, 'button', { name: 'Test connection for openai' }));
  await waitFor(() =>
    expect(getByRole(panel, 'button', { name: 'Review connection' })).toBeVisible(),
  );
  fireEvent.click(getByRole(panel, 'button', { name: 'Review connection' }));
  expect(getByRole(root, 'tab', { selected: true })).toHaveTextContent('Connection');
});

it('runs editable search tests with default query, 1-result cost warning, and no model-list text', async () => {
  const route = makeRoute({
    name: 'brave',
    profile: 'brave',
    upstream: 'https://api.search.brave.com/res/v1',
  });
  const provider = makeProvider({ id: 'brave', label: 'Brave Search', family: 'search' });
  const { root, api } = setup([route], [provider]);
  const test = vi.spyOn(api, 'testProvider').mockResolvedValue({
    ok: true,
    status: 200,
    latency_ms: 310,
    message: 'Search completed — 1 result',
  });

  openProvider(root, 'brave', 'test');
  const panel = getByRole(root, 'tabpanel', { name: 'Test' });
  expect(test).not.toHaveBeenCalled();
  expect(panel).toHaveTextContent('GET api.search.brave.com/res/v1/web/search');
  expect(panel).toHaveTextContent('limited to 1 result');
  expect(panel).toHaveTextContent('May use search quota or credits');
  const query = getByLabelText(panel, 'Search query') as HTMLInputElement;
  expect(query).toHaveValue('Go programming language');

  fireEvent.input(query, { target: { value: 'term-llm proxy' } });
  fireEvent.click(getByRole(panel, 'button', { name: 'Run search for brave' }));
  await waitFor(() => expect(test).toHaveBeenCalledWith('brave', { input: 'term-llm proxy' }));
  const status = getByRole(panel, 'status');
  expect(status).toHaveTextContent('✓ Search completed — 1 result');
  expect(status).not.toHaveTextContent('Model listing only');
});

it.each([
  ['typesafe', 'https://api.typesafe.ai', 'POST api.typesafe.ai/v1/systemone'],
  ['openai-decisions', 'https://api.openai.com/v1', 'POST api.openai.com/v1/decisions'],
  [
    'cloudflare-clef',
    'https://api.cloudflare.com/client/v4/accounts/abc/ai/run',
    'POST api.cloudflare.com/client/v4/accounts/abc/ai/run/@cf/cloudflare/clef',
  ],
])(
  'runs classification test for %s with Billing/Technical sample and cost warning',
  async (profile, upstream, endpoint) => {
    const route = makeRoute({ name: profile, profile, upstream });
    const provider = makeProvider({ id: profile, family: 'classification' });
    const { root, api } = setup([route], [provider]);
    const test = vi.spyOn(api, 'testProvider').mockResolvedValue({
      ok: true,
      status: 200,
      latency_ms: 190,
      message: 'Classification returned — Billing',
    });

    openProvider(root, profile, 'test');
    const panel = getByRole(root, 'tabpanel', { name: 'Test' });
    expect(panel).toHaveTextContent(endpoint);
    expect(panel).toHaveTextContent('Billing · Technical');
    expect(panel).toHaveTextContent('May use credits');
    const sample = getByLabelText(panel, 'Sample message') as HTMLInputElement;
    expect(sample).toHaveValue('My invoice is incorrect');

    fireEvent.click(getByRole(panel, 'button', { name: `Run classification for ${profile}` }));
    await waitFor(() =>
      expect(test).toHaveBeenCalledWith(profile, { input: 'My invoice is incorrect' }),
    );
    const status = getByRole(panel, 'status');
    expect(status).toHaveTextContent('✓ Classification returned — Billing');
    expect(status).not.toHaveTextContent('Model listing only');
  },
);

it.each(['voyage', 'jina'])('runs embeddings test for %s with cost warning', async (profile) => {
  const route = makeRoute({ name: profile, profile, upstream: `https://api.${profile}.ai/v1` });
  const provider = makeProvider({ id: profile, family: 'embeddings' });
  const { root, api } = setup([route], [provider]);
  const test = vi.spyOn(api, 'testProvider').mockResolvedValue({
    ok: true,
    status: 200,
    latency_ms: 155,
    message: 'Embedding returned',
  });

  openProvider(root, profile, 'test');
  const panel = getByRole(root, 'tabpanel', { name: 'Test' });
  expect(panel).toHaveTextContent(`POST api.${profile}.ai/v1/embeddings`);
  expect(panel).toHaveTextContent('May use credits');
  fireEvent.click(getByRole(panel, 'button', { name: `Run embedding for ${profile}` }));
  await waitFor(() =>
    expect(test).toHaveBeenCalledWith(profile, { input: 'Go programming language' }),
  );
  expect(getByRole(panel, 'status')).toHaveTextContent('✓ Embedding returned');
});

it('runs ElevenLabs voice listing without cost warning', async () => {
  const route = makeRoute({
    name: 'elevenlabs',
    profile: 'elevenlabs',
    upstream: 'https://api.elevenlabs.io',
  });
  const provider = makeProvider({ id: 'elevenlabs', family: 'media' });
  const { root, api } = setup([route], [provider]);
  const test = vi.spyOn(api, 'testProvider').mockResolvedValue({
    ok: true,
    status: 200,
    latency_ms: 280,
    message: '5 voices returned',
  });

  openProvider(root, 'elevenlabs', 'test');
  const panel = getByRole(root, 'tabpanel', { name: 'Test' });
  expect(panel).toHaveTextContent('GET api.elevenlabs.io/v2/voices');
  expect(panel).toHaveTextContent('No audio is generated');
  expect(panel).not.toHaveTextContent('May use credits');
  fireEvent.click(getByRole(panel, 'button', { name: 'List voices for elevenlabs' }));
  await waitFor(() => expect(test).toHaveBeenCalledWith('elevenlabs', {}));
  expect(getByRole(panel, 'status')).toHaveTextContent('✓ 5 voices returned');
});

it('allows custom empty-profile routes to send GET regardless of testable flag', async () => {
  const route = makeRoute({
    name: 'custom-api',
    profile: '',
    upstream: 'https://internal.example.test/api',
  });
  const provider = makeProvider({ id: 'custom-api', family: 'inference', testable: false });
  const { root, api } = setup([route], [provider]);
  const test = vi.spyOn(api, 'testProvider').mockResolvedValue({
    ok: true,
    status: 200,
    latency_ms: 75,
    message: 'HTTP 200 OK',
  });

  openProvider(root, 'custom-api', 'test');
  const panel = getByRole(root, 'tabpanel', { name: 'Test' });
  expect(queryByRole(panel, 'combobox', { name: 'Client headers' })).toBeNull();
  fireEvent.input(getByLabelText(panel, 'Path'), { target: { value: '/health' } });
  fireEvent.click(getByRole(panel, 'button', { name: 'Send GET' }));
  await waitFor(() => expect(test).toHaveBeenCalledWith('custom-api', { path: '/health' }));
  expect(getByRole(panel, 'status')).toHaveTextContent('✓ HTTP 200 OK');
});

it('shows disabled UI only when no routes are enabled and unavailable UI for unsupported profiles', () => {
  const disabledRoute = makeRoute({ name: 'openai', profile: 'openai', enabled: false });
  const fluxRoute = makeRoute({ name: 'flux', profile: 'flux', upstream: 'https://api.bfl.ai/v1' });
  const { root } = setup(
    [disabledRoute, fluxRoute],
    [
      makeProvider({ id: 'openai', status: 'grey', reason: 'Disabled', testable: false }),
      makeProvider({ id: 'flux', family: 'media', status: 'grey', reason: '', testable: false }),
    ],
  );

  openProvider(root, 'openai', 'test');
  let panel = getByRole(root, 'tabpanel', { name: 'Test' });
  expect(panel).toHaveTextContent('Provider disabled');
  expect(queryByRole(panel, 'button', { name: /Test connection/ })).toBeNull();

  openProvider(root, 'flux', 'test');
  panel = getByRole(root, 'tabpanel', { name: 'Test' });
  expect(panel).toHaveTextContent('Testing unavailable');
  expect(panel).toHaveTextContent('No automatic test is available');
});

it('keeps server-authoritative dot colors: grey stays grey with old success or expired failed test', () => {
  const now = new Date('2026-12-14T14:20:00Z');
  const fiveMinAgo = now.getTime() - 5 * 60_000;
  const twoDaysAgo = now.getTime() - 2 * 24 * 60 * 60_000;
  const enabledRoute = makeRoute({ name: 'openai', profile: 'openai' });

  expect(
    providerDotStatus({ status: 'grey', reason: '', routes: [enabledRoute] }, now),
  ).toMatchObject({
    state: 'untested',
    className: 'provider-dot provider-dot-grey',
    tooltip: 'Not tested',
  });

  // Grey with an expired old last_success_ms MUST remain grey (never green).
  expect(
    providerDotStatus(
      {
        status: 'grey',
        reason: '',
        routes: [enabledRoute],
        last_success_ms: twoDaysAgo,
        last_success_source: 'request',
      },
      now,
    ),
  ).toMatchObject({
    state: 'untested',
    className: 'provider-dot provider-dot-grey',
    tooltip: 'Not recently verified · last worked 2 days ago',
  });

  // Grey with an expired failed test MUST remain grey (never red).
  expect(
    providerDotStatus(
      {
        status: 'grey',
        reason: '',
        routes: [enabledRoute],
        last_test_ms: twoDaysAgo,
        last_test_ok: false,
      },
      now,
    ),
  ).toMatchObject({
    state: 'untested',
    className: 'provider-dot provider-dot-grey',
    tooltip: 'Not recently verified · last test failed 2 days ago',
  });

  expect(
    providerDotStatus(
      { status: 'grey', reason: 'Disabled', routes: [{ ...enabledRoute, enabled: false }] },
      now,
    ),
  ).toMatchObject({
    state: 'grey',
    className: 'provider-dot provider-dot-grey',
    tooltip: 'Disabled',
  });

  expect(
    providerDotStatus(
      {
        status: 'green',
        reason: '',
        routes: [enabledRoute],
        last_success_ms: fiveMinAgo,
        last_success_source: 'request',
      },
      now,
    ),
  ).toMatchObject({
    state: 'green',
    className: 'provider-dot provider-dot-green',
    tooltip: 'Last request succeeded · 5 min ago',
  });

  expect(
    providerDotStatus(
      {
        status: 'red',
        reason: 'Credentials rejected',
        routes: [enabledRoute],
        last_test_ms: fiveMinAgo,
        last_test_ok: false,
      },
      now,
    ),
  ).toMatchObject({
    state: 'red',
    className: 'provider-dot provider-dot-red',
    tooltip: 'Credentials rejected',
  });

  expect(
    providerDotStatus(
      {
        status: 'orange',
        reason: 'Rate limited',
        routes: [enabledRoute],
        last_test_ms: fiveMinAgo,
        last_test_ok: false,
      },
      now,
    ),
  ).toMatchObject({
    state: 'orange',
    className: 'provider-dot provider-dot-orange',
    tooltip: 'Rate limited',
  });
});
