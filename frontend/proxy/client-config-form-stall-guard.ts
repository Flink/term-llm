import { pendingFields } from './client-config-pending';
import type { ProxyProviderClientConfig, ProxyState } from '../src/api/proxy-client';
import { button, el, field, select, type UIContext } from './dom';
import type { ProviderGroup } from './provider-groups';
import { createNumberControl } from './client-config-form-controls';
import {
  asRecord,
  ensureModelObject,
  findSchemaField,
  getStallGuard,
  makeSmallButton,
  modelDisplayName,
  nextUniqueId,
  ownKeys,
  pruneEmptyStallGuard,
  readModelEntry,
  safeDeleteOwn,
  safeSetOwn,
  type DynamicRecord,
  type ProxyClientConfigSchema,
  type ProxyClientStallGuard,
  type ValidationIssue,
} from './client-config-form-types';

export type StallGuardMode = 'Off' | 'Shadow' | 'On';

export interface ClassifierCoverage {
  route: string;
  totalClients: number;
  coveredClients: number;
  hasWarning: boolean;
}

export interface StallGuardSectionOptions {
  config: ProxyProviderClientConfig;
  schema: ProxyClientConfigSchema;
  state: ProxyState;
  group: ProviderGroup;
  context: UIContext;
  changed: () => void;
}

export interface StallGuardSectionHandle {
  element: HTMLElement;
  syncModels: () => void;
  syncProviderType: () => void;
  open: () => void;
  validate: () => ValidationIssue | null;
}

const MODES: readonly StallGuardMode[] = ['Off', 'Shadow', 'On'];
const DEFAULT_THRESHOLD = 0.2;
const DEFAULT_MAX_NUDGES = 1;
const PRIVACY_NOTE_TEXT =
  "The classifier sees excerpts of the user's request and the model's reply. Shadow sends the same excerpts.";
const NO_CLASSIFIER_TEXT =
  'No proxy default classifier. Clients run local empty-turn checks only, unless they chose a classifier for the stall guard themselves.';

const MODE_DESCRIPTIONS: Record<StallGuardMode, string> = {
  On: 'Nudge the model if it stops after tool use without finishing the task.',
  Shadow: 'Log when the client would nudge, without continuing the turn.',
  Off: 'Only models explicitly enabled below will be checked.',
};

export function providerStallGuardMode(sg?: ProxyClientStallGuard): StallGuardMode {
  if (!sg || !sg.enabled) return 'Off';
  return sg.shadow ? 'Shadow' : 'On';
}

export function effectiveModelStallGuardMode(
  providerSg?: ProxyClientStallGuard,
  modelSg?: ProxyClientStallGuard,
): StallGuardMode {
  const enabled = modelSg?.enabled !== undefined ? modelSg.enabled : providerSg?.enabled;
  const shadow = modelSg?.shadow !== undefined ? modelSg.shadow : providerSg?.shadow;
  if (!enabled) return 'Off';
  return shadow ? 'Shadow' : 'On';
}

export function modelStallGuardSelectValue(
  providerSg?: ProxyClientStallGuard,
  modelSg?: ProxyClientStallGuard,
): 'Inherit' | StallGuardMode {
  if (modelSg?.enabled === undefined && modelSg?.shadow === undefined) return 'Inherit';
  return effectiveModelStallGuardMode(providerSg, modelSg);
}

export function applyStallGuardMode(target: DynamicRecord, mode: 'Inherit' | StallGuardMode): void {
  if (mode === 'Inherit') {
    const sg = getStallGuard(target);
    if (!sg) return;
    const sgRecord = sg as DynamicRecord;
    safeDeleteOwn(sgRecord, 'enabled');
    safeDeleteOwn(sgRecord, 'shadow');
    pruneEmptyStallGuard(target);
    return;
  }
  const existing = getStallGuard(target);
  const sgRecord: DynamicRecord = existing ? (existing as DynamicRecord) : {};
  if (!existing) safeSetOwn(target, 'stall_guard', sgRecord);

  if (mode === 'Off') {
    safeSetOwn(sgRecord, 'enabled', false);
    safeDeleteOwn(sgRecord, 'shadow');
  } else if (mode === 'Shadow') {
    safeSetOwn(sgRecord, 'enabled', true);
    safeSetOwn(sgRecord, 'shadow', true);
  } else {
    safeSetOwn(sgRecord, 'enabled', true);
    safeSetOwn(sgRecord, 'shadow', false);
  }
}

