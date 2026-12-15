import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, getByLabelText, getByRole } from '@testing-library/preact';
import type {
  ProxyClientConfigSchema,
  ProxyProviderClientConfig,
  ProxyProviderClientModelObject,
} from '../src/api/proxy-client';
import type { UIContext } from './dom';
import { renderModelsSection } from './client-config-form-models';

function makeSchema(
  limits = { models: 256, reasoning_efforts: 32, headers: 32 },
): ProxyClientConfigSchema {
  return {
    fields: [
      { path: 'id', scope: 'model', kind: 'string', category: 'Model', primary: true },
      { path: 'alias', scope: 'model', kind: 'string', category: 'Model', primary: true },
      {
        path: 'reasoning_efforts',
        scope: 'model',
        kind: 'string_list',
        category: 'Model',
        primary: true,
      },
      {
        path: 'default_reasoning_effort',
        scope: 'model',
        kind: 'string',
        category: 'Model',
        primary: true,
      },
      { path: 'context_window', scope: 'model', kind: 'int', category: 'Model', min: 0 },
      { path: 'max_output_tokens', scope: 'model', kind: 'int', category: 'Model', min: 0 },
      { path: 'thinking_param', scope: 'model', kind: 'string', category: 'Model' },
      {
        path: 'parse_reasoning',
        scope: 'model',
        kind: 'bool',
        category: 'Model',
        tristate: true,
      },
      {
        path: 'include_reasoning',
        scope: 'model',
        kind: 'bool',
        category: 'Model',
        tristate: true,
      },
      { path: 'vision_via', scope: 'model', kind: 'string', category: 'Model' },
      { path: 'future_model_knob', scope: 'model', kind: 'string', category: 'Model' },
    ],
    limits,
    effort_suggestions: ['none', 'low', 'medium', 'high', 'xhigh'],
    provider_types: ['vllm'],
    own_loop_types: [],
  };
}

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

