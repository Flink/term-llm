import type {
  ProxyProviderClientConfig,
  ProxyProviderClientModelObject,
  ProxyValidatedProviderConfig,
} from '../src/api/proxy-client';
import { hasStallGuardConfig } from './client-config-draft';
import { button, el, field, select } from './dom';

export interface ClientConfigPreviewOptions {
  result: ProxyValidatedProviderConfig;
  onBack: () => void;
}

interface PreviewEntry {
  model: ProxyProviderClientModelObject;
  label: string;
}

function modelLabel(entry: ProxyProviderClientModelObject): string {
  return entry.alias?.trim() || entry.id?.trim() || 'Automatic';
}

function buildPreviewEntries(cfg: ProxyProviderClientConfig): {
  entries: PreviewEntry[];
  defaultIndex: number;
} {
  const models = (cfg.models ?? []).map((entry) =>
    typeof entry === 'string' ? { id: entry } : entry,
  );
  const defaultModel = cfg.model?.trim();
  if (!models.length && defaultModel) {
    return {
      entries: [{ model: { id: defaultModel }, label: defaultModel }],
      defaultIndex: 0,
    };
  }
  const entries = models.map((model) => ({ model, label: modelLabel(model) }));
  if (!defaultModel) {
    return { entries, defaultIndex: 0 };
  }
  const matchedIndex = models.findIndex(
    (entry) => entry.id?.trim() === defaultModel || entry.alias?.trim() === defaultModel,
  );
  if (matchedIndex >= 0) {
    return { entries, defaultIndex: matchedIndex };
  }
  // Keep an unlisted default model visible and preselected instead of selecting an unrelated row.
  return {
    entries: [{ model: { id: defaultModel }, label: `${defaultModel} (default)` }, ...entries],
    defaultIndex: 0,
  };
}

function headerNoteText(headerCount: number): string {
  if (!headerCount) return 'No upstream headers configured.';
  return `${headerCount} upstream ${headerCount === 1 ? 'header stays' : 'headers stay'} on the proxy. Only the settings below reach the client.`;
}

function formatLimit(value?: number): string {
  return value && value > 0 ? value.toLocaleString('en-US') : 'Auto';
}

export function clientConfigPreview(opts: ClientConfigPreviewOptions): HTMLElement {
  const { result, onBack } = opts;
  const headerCount = Object.keys(result.config?.headers ?? {}).length;

  const back = button('Back to editor', onBack);
  const headButtons = el('div', back);
  headButtons.className = 'cc-head-buttons';

  const head = el('div', el('h3', 'Client preview'), headButtons);
  head.className = 'provider-section-header cc-head';

  const intro = el('p', 'What an approved client receives before applying local settings.');
  intro.className = 'provider-note';

  const root = el('div', head, intro);
  root.className = 'cc-preview';

  const advertised = result.advertised;
  const advertisedYAML = result.advertised_yaml.trim();
  if (!advertised || !advertisedYAML) {
    const empty = el('p', 'Clients receive no settings for this provider.');
    empty.className = 'cc-preview-empty';
    root.append(empty);
    if (headerCount > 0) {
      const note = el(
        'p',
        `${headerCount} upstream ${headerCount === 1 ? 'header stays' : 'headers stay'} on the proxy.`,
      );
      note.className = 'provider-note';
      root.append(note);
    }
    return root;
  }

  const { entries, defaultIndex } = buildPreviewEntries(advertised);
  const picker = entries.length
    ? select(
        entries.map((entry, index) => [String(index), entry.label]),
        String(defaultIndex),
      )
    : select([['', 'Automatic']], '');
  picker.disabled = !entries.length;

  const effort = el('select');
  const routing = el('div');
  routing.className = 'cc-preview-routing';

  const syncSelected = () => {
    const selected = entries.length ? entries[Number(picker.value)]?.model : undefined;
    const efforts = selected?.reasoning_efforts ?? [];
    if (efforts.length) {
      const defaultEffort = selected?.default_reasoning_effort?.trim().toLowerCase();
      const matched = defaultEffort
        ? efforts.find((value) => value.trim().toLowerCase() === defaultEffort)
        : undefined;
      const options: HTMLOptionElement[] = [];
      if (!matched) {
        const unset = el('option', 'Provider default');
        unset.value = '';
        options.push(unset);
      }
      for (const value of efforts) {
        const option = el('option', value);
        option.value = value;
        options.push(option);
      }
      effort.replaceChildren(...options);
      effort.disabled = false;
      effort.value = matched ?? '';
    } else {
      const option = el('option', 'Provider default');
      option.value = '';
      effort.replaceChildren(option);
      effort.value = '';
      effort.disabled = true;
    }

    const modelID =
      selected?.id?.trim() || selected?.alias?.trim() || advertised.model?.trim() || 'Automatic';
    const contextWindow = selected?.context_window ?? advertised.context_window;
    const maxOutput = selected?.max_output_tokens ?? advertised.max_output_tokens;
    routing.replaceChildren(
      el('span', 'Model ID ', el('code', modelID)),
      el('span', 'Context ', el('b', formatLimit(contextWindow))),
      el('span', 'Max output ', el('b', formatLimit(maxOutput))),
    );
  };

  picker.addEventListener('change', syncSelected);
  syncSelected();

  const example = el('div', field('Model picker', picker), field('Reasoning effort', effort));
  example.className = 'cc-preview-pair';
  root.append(example, routing);

  if (hasStallGuardConfig(advertised) || hasStallGuardConfig(result.config)) {
    const guardNote = el(
      'p',
      'Only clients that advertise stall guard support receive these settings. Restart running clients to refresh discovery.',
    );
    guardNote.className = 'cc-preview-note';
    root.append(guardNote);
  }

  const headerNote = el('p', headerNoteText(headerCount));
  headerNote.className = 'provider-note';

  const payload = el(
    'div',
    el('h4', 'Discovery payload'),
    headerNote,
    el('pre', el('code', result.advertised_yaml)),
  );
  payload.className = 'cc-preview-discovery';
  root.append(payload);

  return root;
}