export function computeClassifierCoverage(
  state: ProxyState,
  group: ProviderGroup,
): ClassifierCoverage {
  const route = state.defaults?.classify?.trim() ?? '';
  const activeProviderRoutes = new Set(
    group.routes.filter((item) => item.enabled).map((item) => item.name),
  );
  const classifyRouteRecord = route ? state.routes.find((item) => item.name === route) : undefined;
  const classifyActive = classifyRouteRecord?.enabled;

  const seenCallerIds = new Set<string>();
  let totalClients = 0;
  let coveredClients = 0;

  for (const caller of state.callers) {
    if (caller.revoked || seenCallerIds.has(caller.id)) continue;
    seenCallerIds.add(caller.id);
    if (!caller.grants.some((grant) => activeProviderRoutes.has(grant))) continue;
    totalClients += 1;
    if (classifyActive && caller.grants.includes(route)) {
      coveredClients += 1;
    }
  }

  return {
    route,
    totalClients,
    coveredClients,
    hasWarning: Boolean(route) && coveredClients < totalClients,
  };
}

function writeStallGuardNumber(
  target: DynamicRecord,
  key: 'threshold' | 'max_nudges',
  value: number | undefined,
): void {
  if (value === undefined) {
    const existing = getStallGuard(target);
    if (!existing) return;
    safeDeleteOwn(existing as DynamicRecord, key);
    pruneEmptyStallGuard(target);
    return;
  }
  const existing = getStallGuard(target);
  const sgRecord: DynamicRecord = existing ? (existing as DynamicRecord) : {};
  if (!existing) safeSetOwn(target, 'stall_guard', sgRecord);
  safeSetOwn(sgRecord, key, value);
}

