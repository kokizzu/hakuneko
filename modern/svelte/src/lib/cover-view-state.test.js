import assert from 'node:assert/strict';
import test from 'node:test';
import { coverViewStateKey, readCoverView, saveCoverView } from './cover-view-state.js';

function memoryStorage() {
  const values = new Map();
  return {
    getItem: (key) => values.get(key) || null,
    setItem: (key, value) => values.set(key, value),
  };
}

test('bookmark and chapter thumbnail/list preferences persist independently', () => {
  const storage = memoryStorage();
  assert.equal(readCoverView(storage, 'bookmarks'), 'table');
  assert.equal(readCoverView(storage, 'chapters'), 'table');
  saveCoverView(storage, 'bookmarks', 'covers');
  assert.equal(readCoverView(storage, 'bookmarks'), 'covers');
  assert.equal(readCoverView(storage, 'chapters'), 'table');
  saveCoverView(storage, 'chapters', 'covers');
  assert.equal(readCoverView(storage, 'chapters'), 'covers');
  assert.ok(storage.getItem(coverViewStateKey));
});

test('invalid stored cover view falls back to table mode', () => {
  const storage = memoryStorage();
  storage.setItem(coverViewStateKey, JSON.stringify({ bookmarks: 'unexpected', chapters: 'covers' }));
  assert.equal(readCoverView(storage, 'bookmarks'), 'table');
  assert.equal(readCoverView(storage, 'chapters'), 'covers');
});
