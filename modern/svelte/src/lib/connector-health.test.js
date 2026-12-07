import test from 'node:test';
import assert from 'node:assert/strict';
import { summarizeConnectorOutcomes } from './connector-health.js';

test('marks a connector faulty only after more than 100 errors and no successes', () => {
  assert.deepEqual(summarizeConnectorOutcomes([
    { outcome: 'error', count: 101 },
  ]), { errors: 101, successes: 0, faulty: true });

  assert.deepEqual(summarizeConnectorOutcomes([
    { outcome: 'error', count: 100 },
  ]), { errors: 100, successes: 0, faulty: false });

  assert.deepEqual(summarizeConnectorOutcomes([
    { outcome: 'error', count: 200 },
    { outcome: 'ok', count: 1 },
  ]), { errors: 200, successes: 1, faulty: false });
});

test('sums error and success categories for a connector', () => {
  assert.deepEqual(summarizeConnectorOutcomes([
    { outcome: 'error', count: 55 },
    { outcome: 'error', count: 47 },
    { outcome: 'ok', count: 3 },
  ]), { errors: 102, successes: 3, faulty: false });
});
