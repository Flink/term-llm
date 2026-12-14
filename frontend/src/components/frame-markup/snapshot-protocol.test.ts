import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { captureFrame } from './capture';

const tinyPng =
  'iVBORw0KGgoAAAANSUhEUgAAAAgAAAAGCAIAAABxZ0isAAAAFElEQVR4nGPsVTNiwAaYsIrSSQIAiNkA8Z8AdeYAAAAASUVORK5CYII=';
const png = () => Uint8Array.from(atob(tinyPng), (char) => char.charCodeAt(0)).buffer;

function iframe(width = 3000, height = 2000) {
  const frame = document.createElement('iframe');
  frame.setAttribute('sandbox', 'allow-scripts');
  document.body.append(frame);
  vi.spyOn(frame, 'clientWidth', 'get').mockReturnValue(width);
  vi.spyOn(frame, 'clientHeight', 'get').mockReturnValue(height);
  const child = frame.contentWindow as Window;
  const post = vi.spyOn(child, 'postMessage').mockImplementation(() => {});
  function reply(data: object, source = child, origin = 'null') {
    window.dispatchEvent(new MessageEvent('message', { origin, source, data }));
  }
  function response(bytes: unknown = png()) {
    return { type: 'term-llm:frame-snapshot-response', id: post.mock.lastCall?.[0].id, png: bytes };
  }
  return { frame, post, reply, response };
}

const decode = () => vi.spyOn(HTMLImageElement.prototype, 'decode');
const signal = () => new AbortController().signal;

beforeEach(() => {
  Object.defineProperty(HTMLImageElement.prototype, 'decode', {
    configurable: true,
    writable: true,
    value: async () => {},
  });
  vi.stubGlobal(
    'URL',
    Object.assign(class extends URL {}, {
      createObjectURL: vi.fn(() => 'blob:preview-test'),
      revokeObjectURL: vi.fn(),
    }),
  );
  vi.spyOn(HTMLImageElement.prototype, 'naturalWidth', 'get').mockReturnValue(8);
  vi.spyOn(HTMLImageElement.prototype, 'naturalHeight', 'get').mockReturnValue(6);
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
    drawImage: vi.fn(),
    getImageData: vi.fn(),
  } as unknown as CanvasRenderingContext2D);
});

