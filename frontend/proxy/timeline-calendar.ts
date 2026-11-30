import { button, el, input } from './dom';
import { dailySpend, spendSummary, type CalendarContext } from './timeline-calendar-data';
import { isTimelineWarming, retryTimeline } from './timeline-retry';
import {
  civilDate,
  dateISO,
  dayCount,
  friendlyDay,
  monthStart,
  orderedDays,
  quickPicks,
  rangeLabel,
  typedDay,
  weekday,
  type DayRange,
} from './timeline-dates';

const formatDay = new Intl.DateTimeFormat(undefined, {
  dateStyle: 'full',
  timeZone: 'UTC',
  calendar: 'gregory',
});
const formatMonth = new Intl.DateTimeFormat(undefined, {
  month: 'long',
  calendar: 'gregory',
  year: 'numeric',
  timeZone: 'UTC',
});
const formatPercent = new Intl.NumberFormat(undefined, {
  style: 'percent',
  signDisplay: 'exceptZero',
  maximumFractionDigits: 1,
});
const dates = ({ from, to }: DayRange) => ({ from: dateISO(from), to: dateISO(to) });
const weekdays = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'];

export function calendarIcon(): SVGElement {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('viewBox', '0 0 16 16');
  svg.setAttribute('width', '14');
  svg.setAttribute('height', '14');
  svg.setAttribute('aria-hidden', 'true');
  const path = document.createElementNS(svg.namespaceURI, 'path');
  path.setAttribute(
    'd',
    'M4 3h8a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2ZM2 6.5h12M5.5 1.5v3M10.5 1.5v3',
  );
  path.setAttribute('fill', 'none');
  path.setAttribute('stroke', 'currentColor');
  path.setAttribute('stroke-width', '1.4');
  svg.append(path);
  return svg;
}

