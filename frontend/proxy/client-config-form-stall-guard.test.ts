import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, getByLabelText, getByRole } from '@testing-library/preact';
import type {
  ProxyAdminRoute,
  ProxyClientConfigSchema,
  ProxyProviderClientConfig,
  ProxyProviderClientModelObject,
  ProxyState,
} from '../src/api/proxy-client';
import type { UIContext } from './dom';
import type { ProviderGroup } from './provider-groups';
import {
  computeClassifierCoverage,
  renderStallGuardSection,
} from './client-config-form-stall-guard';

function makeSchema(): ProxyClientConfigSchema {
  return {
    fields: [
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
    ],
    limits: { models: 256, reasoning_efforts: 32, headers: 32 },
    effort_suggestions: [],
    provider_types: ['vllm', 'claude-bin'],
    own_loop_types: ['claude-bin', 'grok-bin', 'agy-bin'],
  };
}

function makeRoute(name: string, enabled = true, serves: string[] = []): ProxyAdminRoute {
  return {
    name,
    provider: name,
    profile: name,
    serves,
    local_prefix: `/${name}/`,
    upstream: `https://${name}.example.invalid`,
    enabled,
    allow_insecure_http: false,
    caller_auth: { header: 'Authorization', prefix: 'Bearer ' },
    set_headers: {},
  };
}

function makeStateAndGroup(
  overrides: Partial<ProxyState> = {},
  routes: ProxyAdminRoute[] = [makeRoute('cdck')],
): { state: ProxyState; group: ProviderGroup } {
  const classifyRoute = makeRoute('typesafe', true, ['classify: typesafe']);
  const state: ProxyState = {
    auth: 'bearer',
    mode: 'ui',
    revision: 1,
    defaults: { classify: 'typesafe' },
    routes: [...routes, classifyRoute],
    providers: [
      {
        id: 'cdck',
        label: 'CDCK',
        family: 'inference',
        status: 'green',
        reason: '',
        routes: routes.map((r) => r.name),
      },
    ],
    secrets: [],
    callers: [
      {
        id: 'c1',
        name: 'workstation',
        created: 1,
        revoked: false,
        grants: ['cdck', 'typesafe'],
        created_by: '',
        external_id: '',
      },
      {
        id: 'c2',
        name: 'laptop',
        created: 1,
        revoked: false,
        grants: ['cdck'],
        created_by: '',
        external_id: '',
      },
      {
        id: 'c3',
        name: 'revoked-box',
        created: 1,
        revoked: true,
        grants: ['cdck'],
        created_by: '',
        external_id: '',
      },
    ],
    admin_keys: [],
    csrf: 'csrf',
    ...overrides,
  };
  const group: ProviderGroup = {
    id: 'cdck',
    label: 'CDCK',
    family: 'inference',
    status: 'green',
    reason: '',
    routes,
  };
  return { state, group };
}

function makeContext(): { context: UIContext; navigate: ReturnType<typeof vi.fn> } {
  const navigate = vi.fn();
  const context: UIContext = {
    run: async (fn) => {
      await fn();
      return true;
    },
    refresh: vi.fn().mockResolvedValue(undefined),
    announce: vi.fn(),
    toast: vi.fn(),
    navigate,
    protectToken: vi.fn(),
  };
  return { context, navigate };
}

afterEach(() => {
  document.body.innerHTML = '';
  vi.restoreAllMocks();
});

describe('computeClassifierCoverage', () => {
  it('counts distinct non-revoked clients with active inference and classifier grants', () => {
    const activeRoute = makeRoute('cdck-a', true);
    const disabledRoute = makeRoute('cdck-disabled', false);
    const { state, group } = makeStateAndGroup(
      {
        callers: [
          {
            id: 'c1',
            name: 'both',
            created: 1,
            revoked: false,
            grants: ['cdck-a', 'typesafe'],
            created_by: '',
            external_id: '',
          },
          {
            id: 'c2',
            name: 'inference-only',
            created: 1,
            revoked: false,
            grants: ['cdck-a'],
            created_by: '',
            external_id: '',
          },
          {
            id: 'c3',
            name: 'disabled-route-only',
            created: 1,
            revoked: false,
            grants: ['cdck-disabled', 'typesafe'],
            created_by: '',
            external_id: '',
          },
          {
            id: 'c4',
            name: 'revoked',
            created: 1,
            revoked: true,
            grants: ['cdck-a', 'typesafe'],
            created_by: '',
            external_id: '',
          },
        ],
      },
      [activeRoute, disabledRoute],
    );

    const cov = computeClassifierCoverage(state, group);
    expect(cov).toEqual({
      route: 'typesafe',
      totalClients: 2,
      coveredClients: 1,
      hasWarning: true,
    });
  });
});

