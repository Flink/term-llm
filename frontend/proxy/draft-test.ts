import {
  ProxyAPIError,
  type ProxyClient,
  type ProxyProviderCheck,
  type ProxyProviderTestDraft,
  type ProxyProviderTestOptions,
} from '../src/api/proxy-client';
import { button, el, field, input, select, type UIContext } from './dom';
import { renderCheckResult } from './provider-check';
import { validHeaderValue } from './relay-fields';
import {
  DEFAULT_CLASSIFICATION_INPUT,
  DEFAULT_SEARCH_QUERY,
  testKind,
  type ProviderTestKind,
} from './test-kind';

export interface GetPathSuggestion {
  /** Prefilled path when an exact or concrete GET rule exists. */
  suggested: string;
  /** Example path shown as placeholder. */
  placeholder: string;
  /** Matching GET allow entries. */
  getRules: string[];
  /** True when allow rules exist but none permit GET. */
  hasNonGetOnly: boolean;
}

export interface DraftTestConfig {
  profile: string;
  api: ProxyClient;
  context: UIContext;
  getRevision: () => number;
  buildDraft: () => ProxyProviderTestDraft;
  getAllow?: () => string[] | undefined;
  getClientValueSlots?: () => string[];
}

export interface DraftTestControl {
  view: HTMLElement;
  kind: ProviderTestKind;
  invalidate: () => void;
  sync: () => void;
}

const kindMeta: Record<ProviderTestKind, { button: string; running: string; hint: string }> = {
  key: {
    button: 'Test connection',
    running: 'Testing…',
    hint: 'Checks your OpenRouter key without saving or generating a response.',
  },
  models: {
    button: 'Test connection',
    running: 'Testing…',
    hint: 'Lists models with these settings without saving. No prompt is sent.',
  },
  voices: {
    button: 'Test voice access',
    running: 'Testing…',
    hint: 'Lists voices with these settings without saving. No audio is generated.',
  },
  classification: {
    button: 'Test classification',
    running: 'Testing…',
    hint: `Classifies “${DEFAULT_CLASSIFICATION_INPUT}” (Billing vs Technical) without saving. May use credits.`,
  },
  search: {
    button: 'Test search',
    running: 'Testing…',
    hint: `Searches for “${DEFAULT_SEARCH_QUERY}” without saving. May use quota or credits.`,
  },
  embeddings: {
    button: 'Test embedding',
    running: 'Testing…',
    hint: 'Embeds a short sample phrase without saving. May use credits.',
  },
  get: {
    button: 'Send GET',
    running: 'Sending…',
    hint: 'Sends one GET request with these settings without saving.',
  },
};

function suggestionForRule(entry: string): { suggested: string; placeholder: string } {
  const pattern = entry.slice(4).trim();
  if (pattern.startsWith('=/')) {
    const exact = pattern.slice(1);
    return { suggested: exact, placeholder: exact };
  }
  if (pattern === '/*') {
    return { suggested: '/', placeholder: '/' };
  }
  if (pattern.endsWith('/*')) {
    const base = pattern.slice(0, -1);
    return { suggested: '', placeholder: `${base}123` };
  }
  if (pattern.startsWith('/')) {
    return { suggested: pattern, placeholder: pattern };
  }
  return { suggested: '', placeholder: '/health' };
}

/** Inspects allow entries to suggest a concrete relative GET path when possible. */
export function suggestGetPath(allow?: string[]): GetPathSuggestion {
  const entries = (allow ?? []).map((entry) => entry.trim()).filter(Boolean);
  const getRules: string[] = [];
  let exactRule = '';
  let plainRule = '';
  let wildcardRule = '';
  for (const entry of entries) {
    const parts = entry.split(/\s+/);
    if (parts.length !== 2 || parts[0] !== 'GET') continue;
    const pattern = parts[1];
    getRules.push(entry);
    if (pattern.startsWith('=/')) {
      if (!exactRule) exactRule = entry;
    } else if (pattern.endsWith('/*')) {
      if (!wildcardRule) wildcardRule = entry;
    } else if (pattern.startsWith('/')) {
      if (!plainRule) plainRule = entry;
    }
  }
  const preferred = exactRule || plainRule || wildcardRule;
  if (preferred) {
    return {
      ...suggestionForRule(preferred),
      getRules,
      hasNonGetOnly: false,
    };
  }
  return {
    suggested: '',
    placeholder: '/health',
    getRules,
    hasNonGetOnly: entries.length > 0,
  };
}

