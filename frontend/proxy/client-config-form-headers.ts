import type { ProxyProviderClientConfig } from '../src/api/proxy-client';
import { el, type UIContext } from './dom';
import { createKeyValueEditor } from './client-config-form-controls';
import {
  asRecord,
  isPlainObject,
  safeDeleteOwn,
  safeSetOwn,
  type DynamicRecord,
  type ProxyClientConfigSchema,
  type ValidationIssue,
} from './client-config-form-types';

export interface HeadersSectionOptions {
  config: ProxyProviderClientConfig;
  schema: ProxyClientConfigSchema;
  context: UIContext;
  changed: () => void;
  reportInlineError: (message: string) => void;
}

export interface HeadersSectionHandle {
  element: HTMLElement;
  validate: () => ValidationIssue | null;
}

export function renderHeadersSection(opts: HeadersSectionOptions): HeadersSectionHandle {
  const { config, schema, context, changed, reportInlineError } = opts;
  const record = asRecord(config);
  const initialHeaders =
    Object.hasOwn(record, 'headers') && isPlainObject(record.headers)
      ? (record.headers as DynamicRecord)
      : undefined;

  const editor = createKeyValueEditor({
    draft: config,
    path: 'headers',
    label: 'Upstream headers',
    initial: initialHeaders,
    keyPlaceholder: 'Header name',
    valuePlaceholder: 'Literal value',
    addLabel: '+ Add header',
    removeLabelPrefix: 'Remove header',
    emptyKeyMessage: 'Enter a header name or remove the empty header row.',
    duplicateKeyMessage: (key) => `Duplicate header name "${key}".`,
    caseInsensitiveKeys: true,
    maxEntries: schema.limits.headers,
    onLimitExceeded: (limit) => {
      const message = `At most ${limit} upstream headers are allowed.`;
      reportInlineError(message);
      context.announce(message);
    },
    onWrite: (next) => {
      if (next) safeSetOwn(record, 'headers', next);
      else safeDeleteOwn(record, 'headers');
    },
    onChange: changed,
  });

  editor.element.classList.add('cc-headers');

  const tag = el('span', 'Proxy only');
  tag.className = 'cc-tag';
  const heading = el('h3', 'Upstream headers ', tag);
  const header = el('div', heading, editor.addButton);
  header.className = 'provider-section-header';

  const note = el(
    'p',
    'Added to upstream requests, never sent to clients. Store credentials in Connection.',
  );
  note.className = 'provider-note';

  const section = el('div', header, editor.element, note);
  section.className = 'cc-section';

  return {
    element: section,
    validate: editor.validate,
  };
}
