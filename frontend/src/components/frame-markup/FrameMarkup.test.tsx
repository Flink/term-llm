import { act, fireEvent, render, screen } from '@testing-library/preact';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createRef } from 'preact';
import { FrameMarkup, type EditState } from './FrameMarkup';
import { placeTextLane } from './text-lane';

function context(canvas: HTMLCanvasElement) {
  return {
    canvas,
    save: vi.fn(),
    restore: vi.fn(),
    drawImage: vi.fn(),
    beginPath: vi.fn(),
    arc: vi.fn(),
    fill: vi.fn(),
    moveTo: vi.fn(),
    bezierCurveTo: vi.fn(),
    stroke: vi.fn(),
    fillRect: vi.fn(),
    fillText: vi.fn(),
    measureText: vi.fn((text: string) => ({ width: text.length * 9 })),
    lineWidth: 0,
    fillStyle: '',
  };
}

const contexts = new Map<HTMLCanvasElement, ReturnType<typeof context>>();
let bounds: DOMRect;

beforeEach(() => {
  bounds = new DOMRect(20, 40, 400, 200);
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(function (
    this: HTMLCanvasElement,
  ) {
    const ctx = contexts.get(this) ?? context(this);
    contexts.set(this, ctx);
    return ctx as unknown as CanvasRenderingContext2D;
  } as unknown as typeof HTMLCanvasElement.prototype.getContext);
  vi.spyOn(HTMLCanvasElement.prototype, 'getBoundingClientRect').mockImplementation(() => bounds);
});

afterEach(() => {
  vi.restoreAllMocks();
  contexts.clear();
});

function setup() {
  const frame = document.createElement('canvas');
  frame.width = 800;
  frame.height = 400;
  const onSave = vi.fn<(canvas: HTMLCanvasElement) => Promise<void>>().mockResolvedValue(undefined);
  const onClose = vi.fn();
  const state = createRef<EditState>();
  const view = render(
    <FrameMarkup
      stateRef={state}
      frame={frame}
      name="Example at 0:03"
      onSave={onSave}
      onClose={onClose}
    />,
  );
  const canvas = screen.getByLabelText('Frozen frame') as HTMLCanvasElement;
  const ctx = contexts.get(canvas)!;
  const captured = new Set<number>();
  canvas.setPointerCapture = vi.fn((id) => {
    captured.add(id);
  });
  canvas.hasPointerCapture = (id) => captured.has(id);
  canvas.releasePointerCapture = vi.fn((id) => {
    captured.delete(id);
  });
  return { ...view, frame, canvas, ctx, onSave, onClose, state };
}

const button = (name: string) => screen.getByRole('button', { name });

function rgb(hex: string) {
  return [1, 3, 5].map((at) => parseInt(hex.slice(at, at + 2), 16) / 255);
}

function luminance(channels: number[]) {
  return channels
    .map((value) => (value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4))
    .reduce((sum, value, index) => sum + value * [0.2126, 0.7152, 0.0722][index], 0);
}

function pointer(x: number, y: number, pointerId = 1) {
  return {
    clientX: x,
    clientY: y,
    pointerType: 'touch',
    pointerId,
    isPrimary: pointerId === 1,
    button: 0,
  };
}

function tap(canvas: HTMLCanvasElement, x = 70, y = 100) {
  const event = pointer(x, y);
  fireEvent.pointerDown(canvas, event);
  fireEvent.pointerUp(canvas, event);
}

