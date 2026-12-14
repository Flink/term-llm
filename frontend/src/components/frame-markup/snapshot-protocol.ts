import { boundedFrameSize, maxPngBytes, validSize, type FrameSize } from './capture-support';
import { drawLocalRaster } from './local-raster';
import { inspectPng } from './raster-preflight';

const requestType = 'term-llm:frame-snapshot-request';
const responseType = 'term-llm:frame-snapshot-response';
const snapshotTimeoutMs = 2500;
const pending = new WeakMap<HTMLIFrameElement, AbortController>();

function unavailable(): Error {
  return new Error('Preview capture failed. Choose a screenshot.');
}

function opaqueScriptFrame(frame: HTMLIFrameElement): boolean {
  const tokens = frame
    .getAttribute('sandbox')
    ?.toLowerCase()
    .split(/[\t\n\f\r ]+/);
  return Boolean(tokens?.includes('allow-scripts') && !tokens.includes('allow-same-origin'));
}

function requestSnapshot(
  host: Window,
  child: Window,
  viewport: FrameSize,
  bounds: FrameSize,
  signal: AbortSignal,
  checkCurrent: () => void,
): Promise<ArrayBuffer> {
  const id = Array.from(host.crypto.getRandomValues(new Uint8Array(16)), (byte) =>
    byte.toString(16).padStart(2, '0'),
  ).join('');
  return new Promise((resolve, reject) => {
    function cleanup(): void {
      clearTimeout(timer);
      clearTimeout(fallback);
      host.removeEventListener('message', receive);
      signal.removeEventListener('abort', abort);
    }
    function fail(error: unknown): void {
      cleanup();
      reject(error);
    }
    function abort(): void {
      fail(signal.reason);
    }
    function receive(event: MessageEvent): void {
      if (event.origin !== 'null' || event.source !== child) return;
      const data = event.data;
      if (data?.type !== responseType || data.id !== id) return;
      // Consume exactly one matching reply. Never retry or interpret a URL,
      // markup, instructions, or a size/filename supplied by the frame.
      cleanup();
      try {
        checkCurrent();
        const png = data.png;
        if (!(png instanceof ArrayBuffer) || !png.byteLength || png.byteLength > maxPngBytes)
          throw unavailable();
        resolve(png);
      } catch (error) {
        reject(error);
      }
    }
    const request = {
      id,
      viewportWidth: viewport.width,
      viewportHeight: viewport.height,
      maxWidth: bounds.width,
      maxHeight: bounds.height,
      maxBytes: maxPngBytes,
    };
    function send(type: string): void {
      try {
        checkCurrent();
        // An opaque sandbox cannot be named as targetOrigin; send only the
        // challenge and bounds, never user/draft data. Replies are origin-checked.
        child.postMessage({ type, ...request }, '*');
      } catch (error) {
        fail(error);
      }
    }
    const timer = setTimeout(() => fail(unavailable()), snapshotTimeoutMs);
    // Give a preview's own renderer first chance. If it doesn't answer, ask
    // the built-in helper for the same frame under the same deadline.
    const fallback = setTimeout(() => send('term-llm:render-viewport'), 250);
    host.addEventListener('message', receive);
    signal.addEventListener('abort', abort, { once: true });
    send(requestType);
  });
}

/** Start here while the live iframe still has its on-screen viewport. */
export async function capturePreview(
  frame: HTMLIFrameElement,
  signal: AbortSignal,
): Promise<HTMLCanvasElement> {
  signal.throwIfAborted();
  const host = frame.ownerDocument.defaultView;
  const child = frame.contentWindow;
  const viewport = { width: frame.clientWidth, height: frame.clientHeight };
  if (
    !host ||
    !child ||
    !frame.isConnected ||
    !opaqueScriptFrame(frame) ||
    !validSize(viewport.width, viewport.height)
  )
    throw unavailable();
  const bounds = boundedFrameSize(viewport.width, viewport.height);
  const controller = new AbortController();
  pending.get(frame)?.abort(unavailable());
  pending.set(frame, controller);

  const invalidate = () => controller.abort(unavailable());
  const cancel = () => controller.abort(signal.reason);
  const observer = new MutationObserver(invalidate);
  const src = frame.getAttribute('src');
  const srcdoc = frame.getAttribute('srcdoc');
  function checkCurrent(): void {
    controller.signal.throwIfAborted();
    if (
      !frame.isConnected ||
      frame.contentWindow !== child ||
      !opaqueScriptFrame(frame) ||
      frame.getAttribute('src') !== src ||
      frame.getAttribute('srcdoc') !== srcdoc
    )
      throw unavailable();
  }
  function checkDimensions(width: number, height: number): void {
    if (!validSize(width, height) || width > bounds.width || height > bounds.height)
      throw unavailable();
  }
  try {
    signal.addEventListener('abort', cancel, { once: true });
    frame.addEventListener('load', invalidate, { once: true });
    observer.observe(frame, { attributes: true, attributeFilter: ['src', 'srcdoc', 'sandbox'] });
    const bytes = await requestSnapshot(
      host,
      child,
      viewport,
      bounds,
      controller.signal,
      checkCurrent,
    );
    checkCurrent();
    const header = inspectPng(bytes, checkDimensions);
    return await drawLocalRaster(
      new Blob([bytes], { type: header.type }),
      header,
      frame.ownerDocument,
      controller.signal,
      (width, height) => {
        checkCurrent();
        checkDimensions(width, height);
      },
    );
  } finally {
    observer.disconnect();
    frame.removeEventListener('load', invalidate);
    signal.removeEventListener('abort', cancel);
    if (pending.get(frame) === controller) pending.delete(frame);
  }
}
