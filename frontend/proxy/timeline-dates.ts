import type { ChartRange, TimelineDates } from '../src/api/proxy-timeline';

const dayMillis = 86_400_000;
const monthNames =
  'january february march april may june july august september october november december'.split(
    ' ',
  );
export const maxRangeDays = 400;

// A civil day is an integer, independent of browser offsets and DST. Only
// timezone conversion at the API/display boundary uses an instant.
export function civilDate(day: number): Date {
  return new Date(day * dayMillis);
}
export function dateISO(day: number): string {
  return civilDate(day).toISOString().slice(0, 10);
}
export function isoDay(value: unknown): number | undefined {
  if (typeof value !== 'string' || !/^(?!0000)\d{4}-\d{2}-\d{2}$/.test(value)) return;
  const day = Date.parse(`${value}T00:00:00Z`) / dayMillis;
  if (Number.isInteger(day) && dateISO(day) === value) return day;
}
export function localDay(instant: Date, timezone?: string): number {
  const parts = new Intl.DateTimeFormat('en-CA', {
    timeZone: timezone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).formatToParts(instant);
  const get = (part: Intl.DateTimeFormatPartTypes) =>
    parts.find((item) => item.type === part)?.value;
  return isoDay(`${get('year')?.padStart(4, '0')}-${get('month')}-${get('day')}`)!;
}
const endpointOptions: Intl.DateTimeFormatOptions = {
  weekday: 'short',
  day: 'numeric',
  month: 'short',
  year: 'numeric',
  timeZone: 'UTC',
  calendar: 'gregory',
};
const endpointDate = new Intl.DateTimeFormat(undefined, endpointOptions);
function endpointFormatter(locale?: string) {
  return locale ? new Intl.DateTimeFormat(locale, endpointOptions) : endpointDate;
}
export function friendlyDay(day: number, locale?: string): string {
  return endpointFormatter(locale).format(civilDate(day));
}

function readFriendlyDay(text: string, formatter: Intl.DateTimeFormat): number | undefined {
  // Match the locale's field order and punctuation, then verify the exact date
  // (including the weekday). Do not delegate ambiguous input to Date.parse.
  const sample = formatter.formatToParts(new Date(Date.UTC(2026, 10, 20)));
  const fields = ['year', 'month', 'day'] as const;
  const pattern = sample
    .map(({ type, value }) =>
      type === 'year' || type === 'month' || type === 'day'
        ? `(?<${type}>.+?)`
        : type === 'weekday'
          ? '.+?'
          : value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'),
    )
    .join('');
  const parts = new RegExp(`^${pattern}$`, 'u').exec(text)?.groups;
  if (!parts) return;
  const { locale, numberingSystem } = formatter.resolvedOptions();
  const digits = new Intl.NumberFormat(locale, { numberingSystem, useGrouping: false });
  const numeral = new Map(Array.from({ length: 10 }, (_, n) => [digits.format(n), String(n)]));
  const latin = (value: string) =>
    Array.from(value, (digit) => numeral.get(digit) ?? digit).join('');
  const [year, month, date] = fields.map((field) => parts[field]!);
  const monthIndex = monthNames.findIndex((_, i) =>
    formatter
      .formatToParts(new Date(Date.UTC(2026, i, 20)))
      .some((part) => part.type === 'month' && part.value === month),
  );
  if (monthIndex < 0) return;
  const day = isoDay(
    `${latin(year).padStart(4, '0')}-${String(monthIndex + 1).padStart(2, '0')}-${latin(date).padStart(2, '0')}`,
  );
  if (day !== undefined && formatter.format(civilDate(day)) === text) return day;
}

export function typedDay(value: string, reference: number, locale?: string): number | undefined {
  const text = value.trim();
  const exact = isoDay(text);
  if (exact !== undefined) return exact;
  const lower = text.toLowerCase();
  const match = /^([a-z]+)\s+(\d{1,2})(?:,?\s+(\d{4}))?$/.exec(lower);
  const reverse = /^(\d{1,2})\s+([a-z]+)(?:\s+(\d{4}))?$/.exec(lower);
  const name = match?.[1] ?? reverse?.[2];
  const month = monthNames.findIndex((entry) => entry === name || entry.slice(0, 3) === name);
  if (month < 0) return readFriendlyDay(text, endpointFormatter(locale));
  const year =
    match?.[3] ?? reverse?.[3] ?? String(civilDate(reference).getUTCFullYear()).padStart(4, '0');
  return isoDay(
    `${year}-${String(month + 1).padStart(2, '0')}-${(match?.[2] ?? reverse![1]!).padStart(2, '0')}`,
  );
}
export interface DayRange {
  from: number;
  to: number;
}
export const dayCount = (range: DayRange) => range.to - range.from + 1;
export function validDates(
  dates: Partial<Pick<TimelineDates, 'from' | 'to'>>,
  today: number,
): DayRange | undefined {
  const from = isoDay(dates.from);
  const to = isoDay(dates.to);
  if (
    from === undefined ||
    to === undefined ||
    to > today ||
    from > to ||
    to - from >= maxRangeDays
  )
    return;
  return { from, to };
}
export function orderedDays(a: number, b: number): DayRange {
  return { from: Math.min(a, b), to: Math.max(a, b) };
}
export const weekday = (day: number) => (civilDate(day).getUTCDay() + 6) % 7;
export function monthStart(day: number, offset = 0): number {
  const date = civilDate(day);
  date.setUTCDate(1);
  date.setUTCMonth(date.getUTCMonth() + offset);
  return date.getTime() / dayMillis;
}
export function presetDays(range: Exclude<ChartRange, 'custom'>, today: number): DayRange {
  return { from: today - ({ today: 1, '7d': 7, '30d': 30 }[range] - 1), to: today };
}
export function mappedPreset(range: DayRange, today: number): ChartRange {
  if (range.to !== today) return 'custom';
  return ({ 1: 'today', 7: '7d', 30: '30d' } as const)[dayCount(range) as 1 | 7 | 30] ?? 'custom';
}
export function quickPicks(today: number, earliest: number): { label: string; range: DayRange }[] {
  const monday = today - weekday(today);
  const start = monthStart(today);
  return [
    { label: 'Today', range: presetDays('today', today) },
    { label: 'Yesterday', range: { from: today - 1, to: today - 1 } },
    { label: 'Last 7 days', range: presetDays('7d', today) },
    { label: 'Last 30 days', range: presetDays('30d', today) },
    { label: 'This week', range: { from: monday, to: today } },
    { label: 'Last week', range: { from: monday - 7, to: monday - 1 } },
    { label: 'This month', range: { from: start, to: today } },
    { label: 'Last month', range: { from: monthStart(today, -1), to: start - 1 } },
    { label: 'Last 90 days', range: { from: today - 89, to: today } },
    { label: 'All time', range: { from: earliest, to: today } },
  ].map(({ label, range }) => ({
    label,
    range: { from: Math.max(range.from, earliest), to: range.to },
  }));
}
const rangeOptions: Intl.DateTimeFormatOptions = {
  month: 'short',
  day: 'numeric',
  timeZone: 'UTC',
  calendar: 'gregory',
};
const shortRange = new Intl.DateTimeFormat(undefined, rangeOptions);
const yearRange = new Intl.DateTimeFormat(undefined, { ...rangeOptions, year: 'numeric' });
export function rangeLabel(
  dates: Partial<Pick<TimelineDates, 'from' | 'to'>>,
  locale?: string,
): string {
  const from = isoDay(dates.from);
  const to = isoDay(dates.to);
  if (from === undefined || to === undefined || from > to) return 'Custom';
  const a = civilDate(from);
  const b = civilDate(to);
  const crossYear = a.getUTCFullYear() !== b.getUTCFullYear();
  const formatter = locale
    ? new Intl.DateTimeFormat(
        locale,
        crossYear ? { ...rangeOptions, year: 'numeric' } : rangeOptions,
      )
    : crossYear
      ? yearRange
      : shortRange;
  return from === to ? formatter.format(a) : formatter.formatRange(a, b);
}
