import assert from 'node:assert/strict';
import test from 'node:test';
import { bookmarkViewHref, bookmarkViewStateKey, migrateBookmarkViewState, readBookmarkViewState, saveBookmarkViewState } from './bookmark-state.js';

function memoryStorage() {
  const values = new Map();
  return {
    getItem: (key) => values.get(key) || null,
    setItem: (key, value) => values.set(key, value),
  };
}

test('explicit bookmark URL filters override stored preferences', () => {
  const state = readBookmarkViewState('?q=alpha&connector=nhentai&downloaded=full&reading=not-finished&sort=lastDownloaded&direction=desc&page=3');
  assert.deepEqual(state, {
    query: 'alpha',
    connector: 'nhentai',
    downloaded: 'full',
    reading: 'not-finished',
    sortKey: 'lastDownloaded',
    sortDirection: 'desc',
    page: 3,
  });
});

test('last-read sort is accepted and preserved in the saved library view', () => {
  const state = readBookmarkViewState('?sort=lastRead&direction=desc');
  assert.equal(state.sortKey, 'lastRead');
  assert.equal(state.sortDirection, 'desc');
});

test('rating sort is accepted and preserves its direction', () => {
  const state = readBookmarkViewState('?sort=rating&direction=desc');
  assert.equal(state.sortKey, 'rating');
  assert.equal(state.sortDirection, 'desc');
});

test('never-started reading filter is accepted and saved', () => {
  const state = readBookmarkViewState('?reading=never-started');
  assert.equal(state.reading, 'never-started');
  const storage = memoryStorage();
  saveBookmarkViewState(state, storage);
  assert.equal(readBookmarkViewState('', storage).reading, 'never-started');
});

test('bookmark state rejects invalid options and omits default filters', () => {
  assert.deepEqual(readBookmarkViewState('?downloaded=bad&reading=invalid&sort=invalid&direction=sideways&page=-8'), {
    query: '',
    connector: '',
    downloaded: 'all',
    reading: 'all',
    sortKey: 'title',
    sortDirection: 'asc',
    page: 1,
  });
});

test('library links snapshot durable filters saved in local storage', () => {
  const storage = memoryStorage();
  const state = {
    query: 'alpha', connector: 'nhentai', downloaded: 'full', reading: 'started',
    sortKey: 'lastDownloaded', sortDirection: 'desc', page: 3,
  };
  saveBookmarkViewState(state, storage);

  assert.ok(storage.getItem(bookmarkViewStateKey));
  assert.deepEqual(readBookmarkViewState('', storage), state);
  assert.equal(bookmarkViewHref(storage), '/bookmarks.html?q=alpha&connector=nhentai&downloaded=full&reading=started&sort=lastDownloaded&direction=desc&page=3');
});

test('bookmark preferences migrate from the previous tab-only storage', () => {
  const local = memoryStorage();
  const session = memoryStorage();
  const state = {
    query: 'alpha', connector: 'nhentai', downloaded: 'full', reading: 'finished',
    sortKey: 'lastDownloaded', sortDirection: 'desc', page: 3,
  };
  saveBookmarkViewState(state, session);

  assert.equal(migrateBookmarkViewState(local, session), true);
  assert.deepEqual(readBookmarkViewState('', local), state);
  assert.deepEqual(readBookmarkViewState('?connector=fixture', local), { ...state, connector: 'fixture' });
  assert.equal(bookmarkViewHref(local), '/bookmarks.html?q=alpha&connector=nhentai&downloaded=full&reading=finished&sort=lastDownloaded&direction=desc&page=3');
});

test('source deep links override connector and return links preserve saved sort', () => {
  const storage = memoryStorage();
  const state = {
    query: 'alpha', connector: 'nhentai', downloaded: 'full', reading: 'not-finished',
    sortKey: 'lastDownloaded', sortDirection: 'desc', page: 3,
  };
  saveBookmarkViewState(state, storage);

  const sourceView = readBookmarkViewState('?connector=fixture', storage);
  assert.deepEqual(sourceView, { ...state, connector: 'fixture' });
  saveBookmarkViewState(sourceView, storage);
  assert.equal(bookmarkViewHref(storage), '/bookmarks.html?q=alpha&connector=fixture&downloaded=full&reading=not-finished&sort=lastDownloaded&direction=desc&page=3');
  assert.deepEqual(readBookmarkViewState('', storage), sourceView);
});
