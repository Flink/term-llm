import type {
  ProxyClientStallGuard,
  ProxyProviderClientConfig,
  ProxyProviderClientModelObject,
} from '../src/api/proxy-client';
import { hasStallGuardConfig, hasStallGuardValues } from './client-config-draft';
import { el } from './dom';
import type { ProviderGroup } from './provider-groups';

function guardModeLabel(guard?: ProxyClientStallGuard): 'Off' | 'Shadow' | 'On' {
  if (!guard?.enabled) return 'Off';
  return guard.shadow ? 'Shadow' : 'On';
}

function formatGuardDetails(guard?: ProxyClientStallGuard, inheritedMode?: string): string {
  if (!guard) return inheritedMode ? `Inherit (${inheritedMode})` : 'Off';
  const parts: string[] = [];
  if (guard.enabled !== undefined || guard.shadow !== undefined) {
    parts.push(guardModeLabel(guard));
  } else if (inheritedMode) {
    parts.push(`Inherit (${inheritedMode})`);
  }
  if (guard.threshold !== undefined) parts.push(`threshold ${guard.threshold}`);
  if (guard.max_nudges !== undefined) {
    parts.push(`max ${guard.max_nudges} ${guard.max_nudges === 1 ? 'nudge' : 'nudges'}`);
  }
  return parts.join(' · ') || 'Off';
}

function formatLimits(
  model: ProxyProviderClientModelObject,
  config: ProxyProviderClientConfig,
): string {
  const ctx = model.context_window ?? config.context_window;
  const maxOut = model.max_output_tokens ?? config.max_output_tokens;
  const parts: string[] = [];
  if (ctx) parts.push(`${ctx.toLocaleString('en-US')} ctx`);
  if (maxOut) parts.push(`${maxOut.toLocaleString('en-US')} out`);
  return parts.length ? parts.join(' / ') : 'Auto';
}

export function clientConfigReadonly(group: ProviderGroup): HTMLElement {
  const container = el('div');
  container.className = 'cc-readonly';
  const config = group.config;

  if (config?.models?.length) {
    const models = config.models.map((entry) =>
      typeof entry === 'string' ? { id: entry } : entry,
    );
    const headRow = el(
      'tr',
      el('th', 'Model'),
      el('th', 'Reasoning efforts'),
      el('th', 'Default'),
      el('th', 'Limits'),
    );
    const tbody = el('tbody');
    for (const model of models) {
      const display = model.alias?.trim() || model.id?.trim() || '—';
      const nameCell = el('td', el('strong', display));
      if (model.alias && model.id) {
        nameCell.append(' ', el('code', model.id));
      }
      if (config.model && (model.id === config.model || model.alias === config.model)) {
        const tag = el('span', 'Default');
        tag.className = 'cc-readonly-default';
        nameCell.append(' ', tag);
      }
      const effortsText = model.reasoning_efforts?.length
        ? model.reasoning_efforts.join(', ')
        : '—';
      const defaultEffort = model.default_reasoning_effort?.trim() || '—';
      tbody.append(
        el(
          'tr',
          nameCell,
          el('td', effortsText),
          el('td', defaultEffort),
          el('td', formatLimits(model, config)),
        ),
      );
    }
    const table = el('table', el('thead', headRow), tbody);
    table.className = 'cc-readonly-table';
    const wrap = el('div', table);
    wrap.className = 'cc-readonly-table-wrap';
    const block = el('div', el('h4', 'Models'), wrap);
    block.className = 'cc-readonly-block';
    container.append(block);
  }

  const headerNames = Object.keys(config?.headers ?? {});
  if (headerNames.length) {
    const tag = el('span', 'Proxy only');
    tag.className = 'cc-readonly-tag';
    const list = el('div', ...headerNames.map((name) => el('code', name)));
    list.className = 'cc-readonly-headers';
    const note = el('p', 'Added to upstream requests, never sent to clients.');
    note.className = 'provider-note';
    const block = el('div', el('h4', 'Upstream headers ', tag), list, note);
    block.className = 'cc-readonly-block';
    container.append(block);
  }

  if (config && hasStallGuardConfig(config)) {
    const providerMode = guardModeLabel(config.stall_guard);
    const guardBlock = el(
      'div',
      el('h4', 'Stall guard'),
      el('p', `Provider mode: ${formatGuardDetails(config.stall_guard)}`),
    );
    guardBlock.className = 'cc-readonly-block';
    const overrides = (config.models ?? [])
      .map((entry) => (typeof entry === 'string' ? { id: entry } : entry))
      .filter((entry) => hasStallGuardValues(entry.stall_guard));
    if (overrides.length) {
      const list = el(
        'ul',
        ...overrides.map((entry) =>
          el(
            'li',
            el('code', entry.alias?.trim() || entry.id?.trim() || 'Model'),
            `: ${formatGuardDetails(entry.stall_guard, providerMode)}`,
          ),
        ),
      );
      list.className = 'cc-readonly-overrides';
      guardBlock.append(list);
    }
    container.append(guardBlock);
  }

  if (group.config_yaml) {
    const yamlBlock = el(
      'div',
      el('h4', 'Canonical YAML'),
      el('pre', el('code', group.config_yaml)),
    );
    yamlBlock.className = 'cc-readonly-block cc-readonly-yaml';
    container.append(yamlBlock);
  }

  return container;
}
