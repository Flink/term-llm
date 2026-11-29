import { el } from './dom';
import { amountNodes } from './timeline-breakdown';

const peekLimit = 5;
const gap = 12;
/** Room left under the plot for the axis labels. */
const axisRoom = 28;

export interface PeekRow {
  key: string;
  label: string;
  amount: string;
}

/**
 * Hover card for one chart interval. It is pointer-transparent and hidden from
 * assistive technology: it never covers a bar's hit target, and the pinned
 * detail panel carries the accessible version of the same data.
 */
export function timelinePeek() {
  const view = el('div');
  view.className = 'timeline-peek';
  view.setAttribute('aria-hidden', 'true');

  function show(
    plot: HTMLElement,
    target: SVGGElement,
    heading: string,
    total: string,
    rows: PeekRow[],
    colour: (key: string) => string,
  ) {
    const label = el('span', heading);
    const amount = el('b', ...amountNodes(total));
    const head = el('div', label, amount);
    head.className = 'timeline-peek-head';
    const content: HTMLElement[] = [head];
    if (rows.length) {
      const list = el('div');
      list.className = 'timeline-peek-rows';
      for (const row of rows.slice(0, peekLimit)) {
        const swatch = el('i');
        swatch.className = 'timeline-swatch';
        swatch.style.backgroundColor = colour(row.key);
        list.append(swatch, el('span', row.label), el('b', ...amountNodes(row.amount)));
      }
      if (rows.length > peekLimit) {
        const more = el('span', `+${rows.length - peekLimit} more`);
        more.className = 'timeline-peek-more';
        list.append(more);
      }
      content.push(list);
    }
    view.replaceChildren(...content);
    view.classList.toggle('timeline-peek-empty', !rows.length);

    // Bars in the right half get the card on their left and vice versa, so a
    // sweep across the chart flips sides once rather than at every edge.
    const bounds = plot.getBoundingClientRect();
    const bar = (target.querySelector('.timeline-stack') ?? target).getBoundingClientRect();
    const slot = target.getBoundingClientRect();
    const width = view.offsetWidth;
    const height = view.offsetHeight;
    const centre = slot.left + slot.width / 2 - bounds.left;
    const onLeft = centre > bounds.width / 2;
    const x = onLeft ? bar.left - bounds.left - width - gap : bar.right - bounds.left + gap;
    const y = bar.top - bounds.top - 8;
    const appearing = !view.classList.contains('visible');
    view.classList.toggle('timeline-peek-instant', appearing);
    view.style.setProperty('--peek-origin', onLeft ? 'right' : 'left');
    view.style.setProperty(
      '--peek-x',
      `${Math.round(Math.max(0, Math.min(x, bounds.width - width)))}px`,
    );
    view.style.setProperty(
      '--peek-y',
      `${Math.round(Math.max(0, Math.min(y, bounds.height - height - axisRoom)))}px`,
    );
    view.classList.add('visible');
  }

  return {
    view,
    show,
    hide() {
      view.classList.remove('visible');
    },
  };
}
