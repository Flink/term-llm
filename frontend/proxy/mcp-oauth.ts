import {
  ProxyAPIError,
  type ProxyClient,
  type ProxyMCPPending,
  type ProxyMCPServer,
  type ProxyState,
} from '../src/api/proxy-client';
import { clientLabel, duplicateSuffixes } from './client-list';
import { actions, button, el, field, input, submit, type UIContext } from './dom';
import { factRow, mcpIssuerHost, mcpNotice } from './mcp-setup';

interface MCPSessionMemory {
  notices: Map<string, string>;
  previouslyApproved: Map<string, string[]>;
  rotatedInRepair: Set<string>;
  authURL?: { id: string; version: number; url: string; popupBlocked: boolean };
  pending?: ProxyMCPPending;
  conflictFor?: { id: string; message: string };
}

const sessionMemory = new WeakMap<object, MCPSessionMemory>();

function scopeKey(context: UIContext): object {
  return context.sessionScope ?? context;
}

function memoryFor(context: UIContext): MCPSessionMemory {
  const key = scopeKey(context);
  let store = sessionMemory.get(key);
  if (!store) {
    store = {
      notices: new Map(),
      previouslyApproved: new Map(),
      rotatedInRepair: new Set(),
    };
    sessionMemory.set(key, store);
  }
  return store;
}

export function clearMCPSessionMemory(scope: object): void {
  sessionMemory.delete(scope);
}

export function getMCPNotice(context: UIContext, serverID: string): string | undefined {
  return memoryFor(context).notices.get(serverID);
}

export function setMCPNotice(context: UIContext, serverID: string, message?: string): void {
  const store = memoryFor(context);
  if (message) store.notices.set(serverID, message);
  else store.notices.delete(serverID);
}

export function getMCPPreviouslyApproved(context: UIContext, serverID: string): string[] {
  return memoryFor(context).previouslyApproved.get(serverID) ?? [];
}

export function setMCPPreviouslyApproved(
  context: UIContext,
  serverID: string,
  callerIDs: string[],
): void {
  const store = memoryFor(context);
  if (callerIDs.length) store.previouslyApproved.set(serverID, [...callerIDs]);
  else store.previouslyApproved.delete(serverID);
}

export function clearMCPPreviouslyApprovedCaller(
  context: UIContext,
  serverID: string,
  callerID: string,
): void {
  const store = memoryFor(context);
  const current = store.previouslyApproved.get(serverID);
  if (!current) return;
  const next = current.filter((id) => id !== callerID);
  if (next.length) store.previouslyApproved.set(serverID, next);
  else store.previouslyApproved.delete(serverID);
}

export function isMCPRotatedInRepair(context: UIContext, serverID: string): boolean {
  return memoryFor(context).rotatedInRepair.has(serverID);
}

export function setMCPRotatedInRepair(
  context: UIContext,
  serverID: string,
  rotated: boolean,
): void {
  const store = memoryFor(context);
  if (rotated) store.rotatedInRepair.add(serverID);
  else store.rotatedInRepair.delete(serverID);
}

export function getMCPPendingState(context: UIContext): ProxyMCPPending | undefined {
  return memoryFor(context).pending;
}

export function setMCPPendingState(context: UIContext, pending?: ProxyMCPPending): void {
  const store = memoryFor(context);
  store.pending = pending && pending.status !== 'none' ? pending : undefined;
  if (!store.pending || store.pending.status !== 'waiting') {
    store.authURL = undefined;
  }
}

export function getMCPAuthURL(
  context: UIContext,
  server: Pick<ProxyMCPServer, 'id' | 'version'>,
): { url: string; popupBlocked: boolean } | undefined {
  const saved = memoryFor(context).authURL;
  if (!saved || saved.id !== server.id || saved.version !== server.version) return undefined;
  return { url: saved.url, popupBlocked: saved.popupBlocked };
}

export function setMCPAuthURL(
  context: UIContext,
  server: Pick<ProxyMCPServer, 'id' | 'version'>,
  url: string,
  popupBlocked: boolean,
): void {
  memoryFor(context).authURL = { id: server.id, version: server.version, url, popupBlocked };
}

export function getMCPConflict(
  context: UIContext,
  serverID: string,
): { id: string; message: string } | undefined {
  const conflict = memoryFor(context).conflictFor;
  return conflict?.id === serverID ? conflict : undefined;
}

export function setMCPConflict(
  context: UIContext,
  conflict?: { id: string; message: string },
): void {
  memoryFor(context).conflictFor = conflict;
}

/**
 * Validates an authorization destination returned by mcp/start before opening a
 * popup or link: requires HTTPS, no embedded credentials, and the exact same
 * origin and pathname as the server's pinned authorization_endpoint.
 */
