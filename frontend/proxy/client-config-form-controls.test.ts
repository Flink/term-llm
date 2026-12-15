import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, getByLabelText, getByRole } from '@testing-library/preact';
import type {
  ProxyClientConfigField,
  ProxyClientConfigSchema,
  ProxyProviderClientConfig,
} from '../src/api/proxy-client';
import type { UIContext } from './dom';
import { bindRecordSchemaControl } from './client-config-form-controls';
import { renderHeadersSection } from './client-config-form-headers';
import { deletePath, getPath, setPath, type DynamicRecord } from './client-config-form-types';

function makeContext(): { context: UIContext; announce: ReturnType<typeof vi.fn> } {
  const announce = vi.fn();
  const context: UIContext = {
    run: async (fn) => {
      await fn();
      return true;
    },
    refresh: vi.fn().mockResolvedValue(undefined),
    announce,
    toast: vi.fn(),
    navigate: vi.fn(),
    protectToken: vi.fn(),
  };
  return { context, announce };
}

afterEach(() => {
  document.body.innerHTML = '';
  vi.restoreAllMocks();
});

describe('safe path helpers', () => {
  it('sets, reads, deletes, and prunes empty nested ancestors while keeping siblings', () => {
    const obj: DynamicRecord = {};
    setPath(obj, 'responses.prompt_cache.mode', 'extended');
    setPath(obj, 'responses.prompt_cache.ttl', '24h');
    expect(getPath(obj, 'responses.prompt_cache.mode')).toBe('extended');

    deletePath(obj, 'responses.prompt_cache.ttl');
    expect(getPath(obj, 'responses.prompt_cache.ttl')).toBeUndefined();
    expect(getPath(obj, 'responses.prompt_cache.mode')).toBe('extended');

    deletePath(obj, 'responses.prompt_cache.mode');
    expect(Object.keys(obj)).toEqual([]);
  });

  it('rejects prototype pollution segments safely', () => {
    const obj: DynamicRecord = {};
    setPath(obj, '__proto__.polluted', 'yes');
    setPath(obj, 'constructor.prototype.polluted', 'yes');
    expect(({} as Record<string, unknown>).polluted).toBeUndefined();
    expect(getPath(obj, '__proto__.polluted')).toBeUndefined();
  });
});

describe('schema-driven controls', () => {
  it('handles string, enum (incl unknown value), tristate bool, plain bool, int, number, string_list, and string_map', () => {
    const record: DynamicRecord = {
      reasoning: 'custom-mode',
      thinking_summaries: false,
      responses: { multi_agent: { enabled: true } },
      num_predict: -1,
      min_p: 0.05,
      allowed_models: ['model-a', 'model-b'],
      model_map: { 'gpt-4.1': 'upstream/gpt-4.1' },
    };
    const changed = vi.fn();

    const specs: ProxyClientConfigField[] = [
      { path: 'fast_model', scope: 'provider', kind: 'string', category: 'Routing' },
      {
        path: 'reasoning',
        scope: 'provider',
        kind: 'enum',
        category: 'Reasoning',
        values: ['auto', 'enabled', 'disabled'],
      },
      {
        path: 'thinking_summaries',
        scope: 'provider',
        kind: 'bool',
        category: 'Reasoning',
        tristate: true,
      },
      {
        path: 'responses.multi_agent.enabled',
        scope: 'provider',
        kind: 'bool',
        category: 'Responses',
      },
      {
        path: 'num_predict',
        scope: 'provider',
        kind: 'int',
        category: 'Sampling',
        min: -1,
      },
      {
        path: 'min_p',
        scope: 'provider',
        kind: 'number',
        category: 'Sampling',
        min: 0,
        max: 1,
      },
      { path: 'allowed_models', scope: 'provider', kind: 'string_list', category: 'Routing' },
      { path: 'model_map', scope: 'provider', kind: 'string_map', category: 'Routing' },
    ];

    const root = document.createElement('div');
    const handles = specs.map((spec) => {
      const h = bindRecordSchemaControl(record, spec, spec.path, changed);
      root.append(h.element);
      return { spec, handle: h };
    });
    document.body.append(root);

    // String
    const fastInput = getByLabelText(root, 'fast_model') as HTMLInputElement;
    fireEvent.input(fastInput, { target: { value: 'haiku' } });
    expect(record.fast_model).toBe('haiku');
    fireEvent.input(fastInput, { target: { value: '' } });
    expect('fast_model' in record).toBe(false);

    // Enum preserves unknown initial value and clears on Default
    const reasoningSelect = getByLabelText(root, 'reasoning') as HTMLSelectElement;
    expect(reasoningSelect.value).toBe('custom-mode');
    fireEvent.change(reasoningSelect, { target: { value: 'enabled' } });
    expect(record.reasoning).toBe('enabled');
    fireEvent.change(reasoningSelect, { target: { value: '' } });
    expect('reasoning' in record).toBe(false);

    // Tristate bool
    const summariesSelect = getByLabelText(root, 'thinking_summaries') as HTMLSelectElement;
    expect(summariesSelect.value).toBe('false');
    fireEvent.change(summariesSelect, { target: { value: 'true' } });
    expect(record.thinking_summaries).toBe(true);
    fireEvent.change(summariesSelect, { target: { value: '' } });
    expect('thinking_summaries' in record).toBe(false);

    // Plain bool removes key and prunes empty parents when unchecked
    const multiAgentCheck = getByLabelText(
      root,
      'responses.multi_agent.enabled',
    ) as HTMLInputElement;
    expect(multiAgentCheck.checked).toBe(true);
    fireEvent.click(multiAgentCheck);
    expect(record.responses).toBeUndefined();
    fireEvent.click(multiAgentCheck);
    expect(getPath(record, 'responses.multi_agent.enabled')).toBe(true);

    // Int enforces whole number & min
    const numPredictHandle = handles.find((h) => h.spec.path === 'num_predict')!.handle;
    const numPredictInput = getByLabelText(root, 'num_predict') as HTMLInputElement;
    expect(numPredictInput.value).toBe('-1');
    fireEvent.input(numPredictInput, { target: { value: '1.5' } });
    expect(numPredictHandle.validate()?.message).toContain('whole number');
    fireEvent.input(numPredictInput, { target: { value: '-2' } });
    expect(numPredictHandle.validate()?.message).toContain('at least -1');
    fireEvent.input(numPredictInput, { target: { value: '0' } });
    expect(numPredictHandle.validate()).toBeNull();
    expect(record.num_predict).toBe(0);

    // Number enforces [0, 1]
    const minPHandle = handles.find((h) => h.spec.path === 'min_p')!.handle;
    const minPInput = getByLabelText(root, 'min_p') as HTMLInputElement;
    fireEvent.input(minPInput, { target: { value: '1.2' } });
    expect(minPHandle.validate()?.message).toContain('at most 1');
    fireEvent.input(minPInput, { target: { value: '0.25' } });
    expect(minPHandle.validate()).toBeNull();
    expect(record.min_p).toBe(0.25);

    // String list (one-per-line)
    const allowedInput = getByLabelText(root, 'allowed_models') as HTMLTextAreaElement;
    expect(allowedInput.value).toBe('model-a\nmodel-b');
    fireEvent.input(allowedInput, { target: { value: 'alpha\n\n  beta gamma  \n' } });
    expect(record.allowed_models).toEqual(['alpha', 'beta gamma']);
    fireEvent.input(allowedInput, { target: { value: '  \n  ' } });
    expect('allowed_models' in record).toBe(false);

    // String map treats dotted keys as opaque data and catches duplicates/empty keys
    const mapHandle = handles.find((h) => h.spec.path === 'model_map')!.handle;
    expect((record.model_map as DynamicRecord)['gpt-4.1']).toBe('upstream/gpt-4.1');
    fireEvent.click(getByRole(mapHandle.element, 'button', { name: '+ Add entry' }));
    expect(mapHandle.validate()?.message).toContain('Enter a key');

    const key2 = getByLabelText(mapHandle.element, 'Key 2') as HTMLInputElement;
    const val2 = getByLabelText(mapHandle.element, 'Value 2') as HTMLInputElement;
    fireEvent.input(key2, { target: { value: 'gpt-4.1' } });
    fireEvent.input(val2, { target: { value: 'other' } });
    expect(mapHandle.validate()?.message).toContain('Duplicate key "gpt-4.1"');

    fireEvent.input(key2, { target: { value: 'a.b.c' } });
    expect(mapHandle.validate()).toBeNull();
    expect(record.model_map).toEqual({ 'gpt-4.1': 'upstream/gpt-4.1', 'a.b.c': 'other' });
  });
});

