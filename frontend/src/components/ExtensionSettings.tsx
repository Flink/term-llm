import { reloadExtensions, saveExtensions } from '../api/extension-settings';
import { Icon } from './Icon';
import '../styles/features/extensions.css';
import { useEffect, useMemo, useState } from 'preact/hooks';
import { useStore } from '../app/context';
import {
  extensionRuntime,
  exitExtensionRecovery,
  recoveryURL,
  type ExtensionStatus,
  type WebExtension,
} from '../stores/extension-runtime';
import { errorMessage } from '../domain/text';
import {
  ExtensionInstallForm,
  ExtensionPlanReview,
  permissionKinds,
  permissionLabels,
  shortCommit,
} from './ExtensionInstall';
import type { ExtensionPlan } from '../stores/extension-runtime';
import { extensionInstallEndpoints } from '../api/extension-install';

function doneNotice(plan: ExtensionPlan) {
  const what = plan.current_commit
    ? `Updated ${plan.id}. You can roll it back from the list.`
    : `Installed ${plan.id}. Turn it on below, then save.`;
  if (plan.risky) return `${what} You accepted the high-severity findings.`;
  if (plan.review_unavailable) return `${what} Only the static check ran.`;
  const concerns = plan.review?.concerns.length ?? 0;
  if (plan.review && !concerns) return `${what} The AI review raised no concerns.`;
  if (plan.review)
    return `${what} The AI review raised ${concerns} lower-severity concern${concerns === 1 ? '' : 's'}.`;
  return what;
}

/** Declared hosts and recent policy violations attributed to one extension. */
function ExtensionNetwork({ entry, status }: { entry: WebExtension; status: ExtensionStatus }) {
  const declared = permissionKinds.filter((kind) => entry.permissions?.[kind]?.length);
  const violations = (status.csp?.violations || [])
    .filter((violation) => violation.extension === entry.id)
    .slice(0, 3);
  const verb = status.csp?.mode === 'enforce' ? 'Blocked' : 'Would be blocked';
  return (
    <>
      {declared.map((kind) => (
        <small class="extension-permissions" key={kind}>
          {permissionLabels[kind]} {entry.permissions?.[kind]?.join(', ')}
        </small>
      ))}
      {violations.map((violation) => (
        <small
          class="extension-csp-warning"
          key={`${violation.directive} ${violation.blocked} ${violation.source_path || ''} ${violation.disposition || ''}`}
        >
          {verb}: {violation.blocked} ({violation.directive}
          {violation.count > 1 ? `, ${violation.count}×` : ''})
        </small>
      ))}
    </>
  );
}