/** Validates a slash-rooted relative path for relay/custom GET draft tests. */
export function validateGetPath(raw: string): string {
  const path = raw.trim();
  if (!path) throw new Error('Enter a relative GET path starting with /, such as /health.');
  if (!path.startsWith('/') || path.startsWith('//')) {
    throw new Error('Enter a relative path starting with /, not a full URL.');
  }
  if (/[#\s]/.test(path)) {
    throw new Error('Enter a relative path without spaces or a # fragment.');
  }
  return path;
}

function renderMessage(output: HTMLElement, text: string, state?: 'running' | 'failed'): void {
  if (state) output.dataset.state = state;
  else delete output.dataset.state;
  const node =
    state === 'failed'
      ? Object.assign(el('strong', `✗ ${text}`), { className: 'test-fail' })
      : Object.assign(el('span', text), { className: 'provider-note' });
  output.replaceChildren(node);
}

function showResult(output: HTMLElement, result: ProxyProviderCheck): void {
  renderCheckResult(output, result, { detail: 'Not saved.' });
}

/**
 * Compact, independent draft test block placed before Create/Save actions.
 * Never persists configuration or credentials and invalidates on connection edits.
 */
export function draftTestSection(config: DraftTestConfig): DraftTestControl | undefined {
  const kind = testKind(config.profile);
  if (!kind) return undefined;
  const meta = kindMeta[kind];

  const view = el('div');

  const output = el('div');
  output.className = 'provider-note';
  output.setAttribute('role', 'status');

  let requestSeq = 0;
  let hasTestResult = false;
  let pathEditedByUser = false;

  const invalidate = () => {
    ++requestSeq;
    runButton.disabled = false;
    if (hasTestResult) {
      hasTestResult = false;
      renderMessage(output, 'Settings changed. Test again to check these values.');
    } else if (output.dataset.state === 'failed') {
      delete output.dataset.state;
      output.replaceChildren();
    }
  };

  let sendRow: HTMLElement | undefined;
  let ruleSelect: HTMLSelectElement | undefined;
  let ruleField: HTMLElement | undefined;
  let pathInput: HTMLInputElement | undefined;
  let pathHint: HTMLElement | undefined;
  let slotsSection: HTMLElement | undefined;
  let slotsContainer: HTMLElement | undefined;
  const slotInputs = new Map<string, HTMLInputElement>();

  const onTestKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'Enter') {
      event.preventDefault();
      void run();
    }
  };

  const runButton = button(meta.button, () => {
    void run();
  });

  if (kind === 'get') {
    output.classList.add('get-result');
    view.className = 'route-form-advanced';
    const initial = suggestGetPath(config.getAllow?.());

    ruleSelect = select([]);
    ruleSelect.addEventListener('change', () => {
      if (!pathInput || !ruleSelect) return;
      const next = suggestionForRule(ruleSelect.value);
      pathInput.placeholder = next.placeholder;
      pathInput.value = next.suggested;
      pathEditedByUser = false;
      invalidate();
    });
    ruleField = field('GET rule', ruleSelect);
    ruleField.hidden = true;

    pathInput = input(initial.suggested);
    pathInput.spellcheck = false;
    pathInput.placeholder = initial.placeholder;
    pathInput.addEventListener('input', () => {
      pathEditedByUser = true;
      invalidate();
    });
    pathInput.addEventListener('keydown', onTestKeyDown);
    const pathField = field('Test GET path', pathInput);

    sendRow = el('div', ruleField, pathField, runButton);
    sendRow.className = 'actions test-get';

    pathHint = el('p');
    pathHint.className = 'provider-note';

    slotsContainer = el('div');
    slotsContainer.className = 'route-form-grid';
    const slotsNote = el('p', 'Temporary per-client header values for this test only; not saved.');
    slotsNote.className = 'provider-note';
    slotsSection = el('div', slotsNote, slotsContainer);
    slotsSection.hidden = true;

    view.append(sendRow, pathHint, slotsSection, output);
  } else {
    const hint = el('p', meta.hint);
    hint.className = 'provider-note';
    const line = el('div', runButton, hint);
    line.className = 'actions';
    view.append(line, output);
  }

  function syncGetControls() {
    if (kind !== 'get' || !pathInput || !pathHint || !sendRow || !ruleSelect || !ruleField) return;
    const suggestion = suggestGetPath(config.getAllow?.());

    const multipleRules = suggestion.getRules.length > 1;
    ruleField.hidden = !multipleRules;
    if (multipleRules) {
      const previous = ruleSelect.value;
      const preferred =
        suggestion.getRules.find((rule) => rule === previous) ??
        suggestion.getRules.find((rule) => rule.slice(4).trim().startsWith('=/')) ??
        suggestion.getRules[0];
      ruleSelect.replaceChildren(
        ...suggestion.getRules.map((rule) => {
          const option = el('option', rule);
          option.value = rule;
          return option;
        }),
      );
      ruleSelect.value = preferred;
      const activeSuggestion = suggestionForRule(preferred);
      pathInput.placeholder = activeSuggestion.placeholder;
      if (!pathEditedByUser) pathInput.value = activeSuggestion.suggested;
    } else {
      ruleSelect.replaceChildren();
      pathInput.placeholder = suggestion.placeholder;
      if (!pathEditedByUser) pathInput.value = suggestion.suggested;
    }

    if (suggestion.getRules.length) {
      pathHint.replaceChildren('Allowed GET: ');
      suggestion.getRules.forEach((rule, index) => {
        if (index > 0) pathHint!.append(', ');
        pathHint!.append(el('code', rule));
      });
      pathHint.append(` · ${meta.hint}`);
    } else if (suggestion.hasNonGetOnly) {
      pathHint.textContent =
        'No GET allow rules configured. Add a GET rule to send a test GET without saving.';
    } else {
      pathHint.textContent = `Relative path starting with / (not a full URL). ${meta.hint}`;
    }

    if (!slotsSection || !slotsContainer) return;
    const rawSlots = config.getClientValueSlots?.() ?? [];
    const uniqueSlots: string[] = [];
    const seenLower = new Set<string>();
    for (const raw of rawSlots) {
      const slot = raw.trim();
      if (!slot) continue;
      const lower = slot.toLowerCase();
      if (seenLower.has(lower)) continue;
      seenLower.add(lower);
      uniqueSlots.push(slot);
    }
    const active = new Set(uniqueSlots);
    for (const key of [...slotInputs.keys()]) {
      if (!active.has(key)) slotInputs.delete(key);
    }
    if (!uniqueSlots.length) {
      slotsSection.hidden = true;
      slotsContainer.replaceChildren();
      return;
    }
    slotsSection.hidden = false;
    const controls = uniqueSlots.map((slot) => {
      let control = slotInputs.get(slot);
      if (!control) {
        control = input('');
        control.addEventListener('input', invalidate);
        control.addEventListener('keydown', onTestKeyDown);
        slotInputs.set(slot, control);
      }
      return field(`Test ${slot}`, control);
    });
    slotsContainer.replaceChildren(...controls);
  }

  function readClientValues(): Record<string, string> | undefined {
    const slotNames = (config.getClientValueSlots?.() ?? []).map((s) => s.trim()).filter(Boolean);
    if (!slotNames.length) return undefined;
    const values: Record<string, string> = {};
    for (const slot of slotNames) {
      const value = slotInputs.get(slot)?.value ?? '';
      if (!value) {
        throw new Error(`Enter a temporary value for ${slot} to test this relay.`);
      }
      if (!validHeaderValue(value, 1024) || /\$[({]/.test(value)) {
        throw new Error(
          `Enter a valid temporary value for ${slot} (maximum 1 KiB, no shell expansions).`,
        );
      }
      values[slot] = value;
    }
    return values;
  }

  async function run() {
    if (runButton.disabled) return;
    let draft: ProxyProviderTestDraft;
    let options: ProxyProviderTestOptions | undefined;
    try {
      draft = config.buildDraft();
      if (kind === 'get') {
        const path = validateGetPath(pathInput?.value ?? '');
        const clientValues = readClientValues();
        options = clientValues ? { path, client_values: clientValues } : { path };
      }
    } catch (error) {
      hasTestResult = false;
      renderMessage(
        output,
        error instanceof Error ? error.message : 'Check the connection settings.',
        'failed',
      );
      return;
    }

    await config.context.run(async () => {
      const token = ++requestSeq;
      hasTestResult = true;
      runButton.disabled = true;
      renderMessage(output, meta.running, 'running');
      try {
        const result = options
          ? await config.api.testProviderDraft(config.getRevision(), draft, options)
          : await config.api.testProviderDraft(config.getRevision(), draft);
        if (token !== requestSeq || !view.isConnected) return;
        runButton.disabled = false;
        showResult(output, result);
      } catch (error) {
        if (token !== requestSeq || !view.isConnected) return;
        runButton.disabled = false;
        if (error instanceof ProxyAPIError && error.status === 401) {
          hasTestResult = false;
          delete output.dataset.state;
          output.replaceChildren();
          throw error;
        }
        renderMessage(
          output,
          error instanceof Error ? error.message : 'Draft test failed.',
          'failed',
        );
      }
    });
  }

  syncGetControls();

  return {
    view,
    kind,
    invalidate,
    sync: syncGetControls,
  };
}

/** Wires connection-field input/change events on a form to invalidate and sync a draft test. */
export function bindDraftTestEvents(
  form: HTMLFormElement,
  draftTest: DraftTestControl | undefined,
  isIgnored?: (target: EventTarget | null) => boolean,
): void {
  if (!draftTest) return;
  const onFormChange = (event: Event) => {
    const target = event.target;
    if (target instanceof Node && draftTest.view.contains(target)) return;
    if (isIgnored?.(target)) return;
    draftTest.sync();
    draftTest.invalidate();
  };
  form.addEventListener('input', onFormChange);
  form.addEventListener('change', onFormChange);
}
