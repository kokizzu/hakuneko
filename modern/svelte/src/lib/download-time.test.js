import assert from 'node:assert/strict';
import test from 'node:test';
import { elapsedDuration } from './download-time.js';

test('formats short elapsed download durations with seconds', () => {
  assert.equal(elapsedDuration('2026-12-07T03:00:00Z', Date.parse('2026-12-07T03:04:08Z')), '4m 08s');
});

test('formats long elapsed download durations with days and zero-padded fields', () => {
  assert.equal(elapsedDuration('2026-12-05T03:00:00Z', Date.parse('2026-12-07T07:05:06Z')), '2d 04h 05m 06s');
});

test('handles missing or future download start times without negative durations', () => {
  assert.equal(elapsedDuration('', Date.parse('2026-12-07T03:00:00Z')), 'unknown');
  assert.equal(elapsedDuration('2026-12-07T04:00:00Z', Date.parse('2026-12-07T03:00:00Z')), '0s');
});
