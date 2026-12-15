import type { ProxyProviderClientConfig } from '../src/api/proxy-client';
import { button, el, field, input, type UIContext } from './dom';
import { renderSchemaControl, type ControlHandle } from './client-config-form-controls';
import { removeModelFields } from './client-config-pending';
import {
  asRecord,
  deletePath,
  ensureModelObject,
  getPath,
  makeRemoveButton,
  makeSmallButton,
  modelDisplayName,
  nextUniqueId,
  readModelEntry,
  safeDeleteOwn,
  safeSetOwn,
  setPath,
  titleCaseField,
  type ProxyClientConfigField,
  type ProxyClientConfigSchema,
  type ValidationIssue,
} from './client-config-form-types';

export interface ModelsSectionOptions {
  config: ProxyProviderClientConfig;
  schema: ProxyClientConfigSchema;
  context: UIContext;
  changed: () => void;
  onModelsChanged: () => void;
  onDefaultModelChanged: (nextModel: string) => void;
  reportInlineError: (message: string) => void;
}

export interface ModelsSectionHandle {
  element: HTMLElement;
  syncDefaultModel: () => void;
  syncProviderPlaceholders: () => void;
  validate: () => ValidationIssue | null;
}

function modelOverridePlaceholder(
  config: ProxyProviderClientConfig,
  spec: ProxyClientConfigField,
): { placeholder: string; emptyOptionLabel: string } {
  const providerVal = getPath(asRecord(config), spec.path);
  if (spec.kind === 'bool' && spec.tristate) {
    if (providerVal === true) return { placeholder: 'Inherit', emptyOptionLabel: 'Inherit (On)' };
    if (providerVal === false) return { placeholder: 'Inherit', emptyOptionLabel: 'Inherit (Off)' };
    return { placeholder: 'Inherit', emptyOptionLabel: 'Inherit' };
  }
  if (spec.kind === 'enum') {
    if (typeof providerVal === 'string' && providerVal) {
      return { placeholder: providerVal, emptyOptionLabel: `Inherit (${providerVal})` };
    }
    return { placeholder: 'Inherit', emptyOptionLabel: 'Inherit' };
  }
  if (providerVal !== undefined && providerVal !== '') {
    return { placeholder: String(providerVal), emptyOptionLabel: 'Inherit' };
  }
  return { placeholder: 'Inherit', emptyOptionLabel: 'Inherit' };
}

