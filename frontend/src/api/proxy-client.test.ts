import { expect, it, vi } from 'vitest';
import { ProxyClient } from './proxy-client';

it('reads ordered request header rules and updates only the revisioned list via the admin API', async () => {
  const rules = ['X-Edge-Trace', 'X-Internal-*'];
  const fetcher = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(
      Response.json({ revision: 7, csrf: 'state-csrf', strip_request_headers: rules }),
    )
    .mockResolvedValueOnce(Response.json({ revision: 8 }))
    .mockResolvedValueOnce(Response.json({ revision: 9 }));
  const api = new ProxyClient(fetcher);
  expect((await api.state()).strip_request_headers).toEqual(rules);
  await expect(api.updateStripRequestHeaders(7, rules)).resolves.toEqual({ revision: 8 });
  await expect(api.updateStripRequestHeaders(8, [])).resolves.toEqual({ revision: 9 });

  for (const [i, input] of [rules, []].entries()) {
    const [url, request] = fetcher.mock.calls[i + 1];
    expect(url).toBe('/_proxy/api/strip-request-headers');
    expect(request).toMatchObject({
      method: 'PUT',
      credentials: 'same-origin',
      cache: 'no-store',
      redirect: 'error',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': 'state-csrf' },
      body: JSON.stringify({ revision: 7 + i, strip_request_headers: input }),
    });
  }
});

it('opens with no rules if an older state response omits the list', async () => {
  const fetcher = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(Response.json({ csrf: 'state-csrf' }));
  expect((await new ProxyClient(fetcher).state()).strip_request_headers).toEqual([]);
});

it('uses bounded curated errors for the editor without retrying conflicts', async () => {
  const error = 'Configuration changed in another tab; refresh before saving';
  const fetcher = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(Response.json({ error }, { status: 409 }));
  await expect(
    new ProxyClient(fetcher).updateStripRequestHeaders(7, ['X-Edge-Trace']),
  ).rejects.toMatchObject({ status: 409, message: error });
  expect(fetcher).toHaveBeenCalledOnce();
});

it('rejects empty and non-YAML exports before a destructive import can proceed', async () => {
  const fetcher = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(
      new Response('<html>Sign in</html>', { headers: { 'Content-Type': 'text/html' } }),
    )
    .mockResolvedValueOnce(new Response('', { headers: { 'Content-Type': 'application/yaml' } }))
    .mockResolvedValueOnce(
      new Response('routes: []', {
        headers: { 'Content-Type': 'application/yaml; charset=utf-8' },
      }),
    );
  const api = new ProxyClient(fetcher);
  await expect(api.exportYAML()).rejects.toThrow(/export/i);
  await expect(api.exportYAML()).rejects.toThrow(/export/i);
  await expect(api.exportYAML()).resolves.toBe('routes: []');
});