describe('frame markup', () => {
  it('protects even the first uncommitted pointer sample or an unfinished label when switching', () => {
    const { canvas, state } = setup();
    expect(state.current?.()).toBe('clean');
    fireEvent.pointerDown(canvas, pointer(60, 90));
    expect(state.current?.()).toBe('dirty');
    fireEvent.pointerCancel(canvas, pointer(60, 90));
    expect(state.current?.()).toBe('clean');
    fireEvent.click(button('Text'));
    fireEvent.keyDown(canvas, { key: 'Enter' });
    const label = screen.getByRole('textbox');
    expect(state.current?.()).toBe('clean');
    fireEvent.input(label, { target: { value: 'Unfinished label' } });
    expect(state.current?.()).toBe('dirty');
    fireEvent.keyDown(label, { key: 'Escape' });
    expect(state.current?.()).toBe('clean');
    fireEvent.click(button('Pen'));
    tap(canvas);
    expect(state.current?.()).toBe('dirty');
  });
  it.each([
    ['mouse', 200, 1.25],
    ['touch', 200, 1.75],
    ['mouse', 800, 2.5],
  ])('starts with a fine %s pen on a %ipx-wide preview', (pointerType, displayWidth, cssWidth) => {
    const { canvas, ctx } = setup();
    bounds = new DOMRect(20, 40, displayWidth, displayWidth / 2);
    expect(canvas).toHaveAttribute('data-tool', 'pen');
    fireEvent.pointerDown(canvas, { ...pointer(30, 50), pointerType });
    expect((ctx.lineWidth * displayWidth) / canvas.width).toBeCloseTo(cssWidth);
    expect(ctx.fillStyle).toBe('#ec6552');
  });

  it('paints a touch dot immediately and consumes coalesced incremental samples without replaying old ink', () => {
    const { canvas, ctx, frame } = setup();
    expect(canvas).toHaveFocus();
    expect(ctx.drawImage).toHaveBeenCalledWith(frame, 0, 0);
    for (let i = 0; i < 32; i++) tap(canvas, 70 + i);
    vi.mocked(canvas.releasePointerCapture).mockClear();
    ctx.drawImage.mockClear();
    ctx.arc.mockClear();
    ctx.stroke.mockClear();
    const event = pointer(30, 50);
    fireEvent.pointerDown(canvas, event);
    expect(ctx.arc).toHaveBeenCalledExactlyOnceWith(20, 20, 1.75, 0, Math.PI * 2);
    fireEvent.pointerDown(canvas, pointer(210, 60, 2));
    fireEvent.pointerMove(canvas, pointer(250, 80, 2));
    const move = new PointerEvent('pointermove', { ...pointer(34, 50), bubbles: true });
    Object.defineProperty(move, 'getCoalescedEvents', {
      value: () => [pointer(32, 50), pointer(34, 50)],
    });
    fireEvent(canvas, move);
    for (let i = 1; i <= 62; i++) fireEvent.pointerMove(canvas, pointer(34 + i, 50));
    expect(ctx.drawImage).not.toHaveBeenCalled();
    expect(ctx.stroke).toHaveBeenCalledTimes(64);
    expect(ctx.bezierCurveTo.mock.lastCall?.slice(-2)).toEqual([152, 20]);
    fireEvent.pointerUp(canvas, pointer(250, 80, 2));
    expect(canvas.releasePointerCapture).not.toHaveBeenCalled();
    fireEvent.pointerUp(canvas, pointer(96, 50));
    expect(canvas.releasePointerCapture).toHaveBeenCalledExactlyOnceWith(1);
    expect(button('Undo')).toBeEnabled();
  });

  it('moves focus to the canvas before an exhausted history button is disabled', () => {
    const { canvas } = setup();
    tap(canvas);
    const undo = button('Undo');
    const redo = button('Redo');
    undo.focus();
    fireEvent.click(undo);
    expect(undo).toBeDisabled();
    expect(canvas).toHaveFocus();
    redo.focus();
    fireEvent.click(redo);
    expect(redo).toBeDisabled();
    expect(canvas).toHaveFocus();
    fireEvent.keyDown(document.activeElement!, { key: 'z', ctrlKey: true });
    expect(redo).toBeEnabled();
  });

  it('restores committed pixels on cancellation, replays history at frame resolution, and clears redo on new ink', () => {
    const { canvas, ctx, frame } = setup();
    tap(canvas, 70, 100);
    bounds = new DOMRect(20, 40, 200, 100);
    fireEvent.pointerDown(canvas, pointer(70, 100));
    expect(ctx.arc.mock.lastCall?.slice(0, 3)).toEqual([200, 240, 3.5]);
    fireEvent.pointerCancel(canvas, pointer(70, 100));
    expect(ctx.drawImage.mock.lastCall?.[0]).not.toBe(frame);
    fireEvent.keyDown(canvas, { key: 'z', ctrlKey: true });
    expect(ctx.drawImage.mock.lastCall?.[0]).toBe(frame);
    expect(button('Undo')).toBeDisabled();
    expect(button('Redo')).toBeEnabled();
    fireEvent.keyDown(canvas, { key: 'z', metaKey: true, shiftKey: true });
    expect(ctx.arc.mock.lastCall?.slice(0, 3)).toEqual([100, 120, 1.75]);
    fireEvent.click(button('Undo'));
    fireEvent.click(button('Ink colour: Coral'));
    fireEvent.click(button('Ice ink'));
    expect(button('Ink colour: Ice')).toHaveFocus();
    tap(canvas);
    expect(ctx.fillStyle).toBe('#80d8ee');
    expect(button('Redo')).toBeDisabled();
  });

  it.each([
    ['Coral', '#ec6552'],
    ['Gold', '#ffd460'],
    ['Ice', '#80d8ee'],
    ['White', '#ffffff'],
  ])('keeps %s labels legible over white frames', (name, color) => {
    const { canvas, ctx } = setup();
    if (name !== 'Coral') {
      fireEvent.click(button('Ink colour: Coral'));
      fireEvent.click(button(`${name} ink`));
    }
    fireEvent.click(button('Text'));
    tap(canvas);
    fireEvent.input(screen.getByRole('textbox', { name: 'Frame label' }), {
      target: { value: 'Look here' },
    });
    let backing = '';
    ctx.fillRect.mockImplementationOnce(() => {
      backing = ctx.fillStyle;
    });
    fireEvent.click(button('Done'));
    expect(ctx.fillText).toHaveBeenCalledOnce();
    expect(ctx.fillStyle).toBe(color);
    // A white source frame gives the translucent backing its highest luminance.
    const alpha = parseInt(backing.slice(7) || 'ff', 16) / 255;
    expect(alpha).toBeLessThanOrEqual(0.86); // Let the underlying frame show through.
    const background = luminance(rgb(backing).map((value) => alpha * value + (1 - alpha)));
    expect((luminance(rgb(color)) + 0.05) / (background + 0.05)).toBeGreaterThanOrEqual(4.5);
  });

  it('keeps a line on its backing when canvas glyphs measure wider than the writing lane', () => {
    const { canvas, ctx } = setup();
    fireEvent.click(button('Text'));
    tap(canvas, 418, 239);
    fireEvent.input(screen.getByRole('textbox'), { target: { value: 'Wide glyphs' } });
    ctx.measureText.mockReturnValue({ width: 3000 });
    fireEvent.click(button('Done'));
    const [x, , backing] = ctx.fillRect.mock.lastCall!;
    const [, start, , maxWidth] = ctx.fillText.mock.lastCall!;
    expect(start).toBeGreaterThan(x);
    expect(maxWidth).toBeGreaterThan(0);
    expect(start + maxWidth).toBeLessThan(x + backing);
    expect(x + backing).toBeLessThanOrEqual(canvas.width);
  });

  it('reserves a near-edge writing lane, retains line breaks, and does not commit during IME composition', () => {
    const prototype = Range.prototype;
    const previous = Object.getOwnPropertyDescriptor(prototype, 'getBoundingClientRect');
    // jsdom has no layout. Simulate a soft wrap after "first " in addition to a hard newline.
    Object.defineProperty(prototype, 'getBoundingClientRect', {
      configurable: true,
      value(this: Range) {
        return new DOMRect(0, this.startOffset >= 6 ? 20 : 0, 1, 10);
      },
    });
    try {
      const { canvas, ctx } = setup();
      fireEvent.click(button('Text'));
      fireEvent.pointerDown(canvas, pointer(418, 239, 2));
      expect(screen.queryByRole('textbox', { name: 'Frame label' })).not.toBeInTheDocument();
      // The primary tap can arrive without a synthesized click after a touch drag.
      tap(canvas, 418, 239);
      const label = screen.getByRole('textbox', { name: 'Frame label' });
      expect(label).toHaveFocus();
      const lane = label.parentElement!;
      const { left, top, width } = lane.style;
      expect(parseFloat(left) + parseFloat(width)).toBeCloseTo(100);
      fireEvent.input(label, { target: { value: 'first wrapped\nnew line' } });
      fireEvent.compositionStart(label);
      fireEvent.keyDown(label, { key: 'Enter' });
      expect(ctx.fillText).not.toHaveBeenCalled();
      expect([lane.style.left, lane.style.top, lane.style.width]).toEqual([left, top, width]);
      fireEvent.compositionEnd(label);
      fireEvent.keyDown(label, { key: 'Enter' });
      expect(ctx.fillText.mock.calls.map(([line]) => line)).toEqual([
        'first ',
        'wrapped',
        'new line',
      ]);
      const [x, y, , height] = ctx.fillRect.mock.lastCall!;
      expect(x).toBeCloseTo((parseFloat(left) * 800) / 100);
      expect(y).toBeLessThan((parseFloat(top) * 400) / 100);
      expect(y + height).toBeCloseTo(400);
      expect(canvas).toHaveFocus();
      expect(button('Undo')).toBeEnabled();
    } finally {
      if (previous) Object.defineProperty(prototype, 'getBoundingClientRect', previous);
      else Reflect.deleteProperty(prototype, 'getBoundingClientRect');
    }
  });

  it('commits two near-bottom lines at the unchanged writing origin', () => {
    const { canvas, ctx } = setup();
    fireEvent.click(button('Text'));
    tap(canvas, 418, 239);
    const label = screen.getByRole('textbox', { name: 'Frame label' });
    const { left, top } = label.parentElement!.style;
    fireEvent.input(label, { target: { value: 'One short\nsecond line' } });
    fireEvent.click(button('Done'));
    const [x, y] = ctx.fillRect.mock.lastCall!;
    expect(x).toBeCloseTo((parseFloat(left) * 800) / 100);
    expect(y).toBeCloseTo((parseFloat(top) * 400) / 100);
  });

  it('closes the ink palette before cancelling an unfinished label on Escape', () => {
    const { canvas, onClose, state } = setup();
    fireEvent.click(button('Text'));
    fireEvent.keyDown(canvas, { key: 'Enter' });
    const label = screen.getByRole('textbox');
    fireEvent.input(label, { target: { value: 'Keep this label' } });
    const swatch = button('Ink colour: Coral');
    fireEvent.click(swatch);
    fireEvent.keyDown(button('Ice ink'), { key: 'Escape' });
    expect(swatch).toHaveAttribute('aria-expanded', 'false');
    expect(swatch).toHaveFocus();
    expect(label).toHaveValue('Keep this label');
    expect(state.current?.()).toBe('dirty');
    expect(onClose).not.toHaveBeenCalled();
  });

  it('closes a blank label without confirmation but protects redo history', () => {
    const { canvas, onClose, state } = setup();
    fireEvent.click(button('Text'));
    fireEvent.keyDown(canvas, { key: 'Enter' });
    fireEvent.input(screen.getByRole('textbox'), { target: { value: ' \n ' } });
    expect(state.current?.()).toBe('clean');
    fireEvent.click(button('Close editor'));
    expect(onClose).toHaveBeenCalledOnce();
    expect(screen.queryByText('Discard your marks?')).not.toBeInTheDocument();

    fireEvent.click(button('Pen'));
    tap(canvas);
    fireEvent.click(button('Undo'));
    expect(button('Undo')).toBeDisabled();
    expect(button('Redo')).toBeEnabled();
    expect(state.current?.()).toBe('dirty');
    fireEvent.click(button('Close editor'));
    fireEvent.click(button('Keep editing'));
    expect(button('Redo')).toBeEnabled();
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('opens text with the keyboard, cancels the label on Escape, and closes cleanly without saving', () => {
    const { canvas, ctx, onClose, onSave } = setup();
    fireEvent.click(button('Text'));
    expect(canvas).toHaveFocus();
    fireEvent.keyDown(canvas, { key: 'ArrowRight', shiftKey: true });
    fireEvent.keyDown(canvas, { key: 'Enter' });
    const label = screen.getByRole('textbox', { name: 'Frame label' });
    const expected = placeTextLane({ width: 800, height: 400 }, { x: 440, y: 200 }, 0.5);
    expect(label.parentElement?.style.left).toBe(`${expected.x / 8}%`);
    fireEvent.input(label, { target: { value: 'Draft label' } });
    fireEvent.keyDown(label, { key: 'Escape' });
    expect(ctx.fillText).not.toHaveBeenCalled();
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.keyDown(canvas, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledOnce();
    expect(onSave).not.toHaveBeenCalled();
  });

  it('confirms dirty close, keeps unsaved text on neutral dismissal, and discards without saving', () => {
    const { canvas, onClose, onSave } = setup();
    fireEvent.click(button('Text'));
    fireEvent.keyDown(canvas, { key: 'Enter' });
    const label = screen.getByRole('textbox', { name: 'Frame label' });
    fireEvent.input(label, { target: { value: 'Keep me' } });
    fireEvent.click(button('Close editor'));
    expect(screen.getByRole('dialog', { name: 'Discard your marks?' })).toHaveAttribute('open');
    fireEvent.keyDown(button('Keep editing'), { key: 'Escape' });
    expect(label).toHaveFocus();
    expect(label).toHaveValue('Keep me');
    fireEvent.click(button('Close editor'));
    fireEvent.click(button('Discard'));
    expect(onClose).toHaveBeenCalledOnce();
    expect(onSave).not.toHaveBeenCalled();
  });

  it('hands off a detached flattened canvas once and keeps its marks for retry on rejection', async () => {
    const { frame, canvas, ctx, onSave, onClose, state } = setup();
    tap(canvas);
    fireEvent.click(button('Text'));
    fireEvent.keyDown(canvas, { key: 'Enter' });
    fireEvent.input(screen.getByRole('textbox'), { target: { value: 'Label on Add' } });
    let reject!: (error: Error) => void;
    onSave.mockReturnValueOnce(
      new Promise<void>((_resolve, fail) => {
        reject = fail;
      }),
    );
    fireEvent.click(button('Add to draft'));
    expect(state.current?.()).toBe('saving');
    fireEvent.click(button('Adding…'));
    expect(onSave).toHaveBeenCalledOnce();
    expect(ctx.fillText.mock.lastCall?.[0]).toBe('Label on Add');
    fireEvent.keyDown(button('Adding…'), { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();
    const [output] = onSave.mock.calls[0];
    expect(output).not.toBe(frame);
    expect(output).not.toBe(canvas);
    expect(output.isConnected).toBe(false);
    expect([output.width, output.height]).toEqual([800, 400]);
    expect(contexts.has(frame)).toBe(false);
    expect(contexts.get(output)!.drawImage).toHaveBeenCalledOnce();
    await act(async () => reject(new Error('Draft already full.')));
    expect(state.current?.()).toBe('dirty');
    expect([output.width, output.height]).toEqual([0, 0]);
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Draft already full. Your marks are still here.',
    );
    expect(button('Undo')).toBeEnabled();
    const retryDuringSave: number[] = [];
    onSave.mockImplementationOnce(async (retry) => {
      retryDuringSave.push(retry.width, retry.height);
    });
    await act(async () => {
      fireEvent.click(button('Add to draft'));
    });
    expect(onSave).toHaveBeenCalledTimes(2);
    expect(retryDuringSave).toEqual([800, 400]);
    const [retry] = onSave.mock.calls[1];
    expect([retry.width, retry.height]).toEqual([0, 0]);
    expect(onClose).not.toHaveBeenCalled();
  });

  it('releases pointer capture on unmount', () => {
    const { canvas, unmount } = setup();
    fireEvent.pointerDown(canvas, pointer(70, 100));
    unmount();
    expect(canvas.releasePointerCapture).toHaveBeenCalledExactlyOnceWith(1);
  });
});
