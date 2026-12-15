import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, getByLabelText, getByRole } from '@testing-library/preact';
import type { ProxyValidatedProviderConfig } from '../src/api/proxy-client';
import { clientConfigPreview } from './client-config-preview';

afterEach(() => {
  document.body.innerHTML = '';
});

const cdckFixtureResult: ProxyValidatedProviderConfig = {
  config: {
    type: 'vllm',
    model: 'CDCK/MoM',
    models: [
      {
        id: 'CDCK/MoM',
        alias: 'qwen-flash-next',
        reasoning_efforts: ['none', 'low', 'medium', 'xhigh'],
        default_reasoning_effort: 'xhigh',
      },
    ],
    context_window: 300000,
    max_output_tokens: 30000,
    vllm_thinking_param: 'enable_thinking',
    headers: { 'X-Discourse-AI-Site': 'sam' },
  },
  config_yaml: 'type: vllm\nmodel: CDCK/MoM\nheaders:\n  X-Discourse-AI-Site: sam',
  advertised: {
    type: 'vllm',
    model: 'CDCK/MoM',
    models: [
      {
        id: 'CDCK/MoM',
        alias: 'qwen-flash-next',
        reasoning_efforts: ['none', 'low', 'medium', 'xhigh'],
        default_reasoning_effort: 'xhigh',
      },
    ],
    context_window: 300000,
    max_output_tokens: 30000,
    vllm_thinking_param: 'enable_thinking',
  },
  advertised_yaml: [
    'type: vllm',
    'model: CDCK/MoM',
    'models:',
    '  - id: CDCK/MoM',
    '    alias: qwen-flash-next',
    '    reasoning_efforts:',
    '      - none',
    '      - low',
    '      - medium',
    '      - xhigh',
    '    default_reasoning_effort: xhigh',
    'context_window: 300000',
    'max_output_tokens: 30000',
    'vllm_thinking_param: enable_thinking',
  ].join('\n'),
};