export function safeAuthorizationURL(
  raw: string,
  authorizationEndpoint: string,
): string | undefined {
  let parsed: URL;
  let expected: URL;
  try {
    parsed = new URL(raw);
    expected = new URL(authorizationEndpoint);
  } catch {
    return undefined;
  }
  if (parsed.protocol !== 'https:' || expected.protocol !== 'https:') return undefined;
  if (parsed.username || parsed.password || expected.username || expected.password)
    return undefined;
  if (parsed.origin !== expected.origin || parsed.pathname !== expected.pathname) return undefined;
  return parsed.href;
}

export interface MCPPendingPoller {
  checkNow: () => Promise<ProxyMCPPending | undefined>;
  startPolling: () => void;
  stopPolling: () => void;
  dispose: () => void;
}

const POLL_INTERVAL_MS = 1500;
const MAX_TRANSIENT_FAILURES = 3;

function isTransientPollError(error: unknown): boolean {
  return (
    !(error instanceof ProxyAPIError) ||
    error.status === 408 ||
    error.status === 429 ||
    error.status >= 500
  );
}

/**
 * Polls GET /_proxy/api/mcp/pending only while mounted and visible; always
 * cleans up on stop. onFailure reports an active poll that gave up, so the
 * view never silently stops tracking a sign-in.
 */
export function createMCPPendingPoller(
  api: ProxyClient,
  context: UIContext,
  isConnected: () => boolean,
  onUpdate: (pending: ProxyMCPPending) => void,
  onFailure?: (error: unknown) => void,
): MCPPendingPoller {
  let timer: number | undefined;
  let controller: AbortController | undefined;
  let active = false;
  let stopped = false;
  let failures = 0;

  function clearTimer() {
    if (timer !== undefined) {
      window.clearTimeout(timer);
      timer = undefined;
    }
  }

  function abortInFlight() {
    controller?.abort();
    controller = undefined;
  }

  function schedule() {
    clearTimer();
    if (stopped || !active || !isConnected() || document.hidden) return;
    timer = window.setTimeout(() => {
      timer = undefined;
      void pollOnce(true);
    }, POLL_INTERVAL_MS);
  }

  async function pollOnce(fromTimer: boolean): Promise<ProxyMCPPending | undefined> {
    if (stopped || !isConnected()) {
      dispose();
      return undefined;
    }
    if (fromTimer && document.hidden) return undefined;
    abortInFlight();
    const requestController = new AbortController();
    controller = requestController;
    try {
      const result = await api.mcpPending(requestController.signal);
      if (stopped || requestController.signal.aborted || !isConnected()) return undefined;
      failures = 0;
      onUpdate(result);
      if (result.status === 'waiting') {
        active = true;
        schedule();
      } else {
        active = false;
        clearTimer();
      }
      return result;
    } catch (error) {
      if (stopped || requestController.signal.aborted || !isConnected()) return undefined;
      if (error instanceof ProxyAPIError && error.status === 401) {
        dispose();
        await context.run(() => {
          throw error;
        });
        return undefined;
      }
      if (active && failures < MAX_TRANSIENT_FAILURES && isTransientPollError(error)) {
        failures++;
        schedule();
        return undefined;
      }
      const wasActive = active;
      active = false;
      clearTimer();
      if (wasActive) onFailure?.(error);
      return undefined;
    } finally {
      if (controller === requestController) controller = undefined;
    }
  }

  const onVisibilityChange = () => {
    if (stopped || !active) return;
    if (document.hidden) {
      clearTimer();
      abortInFlight();
    } else if (isConnected()) {
      void pollOnce(false);
    }
  };
  document.addEventListener('visibilitychange', onVisibilityChange);
  // Returning from the sign-in popup focuses this window, which may not
  // change visibility (side-by-side windows): check at once, not on the timer.
  const onFocus = () => {
    if (!stopped && active && !document.hidden && isConnected()) void pollOnce(false);
  };
  window.addEventListener('focus', onFocus);

  function startPolling() {
    if (stopped) return;
    active = true;
    failures = 0;
    schedule();
  }

  function stopPolling() {
    active = false;
    clearTimer();
    abortInFlight();
  }

  function dispose() {
    stopped = true;
    stopPolling();
    document.removeEventListener('visibilitychange', onVisibilityChange);
    window.removeEventListener('focus', onFocus);
  }

  return {
    checkNow: () => pollOnce(false),
    startPolling,
    stopPolling,
    dispose,
  };
}

