import { afterEach, expect, it, vi } from 'vitest';
import type { MoneyTimeline, TimelineSeries } from '../src/api/proxy-timeline';
import {
  calendarContext,
  dailySpend,
  invalidateCalendarSpend,
  spendSummary,
} from './timeline-calendar-data';
import { isoDay } from './timeline-dates';

const total: TimelineSeries = {
  key: 'total',
  label: 'Total',
  costs: [],
  unknown_cost: 0,
  unknown_tokens: 0,
  plan: 0,
};
const bucket = (day: string, ...series: TimelineSeries[]) => ({
  start: `${day}T00:00:00Z`,
  end: `${day}T23:59:59Z`,
  label: day,
  series,
});
const chart: MoneyTimeline = {
  range: 'custom',
  timezone: 'UTC',
  start: '2026-11-16T00:00:00Z',
  end: '2026-11-20T17:00:00Z',
  history_start: '2026-11-16T00:00:00Z',
  currencies: ['USD', 'AUD'],
  buckets: [
    bucket('2026-11-16'),
    bucket('2026-11-17', { ...total, unknown_cost: 1 }),
    bucket('2026-11-18', {
      ...total,
      costs: [{ currency: 'AUD', micros: 1_000_000, estimated: false }],
    }),
  ],
};

afterEach(() => {
  invalidateCalendarSpend();
  vi.useRealTimers();
});

it('reuses settled calendar spend until the 60-second TTL, then revalidates on reopen', async () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date('2026-11-20T17:00:00Z'));
  const fetch = vi.fn().mockResolvedValue(chart);
  const open = () => calendarContext(chart, 'USD', String, fetch).load!();
  await open();
  vi.advanceTimersByTime(59_999);
  await open();
  expect(fetch).toHaveBeenCalledTimes(1);
  vi.advanceTimersByTime(1);
  await open();
  expect(fetch).toHaveBeenCalledTimes(2);
});

it('does not reuse or republish calendar spend that was pending at explicit refresh', async () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date('2026-11-20T17:00:00Z'));
  let resolve!: (chart: MoneyTimeline) => void;
  const pending = new Promise<MoneyTimeline>((done) => {
    resolve = done;
  });
  const fresh = { ...chart, buckets: [] };
  const fetch = vi.fn().mockReturnValueOnce(pending).mockResolvedValue(fresh);
  const open = () => calendarContext(chart, 'USD', String, fetch).load!();
  expect(open()).toBe(pending);
  invalidateCalendarSpend();
  expect(await open()).toBe(fresh);
  resolve(chart);
  await pending;
  expect(await open()).toBe(fresh);
  expect(fetch).toHaveBeenCalledTimes(2);
});

it('counts loaded empty days as zero and limits unknowns to missing or unpriced evidence', () => {
  const days = dailySpend(chart, 'USD');
  const summary = (from: number, to = from) => spendSummary(days, { from, to });
  const first = isoDay('2026-11-16')!;
  expect(summary(first)).toMatchObject({ amount: 0, unknown: false });
  expect(summary(first + 1)).toMatchObject({ amount: undefined, unknown: true });
  expect(summary(first + 2)).toMatchObject({ amount: 0, unknown: false });
  expect(summary(first + 3)).toMatchObject({ amount: undefined, unknown: true });
  expect(summary(first, first + 1)).toMatchObject({ amount: 0, unknown: true });
});