describe('client-config-preview', () => {
  it('renders CDCK/MoM fixture with alias, default effort, limits, and no headers in payload', () => {
    const onBack = vi.fn();
    const view = clientConfigPreview({ result: cdckFixtureResult, onBack });
    document.body.append(view);

    const picker = getByLabelText(view, 'Model picker') as HTMLSelectElement;
    expect(picker.options[picker.selectedIndex].textContent).toBe('qwen-flash-next');

    const effort = getByLabelText(view, 'Reasoning effort') as HTMLSelectElement;
    expect(effort.disabled).toBe(false);
    expect([...effort.options].map((opt) => opt.textContent)).toEqual([
      'none',
      'low',
      'medium',
      'xhigh',
    ]);
    expect(effort.value).toBe('xhigh');

    expect(view.textContent).toContain('Model ID CDCK/MoM');
    expect(view.textContent).toContain('Context 300,000');
    expect(view.textContent).toContain('Max output 30,000');
    expect(view.textContent).toContain('1 upstream header stays on the proxy.');

    const payload = view.querySelector('pre code')?.textContent ?? '';
    expect(payload).not.toContain('headers:');
    expect(payload).not.toContain('X-Discourse-AI-Site');
    expect(payload).toContain('alias: qwen-flash-next');

    fireEvent.click(getByRole(view, 'button', { name: 'Back to editor' }));
    expect(onBack).toHaveBeenCalledTimes(1);
  });

  it('does not invent a default effort when none is configured and updates limits on model switch', () => {
    const result: ProxyValidatedProviderConfig = {
      config: {
        type: 'openai',
        model: 'alpha',
        context_window: 128000,
        models: [
          {
            id: 'alpha',
            reasoning_efforts: ['low', 'high'],
          },
          {
            id: 'beta',
            context_window: 64000,
            max_output_tokens: 8000,
          },
        ],
      },
      config_yaml: 'type: openai',
      advertised: {
        type: 'openai',
        model: 'alpha',
        context_window: 128000,
        models: [
          {
            id: 'alpha',
            reasoning_efforts: ['low', 'high'],
          },
          {
            id: 'beta',
            context_window: 64000,
            max_output_tokens: 8000,
          },
        ],
      },
      advertised_yaml: 'type: openai\nmodel: alpha',
    };

    const view = clientConfigPreview({ result, onBack: vi.fn() });
    document.body.append(view);

    const effort = getByLabelText(view, 'Reasoning effort') as HTMLSelectElement;
    expect(effort.disabled).toBe(false);
    expect(effort.value).toBe('');
    expect(effort.options[effort.selectedIndex].textContent).toBe('Provider default');
    expect([...effort.options].map((opt) => opt.textContent)).toEqual([
      'Provider default',
      'low',
      'high',
    ]);
    expect(view.textContent).toContain('Context 128,000');
    expect(view.textContent).toContain('Max output Auto');

    const picker = getByLabelText(view, 'Model picker') as HTMLSelectElement;
    fireEvent.change(picker, { target: { value: '1' } });
    expect(effort.disabled).toBe(true);
    expect(effort.options[0].textContent).toBe('Provider default');
    expect(view.textContent).toContain('Model ID beta');
    expect(view.textContent).toContain('Context 64,000');
    expect(view.textContent).toContain('Max output 8,000');
  });

  it('handles zero-model defaults and unlisted default models without picking an unrelated row', () => {
    const zeroModels = clientConfigPreview({
      result: {
        config: { type: 'vllm', model: 'solo-model' },
        config_yaml: 'type: vllm\nmodel: solo-model',
        advertised: { type: 'vllm', model: 'solo-model' },
        advertised_yaml: 'type: vllm\nmodel: solo-model',
      },
      onBack: vi.fn(),
    });
    const soloPicker = getByLabelText(zeroModels, 'Model picker') as HTMLSelectElement;
    expect(soloPicker.options[soloPicker.selectedIndex].textContent).toBe('solo-model');

    const unlistedDefault = clientConfigPreview({
      result: {
        config: { type: 'vllm', model: 'custom-default', models: [{ id: 'other-model' }] },
        config_yaml: 'type: vllm\nmodel: custom-default',
        advertised: { type: 'vllm', model: 'custom-default', models: [{ id: 'other-model' }] },
        advertised_yaml: 'type: vllm\nmodel: custom-default',
      },
      onBack: vi.fn(),
    });
    const unlistedPicker = getByLabelText(unlistedDefault, 'Model picker') as HTMLSelectElement;
    expect(unlistedPicker.options[unlistedPicker.selectedIndex].textContent).toBe(
      'custom-default (default)',
    );
    expect(unlistedDefault.textContent).toContain('Model ID custom-default');
  });

  it('shows empty notice for headers-only configs and capability notice for stall guard', () => {
    const headersOnly = clientConfigPreview({
      result: {
        config: { headers: { 'X-Site': 'a', 'X-Env': 'b' } },
        config_yaml: 'headers:\n  X-Env: b\n  X-Site: a',
        advertised: null,
        advertised_yaml: '',
      },
      onBack: vi.fn(),
    });
    expect(headersOnly.textContent).toContain('Clients receive no settings for this provider.');
    expect(headersOnly.textContent).toContain('2 upstream headers stay on the proxy.');
    expect(headersOnly.querySelector('pre')).toBeNull();

    const withGuard = clientConfigPreview({
      result: {
        config: { type: 'vllm', stall_guard: { enabled: true, shadow: true } },
        config_yaml: 'type: vllm\nstall_guard:\n  enabled: true\n  shadow: true',
        advertised: { type: 'vllm', stall_guard: { enabled: true, shadow: true } },
        advertised_yaml: 'type: vllm\nstall_guard:\n  enabled: true\n  shadow: true',
      },
      onBack: vi.fn(),
    });
    expect(withGuard.textContent).toContain(
      'Only clients that advertise stall guard support receive these settings. Restart running clients to refresh discovery.',
    );
  });
});