export async function startMCPSignIn(
  server: ProxyMCPServer,
  api: ProxyClient,
  context: UIContext,
  onStarted: () => void,
): Promise<void> {
  if (context.hasProtectedToken?.()) {
    context.announce('Finish saving or dismissing the one-time token before starting sign-in.');
    return;
  }
  setMCPNotice(context, server.id, undefined);
  setMCPConflict(context, undefined);
  const started = await api.mcpStart(server.id, server.version);
  const nextVersion = typeof started.version === 'number' ? started.version : server.version;
  server.version = nextVersion;
  const destination = safeAuthorizationURL(
    started.authorization_url,
    server.authorization_endpoint,
  );
  if (!destination) {
    try {
      await api.mcpCancel(server.id, nextVersion);
    } catch {
      // Best-effort cancel if destination failed validation.
    }
    throw new Error('Bridge returned an unexpected OAuth authorization URL.');
  }
  const popup = window.open(destination, 'bridge_mcp_oauth', 'popup=yes,width=600,height=740');
  if (popup) popup.opener = null;
  const popupBlocked = !popup || popup.closed;
  setMCPAuthURL(context, { id: server.id, version: nextVersion }, destination, popupBlocked);
  setMCPPendingState(context, {
    status: 'waiting',
    id: server.id,
    version: nextVersion,
  });
  onStarted();
}

export interface MCPOAuthPanelOptions {
  server: ProxyMCPServer;
  state: ProxyState;
  api: ProxyClient;
  context: UIContext;
  pending?: ProxyMCPPending;
  onChanged: () => void;
}

function approvedCallerNames(server: ProxyMCPServer, state: ProxyState): string {
  const suffixes = duplicateSuffixes(state.callers);
  const names = server.approved
    .map((id) => state.callers.find((caller) => caller.id === id && !caller.revoked))
    .filter((caller): caller is NonNullable<typeof caller> => !!caller)
    .map((caller) => clientLabel(caller, suffixes));
  return names.join(', ');
}

function clientCountLabel(count: number): string {
  return `${count} ${count === 1 ? 'client' : 'clients'}`;
}

/**
 * Renders the active OAuth Waiting, Review, or Conflict panel for `server`,
 * or returns undefined if there is no pending attempt for this server.
 */