it('sends exact POST/GET requests for every Remote MCP admin contract action', async () => {
  const sampleServer = {
    id: 'docs',
    label: 'Team docs',
    url: 'https://docs.example.org/mcp',
    issuer: 'https://auth.example.org',
    authorization_endpoint: 'https://auth.example.org/authorize',
    token_endpoint: 'https://auth.example.org/token',
    auth_method: 'client_secret_basic',
    callback: 'https://bridge.example.com/_proxy/mcp/reg-1/callback',
    client_url: 'https://bridge.example.com/mcp/docs/',
    client_id: '',
    account: '',
    scope: '',
    status: 'draft' as const,
    paused: false,
    version: 1,
    approved: null as unknown as string[],
  };
  const fetcher = vi
    .fn<typeof fetch>()
    .mockResolvedValueOnce(
      Response.json({
        csrf: 'mcp-csrf',
        mcp: [sampleServer],
        mcp_unavailable: 'Set --public-url to an HTTPS origin.',
      }),
    )
    .mockResolvedValueOnce(Response.json({ ...sampleServer, approved: [] }))
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(
      Response.json({
        authorization_url: 'https://auth.example.org/authorize?state=1',
        version: 9,
      }),
    )
    .mockResolvedValueOnce(
      Response.json({ status: 'review', id: 'docs', version: 2, scope: 'read' }),
    )
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(Response.json({ token: 'tok-once' }))
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(
      Response.json({
        protocol: '2025-11-25',
        capabilities: ['tools'],
        tools: ['search'],
        partial: true,
      }),
    );

  const api = new ProxyClient(fetcher);
  const loaded = await api.state();
  expect(loaded.mcp?.[0].approved).toEqual([]);
  expect(loaded.mcp_unavailable).toBe('Set --public-url to an HTTPS origin.');

  await api.mcpDraft('docs', 'Team docs', 'https://docs.example.org/mcp');
  await api.mcpRegister('docs', 1, 'cid-1', 'csec-1');
  await api.mcpRotate('docs', 2, 'csec-2');
  await api.mcpPause('docs', 3, true);
  await api.mcpLabel('docs', 4, 'Docs');
  await api.mcpDisconnect('docs', 5);
  await api.mcpDelete('docs', 6);
  await api.mcpRefresh('docs', 7);
  await expect(api.mcpStart('docs', 8)).resolves.toEqual({
    authorization_url: 'https://auth.example.org/authorize?state=1',
    version: 9,
  });
  await expect(api.mcpPending()).resolves.toEqual({
    status: 'review',
    id: 'docs',
    version: 2,
    scope: 'read',
  });
  await api.mcpCancel('docs', 8);
  await api.mcpConfirm('docs', 8, 'Sam');
  await expect(api.mcpApprove('docs', 9, { name: 'Client · docs' })).resolves.toEqual({
    token: 'tok-once',
  });
  await expect(api.mcpApprove('docs', 10, { caller: 'c_1' })).resolves.toEqual({});
  await api.mcpRemove('docs', 11, 'c_1');
  await expect(api.mcpTest('docs', 12)).resolves.toEqual({
    protocol: '2025-11-25',
    capabilities: ['tools'],
    tools: ['search'],
    partial: true,
  });

  const expectedCalls: [string, string, unknown][] = [
    [
      '/_proxy/api/mcp/draft',
      'POST',
      { id: 'docs', label: 'Team docs', url: 'https://docs.example.org/mcp' },
    ],
    [
      '/_proxy/api/mcp/register',
      'POST',
      { id: 'docs', version: 1, client_id: 'cid-1', client_secret: 'csec-1' },
    ],
    ['/_proxy/api/mcp/rotate', 'POST', { id: 'docs', version: 2, client_secret: 'csec-2' }],
    ['/_proxy/api/mcp/pause', 'POST', { id: 'docs', version: 3, paused: true }],
    ['/_proxy/api/mcp/label', 'POST', { id: 'docs', version: 4, label: 'Docs' }],
    ['/_proxy/api/mcp/disconnect', 'POST', { id: 'docs', version: 5 }],
    ['/_proxy/api/mcp/delete', 'POST', { id: 'docs', version: 6 }],
    ['/_proxy/api/mcp/refresh', 'POST', { id: 'docs', version: 7 }],
    ['/_proxy/api/mcp/start', 'POST', { id: 'docs', version: 8 }],
    ['/_proxy/api/mcp/pending', 'GET', undefined],
    ['/_proxy/api/mcp/cancel', 'POST', { id: 'docs', version: 8 }],
    ['/_proxy/api/mcp/confirm', 'POST', { id: 'docs', version: 8, account: 'Sam' }],
    ['/_proxy/api/mcp/approve', 'POST', { id: 'docs', version: 9, name: 'Client · docs' }],
    ['/_proxy/api/mcp/approve', 'POST', { id: 'docs', version: 10, caller: 'c_1' }],
    ['/_proxy/api/mcp/remove', 'POST', { id: 'docs', version: 11, caller: 'c_1' }],
    ['/_proxy/api/mcp/test', 'POST', { id: 'docs', version: 12 }],
  ];

  for (const [index, [url, method, body]] of expectedCalls.entries()) {
    const [actualURL, init] = fetcher.mock.calls[index + 1];
    expect(actualURL).toBe(url);
    expect(init).toMatchObject({
      method,
      credentials: 'same-origin',
      cache: 'no-store',
      redirect: 'error',
      ...(method === 'POST'
        ? {
            headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': 'mcp-csrf' },
            body: JSON.stringify(body),
          }
        : {}),
    });
  }
});