export function openCalendar(
  trigger: HTMLButtonElement,
  context: CalendarContext,
  initial: DayRange,
  apply: (range: DayRange) => void,
  openedByTouch = false,
): () => void {
  const dialog = el('dialog');
  dialog.className = 'timeline-calendar';
  dialog.setAttribute('aria-label', 'Choose a date range');
  const narrow = window.matchMedia('(max-width: 40rem)');
  const touch = openedByTouch || window.matchMedia('(pointer: coarse)').matches;
  const abort = new AbortController();
  let suppressClick = false;
  let peak = 1;
  const { earliest, today, format } = context;
  let selected = {
    from: Math.max(earliest, Math.min(initial.from, today)),
    to: Math.max(earliest, Math.min(initial.to, today)),
  };
  let active = selected.to;
  let lastMonth = monthStart(active);
  let anchor: number | undefined;
  let hover: number | undefined;
  let drag: { day: number; pointer: number; moved: boolean } | undefined;
  let series: ReturnType<typeof dailySpend> | undefined;
  let spendStatus = context.covered ? 'Loading spend…' : 'No retained history';
  let dirtyFields = false;
  const from = input();
  const to = input();
  const error = el('p');
  error.className = 'calendar-error';
  error.role = 'status';
  error.hidden = true;
  const fields = el('div', field('From', from), el('span', '→'), field('To', to));
  fields.className = 'calendar-fields';
  const picks = el('div', el('h3', 'Quick picks'));
  picks.className = 'calendar-picks';
  const choices = quickPicks(today, earliest).map(({ label, range }) => {
    const hint = el('span');
    const control = button(label, () => select(range, true));
    control.append(hint);
    control.disabled = range.from > range.to;
    picks.append(control);
    return { control, hint, range };
  });
  const months = el('div');
  months.className = 'calendar-months';
  const previous = nav('‹', 'Previous month', -1);
  const next = nav('›', 'Next month', 1);
  const hint = el(
    'p',
    touch
      ? 'Bars show daily spend · tap the first and last day, or tap a month name'
      : 'Bars show daily spend · drag across days, or click a month name',
  );
  hint.className = 'calendar-hint';
  const main = el('div', fields, error, months, hint);
  main.className = 'calendar-main';
  const rangeText = el('strong');
  const meta = el('span');
  const summary = el('div', rangeText, meta);
  summary.className = 'calendar-summary';
  summary.setAttribute('aria-live', 'polite');
  const spark = el('div');
  spark.className = 'calendar-spark';
  spark.setAttribute('aria-hidden', 'true');
  const commit = button('Apply', finish);
  commit.className = 'primary';
  const enter = el('kbd', '↵');
  enter.setAttribute('aria-hidden', 'true');
  commit.append(' ', enter);
  const actions = el('div', button('Cancel', close), commit);
  actions.className = 'calendar-actions';
  const footer = el('div', summary, spark, actions);
  footer.className = 'calendar-footer';
  dialog.append(picks, main, footer);
  document.body.append(dialog);
  trigger.setAttribute('aria-expanded', 'true');
  // Nonmodal: outside clicks can act on the underlying Home controls.
  if (typeof dialog.show === 'function') dialog.show();
  else dialog.open = true;
  syncFields();
  paintMonths();
  if (touch) focusDay();
  else from.focus({ preventScroll: true });
  position();
  window.addEventListener(
    'resize',
    () => {
      paintMonths();
      position();
    },
    { signal: abort.signal },
  );
  window.addEventListener('scroll', position, { capture: true, signal: abort.signal });
  document.addEventListener(
    'pointerdown',
    (event) => {
      if (
        event.target instanceof Node &&
        !dialog.contains(event.target) &&
        !trigger.contains(event.target)
      )
        close();
    },
    { signal: abort.signal },
  );
  document.addEventListener(
    'keydown',
    (event) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        close();
      }
    },
    { signal: abort.signal },
  );
  const cleanup = new MutationObserver(() => {
    if (!trigger.isConnected) close();
  });
  cleanup.observe(document.body, { childList: true, subtree: true });
  if (context.load)
    void retryTimeline(abort.signal, context.load, () => {
      spendStatus = 'Spend history is still being indexed';
      paintSelection();
    })
      .then((chart) => {
        if (!dialog.isConnected) return;
        series = dailySpend(chart, context.currency);
        peak = Math.max(1, ...Array.from(series.values(), (entry) => entry.micros ?? 0));
        for (const control of months.querySelectorAll<HTMLButtonElement>('.calendar-day'))
          paintDaySpend(control, Number(control.dataset.day));
        paintSelection();
      })
      .catch((error: unknown) => {
        if (!dialog.isConnected || isTimelineWarming(error)) return;
        spendStatus = 'Spend unavailable';
        paintSelection();
      });

  function close() {
    if (!dialog.isConnected) return;
    abort.abort();
    cleanup.disconnect();
    const restoreFocus = dialog.contains(document.activeElement);
    dialog.remove();
    trigger.setAttribute('aria-expanded', 'false');
    if (restoreFocus) trigger.focus({ preventScroll: true });
  }
  function position() {
    if (narrow.matches) {
      dialog.style.removeProperty('left');
      dialog.style.removeProperty('top');
      return;
    }
    const anchor =
      trigger.closest('.timeline-heading')?.getBoundingClientRect() ??
      trigger.getBoundingClientRect();
    const left = Math.max(8, Math.min(anchor.right, window.innerWidth - 8) - dialog.offsetWidth);
    dialog.style.left = `${left}px`;
    dialog.style.top = `${Math.max(8, Math.min(anchor.bottom + 8, window.innerHeight - dialog.offsetHeight - 8))}px`;
  }
  function field(name: string, control: HTMLInputElement) {
    control.autocomplete = 'off';
    control.spellcheck = false;
    control.addEventListener('input', () => {
      dirtyFields = true;
    });
    control.addEventListener('blur', () => parseFields());
    return el('label', el('span', name), control);
  }
  function syncFields() {
    from.value = friendlyDay(selected.from);
    to.value = friendlyDay(selected.to);
    dirtyFields = false;
    showError('');
  }
  function showError(message: string) {
    error.textContent = message;
    error.hidden = !message;
    commit.disabled = Boolean(message);
    position();
  }
  function parseFields() {
    if (!dirtyFields) return true;
    const start = typedDay(from.value, selected.from);
    const end = typedDay(to.value, selected.to);
    from.setAttribute(
      'aria-invalid',
      String(start === undefined || start < earliest || start > today),
    );
    to.setAttribute(
      'aria-invalid',
      String(
        end === undefined || end < earliest || end > today || (start !== undefined && start > end),
      ),
    );
    if (start === undefined || end === undefined)
      showError('Use YYYY-MM-DD or a month name, e.g. Nov 3.');
    else if (start > end || start < earliest || end > today)
      showError('Choose an ordered range within available dates.');
    else {
      select({ from: start, to: end }, true);
      return true;
    }
    return false;
  }
  function finish() {
    if (!parseFields()) return;
    close();
    apply(selected);
  }
  dialog.addEventListener('keydown', (event) => {
    if (
      event.key === 'Enter' &&
      (event.target === from || event.target === to || event.target === dialog)
    ) {
      event.preventDefault();
      finish();
    }
  });
  function select(range: DayRange, navigate = false) {
    selected = range;
    anchor = hover = undefined;
    from.removeAttribute('aria-invalid');
    to.removeAttribute('aria-invalid');
    syncFields();
    if (navigate) {
      active = range.to;
      lastMonth = monthStart(active);
      paintMonths();
    } else paintSelection();
  }
  function nav(text: string, label: string, by: number) {
    const control = button(text, () => {
      lastMonth = monthStart(lastMonth, by);
      paintMonths();
      const other = by < 0 ? next : previous;
      if (!control.disabled) control.focus();
      else if (!other.disabled) other.focus();
      else focusDay();
    });
    control.setAttribute('aria-label', label);
    control.className = `calendar-nav ${by < 0 ? 'prev' : 'next'}`;
    return control;
  }
  function paintMonths() {
    const single = narrow.matches;
    const earliestMonth = monthStart(earliest);
    const todayMonth = monthStart(today);
    // Bound the right pane, not the left: when all history is in one month,
    // a disabled past month is preferable to an entirely future month.
    lastMonth = Math.max(earliestMonth, Math.min(todayMonth, lastMonth));
    const firstMonth = single ? lastMonth : monthStart(lastMonth, -1);
    previous.disabled = lastMonth <= earliestMonth;
    next.disabled = lastMonth >= todayMonth;
    if (active < firstMonth || active >= monthStart(lastMonth, 1))
      active = Math.max(earliest, firstMonth);
    months.replaceChildren(
      ...(single
        ? [paintMonth(lastMonth, { previous, next })]
        : [paintMonth(firstMonth, { previous }), paintMonth(lastMonth, { next })]),
    );
    paintSelection();
  }
  function paintMonth(
    start: number,
    nav: { previous?: HTMLButtonElement; next?: HTMLButtonElement },
  ) {
    const name = formatMonth.format(civilDate(start));
    const end = monthStart(start, 1) - 1;
    const selectMonth = button(name, () =>
      select({ from: Math.max(start, earliest), to: Math.min(end, today) }),
    );
    selectMonth.setAttribute('aria-label', `Select ${name}`);
    selectMonth.disabled = end < earliest;
    const heading = el('h3', selectMonth);
    const title = el('div');
    if (nav.previous) title.append(nav.previous);
    title.append(heading);
    if (nav.next) title.append(nav.next);
    title.className = 'calendar-month-title';
    const header = el(
      'div',
      ...weekdays.map((day) => {
        const item = el('span', day.slice(0, 2));
        item.role = 'columnheader';
        item.setAttribute('aria-label', day);
        return item;
      }),
    );
    header.role = 'row';
    const grid = el('div', header);
    grid.className = 'calendar-grid';
    grid.role = 'grid';
    grid.setAttribute('aria-label', name);
    for (let monday = start - weekday(start); monday <= end; monday += 7) {
      const row = el('div');
      row.role = 'row';
      for (let day = monday; day < monday + 7; day++) {
        const cell = el('div');
        cell.role = 'gridcell';
        if (day >= start && day <= end) cell.append(dayButton(day));
        row.append(cell);
      }
      grid.append(row);
    }
    return el('div', title, grid);
  }
  function dayButton(day: number) {
    const date = civilDate(day);
    const control = button('');
    control.className = 'calendar-day';
    control.dataset.day = String(day);
    control.disabled = day < earliest || day > today;
    control.tabIndex = day === active && !control.disabled ? 0 : -1;
    if (day === today) control.setAttribute('aria-current', 'date');
    control.append(el('span', String(date.getUTCDate())), el('i'));
    paintDaySpend(control, day);
    control.addEventListener('focus', () => setActiveDay(day, control));
    control.addEventListener('click', (event) => choose(day, event.shiftKey));
    control.addEventListener('keydown', (event) => {
      const delta = { ArrowRight: 1, ArrowLeft: -1, ArrowUp: -7, ArrowDown: 7 }[event.key];
      if (delta === undefined) return;
      event.preventDefault();
      const target = Math.max(earliest, Math.min(today, day + delta));
      if (event.shiftKey) choose(target, true);
      if (!findDay(target)) {
        active = target;
        lastMonth = monthStart(target, target < day && !narrow.matches ? 1 : 0);
        paintMonths();
      }
      focusDay(target);
    });
    return control;
  }
  function paintDaySpend(control: HTMLButtonElement, day: number) {
    const spend = series?.get(day);
    const amount = !spend
      ? 'Spend unavailable'
      : !spend.activity
        ? 'No activity'
        : spend.micros === undefined
          ? 'Spend not measured'
          : `${spend.unknown ? '≥ ' : spend.estimated ? '≈ ' : ''}${format(spend.micros)}`;
    control.setAttribute('aria-label', `${formatDay.format(civilDate(day))} · ${amount}`);
    control.title = amount;
    const bar = control.querySelector('i')!;
    bar.style.height = `${spend?.micros ? 2 + 13 * Math.sqrt(spend.micros / peak) : 2}px`;
    bar.hidden = !series || control.disabled;
  }
  function findDay(day: number) {
    return months.querySelector<HTMLButtonElement>(`[data-day="${day}"]`);
  }
  function setActiveDay(day: number, control: HTMLButtonElement) {
    months
      .querySelector<HTMLButtonElement>('.calendar-day[tabindex="0"]')
      ?.setAttribute('tabindex', '-1');
    control.tabIndex = 0;
    active = day;
  }
  function focusDay(day = active) {
    const control = findDay(day);
    if (!control || control.disabled) return;
    setActiveDay(day, control);
    control.focus({ preventScroll: true });
  }
  function choose(day: number, extend: boolean) {
    if (extend) select(orderedDays(anchor ?? selected.from, day));
    else if (anchor !== undefined) select(orderedDays(anchor, day));
    else {
      select({ from: day, to: day });
      anchor = day;
      paintSelection();
    }
  }
  function eventDay(target: EventTarget | null) {
    const control =
      target instanceof Element
        ? target.closest<HTMLButtonElement>('.calendar-day:not(:disabled)')
        : null;
    return control ? Number(control.dataset.day) : undefined;
  }
  dialog.addEventListener(
    'click',
    (event) => {
      if (!suppressClick) return;
      suppressClick = false;
      event.preventDefault();
      event.stopPropagation();
    },
    true,
  );
  dialog.addEventListener(
    'pointerdown',
    () => {
      suppressClick = false;
    },
    true,
  );
  dialog.addEventListener(
    'keydown',
    () => {
      suppressClick = false;
    },
    true,
  );
  months.addEventListener('pointerdown', (event) => {
    const day = eventDay(event.target);
    if (
      day !== undefined &&
      event.isPrimary &&
      event.button === 0 &&
      !event.shiftKey &&
      event.pointerType !== 'touch'
    )
      drag = { day, pointer: event.pointerId, moved: false };
  });
  months.addEventListener('pointerover', (event) => {
    const day = eventDay(event.target);
    if (day === undefined || (drag === undefined && anchor === undefined)) return;
    hover = day;
    if (drag && day !== drag.day) drag.moved = true;
    paintSelection();
  });
  months.addEventListener('pointerleave', () => {
    hover = undefined;
    paintSelection();
  });
  window.addEventListener(
    'pointercancel',
    () => {
      drag = undefined;
      hover = undefined;
      paintSelection();
    },
    { signal: abort.signal },
  );
  window.addEventListener(
    'pointerup',
    (event) => {
      if (!drag || drag.pointer !== event.pointerId) return;
      const moved = drag.moved;
      const start = drag.day;
      drag = undefined;
      if (!moved || hover === undefined) return;
      const end = hover;
      select(orderedDays(start, end));
      // Mouseup may synthesize a click on the same cell after the drag commit.
      suppressClick = true;
      focusDay(end);
    },
    { signal: abort.signal },
  );
  function paintSelection() {
    const settingEnd = anchor !== undefined;
    from.toggleAttribute('data-next-endpoint', !settingEnd);
    to.toggleAttribute('data-next-endpoint', settingEnd);
    (settingEnd ? from : to).removeAttribute('aria-description');
    (settingEnd ? to : from).setAttribute(
      'aria-description',
      'The next day click sets this endpoint.',
    );
    const start = drag?.day ?? anchor;
    const preview =
      start !== undefined && hover !== undefined ? orderedDays(start, hover) : undefined;
    const shown = preview ?? selected;
    for (const cell of months.querySelectorAll<HTMLButtonElement>('.calendar-day')) {
      const day = Number(cell.dataset.day);
      const inRange = !cell.disabled && day >= shown.from && day <= shown.to;
      cell
        .closest('[role="gridcell"]')
        ?.setAttribute('aria-selected', String(day >= selected.from && day <= selected.to));
      cell.classList.toggle('in-range', inRange);
      cell.classList.toggle('range-start', inRange && day === shown.from);
      cell.classList.toggle('range-end', inRange && day === shown.to);
      cell.classList.toggle('preview', inRange && Boolean(preview));
    }
    const pressed = choices.find(
      ({ range }) => range.from === selected.from && range.to === selected.to,
    );
    for (const { control, hint, range } of choices) {
      control.setAttribute('aria-pressed', String(control === pressed?.control));
      if (series && !hint.textContent && !control.disabled)
        hint.textContent = spendText(spendSummary(series, range));
    }
    rangeText.textContent = rangeLabel(dates(shown));
    const n = dayCount(shown);
    const label = `${n} ${n === 1 ? 'day' : 'days'}`;
    if (!series) {
      meta.textContent = `${label} · ${spendStatus}`;
      return;
    }
    const total = spendSummary(series, shown);
    const prior =
      shown.from - n >= earliest
        ? spendSummary(series, { from: shown.from - n, to: shown.from - 1 })
        : undefined;
    const eligible = !(shown.from - n === earliest && context.partialHistoryDay);
    const delta =
      eligible && prior?.amount && total.amount !== undefined && !prior.unknown && !total.unknown
        ? ` · ${formatPercent.format((total.amount - prior.amount) / prior.amount)} vs prior`
        : '';
    meta.textContent = `${label} · ${spendText(total) || 'Spend not measured'}${delta}`;
    const max = Math.max(1, ...total.series);
    spark.replaceChildren(
      ...total.series.map((value) => {
        const bar = el('i');
        bar.style.height = `${Math.max(5, (100 * value) / max)}%`;
        return bar;
      }),
    );
  }
  function spendText(total: ReturnType<typeof spendSummary>) {
    return total.amount === undefined
      ? ''
      : `${total.unknown ? '≥ ' : total.estimated ? '≈ ' : ''}${format(total.amount)}`;
  }
  return close;
}