export function ExtensionSettings() {
  const store = useStore();
  const [status, setStatus] = useState<ExtensionStatus | null>(null);
  const [enabled, setEnabled] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [plan, setPlan] = useState<ExtensionPlan | null>(null);
  const [notice, setNotice] = useState('');
  const install = useMemo(() => extensionInstallEndpoints(store.api), [store]);
  useEffect(() => {
    let live = true;
    void store.endpoints
      .extensionsStatus()
      .then((value) => {
        if (live) {
          setStatus(value);
          setEnabled(value.enabled);
        }
      })
      .catch((error) => {
        if (live) setError(errorMessage(error));
      });
    return () => {
      live = false;
    };
  }, [store]);
  const controlled = status?.disabled || status?.source === 'command-line';
  const safe = extensionRuntime.safeMode.value;
  const reload = async (save: boolean) => {
    if (!status) return;
    setBusy(true);
    setError('');
    try {
      const next = save
        ? await saveExtensions(store.api, enabled, status.config_revision)
        : await reloadExtensions(store.api);
      setStatus(next);
      setEnabled(next.enabled);
      if (save && !safe) location.reload();
    } catch (error) {
      setError(errorMessage(error));
    } finally {
      setBusy(false);
    }
  };
  // Installs never enable anything, so keep unsaved list edits and only drop
  // IDs that no longer exist after a remove.
  const applyStatus = (next: ExtensionStatus) => {
    setStatus(next);
    setEnabled((current) =>
      current.filter((id) => next.enabled.includes(id) || next.entries.some((e) => e.id === id)),
    );
  };
  const run = async (action: () => Promise<void>, refresh = false) => {
    setBusy(true);
    setError('');
    setNotice('');
    try {
      await action();
    } catch (err) {
      setError(errorMessage(err));
      // A failed rollback or remove can still have moved files.
      if (refresh) await store.endpoints.extensionsStatus().then(applyStatus, () => undefined);
    } finally {
      setBusy(false);
    }
  };
  const preview = (source: string, name: string) =>
    run(async () => setPlan(await install.previewInstall(source, name)));
  const checkUpdate = (id: string) =>
    run(async () => {
      const next = await install.previewUpdate(id);
      if (next.up_to_date) {
        setPlan(null);
        setNotice(`${id} is up to date at ${shortCommit(next.commit)}.`);
      } else setPlan(next);
    });
  const rollback = (id: string) => {
    if (!confirm(`Roll ${id} back to the version before its last update?`)) return;
    void run(async () => {
      applyStatus(await install.rollback(id));
      setNotice(`Rolled ${id} back. Roll back again to return to the newer version.`);
    }, true);
  };
  const remove = (id: string) => {
    if (!confirm(`Remove ${id} and its rollback copy?`)) return;
    void run(async () => {
      const next = await install.remove(id);
      applyStatus(next);
      setNotice(next.warning || `Removed ${id}.`);
    }, true);
  };
  const cancelPlan = (message?: string) => {
    if (plan?.plan_id) void install.discard(plan.plan_id).catch(() => undefined);
    setPlan(null);
    if (message) setNotice(message);
  };
  const flagEnabled = (id: string) =>
    status?.source === 'command-line' && status.enabled.includes(id);
  const move = (id: string, offset: number) => {
    const next = [...enabled];
    const i = next.indexOf(id);
    const j = i + offset;
    if (i < 0 || j < 0 || j >= next.length) return;
    [next[i], next[j]] = [next[j], next[i]];
    setEnabled(next);
  };
  const startExtensionBuilder = async () => {
    store.modal.value = '';
    const existing = store.sessions
      .peek()
      .find((session) => session.agent === 'extension-builder' && !session.archived);
    if (existing) {
      await store.selectSession(existing);
      return;
    }
    store.newChat();
    store.setPreference('agent', 'extension-builder');
    store.composer.prompt.value =
      'Help me find a look that feels like mine. I’d like to personalize this interface.';
  };
  const ordered = status
    ? [
        ...enabled.map(
          (id) =>
            status.entries.find((e) => e.id === id) || {
              id,
              title: id,
              description: '',
              error: 'Not found in extension directory',
            },
        ),
        ...status.entries.filter((e) => !enabled.includes(e.id)),
      ]
    : [];
  return (
    <section class="extension-settings" aria-label="Extensions">
      <div class="settings-panel-body">
        {store.runtime.agentNames.value.includes('extension-builder') && (
          <button type="button" class="btn extension-builder" onClick={startExtensionBuilder}>
            <Icon class="glyph-icon" name="sparkles" /> Make UI Mine
          </button>
        )}
        {safe && (
          <div class="extension-recovery" role="status">
            <strong>Safe mode is on</strong>
            <button type="button" class="btn" onClick={exitExtensionRecovery}>
              Exit safe mode and reload
            </button>
          </div>
        )}
        {error && (
          <p class="extension-error" role="alert">
            {error}
          </p>
        )}
        {notice && (
          <p class="extension-caption" role="status">
            {notice}
          </p>
        )}
        {status?.installed_error && (
          <p class="extension-error" role="alert">
            Couldn’t read install records: {status.installed_error}
          </p>
        )}
        {status && (
          <>
            {plan ? (
              <ExtensionPlanReview
                key={plan.plan_id}
                plan={plan}
                endpoints={install}
                onPlan={setPlan}
                onCancel={cancelPlan}
                onDone={(next, final) => {
                  applyStatus(next);
                  setPlan(null);
                  setNotice(doneNotice(final));
                }}
              />
            ) : (
              <ExtensionInstallForm disabled={busy} onPreview={preview} />
            )}
            {controlled && (
              <p class="extension-caption">
                {status.disabled ? 'Disabled by boot flag.' : 'Controlled by boot flags.'}
              </p>
            )}
            {status.entries.some((entry) => entry.js) && (
              <p class="extension-caption">
                Only enable JavaScript you trust. It can read chats and change agent files,
                including executable scripts. Disabling it won’t undo those changes.
              </p>
            )}
            {!ordered.length && <p class="extension-empty">No extensions installed.</p>}
            <div class="extension-list">
              {ordered.map((entry) => (
                <div
                  class={`extension-card ${enabled.includes(entry.id) ? 'is-enabled' : ''}`}
                  key={entry.id}
                >
                  <label>
                    <input
                      type="checkbox"
                      checked={enabled.includes(entry.id)}
                      disabled={controlled || busy}
                      onChange={(event) =>
                        setEnabled(
                          event.currentTarget.checked
                            ? [...enabled, entry.id]
                            : enabled.filter((id) => id !== entry.id),
                        )
                      }
                    />
                    <span>
                      <strong>{entry.title || entry.id}</strong>
                      {entry.description && <small>{entry.description}</small>}
                      {entry.error && <small class="extension-error">{entry.error}</small>}
                      <ExtensionNetwork entry={entry} status={status} />
                      {status.installed?.[entry.id] && (
                        <small>
                          From <code>{status.installed[entry.id].source}</code> at{' '}
                          <code>{shortCommit(status.installed[entry.id].commit)}</code>
                        </small>
                      )}
                    </span>
                  </label>
                  {status.installed?.[entry.id] && (
                    <div class="extension-order extension-actions">
                      <button
                        class="btn"
                        type="button"
                        aria-label={`Check ${entry.title || entry.id} for an update`}
                        disabled={busy || Boolean(plan)}
                        onClick={() => void checkUpdate(entry.id)}
                      >
                        Check for update
                      </button>
                      {status.installed[entry.id].previous_commit && (
                        <button
                          class="btn"
                          type="button"
                          aria-label={`Roll back ${entry.title || entry.id}`}
                          disabled={busy || Boolean(plan)}
                          onClick={() => rollback(entry.id)}
                        >
                          Roll back
                        </button>
                      )}
                      <button
                        class="btn"
                        type="button"
                        aria-label={`Remove ${entry.title || entry.id}`}
                        disabled={busy || Boolean(plan) || flagEnabled(entry.id)}
                        onClick={() => remove(entry.id)}
                      >
                        Remove
                      </button>
                    </div>
                  )}
                  {enabled.includes(entry.id) && (
                    <div class="extension-order">
                      <button
                        class="btn"
                        type="button"
                        aria-label={`Move ${entry.title} up`}
                        disabled={controlled || busy || enabled.indexOf(entry.id) === 0}
                        onClick={() => move(entry.id, -1)}
                      >
                        <Icon class="glyph-icon" name="arrow-up" />
                      </button>
                      <button
                        class="btn"
                        type="button"
                        aria-label={`Move ${entry.title} down`}
                        disabled={
                          controlled || busy || enabled.indexOf(entry.id) === enabled.length - 1
                        }
                        onClick={() => move(entry.id, 1)}
                      >
                        <Icon class="glyph-icon" name="arrow-down" />
                      </button>
                    </div>
                  )}
                </div>
              ))}
            </div>
            {extensionRuntime.errors.value.map((message) => (
              <p class="extension-error" key={message}>
                {message}
              </p>
            ))}
            <details class="extension-details">
              <summary>Directory & recovery</summary>
              <code>{status.directory}</code>
              <p>
                <a href={recoveryURL()} target="_blank" rel="noreferrer">
                  Open safe mode
                </a>{' '}
                · Extensions run trusted code.
              </p>
              <p>
                Extensions declare the hosts they contact. The page security policy reports requests
                to other hosts, or blocks them when enforced. Declared hosts apply to the whole
                page, so every enabled extension can reach them.
              </p>
            </details>
          </>
        )}
      </div>
      {status && (
        <div class="modal-actions settings-footer">
          <div class="settings-footer-secondary">
            <button type="button" class="btn" disabled={busy} onClick={() => void reload(false)}>
              Rescan files
            </button>
            <button
              type="button"
              class="btn"
              disabled={busy || controlled || !enabled.length}
              onClick={() => setEnabled([])}
            >
              Disable all
            </button>
          </div>
          {!safe && !status.disabled && status.generation !== extensionRuntime.generation.value && (
            <button type="button" class="btn" disabled={busy} onClick={() => location.reload()}>
              Reload UI to apply changes
            </button>
          )}
          <button
            type="button"
            class="btn primary"
            disabled={busy || controlled}
            onClick={() => void reload(true)}
          >
            {busy ? 'Saving…' : safe ? 'Save configuration' : 'Save and reload UI'}
          </button>
        </div>
      )}
    </section>
  );
}
