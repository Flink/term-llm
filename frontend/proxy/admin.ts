import type { ProxyClient, ProxyImport, ProxyState } from '../src/api/proxy-client';
import { adminKeysView } from './admin-keys';
import { button, card, download, el, field, input, select, submit, type UIContext } from './dom';
import { requestHeaderRulesView } from './request-header-rules';

export function adminView(state: ProxyState, api: ProxyClient, context: UIContext): HTMLElement {
  const readonly = state.mode === 'file';
  const section = el(
    'div',
    card(
      'Admin',
      el('p', 'Manage request headers, transfer configuration and issue admin API keys.'),
    ),
  );
  section.firstElementChild?.classList.add('page-intro');
  section.append(requestHeaderRulesView(state, api, context));
  const keys = adminKeysView(state, api, context);
  const exportButton = button('Download routes.yaml', () => {
    void context.run(async () => {
      download('routes.yaml', await api.exportYAML(), 'text/yaml');
      context.toast('Configuration downloaded. Secret values are not included.', 'success');
    }, exportButton);
  });
  section.append(
    card(
      'Download configuration',
      el('p', 'Export routes, request header rules and secret references for --config.'),
      el(
        'p',
        'This is not a full backup: configuration YAML excludes client grants, secret values, client tokens and passkeys.',
      ),
      exportButton,
    ),
  );
  if (readonly) {
    section.append(el('p', 'Edit that file and use Reload file to apply --config changes.'), keys);
    return section;
  }
  section.append(importView(state, api, context), keys);
  return section;
}

function importView(state: ProxyState, api: ProxyClient, context: UIContext) {
  const mode = select(
    [
      ['merge', 'Merge'],
      ['replace', 'Replace'],
    ],
    'merge',
  );
  const explanation = el('p');
  function explainMode() {
    const replace = mode.value === 'replace';
    explanation.className = replace ? 'warning' : '';
    explanation.textContent = replace
      ? 'Replace removes omitted providers, routes, exchanges, defaults, secret references and money settings. Only header rules are preserved when omitted.'
      : 'Merge adds new entries without changing existing ones. Identical entries are skipped. Conflicts stop the entire import.';
  }
  mode.addEventListener('change', explainMode);
  explainMode();
  const file = input('', 'file');
  file.accept = '.yaml,.yml,application/yaml,text/yaml';
  const fileField = field('YAML file', file, 'Choose a configuration file, up to 1 MiB.');
  const yaml = el('textarea');
  yaml.rows = 6;
  yaml.spellcheck = false;
  const source = select(
    [
      ['file', 'File'],
      ['paste', 'Paste YAML'],
    ],
    'file',
  );
  const pasteField = field('Route configuration YAML', yaml);
  pasteField.hidden = true;
  source.addEventListener('change', () => {
    fileField.hidden = source.value !== 'file';
    pasteField.hidden = source.value !== 'paste';
  });
  const form = el(
    'form',
    field('Import mode', mode),
    explanation,
    field('Import source', source),
    fileField,
    pasteField,
  );
  const result = el('div');
  result.setAttribute('aria-live', 'polite');
  let generation = 0;
  function invalidate() {
    generation++;
    result.replaceChildren();
  }
  for (const control of [mode, source, file, yaml]) {
    control.addEventListener('input', invalidate);
    control.addEventListener('change', invalidate);
  }
  const tokenGuard = () => {
    if (!context.hasProtectedToken?.()) return false;
    context.announce('Save or dismiss the one-time API key token before importing configuration.');
    return true;
  };
  submit(
    form,
    context,
    async () => {
      invalidate();
      if (tokenGuard()) return;
      const current = generation;
      const stale = () => current !== generation || !form.isConnected;
      const replace = mode.value === 'replace';
      let contents: string;
      if (source.value === 'paste') {
        contents = yaml.value;
      } else {
        const selected = file.files?.[0];
        if (!selected) throw new Error('Choose a YAML file, or select Paste YAML.');
        if (selected.size > 1 << 20)
          throw new Error('Configuration files must be 1 MiB or smaller.');
        try {
          contents = await selected.text();
        } catch {
          throw new Error(
            'Could not read the configuration file. Choose it again or paste the YAML instead.',
          );
        }
      }
      if (!contents.trim())
        throw new Error('The configuration is empty. Choose a file or paste configuration YAML.');
      if (new TextEncoder().encode(contents).length > 1 << 20)
        throw new Error('Configuration must be 1 MiB or smaller.');
      if (stale() || tokenGuard()) return;
      const config: ProxyImport = {
        revision: state.revision,
        yaml: contents,
        mode: replace ? 'replace' : 'merge',
      };
      const preview = await api.previewYAML(config);
      if (stale() || tokenGuard()) return;
      const { added, changed, removed, grants_lost, token } = preview;
      if (!added.length && !changed.length && !removed.length && !grants_lost.length) {
        result.append(el('p', 'No changes to apply.'));
        return;
      }
      const summary = el(
        'p',
        `${added.length} added · ${changed.length} changed · ${removed.length} removed`,
      );
      summary.className =
        changed.length || removed.length || grants_lost.length ? 'warning' : 'preview';
      result.append(summary);
      function group(title: string, names: string[], danger = false) {
        if (!names.length) return;
        const heading = el('h3', title);
        if (danger) heading.className = 'danger';
        result.append(heading, el('ul', ...names.map((name) => el('li', name))));
      }
      group('Added', added);
      group('Changed', changed);
      group(
        'Route destinations and credentials',
        preview.destinations,
        replace && changed.length > 0,
      );
      group('Removed', removed, true);
      group('Any client approvals for these routes will be removed', grants_lost, true);
      const confirmation = input();
      let backupRequested = false;
      const confirmed = () => !replace || (backupRequested && confirmation.value === 'REPLACE');
      const apply = button(replace ? 'Apply replacement' : 'Apply merge', () => {
        void context.run(async () => {
          if (stale() || !confirmed() || tokenGuard()) return;
          await api.importYAML(config, token, replace ? 'REPLACE' : undefined);
          invalidate();
          if (context.hasProtectedToken?.()) {
            context.announce(
              'Configuration imported. Save or dismiss the one-time API key token to refresh state and review client grants.',
            );
            return;
          }
          await context.refresh();
          context.announce('Configuration imported. Review client grants.');
        }, form);
      });
      apply.className = replace ? 'danger' : 'primary';
      if (replace) {
        // A browser can cancel or block a save even after the export succeeded.
        // Give the operator a chance to check the file before confirming.
        confirmation.disabled = true;
        const backup = button('Download backup', () => {
          void context.run(async () => {
            if (stale() || tokenGuard()) return;
            const contents = await api.exportYAML();
            if (stale() || tokenGuard()) return;
            download('routes-before-replace.yaml', contents, 'text/yaml');
            backupRequested = true;
            confirmation.disabled = false;
          }, form);
        });
        result.append(
          el(
            'p',
            'Non-relay routes with unchanged names keep client approvals, even if their upstream changes. Requests already dispatched may continue.',
          ),
          el(
            'p',
            'Download routes-before-replace.yaml and verify it was saved before confirming. This backup excludes client grants, secret values, client tokens and passkeys.',
          ),
          backup,
          field('Type REPLACE to confirm', confirmation),
        );
        apply.disabled = true;
        confirmation.addEventListener('input', () => {
          apply.disabled = !confirmed();
        });
      }
      result.append(apply);
    },
    'Preview import',
  );
  form.append(result);
  return card('Import configuration', form);
}