afterEach(() => {
  document.body.replaceChildren();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('one-shot cooperative preview snapshot', () => {
  it('sends only one viewport budget and accepts a single reply from the exact opaque frame', async () => {
    const { frame, post, reply, response } = iframe();
    const wrongFrame = iframe();
    const calledDecode = decode().mockResolvedValue(undefined);
    const removeMessage = vi.spyOn(window, 'removeEventListener');
    const removeFrame = vi.spyOn(frame, 'removeEventListener');
    const capture = captureFrame(frame, 'demo.html', signal());
    expect(post).toHaveBeenCalledExactlyOnceWith(
      {
        type: 'term-llm:frame-snapshot-request',
        id: expect.stringMatching(/^[a-f0-9]{32}$/),
        viewportWidth: 3000,
        viewportHeight: 2000,
        maxWidth: 1224,
        maxHeight: 816,
        maxBytes: 1048576,
      },
      '*',
    );
    reply(response(), wrongFrame.frame.contentWindow as Window);
    reply(response(), frame.contentWindow as Window, 'https://forged.example');
    reply({ ...response(), id: 'stale' });
    reply({ ...response(), type: 'term-llm:preview-height' });
    await Promise.resolve();
    expect(calledDecode).not.toHaveBeenCalled();
    reply(response());
    reply(response(new ArrayBuffer(2)));
    const result = await capture;
    expect(result.name).toBe('demo-marked.png');
    expect([result.canvas.width, result.canvas.height]).toEqual([8, 6]);
    expect(calledDecode).toHaveBeenCalledOnce();
    expect(removeMessage).toHaveBeenCalledWith('message', expect.any(Function));
    expect(removeFrame).toHaveBeenCalledWith('load', expect.any(Function));
  });

  it('asks the built-in renderer only for an unanswered request, with the same challenge and limits', async () => {
    vi.useFakeTimers();
    const { frame, post, reply, response } = iframe();
    const capture = captureFrame(frame, 'demo.html', signal());
    const [request] = post.mock.calls[0];
    await vi.advanceTimersByTimeAsync(250);
    expect(post).toHaveBeenNthCalledWith(2, { ...request, type: 'term-llm:render-viewport' }, '*');
    reply(response());
    await expect(capture).resolves.toMatchObject({ name: 'demo-marked.png' });
    const cooperative = captureFrame(frame, 'demo.html', signal());
    reply(response());
    await cooperative;
    await vi.advanceTimersByTimeAsync(2500);
    expect(post).toHaveBeenCalledTimes(3);
  });

  it.each([
    ['bytes over the cap', () => new ArrayBuffer(1048577)],
    ['a URL', () => 'https://forged.example/preview.png'],
    ['a typed-array envelope', () => new Uint8Array(png())],
    ['a malformed PNG container', () => png().slice(0, 44)],
    [
      'a PNG wider than the parent viewport',
      () => {
        const oversized = png();
        new DataView(oversized).setUint32(16, 1537);
        return oversized;
      },
    ],
  ])('rejects %s before decode or URL creation', async (_label, bytes) => {
    const { frame, reply, response } = iframe(12, 8);
    const calledDecode = decode();
    const capture = captureFrame(frame, 'demo.html', signal());
    reply(response(bytes()));
    await expect(capture).rejects.toThrow();
    expect(calledDecode).not.toHaveBeenCalled();
    expect(URL.createObjectURL).not.toHaveBeenCalled();
  });

  it('does not send to a same-origin-capable sandbox or a hidden viewport', async () => {
    const { frame, post } = iframe();
    frame.setAttribute('sandbox', 'allow-scripts allow-same-origin');
    await expect(captureFrame(frame, 'demo', signal())).rejects.toThrow(/Choose a screenshot/);
    expect(post).not.toHaveBeenCalled();
    const hidden = iframe(0, 100);
    await expect(captureFrame(hidden.frame, 'demo', signal())).rejects.toThrow(
      /Choose a screenshot/,
    );
    expect(hidden.post).not.toHaveBeenCalled();
  });

  it('supersedes an outstanding request and ignores its stale reply', async () => {
    const { frame, reply, response } = iframe();
    const calledDecode = decode().mockResolvedValue(undefined);
    const first = captureFrame(frame, 'demo.html', signal());
    const obsolete = response();
    const second = captureFrame(frame, 'demo.html', signal());
    expect(response().id).not.toEqual(obsolete.id);
    await expect(first).rejects.toThrow(/Choose a screenshot/);
    reply(obsolete);
    await Promise.resolve();
    expect(calledDecode).not.toHaveBeenCalled();
    reply(response());
    await expect(second).resolves.toMatchObject({ name: 'demo-marked.png' });
  });

  it.each(['abort', 'navigation', 'timeout'] as const)(
    'cleans listeners on %s and ignores later messages',
    async (mode) => {
      vi.useFakeTimers();
      const { frame, reply, response } = iframe();
      const calledDecode = decode();
      const remove = vi.spyOn(window, 'removeEventListener');
      const controller = new AbortController();
      const capture = captureFrame(frame, 'demo.html', controller.signal);
      const rejection = expect(capture).rejects.toThrow(
        mode === 'abort' ? /abort/i : /Choose a screenshot/,
      );
      if (mode === 'abort') controller.abort();
      else if (mode === 'navigation') frame.dispatchEvent(new Event('load'));
      else await vi.advanceTimersByTimeAsync(2500);
      await rejection;
      expect(remove).toHaveBeenCalledWith('message', expect.any(Function));
      expect(vi.getTimerCount()).toBe(0);
      reply(response());
      expect(calledDecode).not.toHaveBeenCalled();
    },
  );

  it('rejects a reply queued before the parent changes the iframe source', async () => {
    const { frame, reply, response } = iframe();
    const calledDecode = decode();
    const capture = captureFrame(frame, 'demo.html', signal());
    frame.setAttribute('src', 'about:blank#other');
    reply(response());
    await expect(capture).rejects.toThrow(/Choose a screenshot/);
    expect(calledDecode).not.toHaveBeenCalled();
    expect(URL.createObjectURL).not.toHaveBeenCalled();
  });

  it('does not draw a valid reply after its frame disconnects', async () => {
    const { frame, reply, response } = iframe();
    const calledDecode = decode();
    const capture = captureFrame(frame, 'demo.html', signal());
    frame.remove();
    reply(response());
    await expect(capture).rejects.toThrow(/Choose a screenshot/);
    expect(calledDecode).not.toHaveBeenCalled();
  });

  it('aborts and revokes the object URL when the frame loads again during decode', async () => {
    const { frame, reply, response } = iframe();
    const calledDecode = decode().mockReturnValue(new Promise(() => {}));
    const capture = captureFrame(frame, 'demo.html', signal());
    reply(response());
    await Promise.resolve();
    expect(calledDecode).toHaveBeenCalledOnce();
    frame.dispatchEvent(new Event('load'));
    await expect(capture).rejects.toThrow(/Choose a screenshot/);
    expect(URL.revokeObjectURL).toHaveBeenCalledExactlyOnceWith('blob:preview-test');
  });
});