export function renderModelsSection(opts: ModelsSectionOptions): ModelsSectionHandle {
  const {
    config,
    schema,
    context,
    changed,
    onModelsChanged,
    onDefaultModelChanged,
    reportInlineError,
  } = opts;

  const overrideSpecs = schema.fields.filter((item) => item.scope === 'model' && !item.primary);
  const effortListId = nextUniqueId('cc-effort-suggestions');
  const datalist = el('datalist');
  datalist.id = effortListId;
  for (const suggestion of schema.effort_suggestions) {
    datalist.append(el('option', suggestion));
  }

  const countBadge = el('span', String(config.models?.length ?? 0));
  countBadge.className = 'provider-tab-count';

  const listContainer = el('div');
  listContainer.className = 'cc-models';

  const openIndices = new Set<number>(config.models?.length ? [0] : []);
  let rowHooks: Array<{
    syncDefaultView: () => void;
    resetDefaultOwnership: () => void;
    syncPlaceholders: () => void;
    validate: () => ValidationIssue | null;
  }> = [];

  function isSoleDefaultOwner(
    targetIndex: number,
    targetField: 'id' | 'alias',
    valueBeforeEdit: string,
  ): boolean {
    const def = typeof config.model === 'string' ? config.model.trim() : '';
    if (!def || !valueBeforeEdit || valueBeforeEdit !== def) return false;
    const entries = config.models ?? [];
    let matches = 0;
    for (let i = 0; i < entries.length; i++) {
      const entry = readModelEntry(entries[i]);
      const idVal =
        i === targetIndex && targetField === 'id'
          ? valueBeforeEdit
          : typeof entry.id === 'string'
            ? entry.id.trim()
            : '';
      const aliasVal =
        i === targetIndex && targetField === 'alias'
          ? valueBeforeEdit
          : typeof entry.alias === 'string'
            ? entry.alias.trim()
            : '';
      if (idVal === def) matches += 1;
      if (aliasVal === def) matches += 1;
      if (matches > 1) return false;
    }
    return matches === 1;
  }

  const addButton = makeSmallButton('+ Add model', () => {
    const currentCount = config.models?.length ?? 0;
    if (currentCount >= schema.limits.models) {
      const message = `At most ${schema.limits.models} models are allowed.`;
      reportInlineError(message);
      context.announce(message);
      return;
    }
    if (!Array.isArray(config.models)) {
      config.models = [];
    }
    config.models.push({ id: '' });
    const newIndex = config.models.length - 1;
    openIndices.add(newIndex);
    draw();
    onModelsChanged();
    changed();
    const cards = listContainer.querySelectorAll<HTMLDetailsElement>(':scope > details.cc-model');
    cards[newIndex]?.querySelector<HTMLInputElement>('input[name="id"]')?.focus();
  });

  function isDefaultModel(id: string, alias: string): boolean {
    const def = typeof config.model === 'string' ? config.model.trim() : '';
    if (!def) return false;
    return (Boolean(id) && def === id) || (Boolean(alias) && def === alias);
  }

  function draw(): void {
    const entries = config.models ?? [];
    countBadge.textContent = String(entries.length);
    listContainer.replaceChildren();
    rowHooks = [];

    if (entries.length === 0) {
      const emptyNote = el('p', 'No model list supplied. The default model can still be used.');
      emptyNote.className = 'provider-note';
      listContainer.append(emptyNote);
      return;
    }

    entries.forEach((entry, index) => {
      const readEntry = () => {
        const current = config.models?.[index];
        return current !== undefined ? readModelEntry(current) : readModelEntry(entry);
      };

      const card = el('details');
      card.className = 'cc-model';
      card.open = openIndices.has(index);
      card.addEventListener('toggle', () => {
        if (card.open) openIndices.add(index);
        else openIndices.delete(index);
      });

      const summary = el('summary');
      const body = el('div');
      body.className = 'cc-body';
      card.append(summary, body);
      listContainer.append(card);

      const initial = readEntry();
      const idInput = input(typeof initial.id === 'string' ? initial.id : '', 'text');
      idInput.name = 'id';
      idInput.spellcheck = false;

      const aliasInput = input(typeof initial.alias === 'string' ? initial.alias : '', 'text');
      aliasInput.name = 'alias';
      aliasInput.spellcheck = false;
      aliasInput.placeholder = 'Optional display name';

      const syncIdPlaceholder = () => {
        idInput.placeholder = aliasInput.value.trim()
          ? 'Optional when alias is set'
          : 'Upstream model ID (or set alias)';
      };
      syncIdPlaceholder();

      const setDefaultBtn = makeSmallButton('Set as default', () => {
        const current = readEntry();
        const nextDefault =
          (typeof current.id === 'string' && current.id.trim()) ||
          (typeof current.alias === 'string' && current.alias.trim()) ||
          '';
        if (nextDefault) {
          config.model = nextDefault;
          onDefaultModelChanged(nextDefault);
        }
        for (const hook of rowHooks) {
          hook.resetDefaultOwnership();
          hook.syncDefaultView();
        }
        changed();
      });

      const syncSummaryAndDefault = () => {
        const current = readEntry();
        const idText = typeof current.id === 'string' ? current.id.trim() : '';
        const aliasText = typeof current.alias === 'string' ? current.alias.trim() : '';
        const title = el('strong', modelDisplayName(current));
        const parts: Array<Node | string> = [title];
        if (aliasText && idText) {
          const code = el('code', idText);
          code.className = 'cc-key';
          parts.push(code);
        }
        const isDef = isDefaultModel(idText, aliasText);
        if (isDef) {
          const badge = el('span', 'Default');
          badge.className = 'cc-default';
          parts.push(badge);
        }
        summary.replaceChildren(...parts);
        setDefaultBtn.hidden = isDef || (!idText && !aliasText);
      };

      function bindIdentifierInput(
        control: HTMLInputElement,
        fieldName: 'id' | 'alias',
        afterUpdate?: () => void,
      ): () => void {
        let committedValue = control.value.trim();
        let editSessionActive = false;
        let ownsDefault = false;
        let expectedDefault: string | undefined;

        const beginEditSession = () => {
          editSessionActive = true;
          ownsDefault = isSoleDefaultOwner(index, fieldName, committedValue);
          expectedDefault = ownsDefault ? committedValue : undefined;
        };

        const resetOwnership = () => {
          editSessionActive = false;
          ownsDefault = false;
          expectedDefault = undefined;
        };

        control.addEventListener('focusin', beginEditSession);
        control.addEventListener('focusout', resetOwnership);
        control.addEventListener('input', () => {
          if (!editSessionActive) beginEditSession();
          const obj = ensureModelObject(config, index);
          const next = control.value.trim();
          if (next === '') safeDeleteOwn(obj, fieldName);
          else safeSetOwn(obj, fieldName, next);

          if (ownsDefault) {
            const currentDef = typeof config.model === 'string' ? config.model.trim() : '';
            if (currentDef !== (expectedDefault ?? '')) {
              ownsDefault = false;
              expectedDefault = undefined;
            } else {
              if (next === '') delete config.model;
              else config.model = next;
              expectedDefault = next;
              onDefaultModelChanged(next);
            }
          }

          committedValue = next;
          afterUpdate?.();
          for (const hook of rowHooks) hook.syncDefaultView();
          onModelsChanged();
          changed();
        });

        return resetOwnership;
      }

      const resetIdOwnership = bindIdentifierInput(idInput, 'id');
      const resetAliasOwnership = bindIdentifierInput(aliasInput, 'alias', syncIdPlaceholder);

      const idField = field('Model ID', idInput);
      idField.title = 'id';
      const aliasField = field('Alias', aliasInput);
      aliasField.title = 'alias';
      const pairRow = el('div', idField, aliasField);
      pairRow.className = 'cc-pair';

      // Reasoning efforts chips + default effort select
      const chipsLabelId = nextUniqueId('cc-efforts-label');
      const chipsLabel = el('span', 'Reasoning efforts');
      chipsLabel.className = 'cc-label';
      chipsLabel.id = chipsLabelId;

      const chipsBox = el('div');
      chipsBox.className = 'cc-chips';
      chipsBox.setAttribute('role', 'group');
      chipsBox.setAttribute('aria-labelledby', chipsLabelId);

      const addEffortInput = input('', 'text');
      addEffortInput.placeholder = '+ Add';
      addEffortInput.spellcheck = false;
      addEffortInput.setAttribute('aria-label', 'Add reasoning effort');
      addEffortInput.title = 'Type an effort name and press Enter';
      addEffortInput.setAttribute('list', effortListId);

      const defaultEffortSelect = el('select');
      defaultEffortSelect.name = 'default_reasoning_effort';
      const defaultEffortField = field('Default effort', defaultEffortSelect);
      defaultEffortField.title = 'default_reasoning_effort';

      const drawEfforts = () => {
        const current = readEntry();
        const efforts = Array.isArray(current.reasoning_efforts)
          ? current.reasoning_efforts.filter((item): item is string => typeof item === 'string')
          : [];
        const currentDefault =
          typeof current.default_reasoning_effort === 'string'
            ? current.default_reasoning_effort
            : '';

        chipsBox.replaceChildren();
        defaultEffortSelect.replaceChildren();
        const inheritOption = el('option', 'Inherit');
        inheritOption.value = '';
        defaultEffortSelect.append(inheritOption);

        for (const effort of efforts) {
          const removeBtn = makeRemoveButton(`Remove ${effort}`, () => {
            const obj = ensureModelObject(config, index);
            const nextEfforts = efforts.filter((v) => v !== effort);
            if (nextEfforts.length > 0) safeSetOwn(obj, 'reasoning_efforts', nextEfforts);
            else safeDeleteOwn(obj, 'reasoning_efforts');

            const wasDefault =
              typeof obj.default_reasoning_effort === 'string' &&
              obj.default_reasoning_effort.toLowerCase() === effort.toLowerCase();
            if (wasDefault) {
              safeDeleteOwn(obj, 'default_reasoning_effort');
              context.announce(
                `Removed effort ${effort} and cleared default effort for ${modelDisplayName(obj)}.`,
              );
            }
            drawEfforts();
            changed();
            addEffortInput.focus();
          });
          const chip = el('span', effort, removeBtn);
          chip.className = 'cc-chip';
          chipsBox.append(chip);

          const option = el('option', effort);
          option.value = effort;
          defaultEffortSelect.append(option);
        }

        const matchedDefault = efforts.find(
          (item) => item.toLowerCase() === currentDefault.toLowerCase(),
        );
        if (currentDefault && !matchedDefault) {
          const preserved = el('option', currentDefault);
          preserved.value = currentDefault;
          defaultEffortSelect.append(preserved);
          defaultEffortSelect.value = currentDefault;
          defaultEffortSelect.disabled = false;
        } else {
          defaultEffortSelect.value = matchedDefault ?? '';
          defaultEffortSelect.disabled = efforts.length === 0;
        }
        chipsBox.append(addEffortInput);
      };

      defaultEffortSelect.addEventListener('change', () => {
        const obj = ensureModelObject(config, index);
        if (!defaultEffortSelect.value) safeDeleteOwn(obj, 'default_reasoning_effort');
        else safeSetOwn(obj, 'default_reasoning_effort', defaultEffortSelect.value);
        changed();
      });

      const commitEfforts = () => {
        const rawTokens = addEffortInput.value
          .trim()
          .split(/[,\s]+/)
          .filter(Boolean);
        if (rawTokens.length === 0) return;

        const current = readEntry();
        const existing = Array.isArray(current.reasoning_efforts)
          ? current.reasoning_efforts.filter((item): item is string => typeof item === 'string')
          : [];
        const seenLower = new Set(existing.map((item) => item.toLowerCase()));
        const toAdd: string[] = [];

        for (const token of rawTokens) {
          const lower = token.toLowerCase();
          if (seenLower.has(lower)) {
            const message = `Reasoning effort "${token}" is already listed.`;
            reportInlineError(message);
            context.announce(message);
            return;
          }
          if (existing.length + toAdd.length >= schema.limits.reasoning_efforts) {
            const message = `Up to ${schema.limits.reasoning_efforts} reasoning efforts per model.`;
            reportInlineError(message);
            context.announce(message);
            return;
          }
          seenLower.add(lower);
          toAdd.push(token);
        }

        const obj = ensureModelObject(config, index);
        safeSetOwn(obj, 'reasoning_efforts', [...existing, ...toAdd]);
        addEffortInput.value = '';
        drawEfforts();
        changed();
      };

      addEffortInput.addEventListener('keydown', (event) => {
        if (event.key === 'Enter' || event.key === ',') {
          event.preventDefault();
          commitEfforts();
          addEffortInput.focus();
        }
      });
      addEffortInput.addEventListener('change', commitEfforts);
      drawEfforts();

      const effortGroup = el('div', chipsLabel, chipsBox);
      effortGroup.className = 'field';
      effortGroup.title = 'reasoning_efforts';
      const effortsRow = el('div', effortGroup, defaultEffortField);
      effortsRow.className = 'cc-efforts';

      // Model overrides disclosure (schema-driven)
      const overrideControls: Array<{ spec: ProxyClientConfigField; handle: ControlHandle }> = [];
      const overridesSummary = el('summary');
      const syncOverridesSummary = () => {
        const current = readEntry();
        const anyConfigured = overrideSpecs.some(
          (spec) => getPath(current, spec.path) !== undefined,
        );
        overridesSummary.textContent = anyConfigured
          ? 'Model overrides · configured'
          : 'Model overrides';
      };

      const overridesGrid = el('div');
      overridesGrid.className = 'cc-override-fields';
      for (const spec of overrideSpecs) {
        const hints = modelOverridePlaceholder(config, spec);
        const handle = renderSchemaControl({
          draft: config,
          path: `models.${index}.${spec.path}`,
          field: spec,
          label: titleCaseField(spec.path),
          read: () => getPath(readEntry(), spec.path),
          write: (value) => {
            const obj = ensureModelObject(config, index);
            if (value === undefined) deletePath(obj, spec.path);
            else setPath(obj, spec.path, value);
            syncOverridesSummary();
          },
          placeholder: hints.placeholder,
          emptyOptionLabel: hints.emptyOptionLabel,
          onChange: changed,
        });
        overrideControls.push({ spec, handle });
        overridesGrid.append(handle.element);
      }
      syncOverridesSummary();

      const overridesDetails = el('details', overridesSummary, overridesGrid);
      overridesDetails.className = 'cc-overrides';

      // Two-step remove confirmation
      let confirmingRemove = false;
      const removeBtn = button('Remove model', () => {
        if (!confirmingRemove) {
          confirmingRemove = true;
          removeBtn.textContent = 'Confirm removal';
          removeBtn.setAttribute(
            'aria-label',
            `Confirm removal of ${modelDisplayName(readEntry())}`,
          );
          return;
        }
        const list = config.models;
        if (Array.isArray(list)) {
          removeModelFields(config, index);
          list.splice(index, 1);
          if (list.length === 0) delete config.models;
        }
        const nextOpen = new Set<number>();
        for (const idx of openIndices) {
          if (idx < index) nextOpen.add(idx);
          else if (idx > index) nextOpen.add(idx - 1);
        }
        openIndices.clear();
        for (const idx of nextOpen) openIndices.add(idx);
        draw();
        onModelsChanged();
        changed();
        addButton.focus();
      });
      removeBtn.className = 'cc-action';
      removeBtn.addEventListener('keydown', (event) => {
        if (event.key === 'Escape' && confirmingRemove) {
          confirmingRemove = false;
          removeBtn.textContent = 'Remove model';
          removeBtn.removeAttribute('aria-label');
        }
      });

      const actionRow = el('div', overridesDetails, setDefaultBtn, removeBtn);
      actionRow.className = 'cc-actions';

      body.append(pairRow, effortsRow, actionRow);
      syncSummaryAndDefault();

      rowHooks.push({
        syncDefaultView: syncSummaryAndDefault,
        resetDefaultOwnership: () => {
          resetIdOwnership();
          resetAliasOwnership();
        },
        syncPlaceholders: () => {
          for (const item of overrideControls) {
            const hints = modelOverridePlaceholder(config, item.spec);
            item.handle.syncPlaceholder?.(
              item.spec.kind === 'bool' || item.spec.kind === 'enum'
                ? hints.emptyOptionLabel
                : hints.placeholder,
            );
          }
        },
        validate: () => {
          for (const item of overrideControls) {
            const issue = item.handle.validate();
            if (issue) return issue;
          }
          return null;
        },
      });
    });
  }

  const heading = el('h3', 'Models ', countBadge);
  const header = el('div', heading, addButton);
  header.className = 'provider-section-header';

  const section = el('div', header, listContainer, datalist);
  section.className = 'cc-section';

  draw();

  return {
    element: section,
    syncDefaultModel: () => {
      for (const hook of rowHooks) {
        hook.resetDefaultOwnership();
        hook.syncDefaultView();
      }
    },
    syncProviderPlaceholders: () => {
      for (const hook of rowHooks) hook.syncPlaceholders();
    },
    validate: () => {
      for (const hook of rowHooks) {
        const issue = hook.validate();
        if (issue) return issue;
      }
      return null;
    },
  };
}