describe('headers section', () => {
  const schema: ProxyClientConfigSchema = {
    fields: [],
    limits: { models: 256, reasoning_efforts: 32, headers: 2 },
    effort_suggestions: [],
    provider_types: [],
    own_loop_types: [],
  };

  it('adds, edits, validates case-insensitive duplicates, enforces limit, and prunes empty headers', () => {
    const config: ProxyProviderClientConfig = {
      headers: { 'X-Tenant': 'acme' },
    };
    const { context, announce } = makeContext();
    const changed = vi.fn();
    const reportInlineError = vi.fn();

    const section = renderHeadersSection({
      config,
      schema,
      context,
      changed,
      reportInlineError,
    });
    document.body.append(section.element);

    expect(section.element.textContent).toContain('Proxy only');
    expect(section.validate()).toBeNull();

    // Add second row
    fireEvent.click(getByRole(section.element, 'button', { name: '+ Add header' }));
    expect(section.validate()?.message).toContain('Enter a header name');

    // Enforce limit of 2
    fireEvent.click(getByRole(section.element, 'button', { name: '+ Add header' }));
    expect(reportInlineError).toHaveBeenCalledWith('At most 2 upstream headers are allowed.');
    expect(announce).toHaveBeenCalledWith('At most 2 upstream headers are allowed.');

    // Case-insensitive duplicate detection
    const name2 = getByLabelText(section.element, 'Header name 2') as HTMLInputElement;
    const val2 = getByLabelText(section.element, 'Literal value 2') as HTMLInputElement;
    fireEvent.input(name2, { target: { value: 'x-tenant' } });
    fireEvent.input(val2, { target: { value: 'beta' } });
    expect(section.validate()?.message).toBe('Duplicate header name "x-tenant".');
    expect(config.headers).toEqual({ 'X-Tenant': 'acme' });

    // Fix name to unique
    fireEvent.input(name2, { target: { value: 'X-Region' } });
    expect(section.validate()).toBeNull();
    expect(config.headers).toEqual({ 'X-Tenant': 'acme', 'X-Region': 'beta' });

    // Remove both rows -> headers deleted
    fireEvent.click(getByRole(section.element, 'button', { name: 'Remove header X-Region' }));
    fireEvent.click(getByRole(section.element, 'button', { name: 'Remove header X-Tenant' }));
    expect(config.headers).toBeUndefined();
  });
});
