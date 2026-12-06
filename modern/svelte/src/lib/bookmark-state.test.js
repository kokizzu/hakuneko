import assert from 'node:assert/strict';
import test from 'node:test';
import { bookmarkViewHref, bookmarkViewStateKey, migrateBookmarkViewState, readBookmarkViewState, writeBookmarkViewState } from './bookmark-state.js';

function memoryStorage() {
  const values = new Map();
  return {
    getItem: (key) => values.get(key) || null,
    setItem: (key, value) => values.set(key, value),
  };
}

test('bookmark sort and filters survive refresh and return navigation', () => {
  const state = readBookmarkViewState('?q=alpha&connector=nhentai&downloaded=full&sort=lastDownloaded&direction=desc&page=3');
  assert.deepEqual(state, {
    query: 'alpha',
    connector: 'nhentai',
    downloaded: 'full',
    sortKey: 'lastDownloaded',
    sortDirection: 'desc',
    page: 3,
  });
  assert.equal(writeBookmarkViewState('', state), 'q=alpha&connector=nhentai&downloaded=full&sort=lastDownloaded&direction=desc&page=3');
});

test('bookmark state rejects invalid options and omits default filters', () => {
  assert.deepEqual(readBookmarkViewState('?downloaded=bad&sort=invalid&direction=sideways&page=-8'), {
    query: '',
    connector: '',
    downloaded: 'all',
    sortKey: 'title',
    sortDirection: 'asc',
    page: 1,
  });
  assert.equal(writeBookmarkViewState('', { query: '', connector: '', downloaded: 'all', sortKey: 'title', sortDirection: 'asc', page: 1 }), '');
});

test('plain library links restore durable filters from local storage and include them in the URL', () => {
  const storage = memoryStorage();
  const state = {
    query: 'alpha', connector: 'nhentai', downloaded: 'full',
    sortKey: 'lastDownloaded', sortDirection: 'desc', page: 3,
  };
  writeBookmarkViewState('', state, storage);

  assert.ok(storage.getItem(bookmarkViewStateKey));
  assert.deepEqual(readBookmarkViewState('', storage), state);
  assert.equal(bookmarkViewHref(storage), '/bookmarks.html?q=alpha&connector=nhentai&downloaded=full&sort=lastDownloaded&direction=desc&page=3');
});

test('bookmark preferences migrate from the previous tab-only storage', () => {
  const local = memoryStorage();
  const session = memoryStorage();
  const state = {
    query: 'alpha', connector: 'nhentai', downloaded: 'full',
    sortKey: 'lastDownloaded', sortDirection: 'desc', page: 3,
  };
  writeBookmarkViewState('', state, session);

  assert.equal(migrateBookmarkViewState(local, session), true);
  assert.deepEqual(readBookmarkViewState('', local), state);
  assert.deepEqual(readBookmarkViewState('?connector=fixture', local), { ...state, connector: 'fixture' });
  assert.equal(bookmarkViewHref(local), '/bookmarks.html?q=alpha&connector=nhentai&downloaded=full&sort=lastDownloaded&direction=desc&page=3');
});
