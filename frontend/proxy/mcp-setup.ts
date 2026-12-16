import {
  ProxyAPIError,
  type ProxyClient,
  type ProxyMCPServer,
  type ProxyState,
} from '../src/api/proxy-client';
import { clipboardButton } from './clipboard';
import { actions, button, clearPassword, el, field, input, submit, type UIContext } from './dom';

const MCP_ID_PATTERN = /^[a-z][a-z0-9_-]{0,49}$/;

export function mcpIssuerHost(raw: string): string {
  try {
    return new URL(raw).hostname || raw;
  } catch {
    return raw || 'authorization server';
  }
}

export function selectCodeElement(code: HTMLElement): void {
  const selection = window.getSelection();
  if (!selection) return;
  const range = document.createRange();
  range.selectNodeContents(code);
  selection.removeAllRanges();
  selection.addRange(range);
}

/** Displays a read-only URL or callback in a code block with a Copy button. */
export function copyCodeRow(
  value: string,
  copyLabel: string,
  context: UIContext,
  copiedMessage = 'Copied to clipboard.',
): HTMLElement {
  const code = el('code', value);
  code.className = 'mcp-code-value';
  const copy = clipboardButton(copyLabel, context, {
    read: () => value,
    copied: copiedMessage,
    unavailable: 'Copy the selected text manually.',
    fallback: () => selectCodeElement(code),
  });
  const row = el('div', code, copy);
  row.className = 'mcp-copy-row';
  return row;
}

export function factRow(term: string, value: Node | string): HTMLElement {
  const row = el('div', el('dt', term), el('dd', value));
  row.className = 'mcp-fact';
  return row;
}

export function mcpNotice(
  tone: 'info' | 'warn' | 'good' | 'bad',
  ...children: (Node | string)[]
): HTMLElement {
  const box = el('div', ...children);
  box.className = `mcp-note mcp-note-${tone}`;
  return box;
}

export function mcpNameInUse(id: string, state: ProxyState): boolean {
  if (id === 'mcp') return true;
  if (state.providers.some((provider) => provider.id === id)) return true;
  if (state.routes.some((route) => route.name === id || route.provider === id)) return true;
  if ((state.mcp ?? []).some((server) => server.id === id)) return true;
  return false;
}

export function suggestMCPNames(
  rawURL: string,
  state: ProxyState,
): { id: string; label: string } | undefined {
  let parsed: URL;
  try {
    parsed = new URL(rawURL.trim());
  } catch {
    return undefined;
  }
  if (!parsed.hostname) return undefined;
  const candidate =
    parsed.hostname.split('.').find((part) => !['www', 'mcp', 'api'].includes(part)) || 'server';
  const stem =
    candidate
      .toLowerCase()
      .replace(/[^a-z0-9_-]/g, '-')
      .replace(/^[^a-z]+/, '')
      .slice(0, 43) || 'server';
  let slug = stem;
  for (let suffix = 2; mcpNameInUse(slug, state); suffix++) {
    slug = `${stem}-${suffix}`;
  }
  return { id: slug, label: parsed.hostname.slice(0, 65) };
}

function validateMCPServerURL(raw: string): string | undefined {
  let parsed: URL;
  try {
    parsed = new URL(raw);
  } catch {
    return 'Use a public HTTPS endpoint without credentials, a query or a fragment.';
  }
  if (
    parsed.protocol !== 'https:' ||
    parsed.username ||
    parsed.password ||
    parsed.search ||
    parsed.hash ||
    !parsed.hostname
  ) {
    return 'Use a public HTTPS endpoint without credentials, a query or a fragment.';
  }
  return undefined;
}

function composerShell(kicker: string, titleText: string, ...body: HTMLElement[]): HTMLElement {
  const kickerNode = el('p', kicker);
  kickerNode.className = 'mcp-composer-kicker';
  const heading = el('h2', titleText);
  heading.tabIndex = -1;
  const head = el('div', kickerNode, heading);
  head.className = 'mcp-composer-head';
  const section = el('section', head, ...body);
  section.className = 'mcp-composer';
  return section;
}

