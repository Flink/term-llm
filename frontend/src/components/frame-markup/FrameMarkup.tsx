import type { JSX, Ref } from 'preact';
import { useId, useImperativeHandle, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Icon } from '../Icon';
import { clamp, createFrameInk, framePoint, LABEL_BACKGROUND, type Point } from './frame-ink';
import { useTextLane } from './text-lane';
import './frame-markup.css';

const NO_SCROLL = { preventScroll: true };

const INKS = [
  { name: 'Coral', color: '#ec6552' },
  { name: 'Gold', color: '#ffd460' },
  { name: 'Ice', color: '#80d8ee' },
  { name: 'White', color: '#ffffff' },
] as const;

export type EditState = () => 'clean' | 'dirty' | 'saving';

/** In-place editor for one immutable capture. onSave may read its output until it settles. */
export function FrameMarkup({
  frame,
  name,
  onSave,
  onClose,
  focusOnOpen = true,
  stateRef,
}: {
  frame: HTMLCanvasElement;
  focusOnOpen?: boolean;
  stateRef?: Ref<EditState>;
  name: string;
  onSave: (canvas: HTMLCanvasElement) => Promise<void>;
  onClose: () => void;
}): JSX.Element {
  const nameId = useId();
  const hintId = useId();
  const colorsId = useId();
  const discardId = useId();
  const root = useRef<HTMLElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const undoButton = useRef<HTMLButtonElement>(null);
  const redoButton = useRef<HTMLButtonElement>(null);
  const palette = useRef<HTMLDivElement>(null);
  const swatch = useRef<HTMLButtonElement>(null);
  const discard = useRef<HTMLDialogElement>(null);
  const previousFocus = useRef<HTMLElement | null>(null);
  const ink = useRef<ReturnType<typeof createFrameInk> | null>(null);
  const saveLock = useRef(false);
  const [mode, setMode] = useState<'pen' | 'text'>('pen');
  const [inkIndex, setInkIndex] = useState(0);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [saving, setSaving] = useState(false);
  const [unavailable, setUnavailable] = useState(false);
  const [error, setError] = useState('');
  const [history, setHistory] = useState({ undo: false, redo: false });
  const [anchor, setAnchor] = useState<Point | null>(null);
  const target = anchor ?? { x: frame.width / 2, y: frame.height / 2 };
  const { color, name: colorName } = INKS[inkIndex];
  const label = useTextLane(frame, canvas);
  const dirty = () =>
    ink.current?.drawing || ink.current?.canUndo || ink.current?.canRedo || label.hasText();
  // Read at the switch decision itself: pointer capture and textarea input can
  // change without rendering, and a save locks before the first await.
  useImperativeHandle(
    stateRef ?? null,
    () => () => (saveLock.current ? 'saving' : dirty() ? 'dirty' : 'clean'),
  );
  const idle = !saving && !confirm && !unavailable;

  useLayoutEffect(() => {
    const surface = canvas.current;
    if (!surface) return;
    try {
      const controller = createFrameInk(frame, surface);
      ink.current = controller;
      if (focusOnOpen) surface.focus(NO_SCROLL);
      return () => {
        ink.current = null;
        controller.dispose();
      };
    } catch {
      setUnavailable(true);
      setError('Could not open the drawing surface.');
      if (focusOnOpen) root.current?.focus(NO_SCROLL);
    }
  }, [frame, focusOnOpen]);

  useLayoutEffect(() => {
    if (confirm) discard.current?.showModal();
    else if (previousFocus.current) {
      const previous = previousFocus.current;
      previousFocus.current = null;
      (previous.isConnected ? previous : canvas.current)?.focus(NO_SCROLL);
    }
  }, [confirm]);

  const focusFrame = () => canvas.current?.focus(NO_SCROLL);
  const updateHistory = () => {
    const undo = !!ink.current?.canUndo;
    const redo = !!ink.current?.canRedo;
    const active = document.activeElement;
    if ((!undo && active === undoButton.current) || (!redo && active === redoButton.current))
      focusFrame();
    setHistory({ undo, redo });
  };
  const commitLabel = () => {
    const mark = label.take(color);
    if (mark && ink.current) {
      ink.current.addText(mark);
      updateHistory();
    }
  };
  const openLabel = (point: Point, width: number) => {
    commitLabel();
    setAnchor(point);
    label.start(point, width);
  };
  const setTool = (next: typeof mode) => {
    if (!idle || saveLock.current) return;
    ink.current?.cancel();
    if (next === 'pen' && label.active) commitLabel();
    setMode(next);
    if (next === 'text' && !label.active) focusFrame();
  };
  const step = (direction: 'undo' | 'redo') => {
    if (!idle || saveLock.current) return;
    ink.current?.step(direction);
    updateHistory();
  };
  const requestClose = () => {
    if (saveLock.current || confirm) return;
    if (dirty()) {
      const active = root.current?.ownerDocument.activeElement;
      previousFocus.current =
        active instanceof HTMLElement && root.current?.contains(active) ? active : canvas.current;
      setPaletteOpen(false);
      setConfirm(true);
    } else onClose();
  };
  const closePalette = () => {
    setPaletteOpen(false);
    swatch.current?.focus(NO_SCROLL);
  };
  const save = async () => {
    const controller = ink.current;
    if (!idle || !controller || saveLock.current || controller.drawing) return;
    saveLock.current = true;
    setPaletteOpen(false);
    setSaving(true);
    setError('');
    let output: HTMLCanvasElement | undefined;
    try {
      if (label.active) commitLabel();
      output = controller.snapshot();
      await onSave(output);
      // Acceptance closes the editor in the host. Keep the lock until then.
    } catch (reason) {
      if (ink.current !== controller) return;
      setError(
        `${reason instanceof Error && reason.message ? reason.message : 'Could not add this frame to the draft.'} Your marks are still here.`,
      );
      saveLock.current = false;
      setSaving(false);
    } finally {
      if (output) output.width = output.height = 0;
    }
  };

  const keyboard = (event: KeyboardEvent) => {
    if (event.isComposing || label.composing.current || event.keyCode === 229) {
      if (event.key === 'Escape') event.stopPropagation();
      return;
    }
    const inLabel = event.target === label.textarea.current;
    if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      if (saveLock.current) return;
      if (confirm) setConfirm(false);
      else if (paletteOpen) closePalette();
      else if (label.active) {
        label.reset();
        focusFrame();
      } else if (!ink.current?.cancel()) requestClose();
      return;
    }
    if (!idle || saveLock.current) return;
    if (inLabel) {
      if (event.key === 'Enter' && !event.shiftKey) {
        event.preventDefault();
        commitLabel();
        focusFrame();
      }
      // Let the owning dialog keep its Tab focus trap while the input is open.
      if (event.key !== 'Tab') event.stopPropagation();
      return;
    }
    if ((event.ctrlKey || event.metaKey) && !event.altKey) {
      const key = event.key.toLowerCase();
      if (key === 'z' || key === 'y') {
        event.preventDefault();
        event.stopPropagation();
        step(key === 'y' || event.shiftKey ? 'redo' : 'undo');
        return;
      }
    }
    if (mode !== 'text' || event.target !== canvas.current || !canvas.current) return;
    if (event.key === 'Enter') {
      event.preventDefault();
      event.stopPropagation();
      openLabel(target, canvas.current.getBoundingClientRect().width);
    } else if (['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(event.key)) {
      event.preventDefault();
      event.stopPropagation();
      const fraction = event.shiftKey ? 0.05 : 0.01;
      setAnchor((point) => {
        const start = point ?? target;
        return {
          x: clamp(
            start.x +
              fraction *
                frame.width *
                (Number(event.key === 'ArrowRight') - Number(event.key === 'ArrowLeft')),
            frame.width,
          ),
          y: clamp(
            start.y +
              fraction *
                frame.height *
                (Number(event.key === 'ArrowDown') - Number(event.key === 'ArrowUp')),
            frame.height,
          ),
        };
      });
    }
  };

  return (
    <section
      ref={root}
      class="frame-markup"
      aria-label="Mark up frame"
      aria-describedby={nameId}
      tabIndex={-1}
      style={{
        '--markup-frame-width': `${frame.width}px`,
        '--markup-frame-ratio': frame.width / frame.height,
        '--markup-ink': color,
      }}
      onKeyDown={keyboard}
      onPointerDown={(event) => {
        event.stopPropagation();
        if (!palette.current?.contains(event.target as Node)) setPaletteOpen(false);
      }}
      onPointerMove={(event) => event.stopPropagation()}
      onPointerUp={(event) => event.stopPropagation()}
      onDblClick={(event) => event.stopPropagation()}
      onWheel={(event) => event.stopPropagation()}
    >
      <div class="frame-markup-head" inert={confirm || undefined}>
        <Icon name="edit" />
        <span id={nameId} class="frame-markup-name" title={name}>
          {name}
        </span>
        <div class="frame-markup-history" role="group" aria-label="Markup history">
          <button
            type="button"
            ref={undoButton}
            aria-label="Undo"
            title="Undo"
            aria-keyshortcuts="Control+Z Meta+Z"
            disabled={!idle || !history.undo}
            onClick={() => step('undo')}
          >
            <Icon name="steer" class="frame-markup-undo-icon" />
          </button>
          <button
            type="button"
            ref={redoButton}
            aria-label="Redo"
            title="Redo"
            aria-keyshortcuts="Control+Shift+Z Meta+Shift+Z Control+Y"
            disabled={!idle || !history.redo}
            onClick={() => step('redo')}
          >
            <Icon name="steer" />
          </button>
        </div>
        <button
          type="button"
          data-markup-focus={unavailable && !confirm ? '' : undefined}
          aria-label="Close editor"
          title="Close editor"
          aria-disabled={saving || undefined}
          onClick={requestClose}
        >
          <Icon name="close" />
        </button>
      </div>
      <div inert={confirm || undefined}>
        <div class="frame-markup-stage">
          <div class="frame-markup-bitmap">
            <canvas
              ref={canvas}
              class="frame-markup-canvas"
              data-tool={mode}
              data-markup-focus={!confirm && !unavailable ? '' : undefined}
              width={frame.width}
              height={frame.height}
              tabIndex={idle ? 0 : -1}
              aria-label="Frozen frame"
              aria-describedby={hintId}
              onPointerDown={(event) => {
                if (!idle || saveLock.current) return;
                if (mode === 'pen') ink.current?.begin(event, color);
                else if (event.isPrimary && event.button === 0) {
                  // Do not wait for a compatibility click: touch browsers can suppress it
                  // after a drag. Preserve the textarea's focus instead of focusing canvas.
                  event.preventDefault();
                  const box = event.currentTarget.getBoundingClientRect();
                  if (box.width && box.height) openLabel(framePoint(event, box, frame), box.width);
                }
              }}
              onPointerMove={(event) => ink.current?.sample(event)}
              onPointerUp={(event) => {
                if (ink.current?.finish(event)) updateHistory();
              }}
              onPointerCancel={(event) => ink.current?.cancelPointer(event.pointerId)}
              onLostPointerCapture={(event) => ink.current?.cancelPointer(event.pointerId)}
            />
            {mode === 'text' && !label.active && (
              <span
                class="frame-markup-target"
                aria-hidden="true"
                style={{
                  left: `${(target.x * 100) / frame.width}%`,
                  top: `${(target.y * 100) / frame.height}%`,
                }}
              />
            )}
            <div
              ref={label.entry}
              class="frame-markup-label"
              style={{ background: LABEL_BACKGROUND }}
              hidden={!label.active}
            >
              <span ref={label.mirror} class="frame-markup-mirror" aria-hidden="true" />
              <textarea
                ref={label.textarea}
                aria-label="Frame label"
                aria-describedby={hintId}
                rows={1}
                maxLength={90}
                autoComplete="off"
                enterkeyhint="done"
                onInput={label.syncMirror}
                onCompositionStart={() => {
                  label.composing.current = true;
                }}
                onCompositionEnd={() => {
                  label.composing.current = false;
                  label.syncMirror();
                }}
              />
            </div>
          </div>
        </div>
        <div class="frame-markup-tools" role="group" aria-label="Markup tools">
          <div class="frame-markup-mode" role="group" aria-label="Drawing mode">
            <button
              type="button"
              aria-pressed={mode === 'pen'}
              disabled={!idle}
              onClick={() => setTool('pen')}
            >
              <Icon name="edit" />
              Pen
            </button>
            <button
              type="button"
              aria-pressed={mode === 'text'}
              disabled={!idle}
              onClick={() => setTool('text')}
            >
              <Icon name="type" />
              Text
            </button>
          </div>
          <div class="frame-markup-palette" ref={palette}>
            <button
              type="button"
              ref={swatch}
              class="frame-markup-swatch"
              title="Choose ink colour"
              aria-label={`Ink colour: ${colorName}`}
              aria-expanded={paletteOpen}
              aria-controls={colorsId}
              disabled={!idle}
              onClick={() => setPaletteOpen(!paletteOpen)}
            />
            <div
              id={colorsId}
              class="frame-markup-colors"
              role="group"
              aria-label="Ink colours"
              hidden={!paletteOpen}
            >
              {INKS.map((choice, index) => (
                <button
                  key={choice.name}
                  type="button"
                  class="frame-markup-swatch"
                  style={{ '--markup-ink': choice.color }}
                  aria-label={`${choice.name} ink`}
                  title={`${choice.name} ink`}
                  aria-pressed={inkIndex === index}
                  onClick={() => {
                    setInkIndex(index);
                    closePalette();
                  }}
                />
              ))}
            </div>
          </div>
          {label.active && (
            <button
              type="button"
              disabled={!idle}
              onClick={() => {
                commitLabel();
                focusFrame();
              }}
            >
              Done
            </button>
          )}
          <button
            type="button"
            class="frame-markup-add"
            disabled={unavailable}
            aria-disabled={saving || undefined}
            onClick={() => void save()}
          >
            <Icon name="add" />
            {saving ? 'Adding…' : 'Add to draft'}
          </button>
          <span id={hintId} class="frame-markup-hint">
            {label.active
              ? 'Enter to place. Shift+Enter for a new line. Escape to cancel the label.'
              : mode === 'pen'
                ? 'Draw on this copy with a finger, pen, or mouse.'
                : 'Tap a spot, or use the arrow keys and Enter.'}
          </span>
        </div>
      </div>
      {saving && (
        <span class="visually-hidden" role="status">
          Adding frame to draft…
        </span>
      )}
      {error && (
        <p class="frame-markup-error" role="alert">
          {error}
        </p>
      )}
      {confirm && (
        <dialog ref={discard} aria-labelledby={discardId} onCancel={() => setConfirm(false)}>
          <strong id={discardId}>Discard your marks?</strong>
          <button type="button" data-markup-focus="" onClick={() => setConfirm(false)}>
            Keep editing
          </button>
          <button type="button" class="frame-markup-discard" onClick={onClose}>
            Discard
          </button>
        </dialog>
      )}
    </section>
  );
}
