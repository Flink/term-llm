import type { TimelineSeries } from '../src/api/proxy-timeline';
import { button, el } from './dom';
import { amountNodes, amountView } from './timeline-breakdown';

const rowLimit = 20;
let detailSequence = 0;

export interface DetailColumn {
  label: string;
  /** Counts that need attention, such as incomplete requests. */
  warn?: boolean;
}

export interface DetailRow {
  series: TimelineSeries;
  amount: string;
  /** One value per extra column; undefined renders as a dash. */
  cells: (string | undefined)[];
}

export interface DetailContent {
  heading: string;
  total?: string;
  nameLabel: string;
  amountLabel: string;
  columns: DetailColumn[];
  rows: DetailRow[];
  hasPrevious: boolean;
  hasNext: boolean;
}

/** Pinned interval details, laid out under the chart so they never cover a bar. */
export function timelineDetail(actions: { dismiss: () => void; step: (delta: -1 | 1) => void }) {
  const view = el('div');
  view.className = 'timeline-detail';
  view.role = 'region';
  view.hidden = true;
  const card = el('div');
  card.className = 'timeline-detail-card';
  view.append(card);
  const title = el('strong');
  title.id = `timeline-detail-title-${++detailSequence}`;
  title.setAttribute('aria-live', 'polite');
  view.setAttribute('aria-labelledby', title.id);
  const previous = button('‹', () => actions.step(-1));
  previous.className = 'timeline-detail-step';
  previous.setAttribute('aria-label', 'Previous interval');
  const next = button('›', () => actions.step(1));
  next.className = 'timeline-detail-step';
  next.setAttribute('aria-label', 'Next interval');
  const total = el('b');
  total.className = 'timeline-detail-total';
  const close = button('×', actions.dismiss);
  close.className = 'timeline-detail-step timeline-detail-close';
  close.setAttribute('aria-label', 'Dismiss bucket details');
  const head = el('div', previous, title, next, total, close);
  head.className = 'timeline-detail-head';
  const content = el('div');
  card.append(head, content);

  function show(detail: DetailContent, colour: (key: string) => string) {
    title.textContent = detail.heading;
    // Stepping onto the first or last interval disables the focused button.
    const stranded =
      (document.activeElement === previous && !detail.hasPrevious) ||
      (document.activeElement === next && !detail.hasNext);
    previous.disabled = !detail.hasPrevious;
    next.disabled = !detail.hasNext;
    if (stranded) close.focus();
    total.replaceChildren(...amountNodes(detail.total ?? ''));
    // Drop extra columns nobody in this interval has a value for.
    const shown = detail.columns.flatMap((column, index) =>
      detail.rows.some((row) => row.cells[index] !== undefined) ? [{ column, index }] : [],
    );
    const header = el(
      'tr',
      el('th', detail.nameLabel),
      el('th', detail.amountLabel),
      ...shown.map(({ column }) => el('th', column.label)),
    );
    for (const cell of header.children) cell.setAttribute('scope', 'col');
    const body = el('tbody');
    function row(entry: DetailRow) {
      const swatch = el('i');
      swatch.className = 'timeline-swatch';
      swatch.style.backgroundColor = colour(entry.series.key);
      const name = el('th', el('span', swatch, entry.series.label));
      name.setAttribute('scope', 'row');
      const amount = amountView('td', entry.amount);
      amount.className = `${amount.className} timeline-detail-amount`.trim();
      const cells = shown.map(({ column, index }) => {
        const value = entry.cells[index];
        const cell = el('td', value ?? '—');
        if (value === undefined) cell.className = 'timeline-detail-empty';
        else if (column.warn) cell.className = 'timeline-detail-warn';
        return cell;
      });
      return el('tr', name, amount, ...cells);
    }
    for (const entry of detail.rows.slice(0, rowLimit)) body.append(row(entry));
    if (!detail.rows.length) {
      const empty = el('td', 'No activity');
      empty.colSpan = 2 + shown.length;
      empty.className = 'timeline-detail-empty';
      body.append(el('tr', empty));
    }
    const table = el('table', el('thead', header), body);
    const scroller = el('div', table);
    scroller.className = 'timeline-detail-scroll';
    const parts: HTMLElement[] = [scroller];
    if (detail.rows.length > rowLimit) {
      const remaining = detail.rows.length - rowLimit;
      const more = button(
        `${remaining} more ${remaining === 1 ? 'contributor' : 'contributors'}`,
        () => {
          for (const entry of detail.rows.slice(rowLimit)) body.append(row(entry));
          more.remove();
        },
      );
      more.className = 'timeline-detail-more';
      parts.push(more);
    }
    content.replaceChildren(...parts);
    view.hidden = false;
  }

  return {
    view,
    show,
    hide() {
      view.hidden = true;
      content.replaceChildren();
    },
  };
}