/** Shown when backend prerequisites (such as --public-url HTTPS origin or DB ownership) are unmet. */
export function mcpSetupUnavailable(
  reason: string,
  context: UIContext,
  onBack: () => void,
  onCancel: () => void,
): HTMLElement {
  const copy = el('p', reason);
  const note = mcpNotice(
    'warn',
    el('p', 'No draft or credentials have been requested. Resolve this prerequisite and retry.'),
  );
  const back = button('Back', onBack);
  const cancel = button('Cancel', onCancel);
  const retry = button('Refresh state', () => {
    void context.run(() => context.refresh(), retry);
  });
  retry.className = 'primary';
  const footer = actions(back, cancel, retry);
  footer.classList.add('mcp-composer-footer');
  return composerShell('Providers / MCP', 'Remote MCP unavailable', copy, note, footer);
}

export interface MCPDraftComposerOptions {
  onBack: () => void;
  onCancel: () => void;
  onDraftSaved: (draft: ProxyMCPServer) => void;
}

/** Step 1 of 2: URL-first discovery and draft creation. */
export function mcpDraftComposer(
  state: ProxyState,
  api: ProxyClient,
  context: UIContext,
  options: MCPDraftComposerOptions,
): HTMLElement {
  const intro = el(
    'p',
    'Enter the server URL. Bridge checks its published metadata before asking for credentials.',
  );

  const urlInput = input('', 'url');
  urlInput.placeholder = 'https://example.org/mcp';
  urlInput.maxLength = 4096;
  urlInput.spellcheck = false;
  urlInput.autocomplete = 'off';
  urlInput.required = true;

  const idInput = input('');
  idInput.placeholder = 'e.g. team-notes';
  idInput.maxLength = 50;
  idInput.spellcheck = false;
  idInput.autocomplete = 'off';
  idInput.required = true;

  const labelInput = input('');
  labelInput.placeholder = 'e.g. Team notes';
  labelInput.maxLength = 65;
  labelInput.autocomplete = 'off';
  labelInput.required = true;

  let idEdited = false;
  let labelEdited = false;

  const previewEndpoint = (id: string) => `${location.origin}/mcp/${id || 'server-id'}/`;
  const urlPreview = el('code', previewEndpoint(''));
  urlPreview.className = 'mcp-url-preview';

  const errorLine = el('p');
  errorLine.className = 'mcp-inline-error';
  errorLine.setAttribute('role', 'alert');

  urlInput.addEventListener('input', () => {
    errorLine.textContent = '';
    const suggested = suggestMCPNames(urlInput.value, state);
    if (!idEdited) idInput.value = suggested?.id ?? '';
    if (!labelEdited) labelInput.value = suggested?.label ?? '';
    urlPreview.textContent = previewEndpoint(idInput.value.trim());
  });
  idInput.addEventListener('input', () => {
    idEdited = true;
    errorLine.textContent = '';
    urlPreview.textContent = previewEndpoint(idInput.value.trim());
  });
  labelInput.addEventListener('input', () => {
    labelEdited = true;
    errorLine.textContent = '';
  });

  const idField = field(
    'Server ID',
    idInput,
    'Permanent once saved. Used in the URL you give clients.',
  );
  idField.append(urlPreview);

  const form = el(
    'form',
    intro,
    field(
      'Server URL',
      urlInput,
      'Streamable HTTP over public HTTPS. No credentials or query parameters.',
    ),
    idField,
    field('Display label', labelInput, 'You can change this later.'),
    errorLine,
  );
  form.className = 'mcp-setup-form';
  form.noValidate = true;

  const back = button('Back', options.onBack);
  back.className = 'mcp-composer-back';
  const cancel = button('Cancel', options.onCancel);
  const save = submit(
    form,
    context,
    async () => {
      errorLine.textContent = '';
      const rawURL = urlInput.value.trim();
      const id = idInput.value.trim();
      const label = labelInput.value.trim();

      const urlError = validateMCPServerURL(rawURL);
      if (urlError) {
        errorLine.textContent = urlError;
        urlInput.focus();
        return;
      }
      if (!MCP_ID_PATTERN.test(id)) {
        errorLine.textContent =
          'Start with a lowercase letter. Use lowercase letters, numbers, dashes and underscores.';
        idInput.focus();
        return;
      }
      if (mcpNameInUse(id, state)) {
        errorLine.textContent = 'That provider name is in use. Choose another.';
        idInput.focus();
        return;
      }
      if (!label) {
        errorLine.textContent = 'Enter a display label.';
        labelInput.focus();
        return;
      }

      const originalLabel = save.textContent ?? 'Check and save draft';
      save.textContent = 'Checking…';
      try {
        const draft = await api.mcpDraft(id, label, rawURL);
        options.onDraftSaved(draft);
      } catch (error) {
        errorLine.textContent =
          error instanceof Error ? error.message : 'Discovery failed. No draft was saved.';
        throw error;
      } finally {
        save.textContent = originalLabel;
      }
    },
    'Check and save draft',
  );

  const footer = actions(back, cancel, save);
  footer.classList.add('mcp-composer-footer');
  form.append(footer);

  return composerShell('Providers / MCP · 1 of 2', 'Set up a remote MCP server', form);
}

