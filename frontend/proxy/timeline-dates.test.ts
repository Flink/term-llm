import { expect, it } from 'vitest';
import {
  dateISO,
  friendlyDay,
  isoDay,
  localDay,
  mappedPreset,
  orderedDays,
  quickPicks,
  rangeLabel,
  typedDay,
  validDates,
} from './timeline-dates';

const day = (date: string) => isoDay(date)!;
it('accepts exact ISO and unambiguous English month names only', () => {
  expect(typedDay('NOV 3', day('2026-01-02'))).toBe(day('2026-11-03'));
  expect(typedDay('3 november', day('2026-01-02'))).toBe(day('2026-11-03'));
  expect(typedDay('Nov 3, 2025', day('2026-01-02'))).toBe(day('2025-11-03'));
  expect(typedDay('3 November 2025', day('2026-01-02'))).toBe(day('2025-11-03'));
  expect(typedDay('2024-02-29', day('2026-01-02'))).toBe(day('2024-02-29'));
  for (const bad of ['11/3', '3/11', '2026-2-01', '2026-02-29', '31 apr', 'novermber 3', 'today']) {
    expect(typedDay(bad, day('2026-01-02'))).toBeUndefined();
  }
});
it('uses civil days over DST and Monday/month boundaries', () => {
  const today = localDay(new Date('2026-11-01T04:30:00Z'), 'America/New_York');
  const presets = new Map(quickPicks(today, today - 399).map(({ label, range }) => [label, range]));
  expect(presets.get('This week')).toEqual({ from: day('2026-10-26'), to: day('2026-11-01') });
  expect(presets.get('Last month')).toEqual({ from: day('2026-10-01'), to: day('2026-10-31') });
  expect(mappedPreset(presets.get('Last 7 days')!, today)).toBe('7d');
  expect(mappedPreset(presets.get('Yesterday')!, today)).toBe('custom');
  expect(dateISO(localDay(new Date('2026-11-01T18:20:00Z'), 'Asia/Kathmandu'))).toBe('2026-11-02');
  expect(dateISO(localDay(new Date('2026-11-01T18:20:00Z'), 'Asia/Kolkata'))).toBe('2026-11-01');
});
it('orders range endpoints and enforces inclusive date limits', () => {
  const today = day('2026-11-20');
  expect(orderedDays(today, today - 6)).toEqual({ from: today - 6, to: today });
  expect(validDates({ from: dateISO(today - 399), to: dateISO(today) }, today)).toBeDefined();
  expect(validDates({ from: dateISO(today - 400), to: dateISO(today) }, today)).toBeUndefined();
  expect(validDates({ from: dateISO(today), to: dateISO(today + 1) }, today)).toBeUndefined();
  const range = { from: '2026-11-03', to: '2026-11-16' };
  expect(rangeLabel(range, 'en-US')).toBe('Nov 3\u2009–\u200916');
  expect(rangeLabel(range, 'en-AU')).toBe('3–16 Nov');
});

it.each(['en-AU', 'en-US', 'fr-FR', 'de-DE', 'ja-JP', 'ar-SA'])(
  'round-trips displayed dates in %s',
  (locale) => {
    const selected = day('2026-11-20');
    expect(typedDay(friendlyDay(selected, locale), day('2025-01-01'), locale)).toBe(selected);
    expect(typedDay('20/11/2026', selected, locale)).toBeUndefined();
  },
);