export function renderStallGuardSection(opts: StallGuardSectionOptions): StallGuardSectionHandle {
  const { config, schema, state, group, context, changed } = opts;
  const record = asRecord(config);

  const thresholdField = findSchemaField(schema, 'provider', 'stall_guard.threshold');
  const maxNudgesField = findSchemaField(schema, 'provider', 'stall_guard.max_nudges');
  const thresholdMin = thresholdField?.min ?? 0;
  const thresholdMax = thresholdField?.max ?? 1;
  const maxNudgesMin = maxNudgesField?.min ?? 1;
  const maxNudgesMax = maxNudgesField?.max ?? 3;

  const panelId = nextUniqueId('cc-guard-panel');
  const modeTag = el('span');
  modeTag.className = 'cc-tag';
  const summaryNote = el('p');
  summaryNote.className = 'provider-note';

  const panel = el('div');
  panel.className = 'cc-guard-panel';
  panel.id = panelId;
  panel.hidden = true;

  const toggleButton = makeSmallButton('Configure', () => {
    setExpanded(Boolean(panel.hidden));
  });
  toggleButton.setAttribute('aria-expanded', 'false');
  toggleButton.setAttribute('aria-controls', panelId);

  function setExpanded(expanded: boolean): void {
    panel.hidden = !expanded;
    toggleButton.setAttribute('aria-expanded', expanded ? 'true' : 'false');
    toggleButton.textContent = expanded ? 'Done' : 'Configure';
  }

  const header = el('div', el('h3', 'Stall guard ', modeTag), summaryNote, toggleButton);
  header.className = 'provider-section-header';

  // Panel internals
  const ownLoopNote = el('p');
  ownLoopNote.className = 'provider-note cc-guard-own-loop';
  ownLoopNote.hidden = true;

  const modeDescription = el('p');
  modeDescription.className = 'provider-note';

  const segment = el('div');
  segment.className = 'provider-tabs sg-segment';
  segment.setAttribute('role', 'group');
  segment.setAttribute('aria-label', 'Stall guard mode');

  const modeButtons = new Map<StallGuardMode, HTMLButtonElement>();
  for (const m of MODES) {
    const btn = button(m, () => {
      applyStallGuardMode(record, m);
      syncHeaderAndState();
      syncModelPlaceholders();
      changed();
      btn.focus();
    });
    btn.setAttribute('aria-pressed', 'false');
    modeButtons.set(m, btn);
    segment.append(btn);
  }

  const intro = el('div', el('div', el('h4', 'Provider policy'), modeDescription), segment);
  intro.className = 'provider-section-header sg-intro';

  // Classifier coverage + Client defaults link
  const defaultsLink = button('Client defaults', () => {
    const editBtn = document.querySelector<HTMLButtonElement>('.defaults-edit');
    if (editBtn) {
      if (editBtn.getAttribute('aria-expanded') === 'false') {
        editBtn.click();
      }
      document.querySelector<HTMLSelectElement>('.defaults-grid .field:last-child select')?.focus();
      return;
    }
    context.navigate('Routes', 'client-defaults');
  });
  defaultsLink.className = 'sg-link';
  defaultsLink.setAttribute('aria-label', 'Client defaults (proxy-wide setting)');
  defaultsLink.title = 'Proxy-wide client defaults';

  const classifierCaption = el('div', 'Classifier', defaultsLink);
  classifierCaption.className = 'sg-caption';
  const classifierDetail = el('div');
  classifierDetail.className = 'sg-route-name';
  const classifierBox = el('div', classifierCaption, classifierDetail);
  classifierBox.className = 'sg-route';

  function renderClassifier(): void {
    const coverage = computeClassifierCoverage(state, group);
    classifierDetail.replaceChildren();
    if (!coverage.route) {
      const noDefault = el('span', NO_CLASSIFIER_TEXT);
      noDefault.className = 'sg-coverage';
      classifierDetail.append(noDefault);
      return;
    }
    const code = el('code', coverage.route);
    code.className = 'sg-classifier';
    const coverageText = el(
      'span',
      `${coverage.coveredClients} of ${coverage.totalClients} clients with access to this provider can also use it`,
    );
    coverageText.className = coverage.hasWarning ? 'sg-coverage warn' : 'sg-coverage';
    classifierDetail.append(code, coverageText);
  }

  const initialSg = getStallGuard(record);
  const providerThreshold = createNumberControl({
    draft: config,
    label: 'Completion threshold',
    name: 'stall_guard.threshold',
    kind: 'number',
    value: initialSg?.threshold,
    placeholder: String(DEFAULT_THRESHOLD),
    min: thresholdMin,
    max: thresholdMax,
    onWrite: (value) => {
      writeStallGuardNumber(record, 'threshold', value);
      syncModelPlaceholders();
      syncHeaderAndState();
    },
    onChange: changed,
  });
  const providerMaxNudges = createNumberControl({
    draft: config,
    label: 'Max nudges per run',
    name: 'stall_guard.max_nudges',
    kind: 'int',
    value: initialSg?.max_nudges,
    placeholder: String(DEFAULT_MAX_NUDGES),
    min: maxNudgesMin,
    max: maxNudgesMax,
    onWrite: (value) => {
      writeStallGuardNumber(record, 'max_nudges', value);
      syncModelPlaceholders();
      syncHeaderAndState();
    },
    onChange: changed,
  });

  const thresholdWrapped = field('Completion threshold', providerThreshold.input);
  thresholdWrapped.title = 'stall_guard.threshold';
  const maxNudgesWrapped = field('Max nudges per run', providerMaxNudges.input);
  maxNudgesWrapped.title = 'stall_guard.max_nudges';

  const grid = el('div', classifierBox, thresholdWrapped, maxNudgesWrapped);
  grid.className = 'sg-grid';

  const privacyNote = el('p', PRIVACY_NOTE_TEXT);
  privacyNote.className = 'provider-note sg-privacy';

  const overrideHeader = el(
    'div',
    el('h4', 'Model overrides'),
    (() => {
      const p = el('p', 'Grey values are inherited. Clear a field to inherit again.');
      p.className = 'provider-note';
      return p;
    })(),
  );
  overrideHeader.className = 'sg-override';

  const modelsContainer = el('div');
  modelsContainer.className = 'sg-models-wrap';

  let modelValidators: Array<() => ValidationIssue | null> = [];
  let modelPlaceholderSyncs: Array<() => void> = [];

  function syncModelPlaceholders(): void {
    for (const fn of modelPlaceholderSyncs) fn();
  }

  function syncOwnLoopNote(): void {
    const providerType = typeof config.type === 'string' ? config.type.trim() : '';
    const isOwnLoop = Boolean(providerType) && schema.own_loop_types.includes(providerType);
    ownLoopNote.hidden = !isOwnLoop;
    ownLoopNote.textContent = isOwnLoop
      ? `Providers of type ${providerType} run their own tool loop; the stall guard has no effect there yet.`
      : '';
  }

  function syncHeaderAndState(): void {
    const providerSg = getStallGuard(record);
    const currentMode = providerStallGuardMode(providerSg);
    modeTag.textContent = currentMode;
    modeDescription.textContent = MODE_DESCRIPTIONS[currentMode];

    for (const [m, btn] of modeButtons) {
      btn.setAttribute('aria-pressed', m === currentMode ? 'true' : 'false');
    }

    const models = config.models ?? [];
    let overrideCount = 0;
    let anyActive = currentMode !== 'Off';
    for (const entry of models) {
      const mRecord = readModelEntry(entry);
      const mSg = getStallGuard(mRecord);
      if (mSg && ownKeys(mSg as DynamicRecord).length > 0) {
        overrideCount += 1;
      }
      if (effectiveModelStallGuardMode(providerSg, mSg) !== 'Off') {
        anyActive = true;
      }
    }

    summaryNote.textContent =
      overrideCount > 0
        ? `${overrideCount} model ${overrideCount === 1 ? 'override' : 'overrides'}`
        : 'Recover unfinished turns after tool use.';
    privacyNote.hidden = !anyActive;
  }

  function drawModelTable(): void {
    const models = config.models ?? [];
    modelsContainer.replaceChildren();
    modelValidators = [];
    modelPlaceholderSyncs = [];

    if (models.length === 0) {
      const empty = el('p', 'Add models above to configure per-model overrides.');
      empty.className = 'provider-note';
      modelsContainer.append(empty);
      return;
    }

    const table = el('div');
    table.className = 'sg-models';
    const hd = el(
      'div',
      ...['Model', 'Mode', 'Threshold', 'Max nudges'].map((text) => el('span', text)),
    );
    hd.className = 'sg-row sg-hd';
    table.append(hd);

    const providerSg = getStallGuard(record);
    const providerMode = providerStallGuardMode(providerSg);

    models.forEach((entry, index) => {
      const mRecord = readModelEntry(entry);
      const mSg = getStallGuard(mRecord);
      const name = modelDisplayName(entry);
      const effectiveMode = effectiveModelStallGuardMode(providerSg, mSg);
      const selectedMode = modelStallGuardSelectValue(providerSg, mSg);

      const modeSelect = select(
        [
          ['Inherit', `Inherit · ${providerMode}`],
          ['Off', 'Off'],
          ['Shadow', 'Shadow'],
          ['On', 'On'],
        ],
        selectedMode,
      );
      modeSelect.setAttribute('aria-label', `${name} mode`);

      const isOff = effectiveMode === 'Off';
      const thresholdCtrl = createNumberControl({
        draft: config,
        label: `${name} threshold`,
        name: `models.${index}.stall_guard.threshold`,
        kind: 'number',
        value: mSg?.threshold,
        placeholder: isOff ? '—' : String(providerSg?.threshold ?? DEFAULT_THRESHOLD),
        min: thresholdMin,
        max: thresholdMax,
        disabled: isOff,
        ariaLabel: `${name} threshold`,
        onWrite: (value) => {
          const obj = ensureModelObject(config, index);
          writeStallGuardNumber(obj, 'threshold', value);
          syncHeaderAndState();
        },
        onChange: changed,
      });

      const maxNudgesCtrl = createNumberControl({
        draft: config,
        label: `${name} max nudges`,
        name: `models.${index}.stall_guard.max_nudges`,
        kind: 'int',
        value: mSg?.max_nudges,
        placeholder: isOff ? '—' : String(providerSg?.max_nudges ?? DEFAULT_MAX_NUDGES),
        min: maxNudgesMin,
        max: maxNudgesMax,
        disabled: isOff,
        ariaLabel: `${name} max nudges`,
        onWrite: (value) => {
          const obj = ensureModelObject(config, index);
          writeStallGuardNumber(obj, 'max_nudges', value);
          syncHeaderAndState();
        },
        onChange: changed,
      });

      const syncRowPlaceholders = () => {
        const latestProviderSg = getStallGuard(record);
        const latestProviderMode = providerStallGuardMode(latestProviderSg);
        const inheritOpt = modeSelect.options[0];
        if (inheritOpt) inheritOpt.textContent = `Inherit · ${latestProviderMode}`;
        const latestModelSg = getStallGuard(readModelEntry(config.models?.[index] ?? entry));
        modeSelect.value = modelStallGuardSelectValue(latestProviderSg, latestModelSg);
        const latestEffective = effectiveModelStallGuardMode(latestProviderSg, latestModelSg);
        const disabled = latestEffective === 'Off';
        thresholdCtrl.input.disabled = disabled;
        maxNudgesCtrl.input.disabled = disabled;
        thresholdCtrl.input.placeholder = disabled
          ? '—'
          : String(latestProviderSg?.threshold ?? DEFAULT_THRESHOLD);
        maxNudgesCtrl.input.placeholder = disabled
          ? '—'
          : String(latestProviderSg?.max_nudges ?? DEFAULT_MAX_NUDGES);
      };

      modeSelect.addEventListener('change', () => {
        const obj = ensureModelObject(config, index);
        applyStallGuardMode(obj, modeSelect.value as 'Inherit' | StallGuardMode);
        syncRowPlaceholders();
        syncHeaderAndState();
        changed();
      });

      const mobileThreshold = el('span', 'Threshold');
      mobileThreshold.className = 'sg-mobile';
      const mobileNudges = el('span', 'Max nudges');
      mobileNudges.className = 'sg-mobile';

      const row = el(
        'div',
        el('code', name),
        modeSelect,
        el('label', mobileThreshold, thresholdCtrl.input),
        el('label', mobileNudges, maxNudgesCtrl.input),
      );
      row.className = 'sg-row';
      table.append(row);

      modelPlaceholderSyncs.push(syncRowPlaceholders);
      modelValidators.push(thresholdCtrl.validate, maxNudgesCtrl.validate);
    });

    modelsContainer.append(table);
  }

  panel.append(ownLoopNote, intro, grid, privacyNote, overrideHeader, modelsContainer);

  const section = el('div', header, panel);
  section.className = 'cc-section cc-guard';

  renderClassifier();
  if ([...pendingFields(config).keys()].some((key) => key.includes('stall_guard.')))
    setExpanded(true);
  syncOwnLoopNote();
  syncHeaderAndState();
  drawModelTable();

  return {
    element: section,
    syncModels: () => {
      syncHeaderAndState();
      drawModelTable();
    },
    syncProviderType: () => {
      syncOwnLoopNote();
    },
    open: () => setExpanded(true),
    validate: () => {
      const providerChecks = [providerThreshold.validate, providerMaxNudges.validate];
      for (const checkFn of providerChecks) {
        const issue = checkFn();
        if (issue) {
          setExpanded(true);
          return issue;
        }
      }
      for (const checkFn of modelValidators) {
        const issue = checkFn();
        if (issue) {
          setExpanded(true);
          return issue;
        }
      }
      return null;
    },
  };
}
