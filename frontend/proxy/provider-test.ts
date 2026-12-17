import type {
  ProxyAdminRoute,
  ProxyClient,
  ProxyProviderCheck,
  ProxyProviderTestOptions,
  ProxyState,
} from '../src/api/proxy-client';
import { clientLabel, duplicateSuffixes, sortCallers } from './client-list';
import { actions, button, el, field, input, select, type UIContext } from './dom';
import { validateGetPath } from './draft-test';
import { renderCheckResult } from './provider-check';
import { providerApproval, type ProviderGroup } from './provider-groups';
import { isProviderDisabled, providerDotStatus } from './provider-list';
import {
  DEFAULT_CLASSIFICATION_INPUT,
  DEFAULT_EMBEDDINGS_INPUT,
  DEFAULT_SEARCH_QUERY,
  testKind,
  type ProviderTestKind,
} from './test-kind';

export interface ProviderTestDeps {
  state: ProxyState;
  api: ProxyClient;
  context: UIContext;
  /** Updates status dots in place without clearing the manual test result. */
  onResult: (result: ProxyProviderCheck) => void;
  /** Switches tabs inside provider detail (e.g. 'connection' or 'access'). */
  openTab: (id: string) => void;
}

interface OperationSpec {
  title: string;
  action: string;
  hint: string;
  inputLabel?: string;
  defaultInput?: string;
  maxLength?: number;
  emptyMessage?: string;
  successDetail?: string;
}

const OPERATIONS: Record<Exclude<ProviderTestKind, 'get'>, OperationSpec> = {
  key: {
    title: 'Check API key',
    action: 'Test connection',
    hint: 'Checks your OpenRouter key without generating a response.',
  },
  models: {
    title: 'List models',
    action: 'Test connection',
    hint: 'Lists models using the saved credentials. No prompt is sent.',
    successDetail: 'Model listing only. Generation and client access weren’t tested.',
  },
  search: {
    title: 'Test search',
    action: 'Run search',
    hint: 'One search, limited to 1 result. May use search quota or credits.',
    inputLabel: 'Search query',
    defaultInput: DEFAULT_SEARCH_QUERY,
    maxLength: 200,
    emptyMessage: 'Enter a search query first.',
  },
  classification: {
    title: 'Test classification',
    action: 'Run classification',
    hint: 'Sends one classification request. May use credits.',
    inputLabel: 'Sample message',
    defaultInput: DEFAULT_CLASSIFICATION_INPUT,
    maxLength: 300,
    emptyMessage: 'Enter a sample message first.',
  },
  embeddings: {
    title: 'Test embeddings',
    action: 'Run embedding',
    hint: 'Embeds one short phrase. May use credits.',
    inputLabel: 'Sample text',
    defaultInput: DEFAULT_EMBEDDINGS_INPUT,
    maxLength: 200,
    emptyMessage: 'Enter sample text first.',
  },
  voices: {
    title: 'Test voice access',
    action: 'List voices',
    hint: 'Checks voice listing only. No audio is generated.',
  },
};

function safeUpstreamDisplay(value: string): string {
  try {
    const url = new URL(value);
    if (url.protocol === 'https:' || url.protocol === 'http:') {
      return `${url.origin}${url.pathname === '/' ? '' : url.pathname.replace(/\/+$/, '')}`;
    }
    if (url.protocol === 'srv:' && !url.username && !url.password) {
      return `srv://${url.host}${url.pathname.replace(/\/+$/, '')}`;
    }
  } catch {
    // Never echo malformed upstream text, which may contain credentials.
  }
  return '';
}

