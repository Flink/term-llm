import { pendingFields } from './client-config-pending';
import type { ProxyProviderClientConfig } from '../src/api/proxy-client';
import { el, input } from './dom';
import { bindRecordSchemaControl, type ControlHandle } from './client-config-form-controls';
import {
  asRecord,
  deletePath,
  getPath,
  makeRemoveButton,
  makeSmallButton,
  type ProxyClientConfigField,
  type ProxyClientConfigSchema,
  type ValidationIssue,
} from './client-config-form-types';

export interface AdvancedSectionOptions {
  config: ProxyProviderClientConfig;
  schema: ProxyClientConfigSchema;
  isVllmInDefaults: () => boolean;
  changed: () => void;
}

export interface AdvancedSectionHandle {
  element: HTMLElement;
  syncVllmVisibility: () => void;
  validate: () => ValidationIssue | null;
}

function normalizeQuery(text: string): string {
  return text
    .toLowerCase()
    .replace(/[_.\s]+/g, ' ')
    .trim();
}

export function renderAdvancedSection(opts: AdvancedSectionOptions): AdvancedSectionHandle {
  const { config, schema, isVllmInDefaults, changed } = opts;
  const record = asRecord(config);

  const candidateFields = schema.fields.filter(
    (item) => item.scope === 'provider' && !item.primary,
  );

  const activeRows = new Map<string, { row: HTMLElement; handle: ControlHandle }>();

  const countBadge = el('span', '0');
  countBadge.className = 'provider-tab-count';

  const details = el('details', el('summary', 'Advanced settings ', countBadge));
  details.className = 'cc-advanced';

  const settingsContainer = el('div');
  settingsContainer.className = 'cc-settings';

  const searchInput = input('', 'search');
  searchInput.placeholder = 'Find a setting, e.g. fast_model, prompt cache, vision…';
  searchInput.setAttribute('aria-label', 'Find a setting');

  const catalogContainer = el('div');
  catalogContainer.className = 'cc-catalog';

  details.append(settingsContainer, searchInput, catalogContainer);

  function isHiddenInAdvanced(spec: ProxyClientConfigField): boolean {
    return spec.path === 'vllm_thinking_param' && isVllmInDefaults();
  }

  function addFieldRow(spec: ProxyClientConfigField): HTMLElement {
    const existing = activeRows.get(spec.path);
    if (existing) return existing.row;

    const handle = bindRecordSchemaControl(record, spec, spec.path, changed, 'Not set', 'Default');
    const removeBtn = makeRemoveButton(`Remove ${spec.path}`, () => {
      activeRows.delete(spec.path);
      pendingFields(config).delete(spec.path);
      deletePath(record, spec.path);
      row.remove();
      drawCatalog();
      changed();
      searchInput.focus();
    });

    const row = el('div', handle.element, removeBtn);
    row.className = 'cc-advanced-row';
    activeRows.set(spec.path, { row, handle });
    settingsContainer.append(row);
    return row;
  }

  function drawCatalog(): void {
    countBadge.textContent = String(activeRows.size);
    catalogContainer.replaceChildren();

    const rawQuery = searchInput.value.trim().toLowerCase();
    const normQuery = normalizeQuery(searchInput.value);

    const grouped = new Map<string, ProxyClientConfigField[]>();
    for (const spec of candidateFields) {
      if (activeRows.has(spec.path) || isHiddenInAdvanced(spec)) continue;
      if (rawQuery) {
        const pathRaw = spec.path.toLowerCase();
        const pathNorm = normalizeQuery(spec.path);
        const catRaw = spec.category.toLowerCase();
        const catNorm = normalizeQuery(spec.category);
        const matches =
          pathRaw.includes(rawQuery) ||
          pathNorm.includes(normQuery) ||
          catRaw.includes(rawQuery) ||
          catNorm.includes(normQuery);
        if (!matches) continue;
      }
      const list = grouped.get(spec.category) ?? [];
      list.push(spec);
      grouped.set(spec.category, list);
    }

    if (grouped.size === 0) {
      const empty = el('p', 'No matching settings to add.');
      empty.className = 'provider-note';
      catalogContainer.append(empty);
      return;
    }

    for (const [category, fields] of grouped) {
      const groupDetails = el('details', el('summary', category));
      groupDetails.open = Boolean(rawQuery);
      const optionsRow = el('div');
      optionsRow.className = 'cc-options';

      for (const spec of fields) {
        const addBtn = makeSmallButton(`+ ${spec.path}`, () => {
          searchInput.value = '';
          const row = addFieldRow(spec);
          drawCatalog();
          row.querySelector<HTMLElement>('input, select, textarea, button')?.focus();
        });
        optionsRow.append(addBtn);
      }

      groupDetails.append(optionsRow);
      catalogContainer.append(groupDetails);
    }
  }

  for (const spec of candidateFields) {
    if (isHiddenInAdvanced(spec)) continue;
    if (getPath(record, spec.path) !== undefined || pendingFields(config).has(spec.path)) {
      addFieldRow(spec);
    }
  }
  details.open = activeRows.size > 0;
  searchInput.addEventListener('input', drawCatalog);
  drawCatalog();

  return {
    element: details,
    syncVllmVisibility: () => {
      if (isVllmInDefaults()) {
        const active = activeRows.get('vllm_thinking_param');
        if (active) {
          active.row.remove();
          activeRows.delete('vllm_thinking_param');
        }
      }
      drawCatalog();
    },
    validate: () => {
      for (const { handle } of activeRows.values()) {
        const issue = handle.validate();
        if (issue) return issue;
      }
      return null;
    },
  };
}