describe('models section', () => {
  it('manages effort chips, refuses case-insensitive duplicates and limit overflow, and clears default on chip removal', () => {
    const config: ProxyProviderClientConfig = {
      model: 'CDCK/MoM',
      models: [
        {
          id: 'CDCK/MoM',
          alias: 'qwen-flash-next',
          reasoning_efforts: ['low', 'high'],
          default_reasoning_effort: 'high',
        },
      ],
    };
    const { context, announce } = makeContext();
    const changed = vi.fn();
    const reportInlineError = vi.fn();

    const section = renderModelsSection({
      config,
      schema: makeSchema({ models: 256, reasoning_efforts: 3, headers: 32 }),
      context,
      changed,
      onModelsChanged: vi.fn(),
      onDefaultModelChanged: vi.fn(),
      reportInlineError,
    });
    document.body.append(section.element);

    const addEffort = getByLabelText(section.element, 'Add reasoning effort') as HTMLInputElement;

    // Duplicate (case-insensitive) refused
    fireEvent.input(addEffort, { target: { value: 'HIGH' } });
    fireEvent.keyDown(addEffort, { key: 'Enter' });
    expect(reportInlineError).toHaveBeenCalledWith('Reasoning effort "HIGH" is already listed.');
    expect(announce).toHaveBeenCalledWith('Reasoning effort "HIGH" is already listed.');
    expect((config.models![0] as ProxyProviderClientModelObject).reasoning_efforts).toEqual([
      'low',
      'high',
    ]);

    // Add 3rd effort (at limit)
    fireEvent.input(addEffort, { target: { value: 'xhigh' } });
    fireEvent.keyDown(addEffort, { key: 'Enter' });
    expect((config.models![0] as ProxyProviderClientModelObject).reasoning_efforts).toEqual([
      'low',
      'high',
      'xhigh',
    ]);

    // 4th effort refused (limit 3)
    fireEvent.input(addEffort, { target: { value: 'max' } });
    fireEvent.keyDown(addEffort, { key: 'Enter' });
    expect(reportInlineError).toHaveBeenCalledWith('Up to 3 reasoning efforts per model.');

    // Remove the default chip ("high") -> clears default_reasoning_effort and announces
    fireEvent.click(getByRole(section.element, 'button', { name: 'Remove high' }));
    const entry = config.models![0] as ProxyProviderClientModelObject;
    expect(entry.reasoning_efforts).toEqual(['low', 'xhigh']);
    expect(entry.default_reasoning_effort).toBeUndefined();
    expect(announce).toHaveBeenCalledWith(
      'Removed effort high and cleared default effort for qwen-flash-next.',
    );
  });

  it('keeps untouched string entries as strings, surfaces schema model overrides with provider placeholders, and supports Set as default and two-step Remove', () => {
    const config: ProxyProviderClientConfig = {
      context_window: 200000,
      parse_reasoning: true,
      models: ['plain-string-model', { alias: 'alias-only' }],
    };
    const { context } = makeContext();
    const changed = vi.fn();
    const onDefaultModelChanged = vi.fn();

    const section = renderModelsSection({
      config,
      schema: makeSchema(),
      context,
      changed,
      onModelsChanged: vi.fn(),
      onDefaultModelChanged,
      reportInlineError: vi.fn(),
    });
    document.body.append(section.element);

    // String entry untouched on initial render
    expect(config.models![0]).toBe('plain-string-model');

    // Alias-only row title is alias, ID placeholder reflects alias-only
    const cards = section.element.querySelectorAll<HTMLDetailsElement>('.cc-model');
    expect(cards[1].querySelector('summary')?.textContent).toContain('alias-only');
    expect(cards[1].querySelector<HTMLInputElement>('input[name="id"]')?.placeholder).toBe(
      'Optional when alias is set',
    );

    // Overrides automatically include future_model_knob and show provider placeholders
    const overridesSummary = cards[0].querySelector('.cc-overrides > summary');
    expect(overridesSummary?.textContent).toBe('Model overrides');
    const ctxOverride = getByLabelText(cards[0], 'Context window') as HTMLInputElement;
    expect(ctxOverride.placeholder).toBe('200000');
    const parseOverride = getByLabelText(cards[0], 'Parse reasoning') as HTMLSelectElement;
    expect(parseOverride.options[0].textContent).toBe('Inherit (On)');
    const futureKnob = getByLabelText(cards[0], 'Future model knob') as HTMLInputElement;
    fireEvent.input(futureKnob, { target: { value: 'beta' } });
    expect(overridesSummary?.textContent).toBe('Model overrides · configured');
    expect((config.models![0] as Record<string, unknown>).future_model_knob).toBe('beta');

    // Set as default
    const setDefaultBtn = getByRole(cards[1], 'button', { name: 'Set as default' });
    fireEvent.click(setDefaultBtn);
    expect(config.model).toBe('alias-only');
    expect(onDefaultModelChanged).toHaveBeenCalledWith('alias-only');
    expect(cards[1].querySelector('.cc-default')?.textContent).toBe('Default');

    // Two-step remove confirmation
    const removeBtn = getByRole(cards[0], 'button', { name: 'Remove model' });
    fireEvent.click(removeBtn);
    expect(removeBtn.textContent).toBe('Confirm removal');
    expect(config.models).toHaveLength(2);
    fireEvent.click(removeBtn);
    expect(config.models).toHaveLength(1);
    expect(document.activeElement).toBe(
      getByRole(section.element, 'button', { name: '+ Add model' }),
    );
  });

  it('enforces schema model limit when adding models', () => {
    const config: ProxyProviderClientConfig = { models: ['m1'] };
    const { context, announce } = makeContext();
    const reportInlineError = vi.fn();

    const section = renderModelsSection({
      config,
      schema: makeSchema({ models: 1, reasoning_efforts: 32, headers: 32 }),
      context,
      changed: vi.fn(),
      onModelsChanged: vi.fn(),
      onDefaultModelChanged: vi.fn(),
      reportInlineError,
    });
    document.body.append(section.element);

    fireEvent.click(getByRole(section.element, 'button', { name: '+ Add model' }));
    expect(config.models).toHaveLength(1);
    expect(reportInlineError).toHaveBeenCalledWith('At most 1 models are allowed.');
    expect(announce).toHaveBeenCalledWith('At most 1 models are allowed.');
  });

  it('does not hijack default when typing a new model id or alias char-by-char through existing default', () => {
    const config: ProxyProviderClientConfig = {
      model: 'CDCK/MoM',
      models: [{ id: 'CDCK/MoM', alias: 'qwen-flash-next' }],
    };
    const { context } = makeContext();
    const onDefaultModelChanged = vi.fn();

    const section = renderModelsSection({
      config,
      schema: makeSchema(),
      context,
      changed: vi.fn(),
      onModelsChanged: vi.fn(),
      onDefaultModelChanged,
      reportInlineError: vi.fn(),
    });
    document.body.append(section.element);

    // Add a new model row and type CDCK/MoM-v2 char by char (passing through CDCK/MoM)
    fireEvent.click(getByRole(section.element, 'button', { name: '+ Add model' }));
    const cards = section.element.querySelectorAll<HTMLDetailsElement>('.cc-model');
    const newIdInput = cards[1].querySelector<HTMLInputElement>('input[name="id"]')!;
    fireEvent.focusIn(newIdInput);
    const targetId = 'CDCK/MoM-v2';
    for (let i = 1; i <= targetId.length; i++) {
      fireEvent.input(newIdInput, { target: { value: targetId.slice(0, i) } });
      expect(config.model).toBe('CDCK/MoM');
    }
    fireEvent.focusOut(newIdInput);
    expect(config.model).toBe('CDCK/MoM');
    expect((config.models![1] as ProxyProviderClientModelObject).id).toBe('CDCK/MoM-v2');
    expect(onDefaultModelChanged).not.toHaveBeenCalled();

    // Same check for alias when default matches row 0's alias (synthetic input without focusin)
    config.model = 'qwen-flash-next';
    section.syncDefaultModel();
    const newAliasInput = cards[1].querySelector<HTMLInputElement>('input[name="alias"]')!;
    const targetAlias = 'qwen-flash-next-2';
    for (let i = 1; i <= targetAlias.length; i++) {
      fireEvent.input(newAliasInput, { target: { value: targetAlias.slice(0, i) } });
      expect(config.model).toBe('qwen-flash-next');
    }
    expect((config.models![1] as ProxyProviderClientModelObject).alias).toBe('qwen-flash-next-2');
    expect(onDefaultModelChanged).not.toHaveBeenCalled();

    // Blur and re-focus when duplicate identifier creates ambiguity -> still must not hijack default
    fireEvent.focusIn(newAliasInput);
    fireEvent.input(newAliasInput, { target: { value: 'qwen-flash-next' } });
    fireEvent.focusOut(newAliasInput);
    fireEvent.focusIn(newAliasInput);
    fireEvent.input(newAliasInput, { target: { value: 'qwen-flash-next-3' } });
    expect(config.model).toBe('qwen-flash-next');
    expect(onDefaultModelChanged).not.toHaveBeenCalled();
  });

  it('follows original sole default across edits and transient empty, trims identifiers, and stops if default changes elsewhere', () => {
    const config: ProxyProviderClientConfig = {
      model: 'CDCK/MoM',
      models: [{ id: 'CDCK/MoM', alias: 'qwen-flash-next' }, { id: 'other-model' }],
    };
    const { context } = makeContext();
    const onDefaultModelChanged = vi.fn();

    const section = renderModelsSection({
      config,
      schema: makeSchema(),
      context,
      changed: vi.fn(),
      onModelsChanged: vi.fn(),
      onDefaultModelChanged,
      reportInlineError: vi.fn(),
    });
    document.body.append(section.element);

    const cards = section.element.querySelectorAll<HTMLDetailsElement>('.cc-model');
    const id0 = cards[0].querySelector<HTMLInputElement>('input[name="id"]')!;

    // Backspace all the way to empty, then type replacement with surrounding whitespace
    fireEvent.focusIn(id0);
    fireEvent.input(id0, { target: { value: '' } });
    expect(config.model).toBeUndefined();
    expect(onDefaultModelChanged).toHaveBeenLastCalledWith('');

    fireEvent.input(id0, { target: { value: '  CDCK/MoM-v2  ' } });
    expect((config.models![0] as ProxyProviderClientModelObject).id).toBe('CDCK/MoM-v2');
    expect(config.model).toBe('CDCK/MoM-v2');
    expect(onDefaultModelChanged).toHaveBeenLastCalledWith('CDCK/MoM-v2');
    fireEvent.focusOut(id0);

    // If default is changed elsewhere while transiently empty, do not resume overwriting config.model
    fireEvent.focusIn(id0);
    fireEvent.input(id0, { target: { value: '' } });
    expect(config.model).toBeUndefined();

    config.model = 'other-model';
    section.syncDefaultModel();

    fireEvent.input(id0, { target: { value: 'CDCK/MoM-v3' } });
    expect((config.models![0] as ProxyProviderClientModelObject).id).toBe('CDCK/MoM-v3');
    expect(config.model).toBe('other-model');

    // Original sole alias default also follows and trims
    config.model = 'qwen-flash-next';
    section.syncDefaultModel();
    const alias0 = cards[0].querySelector<HTMLInputElement>('input[name="alias"]')!;
    fireEvent.input(alias0, { target: { value: '' } });
    expect(config.model).toBeUndefined();
    fireEvent.input(alias0, { target: { value: '  qwen-v2  ' } });
    expect((config.models![0] as ProxyProviderClientModelObject).alias).toBe('qwen-v2');
    expect(config.model).toBe('qwen-v2');
  });
});