export function mcpOAuthPanel(options: MCPOAuthPanelOptions): HTMLElement | undefined {
  const { server, state, api, context, pending, onChanged } = options;
  const issuerHost = mcpIssuerHost(server.authorization_endpoint || server.issuer);

  const conflict = getMCPConflict(context, server.id);
  if (conflict) {
    const reload = button('Reload connection', () => {
      void context.run(async () => {
        setMCPConflict(context, undefined);
        setMCPPendingState(context, undefined);
        await context.refresh(`mcp:${server.id}`);
      }, reload);
    });
    reload.className = 'primary';
    const box = el(
      'section',
      el('h3', 'Connection changed'),
      mcpNotice('warn', el('p', conflict.message)),
      actions(reload),
    );
    box.className = 'mcp-oauth-panel';
    box.setAttribute('aria-label', 'Sign-in conflict');
    return box;
  }

  if (!pending || pending.status === 'none' || pending.id !== server.id) {
    return undefined;
  }

  if (pending.status === 'waiting') {
    const auth = getMCPAuthURL(context, server);
    const parts: HTMLElement[] = [
      el('h3', `Waiting for ${issuerHost}`),
      el(
        'p',
        `Choose an account and grant access on ${issuerHost}. Return in this browser to review the sign-in before it goes live.`,
      ),
    ];
    if (server.account) {
      parts.push(
        mcpNotice(
          'info',
          el(
            'p',
            `Only confirmation replaces the sign-in and clears approvals for ${clientCountLabel(server.approved.length)} on Bridge. The provider may independently revoke the old sign-in.`,
          ),
        ),
      );
    }
    if (auth) {
      const sameTab = el('a', 'Continue in this browser');
      sameTab.href = auth.url;
      sameTab.className = 'mcp-same-tab-link';
      const hint = el('p', auth.popupBlocked ? 'Popup blocked. ' : 'Popup blocked? ', sameTab, '.');
      hint.className = 'mcp-same-tab-note';
      parts.push(hint);
    } else {
      parts.push(
        el(
          'p',
          'A sign-in attempt is active in this browser. Complete it in the sign-in window or cancel below to start again.',
        ),
      );
    }
    const cancelVersion = pending.version ?? server.version;
    const cancelButton = button('Cancel sign-in', () => {
      void context.run(async () => {
        try {
          await api.mcpCancel(server.id, cancelVersion);
        } finally {
          setMCPPendingState(context, undefined);
        }
        setMCPNotice(context, server.id, 'Sign-in cancelled. No changes were made.');
        onChanged();
      }, cancelButton);
    });
    parts.push(actions(cancelButton));
    const box = el('section', ...parts);
    box.className = 'mcp-oauth-panel';
    box.setAttribute('aria-label', 'Sign-in in progress');
    return box;
  }

  if (pending.status === 'review') {
    if (pending.version !== undefined && pending.version !== server.version) {
      const reload = button('Reload connection', () => {
        void context.run(async () => {
          try {
            await api.mcpCancel(server.id, server.version);
          } catch {
            // Candidate may already be discarded on conflict.
          }
          setMCPPendingState(context, undefined);
          await context.refresh(`mcp:${server.id}`);
        }, reload);
      });
      reload.className = 'primary';
      const box = el(
        'section',
        el('h3', 'Connection changed'),
        mcpNotice(
          'warn',
          el(
            'p',
            'This server changed while you were signing in. Bridge kept the current connection. Reload before signing in again.',
          ),
        ),
        actions(reload),
      );
      box.className = 'mcp-oauth-panel';
      box.setAttribute('aria-label', 'Sign-in conflict');
      return box;
    }

    const replacing = Boolean(server.account);
    const affectedNames = approvedCallerNames(server, state);
    const accountInput = input('');
    accountInput.maxLength = 65;
    accountInput.placeholder = 'e.g. Sam · Team workspace';
    accountInput.autocomplete = 'off';
    accountInput.required = true;

    const errorLine = el('p');
    errorLine.className = 'mcp-inline-error';
    errorLine.setAttribute('role', 'alert');

    const form = el('form');
    form.className = 'mcp-review-form';
    form.noValidate = true;

    form.append(
      el('h3', replacing ? 'Replace the current sign-in?' : 'Review your sign-in'),
      mcpNotice(
        'warn',
        el(
          'p',
          el('strong', 'Account unverified. '),
          `Continue only if you chose the intended ${issuerHost} account.`,
        ),
      ),
    );

    if (replacing) {
      const facts = el(
        'dl',
        factRow('Current label', server.account),
        factRow('Losing access', affectedNames || 'No clients approved'),
      );
      facts.className = 'mcp-facts';
      form.append(facts);
    }

    form.append(
      field('Label for this sign-in', accountInput, 'Your reference only, not proof of identity.'),
      el(
        'p',
        pending.scope
          ? `Reported scopes: ${pending.scope}`
          : `Scopes not reported. Check them at ${issuerHost}.`,
      ),
      replacing
        ? mcpNotice(
            'warn',
            el(
              'p',
              el('strong', `${clientCountLabel(server.approved.length)} will lose access. `),
              'Reapprove each client individually, even for the same account.',
            ),
          )
        : mcpNotice('info', el('p', 'No client gets access until you explicitly approve it.')),
      errorLine,
    );

    const reviewVersion = pending.version ?? server.version;
    const discard = button('Discard', () => {
      if (
        !window.confirm(
          `Discard this sign-in? It will not be used by Bridge. ${issuerHost} may still list this app as authorized.`,
        )
      )
        return;
      void context.run(async () => {
        await api.mcpCancel(server.id, reviewVersion);
        setMCPPendingState(context, undefined);
        setMCPNotice(
          context,
          server.id,
          `Sign-in discarded on Bridge. ${issuerHost} may still list the app as authorized.`,
        );
        onChanged();
      }, discard);
    });

    const confirmButton = submit(
      form,
      context,
      async () => {
        errorLine.textContent = '';
        const label = accountInput.value.trim();
        if (!label) {
          errorLine.textContent = 'Enter a label so you can recognize this sign-in.';
          accountInput.focus();
          return;
        }
        const hadApproved = [...server.approved];
        try {
          await api.mcpConfirm(server.id, reviewVersion, label);
        } catch (error) {
          if (error instanceof ProxyAPIError && error.status === 409) {
            setMCPPendingState(context, undefined);
            setMCPConflict(context, {
              id: server.id,
              message:
                error.message ||
                'Approvals or server state changed while you were reviewing. Bridge discarded the pending sign-in and kept the current connection. Reload before signing in again.',
            });
            onChanged();
            return;
          }
          errorLine.textContent =
            error instanceof Error ? error.message : 'Could not activate this sign-in.';
          throw error;
        }
        setMCPPendingState(context, undefined);
        setMCPNotice(context, server.id, undefined);
        setMCPConflict(context, undefined);
        if (hadApproved.length) {
          setMCPPreviouslyApproved(context, server.id, hadApproved);
        }
        const targetTab = server.paused ? 'settings' : 'access';
        await context.refresh(`mcp:${server.id}:${targetTab}`);
        const message = hadApproved.length
          ? 'Sign-in replaced. Previous approvals cleared.'
          : 'Sign-in saved. No clients approved.';
        context.announce(message);
        context.toast(message, 'success');
      },
      replacing ? 'Replace and clear approvals' : 'Use this sign-in',
    );
    if (replacing) confirmButton.className = 'danger';

    form.append(actions(discard, confirmButton));
    const box = el('section', form);
    box.className = 'mcp-oauth-panel';
    box.setAttribute('aria-label', 'Review pending sign-in');
    return box;
  }

  return undefined;
}
