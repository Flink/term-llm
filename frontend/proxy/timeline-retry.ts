import { ProxyAPIError } from '../src/api/proxy-client';

export function isTimelineWarming(error: unknown): error is ProxyAPIError & { retryAfter: string } {
  return error instanceof ProxyAPIError && error.status === 503 && error.retryAfter !== undefined;
}

const maxRetries = 3;
const maxDelay = 60_000;
function retryDelay(header: string): number {
  const value = header.trim();
  const suggested = /^\d+$/.test(value) ? Number(value) * 1_000 : Date.parse(value) - Date.now();
  const initial = Number.isNaN(suggested) ? 5_000 : Math.max(1_000, suggested);
  // Don't retry sooner than the server asks, even when the hint exceeds our cap.
  return initial;
}

function delay(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    signal.throwIfAborted();
    const timer = setTimeout(() => {
      signal.removeEventListener('abort', cancel);
      resolve();
    }, ms);
    function cancel() {
      clearTimeout(timer);
      reject(signal.reason);
    }
    signal.addEventListener('abort', cancel, { once: true });
  });
}

export async function retryTimeline<T>(
  signal: AbortSignal,
  request: () => Promise<T>,
  showWarming: () => void,
): Promise<T> {
  let backoff = 0;
  for (let attempt = 0; ; attempt++) {
    signal.throwIfAborted();
    try {
      const result = await request();
      signal.throwIfAborted();
      return result;
    } catch (error) {
      signal.throwIfAborted();
      if (!isTimelineWarming(error)) throw error;
      if (attempt === 0) showWarming();
      backoff = Math.max(retryDelay(error.retryAfter), Math.min(maxDelay, backoff * 2));
      if (attempt >= maxRetries || backoff > maxDelay) throw error;
      await delay(backoff, signal);
    }
  }
}

/** One active timeline request and retry loop per view. Observe only while work is pending. */
export function timelineWork(view: HTMLElement) {
  let active: AbortController | undefined;
  return function start() {
    active?.abort();
    const controller = new AbortController();
    active = controller;
    const observer = new MutationObserver(() => {
      if (!view.isConnected) controller.abort();
    });
    observer.observe(document.body, { childList: true, subtree: true });
    const finish = () => {
      observer.disconnect();
      if (active === controller) active = undefined;
    };
    controller.signal.addEventListener('abort', finish, { once: true });
    return { signal: controller.signal, finish };
  };
}
