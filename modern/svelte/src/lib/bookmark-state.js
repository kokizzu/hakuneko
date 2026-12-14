export const bookmarkViewStateKey = 'hakuneko:bookmark-view:v1';

const sortKeys = new Set(['title', 'source', 'id', 'downloaded', 'size', 'lastDownloaded', 'lastRead', 'rating']);
const downloadFilters = new Set(['all', 'some', 'full', 'none']);
const readingFilters = new Set(['all', 'finished', 'started', 'not-finished', 'never-started']);

function normalizeBookmarkViewState(value = {}) {
  const page = Number.parseInt(value.page, 10);
  return {
    query: String(value.query || '').trim(),
    connector: String(value.connector || '').trim(),
    downloaded: downloadFilters.has(value.downloaded) ? value.downloaded : 'all',
    reading: readingFilters.has(value.reading) ? value.reading : 'all',
    sortKey: sortKeys.has(value.sortKey) ? value.sortKey : 'title',
    sortDirection: value.sortDirection === 'desc' ? 'desc' : 'asc',
    page: Number.isFinite(page) && page > 0 ? page : 1,
  };
}

function readStoredState(storage) {
  if (!storage || typeof storage.getItem !== 'function') return normalizeBookmarkViewState();
  try {
    return normalizeBookmarkViewState(JSON.parse(storage.getItem(bookmarkViewStateKey) || '{}'));
  } catch {
    return normalizeBookmarkViewState();
  }
}

function stateFromParams(params, fallback) {
  return normalizeBookmarkViewState({
    query: params.has('q') ? params.get('q') : fallback.query,
    connector: params.has('connector') ? params.get('connector') : fallback.connector,
    downloaded: params.has('downloaded') ? params.get('downloaded') : fallback.downloaded,
    reading: params.has('reading') ? params.get('reading') : fallback.reading,
    sortKey: params.has('sort') ? params.get('sort') : fallback.sortKey,
    sortDirection: params.has('direction') ? params.get('direction') : fallback.sortDirection,
    page: params.has('page') ? params.get('page') : fallback.page,
  });
}

export function readBookmarkViewState(search, storage = null) {
  const params = new URLSearchParams(search || '');
  const hasStateInURL = ['q', 'connector', 'downloaded', 'reading', 'sort', 'direction', 'page'].some((key) => params.has(key));
  const fallback = readStoredState(storage);
  return hasStateInURL ? stateFromParams(params, fallback) : fallback;
}

export function saveBookmarkViewState(value, storage = null) {
  const state = normalizeBookmarkViewState(value);
  if (storage && typeof storage.setItem === 'function') {
    try {
      storage.setItem(bookmarkViewStateKey, JSON.stringify(state));
    } catch {
      // Keep the in-memory view usable when browser storage is unavailable.
    }
  }
  return state;
}

export function migrateBookmarkViewState(storage = null, legacyStorage = null) {
  if (!storage || typeof storage.getItem !== 'function' || typeof storage.setItem !== 'function'
    || !legacyStorage || typeof legacyStorage.getItem !== 'function') return false;
  try {
    if (storage.getItem(bookmarkViewStateKey)) return false;
    const legacyValue = legacyStorage.getItem(bookmarkViewStateKey);
    if (!legacyValue) return false;
    const state = normalizeBookmarkViewState(JSON.parse(legacyValue));
    storage.setItem(bookmarkViewStateKey, JSON.stringify(state));
    return true;
  } catch {
    return false;
  }
}

export function bookmarkViewHref(storage = null, legacyStorage = null) {
  migrateBookmarkViewState(storage, legacyStorage);
  const state = readStoredState(storage);
  if (state.query === '' && state.connector === '' && state.downloaded === 'all' && state.reading === 'all'
    && state.sortKey === 'title' && state.sortDirection === 'asc' && state.page === 1) {
    return '/bookmarks.html';
  }
  const params = new URLSearchParams({
    q: state.query,
    connector: state.connector,
    downloaded: state.downloaded,
    reading: state.reading,
    sort: state.sortKey,
    direction: state.sortDirection,
    page: String(state.page),
  });
  return `/bookmarks.html?${params}`;
}
