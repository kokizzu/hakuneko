import assert from 'node:assert/strict';
import test from 'node:test';
import { chapterPositionDescending, loadReaderPreferences, nextReaderPageGroup, normalizeReaderPreferences, readerChapterBoundaryTarget, readerHeading, readerPageGroup, readerPageGroups, resolveReaderLayout, saveReaderPreferences } from './reader-state.js';

test('reader headings put the manga title before the chapter title', () => {
  assert.equal(readerHeading('Manga Alpha', 'Oneshot'), 'Manga Alpha | Oneshot');
  assert.equal(readerHeading('', 'Oneshot'), 'Oneshot');
  assert.equal(readerHeading('Manga Alpha', ''), 'Manga Alpha');
});

test('reader headings remove square-bracket groups only when the combined title is long', () => {
  assert.equal(readerHeading('Manga Alpha [Scan Group]', 'Oneshot'), 'Manga Alpha [Scan Group] | Oneshot');
  const longTitle = `${'A long manga title '.repeat(8)}[Scan Group]`;
  assert.equal(readerHeading(longTitle, 'Oneshot'), `${'A long manga title '.repeat(8).trim()} | Oneshot`);
});

test('auto-next is off by default and its delay persists within 0–5000 ms', () => {
  const defaults = { pageWidth: 92, pageGap: 8, layout: 'auto', waitForAnimation: true, autoNextEnabled: false, autoNextDelayMs: 1000 };
  assert.deepEqual(loadReaderPreferences(), defaults);
  assert.deepEqual(normalizeReaderPreferences({ autoNextEnabled: true, autoNextDelayMs: -100 }), { ...defaults, autoNextEnabled: true, autoNextDelayMs: 0 });
  assert.deepEqual(normalizeReaderPreferences({ autoNextEnabled: true, autoNextDelayMs: 5100 }), { ...defaults, autoNextEnabled: true, autoNextDelayMs: 5000 });

  const storage = { value: null, getItem() { return this.value; }, setItem(_key, value) { this.value = value; } };
  saveReaderPreferences(storage, { autoNextEnabled: true, autoNextDelayMs: 2300 });
  assert.deepEqual(loadReaderPreferences(storage), { ...defaults, autoNextEnabled: true, autoNextDelayMs: 2300 });
});

test('automatic layout keeps landscape pages single on a landscape screen', () => {
  assert.equal(resolveReaderLayout('auto', 0.72, 1880, 1080, 1.42), 'single');
});

test('automatic layout uses continuous scrolling for Manhwa and Webtoon tags', () => {
  const portraitSlices = [1.3, 1.3, 1.3, 1.3];
  for (const tag of ['Manhwa', 'webtoon']) {
    assert.equal(resolveReaderLayout('auto', 1.3, 1880, 1080, 1.3, [tag]), 'scroll');
    assert.deepEqual(readerPageGroups('auto', portraitSlices, 1880, 1080, [tag]), [[0], [1], [2], [3]]);
  }
  assert.equal(resolveReaderLayout('auto', 1.3, 1880, 1080, 1.3, ['Seinen']), 'double-rtl');
});

test('explicit reader layout choices override title tags', () => {
  assert.equal(resolveReaderLayout('single', 1.3, 1880, 1080, 1.3, ['Manhwa']), 'single');
  assert.equal(resolveReaderLayout('double-rtl', 1.3, 1880, 1080, 1.3, ['Manhwa']), 'double-rtl');
  assert.deepEqual(readerPageGroups('double-rtl', [1.3, 1.3, 1.3], 1880, 1080, ['Manhwa']), [[0, 1], [2]]);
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

test('page-boundary navigation selects the adjacent chapter and correct landing page', () => {
  const chapters = ['Chapter 1', 'Chapter 2', 'Chapter 3'].map((title) => ({ id: title, title }));
  const neighbors = { previousChapter: chapters[0], nextChapter: chapters[2] };
  assert.deepEqual(readerChapterBoundaryTarget(neighbors, 1), { chapter: chapters[2], page: 1 }, 'next at the final page opens the next chapter at page 1');
  assert.deepEqual(readerChapterBoundaryTarget(neighbors, -1), { chapter: chapters[0], page: 'last' }, 'previous at page 1 opens the previous chapter at its last page');
  assert.equal(readerChapterBoundaryTarget({ previousChapter: null, nextChapter: chapters[2] }, -1), null, 'previous at the first chapter stays in place');
  assert.equal(readerChapterBoundaryTarget({ previousChapter: chapters[0], nextChapter: null }, 1), null, 'next at the last chapter stays in place');
});

test('reader chapter position follows the numerically sorted descending chapter list', () => {
  const chapters = ['Chapter 0', 'Chapter 1', 'Chapter 10', 'Chapter 11', 'Chapter 2', 'Chapter 20']
    .map((title) => ({ id: title, title, titleKey: `${title.toLowerCase()} lang en` }));
  assert.deepEqual(chapterPositionDescending(chapters, 'Chapter 2'), { position: 4, total: 6 });
  assert.deepEqual(chapterPositionDescending(chapters, '', 'chapter 10 lang en'), { position: 3, total: 6 });
  assert.equal(chapterPositionDescending(chapters, 'missing'), null);
});
