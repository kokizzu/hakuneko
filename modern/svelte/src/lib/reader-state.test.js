import assert from 'node:assert/strict';
import test from 'node:test';
import { resolveReaderLayout } from './reader-state.js';

test('automatic layout keeps landscape pages single on a landscape screen', () => {
  assert.equal(resolveReaderLayout('auto', 0.72, 1880, 1080, 1.42), 'single');
});

test('automatic layout pairs only two portrait pages on a landscape screen', () => {
  assert.equal(resolveReaderLayout('auto', 1.42, 1880, 1080, 1.38), 'double-ltr');
  assert.equal(resolveReaderLayout('auto', 1.42, 1880, 1080, 0.72), 'single');
});

test('explicit double layout still renders a landscape page as a single page', () => {
  assert.equal(resolveReaderLayout('double-rtl', 0.72, 1880, 1080, 1.42), 'single');
});