function formatEndpoint(route: ProxyAdminRoute, kind: Exclude<ProviderTestKind, 'get'>): string {
  let verb: 'GET' | 'POST' = 'GET';
  let path = '/models';
  if (kind === 'key') {
    path = '/key';
  } else if (kind === 'models') {
    path =
      route.profile === 'anthropic'
        ? '/v1/models'
        : route.profile === 'ollama'
          ? '/api/tags'
          : '/models';
  } else if (kind === 'search') {
    verb = route.profile === 'brave' ? 'GET' : 'POST';
    path = route.profile === 'brave' ? '/web/search' : '/search';
  } else if (kind === 'classification') {
    verb = 'POST';
    path =
      route.profile === 'openai-decisions'
        ? '/decisions'
        : route.profile === 'cloudflare-clef'
          ? '/@cf/cloudflare/clef'
          : '/v1/systemone';
  } else if (kind === 'embeddings') {
    verb = 'POST';
    path = '/embeddings';
  } else if (kind === 'voices') {
    path = '/v2/voices';
  }
  const safe = safeUpstreamDisplay(
    route.rules?.find((rule) => rule.path_prefix === '/')?.upstream || route.upstream || '',
  );
  const base = safe.replace(/^https?:\/\//i, '');
  return base ? `${verb} ${base}${path}` : `${verb} ${path}`;
}

/** Extracts allowed GET rules from a flat route or subpath rules. */
export function extractGetRules(route: ProxyAdminRoute): { restricted: boolean; rules: string[] } {
  if (route.allow?.length) {
    return { restricted: true, rules: route.allow.filter((entry) => entry.startsWith('GET ')) };
  }
  if (route.rules?.length) {
    const rules: string[] = [];
    let restricted = false;
    for (const rule of route.rules) {
      const prefix = rule.path_prefix.replace(/\/+$/, '');
      if (rule.allow?.length) {
        restricted = true;
        for (const entry of rule.allow) {
          if (!entry.startsWith('GET ')) continue;
          const pattern = entry.slice(4).trim();
          const exact = pattern.startsWith('=');
          const raw = exact ? pattern.slice(1) : pattern;
          rules.push(`GET ${exact ? '=' : ''}${prefix}${raw.startsWith('/') ? raw : `/${raw}`}`);
        }
      } else {
        rules.push(`GET ${prefix}/*`);
      }
    }
    return { restricted, rules };
  }
  return { restricted: false, rules: [] };
}

/** Derives a ready-to-send relative path for a GET allow entry. */
export function defaultPathForGetRule(entry: string): string {
  const pattern = entry.slice(4).trim();
  if (pattern.startsWith('=')) return pattern.slice(1) || '/';
  if (pattern.endsWith('/*')) return pattern.slice(0, -1) || '/';
  return pattern.startsWith('/') ? pattern : '/';
}

function placeholderForGetRule(entry?: string): string {
  if (!entry) return '/health';
  const pattern = entry.slice(4).trim();
  if (pattern.startsWith('=')) return pattern.slice(1) || '/';
  if (pattern.endsWith('/*')) {
    const prefix = pattern.slice(0, -1);
    return prefix === '/' ? '/status' : `${prefix}123`;
  }
  return pattern.startsWith('/') ? pattern : '/health';
}

function selectTargetRoute(
  group: ProviderGroup,
): { route: ProxyAdminRoute; kind: ProviderTestKind } | undefined {
  const enabled = group.routes.filter((route) => route.enabled);
  if (!enabled.length) return undefined;
  // Built-in profile tests are gated by backend's testable flag.
  if (group.testable) {
    for (const route of enabled) {
      const kind = testKind(route.profile);
      if (kind && kind !== 'get') return { route, kind };
    }
  }
  // Relay and custom routes (profile '' or 'relay') always support GET tests when enabled.
  for (const route of enabled) {
    if (!route.account && testKind(route.profile) === 'get') return { route, kind: 'get' };
  }
  return undefined;
}

function passiveStatusLine(group: ProviderGroup): HTMLElement | undefined {
  const info = providerDotStatus(group);
  if (info.state === 'grey') return undefined;
  if (info.state === 'untested' && !group.last_success_ms && !group.last_test_ms) return undefined;
  if (info.state === 'green' && !group.last_success_ms && group.last_test_ok === undefined) {
    return undefined;
  }
  const note = el('p', info.tooltip);
  note.className = 'provider-note';
  return note;
}

function showValidationError(
  output: HTMLElement,
  message: string,
  action?: { label: string; onClick: () => void },
): void {
  output.dataset.state = 'failed';
  const headline = el('strong', message);
  headline.className = 'test-fail';
  const row = el('div', headline);
  row.className = 'actions';
  const children: HTMLElement[] = [row];
  if (action) {
    const link = button(action.label, action.onClick);
    const note = el('p', link);
    note.className = 'provider-note';
    children.push(note);
  }
  output.replaceChildren(...children);
}

/**
 * The Test tab panel for a saved provider. Tests are always explicit and never
 * run automatically when the tab opens.
 */
export function providerTestPanel(group: ProviderGroup, deps: ProviderTestDeps): HTMLElement {
  const panel = el('div');
  const section = el('div');
  section.className = 'provider-section';
  panel.append(section);

  if (isProviderDisabled(group)) {
    const review = button('Review connection', () => deps.openTab('connection'));
    section.append(
      el('h3', 'Provider disabled'),
      el('p', 'Enable a route under Connection before testing this provider.'),
      el('p', review),
    );
    return panel;
  }

  const passive = passiveStatusLine(group);
  const target = selectTargetRoute(group);
  if (!target) {
    section.append(
      el('h3', 'Testing unavailable'),
      ...(passive ? [passive] : []),
      el('p', 'No automatic test is available for this provider’s enabled routes.'),
    );
    return panel;
  }

  if (target.kind === 'get') {
    buildGetPanel(section, group, target.route, deps, passive);
  } else {
    buildOperationPanel(section, group, target.route, target.kind, deps, passive);
  }
  return panel;
}

function buildOperationPanel(
  section: HTMLElement,
  group: ProviderGroup,
  route: ProxyAdminRoute,
  kind: Exclude<ProviderTestKind, 'get'>,
  deps: ProviderTestDeps,
  passive?: HTMLElement,
): void {
  const config = OPERATIONS[kind];
  const endpointLine = el('p', el('code', formatEndpoint(route, kind)));
  endpointLine.className = 'provider-note';
  section.append(el('h3', config.title), endpointLine, ...(passive ? [passive] : []));

  if (kind === 'classification') {
    const summary = el(
      'div',
      'Which team should handle this? ',
      el('strong', 'Billing · Technical'),
    );
    summary.className = 'provider-note';
    section.append(summary);
  }

  const form = el('form');
  form.autocomplete = 'off';
  let sampleInput: HTMLInputElement | undefined;
  if (config.inputLabel) {
    sampleInput = input(config.defaultInput ?? '');
    sampleInput.maxLength = config.maxLength ?? 200;
    form.append(field(config.inputLabel, sampleInput));
  }

  const run = button(config.action);
  run.type = 'submit';
  run.className = 'primary';
  run.setAttribute('aria-label', `${config.action} for ${group.id}`);
  const hint = el('p', config.hint);
  hint.className = 'provider-note';
  const row = actions(run, hint);
  form.append(row);

  const output = el('div');
  output.className = 'provider-note';
  output.setAttribute('role', 'status');

  let seq = 0;

  sampleInput?.addEventListener('input', () => {
    ++seq;
    run.disabled = false;
    delete output.dataset.state;
    output.replaceChildren();
    if (passive) {
      passive.hidden = false;
      passive.textContent = providerDotStatus(group).tooltip;
    }
  });

  form.addEventListener('submit', (event) => {
    event.preventDefault();
    const trimmed = sampleInput?.value.trim();
    if (sampleInput && !trimmed) {
      showValidationError(output, config.emptyMessage ?? 'Enter a sample first.');
      return;
    }
    const token = ++seq;
    void deps.context.run(async () => {
      run.disabled = true;
      output.dataset.state = 'running';
      output.textContent = 'Testing…';
      try {
        const options: ProxyProviderTestOptions = trimmed ? { input: trimmed } : {};
        const result = await deps.api.testProvider(group.id, options);
        deps.onResult(result);
        if (token !== seq) return;
        const review =
          !result.ok && (result.status === 401 || result.status === 403 || result.status === 404);
        renderCheckResult(output, result, {
          detail: result.ok ? config.successDetail : undefined,
          action: review
            ? { label: 'Review connection', onClick: () => deps.openTab('connection') }
            : undefined,
        });
        if (passive) passive.hidden = true;
      } catch (error) {
        if (token === seq) {
          delete output.dataset.state;
          output.replaceChildren();
          if (passive) {
            passive.hidden = false;
            passive.textContent = providerDotStatus(group).tooltip;
          }
        }
        throw error;
      } finally {
        if (token === seq) run.disabled = false;
      }
    }, run);
  });

  section.append(form, output);
}

function buildGetPanel(
  section: HTMLElement,
  group: ProviderGroup,
  route: ProxyAdminRoute,
  deps: ProviderTestDeps,
  passive?: HTMLElement,
): void {
  const getInfo = extractGetRules(route);
  if (getInfo.restricted && !getInfo.rules.length) {
    section.append(
      el('h3', 'Testing unavailable'),
      ...(passive ? [passive] : []),
      el(
        'p',
        'This route does not allow GET requests. Only GET requests can be sent from the Test tab.',
      ),
    );
    return;
  }

  section.append(el('h3', 'Send GET request'), ...(passive ? [passive] : []));

  const needsClient = Boolean(route.client_values?.length);
  const callers = sortCallers(deps.state.callers).filter((caller) => !caller.revoked);
  const approved = callers.filter((caller) => providerApproval(group, caller) === 'approved');
  const unapproved = callers.filter((caller) => providerApproval(group, caller) !== 'approved');
  const approvedIDs = new Set(approved.map((caller) => caller.id));

  if (needsClient && !callers.length) {
    const review = button('Review access', () => deps.openTab('access'));
    section.append(
      el(
        'p',
        'This relay requires per-client headers. Approve a client under Access before testing it.',
      ),
      el('p', review),
    );
    return;
  }

  const form = el('form');
  form.autocomplete = 'off';
  const sendRow = el('div');
  sendRow.className = 'actions test-get';

  let clientSelect: HTMLSelectElement | undefined;
  if (needsClient) {
    const labels = duplicateSuffixes(deps.state.callers);
    const options: [string, string][] = [
      ...approved.map((caller): [string, string] => [caller.id, clientLabel(caller, labels)]),
      ...unapproved.map((caller): [string, string] => [
        caller.id,
        `${clientLabel(caller, labels)} · Not approved`,
      ]),
    ];
    clientSelect = select(options, options[0][0]);
    sendRow.append(field('Client headers', clientSelect));
  }

  let ruleSelect: HTMLSelectElement | undefined;
  if (getInfo.rules.length > 1) {
    ruleSelect = select(
      getInfo.rules.map((entry): [string, string] => [entry, entry]),
      getInfo.rules[0],
    );
    sendRow.append(field('Rule', ruleSelect));
  }

  const activeRule = ruleSelect?.value ?? getInfo.rules[0];
  const pathInput = input(activeRule ? defaultPathForGetRule(activeRule) : '/');
  pathInput.spellcheck = false;
  pathInput.placeholder = placeholderForGetRule(activeRule);
  sendRow.append(field('Path', pathInput));

  const send = button('Send GET');
  send.type = 'submit';
  send.className = 'primary';
  sendRow.append(send);
  form.append(sendRow);

  const safeUpstream = safeUpstreamDisplay(route.upstream);
  const hintLine = el('p');
  hintLine.className = 'provider-note';
  if (getInfo.rules.length) {
    hintLine.append('Allowed: ');
    getInfo.rules.forEach((entry, index) => {
      if (index > 0) hintLine.append(' · ');
      hintLine.append(el('code', entry));
    });
  } else if (safeUpstream) {
    hintLine.append('Sends a live GET request to ', el('code', safeUpstream), '.');
  } else {
    hintLine.append('Sends a live GET request to this route’s upstream.');
  }
  form.append(hintLine);

  const output = el('div');
  output.className = 'provider-note get-result';
  output.setAttribute('role', 'status');

  let seq = 0;

  const clearOutput = () => {
    ++seq;
    send.disabled = false;
    delete output.dataset.state;
    output.replaceChildren();
    if (passive) {
      passive.hidden = false;
      passive.textContent = providerDotStatus(group).tooltip;
    }
  };

  ruleSelect?.addEventListener('change', () => {
    pathInput.value = defaultPathForGetRule(ruleSelect.value);
    pathInput.placeholder = placeholderForGetRule(ruleSelect.value);
    clearOutput();
  });
  clientSelect?.addEventListener('change', clearOutput);
  form.addEventListener('input', clearOutput);

  form.addEventListener('submit', (event) => {
    event.preventDefault();
    let path: string;
    try {
      path = validateGetPath(pathInput.value);
    } catch (error) {
      showValidationError(
        output,
        `Not sent · ${error instanceof Error ? error.message : 'Enter a relative path starting with /.'}`,
      );
      return;
    }

    const options: ProxyProviderTestOptions = { path };
    if (clientSelect) {
      if (!approvedIDs.has(clientSelect.value)) {
        showValidationError(output, 'Not sent · This client needs approval under Access.', {
          label: 'Review access',
          onClick: () => deps.openTab('access'),
        });
        return;
      }
      options.client_id = clientSelect.value;
    }

    const targetURL = safeUpstream ? `GET ${safeUpstream}${path}` : `GET ${path}`;
    const token = ++seq;
    void deps.context.run(async () => {
      send.disabled = true;
      output.dataset.state = 'running';
      output.textContent = 'Sending…';
      try {
        const result = await deps.api.testProvider(group.id, options);
        deps.onResult(result);
        if (token !== seq) return;
        const review = !result.ok && (result.status === 401 || result.status === 403);
        renderCheckResult(output, result, {
          target: targetURL,
          action: review
            ? { label: 'Review connection', onClick: () => deps.openTab('connection') }
            : undefined,
        });
        if (passive) passive.hidden = true;
      } catch (error) {
        if (token === seq) {
          delete output.dataset.state;
          output.replaceChildren();
          if (passive) {
            passive.hidden = false;
            passive.textContent = providerDotStatus(group).tooltip;
          }
        }
        throw error;
      } finally {
        if (token === seq) send.disabled = false;
      }
    }, send);
  });

  section.append(form, output);
}
