import './credentials.css';
import type { ProxyClient, ProxyState } from '../src/api/proxy-client';
import { button, el, type UIContext } from './dom';
import { exchangesView } from './exchanges';
import { secretsView } from './security';

export type CredentialsSection = 'secrets' | 'exchanges';

export function credentialsView(
  section: CredentialsSection,
  state: ProxyState,
  api: ProxyClient,
  context: UIContext,
  focusKey?: string,
): HTMLElement {
  const switcher = el('nav');
  switcher.className = 'cred-switch';
  switcher.setAttribute('aria-label', 'Credentials');
  for (const [id, label, target] of [
    ['secrets', 'Secrets', 'Secrets'],
    ['exchanges', 'Exchanges', 'Exchanges'],
  ] as const) {
    const item = button(label, () => context.navigate(target));
    if (section === id) item.setAttribute('aria-current', 'page');
    switcher.append(item);
  }
  const child =
    section === 'exchanges'
      ? exchangesView(state, api, context, focusKey)
      : secretsView(state, api, context);
  const introActions = child.querySelector('.providers-intro-actions');
  if (introActions) {
    introActions.prepend(switcher);
    const view = el('div', child);
    view.className = 'credentials-view';
    return view;
  }
  const bar = el('div', switcher);
  bar.className = 'credentials-bar';
  const view = el('div', bar, child);
  view.className = 'credentials-view';
  return view;
}
