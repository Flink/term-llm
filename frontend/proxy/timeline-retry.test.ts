import { afterEach, expect, it, vi } from 'vitest';
import { ProxyAPIError } from '../src/api/proxy-client';
import { retryTimeline } from './timeline-retry';

afterEach(() => vi.useRealTimers());

it('backs off after Retry-After and stops after three retries', async () => {
  vi.useFakeTimers();
  const warming = new ProxyAPIError(503, 'Warming', '5');
  const request = vi.fn().mockRejectedValue(warming);
  const show = vi.fn();
  const result = retryTimeline(new AbortController().signal, request, show).catch((error) => error);
  expect(request).toHaveBeenCalledTimes(1);
  for (const [index, delay] of [5_000, 10_000, 20_000].entries()) {
    await vi.advanceTimersByTimeAsync(delay - 1);
    expect(request).toHaveBeenCalledTimes(index + 1);
    await vi.advanceTimersByTimeAsync(1);
    expect(request).toHaveBeenCalledTimes(index + 2);
  }
  expect(await result).toBe(warming);
  expect(show).toHaveBeenCalledTimes(1);
});

it('honors HTTP dates and never retries earlier than an over-budget server hint', async () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date('2026-11-20T00:00:00Z'));
  const warming = new ProxyAPIError(503, 'Warming', '120');
  const request = vi
    .fn()
    .mockRejectedValueOnce(new ProxyAPIError(503, 'Warming', 'Fri, 20 Nov 2026 00:00:07 GMT'))
    .mockRejectedValue(warming);
  const result = retryTimeline(new AbortController().signal, request, vi.fn()).catch(
    (error) => error,
  );
  await vi.advanceTimersByTimeAsync(6999);
  expect(request).toHaveBeenCalledTimes(1);
  await vi.advanceTimersByTimeAsync(1);
  expect(request).toHaveBeenCalledTimes(2);
  expect(await result).toBe(warming);
});

it('does not retry a 503 with no Retry-After', async () => {
  const error = new ProxyAPIError(503, 'Other outage');
  const request = vi.fn().mockRejectedValue(error);
  const show = vi.fn();
  await expect(retryTimeline(new AbortController().signal, request, show)).rejects.toBe(error);
  expect(request).toHaveBeenCalledTimes(1);
  expect(show).not.toHaveBeenCalled();
});
