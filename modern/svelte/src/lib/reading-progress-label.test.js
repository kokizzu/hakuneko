import assert from 'node:assert/strict';
import test from 'node:test';
import { bookmarkReadingLabel, chapterReadingLabel } from './reading-progress-label.js';

test('started progress includes the chapter before the page number', () => {
  assert.equal(bookmarkReadingLabel({
    readingState: 'started',
    lastReadStatus: 'started',
    lastReadChapter: 'Chapter 8',
    lastReadPage: 1,
  }), 'Started Chapter 8 page 1');

  assert.equal(chapterReadingLabel({ status: 'started', chapterTitle: 'Chapter 8', page: 1 }), 'Started Chapter 8 page 1');
});

test('finished chapter and new chapter labels keep their existing meaning', () => {
  assert.equal(chapterReadingLabel({ status: 'read', chapterTitle: 'Chapter 8', page: 12 }), 'Finished');
  assert.equal(bookmarkReadingLabel({ readingState: 'finished', lastReadStatus: 'read' }), 'Finished');
  assert.equal(bookmarkReadingLabel({ readingState: 'started', lastReadStatus: 'read' }), 'New chapter');
});