export interface MCPRegisterComposerOptions {
  onFinishLater: () => void;
  onRegistered: (server: ProxyMCPServer) => void;
}

/** Step 2 of 2: Display pinned metadata and callback, then collect write-only OAuth credentials. */
export function mcpRegisterComposer(
  draft: ProxyMCPServer,
  api: ProxyClient,
  context: UIContext,
  options: MCPRegisterComposerOptions,
): HTMLElement {
  const savedBanner = mcpNotice(
    'good',
    el(
      'p',
      'Draft saved. Authorization metadata is pinned and this redirect URL stays the same if you finish later.',
    ),
  );

  const facts = el(
    'dl',
    factRow('Resource', el('code', draft.url)),
    factRow('Issuer', el('code', draft.issuer)),
    factRow('Sign-in URL', el('code', draft.authorization_endpoint)),
    factRow('Token URL', el('code', draft.token_endpoint)),
    factRow('Client auth', el('code', draft.auth_method)),
  );
  facts.className = 'mcp-facts';

  const step1 = el(
    'div',
    el('h3', '1. Register this exact redirect URL'),
    el('p', 'Add it in your authorization server’s OAuth application settings.'),
    copyCodeRow(draft.callback, 'Copy redirect URL', context, 'Redirect URL copied.'),
  );
  step1.className = 'mcp-register-step';

  const clientID = input(draft.client_id || '');
  clientID.maxLength = 1024;
  clientID.autocomplete = 'off';
  clientID.spellcheck = false;
  clientID.required = true;

  const clientSecret = input('', 'password');
  clientSecret.maxLength = 8192;
  clientSecret.autocomplete = 'off';
  clientSecret.required = true;

  const errorLine = el('p');
  errorLine.className = 'mcp-inline-error';
  errorLine.setAttribute('role', 'alert');

  const form = el(
    'form',
    savedBanner,
    facts,
    step1,
    el('h3', '2. Save the app credentials on Bridge'),
    el('p', 'Saving credentials creates no client access. You will sign in next.'),
    field('Client ID', clientID),
    field(
      'Client secret',
      clientSecret,
      'Write-only. Bridge uses this secret only for this OAuth registration.',
    ),
    errorLine,
  );
  form.className = 'mcp-setup-form';
  form.noValidate = true;

  const finishLater = button('Finish later', () => {
    clearPassword(clientSecret);
    options.onFinishLater();
  });

  const save = submit(
    form,
    context,
    async () => {
      errorLine.textContent = '';
      const trimmedID = clientID.value.trim();
      const rawSecret = clientSecret.value;
      if (!trimmedID) {
        errorLine.textContent = 'Enter the OAuth application client ID.';
        clientID.focus();
        return;
      }
      if (!rawSecret.trim()) {
        errorLine.textContent = 'Enter the OAuth application client secret.';
        clientSecret.focus();
        return;
      }
      clearPassword(clientSecret);
      try {
        await api.mcpRegister(draft.id, draft.version, trimmedID, rawSecret);
      } catch (error) {
        if (error instanceof ProxyAPIError && error.status === 409) {
          errorLine.textContent =
            error.message || 'This draft changed in another tab. Refresh before saving.';
          try {
            await context.refresh(`mcp:${draft.id}`);
          } catch {
            // Surface the original conflict error.
          }
          throw error;
        }
        errorLine.textContent =
          error instanceof Error ? error.message : 'Could not save app credentials.';
        throw error;
      }
      options.onRegistered(draft);
    },
    'Save server',
  );

  const footer = actions(finishLater, save);
  footer.classList.add('mcp-composer-footer');
  form.append(footer);

  return composerShell('Providers / MCP · 2 of 2', 'Register the OAuth app', form);
}