describe('stall guard section', () => {
  it('maps Off/Shadow/On modes cleanly, leaves absent mode untouched on mount, and preserves partial overrides', () => {
    const config: ProxyProviderClientConfig = {
      type: 'vllm',
      models: [{ id: 'CDCK/MoM', alias: 'qwen-flash-next' }],
    };
    const { state, group } = makeStateAndGroup();
    const { context } = makeContext();
    const changed = vi.fn();

    const section = renderStallGuardSection({
      config,
      schema: makeSchema(),
      state,
      group,
      context,
      changed,
    });
    document.body.append(section.element);

    // Absent mode shows Off without mutating config
    expect(config.stall_guard).toBeUndefined();
    expect(section.element.querySelector('.cc-tag')?.textContent).toBe('Off');
    expect(changed).not.toHaveBeenCalled();

    // No global control present
    expect(section.element.textContent?.toLowerCase()).not.toContain('all providers');

    // Open disclosure
    fireEvent.click(getByRole(section.element, 'button', { name: 'Configure' }));
    const privacy = section.element.querySelector<HTMLElement>('.sg-privacy')!;
    expect(privacy.hidden).toBe(true);

    // Classifier grant coverage shows warning (1 of 2)
    const coverage = section.element.querySelector('.sg-coverage');
    expect(coverage?.textContent).toContain(
      '1 of 2 clients with access to this provider can also use it',
    );
    expect(coverage?.classList.contains('warn')).toBe(true);

    // Switch provider to Shadow -> writes enabled: true, shadow: true; shows privacy note
    fireEvent.click(getByRole(section.element, 'button', { name: 'Shadow' }));
    expect(config.stall_guard).toEqual({ enabled: true, shadow: true });
    expect(privacy.hidden).toBe(false);
    expect(privacy.textContent).toContain('Shadow sends the same excerpts');

    // Switch provider to On -> writes enabled: true, shadow: false
    fireEvent.click(getByRole(section.element, 'button', { name: 'On' }));
    expect(config.stall_guard).toEqual({ enabled: true, shadow: false });

    // Edit provider threshold -> updates model row placeholder
    const providerThreshold = getByLabelText(
      section.element,
      'Completion threshold',
    ) as HTMLInputElement;
    fireEvent.input(providerThreshold, { target: { value: '0.35' } });
    expect(config.stall_guard?.threshold).toBe(0.35);

    const modelThreshold = getByLabelText(
      section.element,
      'qwen-flash-next threshold',
    ) as HTMLInputElement;
    expect(modelThreshold.disabled).toBe(false);
    expect(modelThreshold.placeholder).toBe('0.35');

    // Switch provider to Off -> writes enabled: false, clears shadow; disables inheriting model inputs
    fireEvent.click(getByRole(section.element, 'button', { name: 'Off' }));
    expect(config.stall_guard).toEqual({ enabled: false, threshold: 0.35 });
    expect(modelThreshold.disabled).toBe(true);
    expect(modelThreshold.placeholder).toBe('—');
    expect(privacy.hidden).toBe(true);

    // Set model override to On -> enables inputs and shows privacy note even though provider is Off
    const modelMode = getByLabelText(section.element, 'qwen-flash-next mode') as HTMLSelectElement;
    fireEvent.change(modelMode, { target: { value: 'On' } });
    expect((config.models![0] as ProxyProviderClientModelObject).stall_guard).toEqual({
      enabled: true,
      shadow: false,
    });
    expect(modelThreshold.disabled).toBe(false);
    expect(privacy.hidden).toBe(false);

    // Model-level Off writes enabled: false; Inherit removes model stall_guard
    fireEvent.change(modelMode, { target: { value: 'Off' } });
    expect((config.models![0] as ProxyProviderClientModelObject).stall_guard).toEqual({
      enabled: false,
    });
    fireEvent.change(modelMode, { target: { value: 'Inherit' } });
    expect((config.models![0] as ProxyProviderClientModelObject).stall_guard).toBeUndefined();
  });

  it('preserves partial stall_guard overrides on unrelated edits', () => {
    const config: ProxyProviderClientConfig = {
      type: 'vllm',
      stall_guard: { shadow: true },
    };
    const { state, group } = makeStateAndGroup();
    const { context } = makeContext();

    const section = renderStallGuardSection({
      config,
      schema: makeSchema(),
      state,
      group,
      context,
      changed: vi.fn(),
    });
    document.body.append(section.element);

    fireEvent.click(getByRole(section.element, 'button', { name: 'Configure' }));
    const providerThreshold = getByLabelText(
      section.element,
      'Completion threshold',
    ) as HTMLInputElement;
    fireEvent.input(providerThreshold, { target: { value: '0.4' } });

    expect(config.stall_guard).toEqual({ shadow: true, threshold: 0.4 });
  });

  it('shows no-default classifier fallback, Client defaults link navigation, and own-loop type note', () => {
    const config: ProxyProviderClientConfig = { type: 'claude-bin' };
    const { state, group } = makeStateAndGroup({ defaults: null });
    const { context, navigate } = makeContext();

    const section = renderStallGuardSection({
      config,
      schema: makeSchema(),
      state,
      group,
      context,
      changed: vi.fn(),
    });
    document.body.append(section.element);

    fireEvent.click(getByRole(section.element, 'button', { name: 'Configure' }));

    const ownLoop = section.element.querySelector<HTMLElement>('.cc-guard-own-loop')!;
    expect(ownLoop.hidden).toBe(false);
    expect(ownLoop.textContent).toContain('claude-bin');

    expect(section.element.textContent).toContain('No proxy default classifier.');

    fireEvent.click(
      getByRole(section.element, 'button', { name: 'Client defaults (proxy-wide setting)' }),
    );
    expect(navigate).toHaveBeenCalledWith('Routes', 'client-defaults');

    // Switching away from own-loop type hides the note
    config.type = 'vllm';
    section.syncProviderType();
    expect(ownLoop.hidden).toBe(true);
  });
});
