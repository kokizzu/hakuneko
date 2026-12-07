import assert from 'node:assert/strict';
import test from 'node:test';
import { nextReaderPageGroup, readerPageGroup, readerPageGroups, resolveReaderLayout } from './reader-state.js';

test('automatic layout keeps landscape pages single on a landscape screen', () => {
  assert.equal(resolveReaderLayout('auto', 0.72, 1880, 1080, 1.42), 'single');
});

test('automatic layout pairs only two portrait pages on a landscape screen', () => {
  assert.equal(resolveReaderLayout('auto', 1.42, 1880, 1080, 1.38), 'double-rtl', 'manga spreads default to Japanese right-to-left reading order');
  assert.equal(resolveReaderLayout('auto', 1.42, 1880, 1080, 0.72), 'single');
});

test('automatic landscape layout never pairs a super-tall manhwa page', () => {
  const longPage = 3.2;
  assert.equal(resolveReaderLayout('auto', 1.42, 1880, 1080, longPage), 'single', 'a portrait page stays single when its neighbor is a long manhwa page');
  assert.equal(resolveReaderLayout('auto', longPage, 1880, 1080, 1.42), 'scroll', 'a long manhwa page uses continuous scrolling');

  const longSecondPage = readerPageGroups('auto', [1.42, longPage, 1.42, 1.38, 1.42], 1880, 1080);
  assert.deepEqual(longSecondPage, [[0], [1], [2, 3], [4]]);

  const longThirdPage = readerPageGroups('auto', [1.42, 1.38, longPage, 1.42, 1.38], 1880, 1080);
  assert.deepEqual(longThirdPage, [[0, 1], [2], [3, 4]]);
  assert.equal(nextReaderPageGroup(longThirdPage, 2, 1), 3, 'Next from page 3 advances to page 4 rather than wrapping to page 1');
});

test('explicit double layout still renders a landscape page as a single page', () => {
  assert.equal(resolveReaderLayout('double-rtl', 0.72, 1880, 1080, 1.42), 'single');
});

test('double-page groups stay aligned around a standalone landscape page', () => {
  const groups = readerPageGroups('auto', [1.42, 1.38, 0.72, 1.35, 1.4], 1880, 1080);
  assert.deepEqual(groups, [[0, 1], [2], [3, 4]]);
  assert.deepEqual(readerPageGroup(groups, 2), [2]);
  assert.deepEqual(readerPageGroup(groups, 4), [3, 4]);
  assert.equal(nextReaderPageGroup(groups, 2, 1), 3);
  assert.equal(nextReaderPageGroup(groups, 4, 1), 4);
  assert.equal(nextReaderPageGroup(groups, 3, -1), 2);
});

test('double-page groups do not start from an arbitrary resumed page', () => {
  const groups = readerPageGroups('auto', [1.42, 1.38, 1.4, 1.36, 1.39, 1.4], 1880, 1080);
  assert.deepEqual(groups, [[0, 1], [2, 3], [4, 5]]);
  assert.deepEqual(readerPageGroup(groups, 5), [4, 5]);
  assert.equal(nextReaderPageGroup(groups, 5, 1), 5);
  assert.equal(nextReaderPageGroup(groups, 5, -1), 2);
});
