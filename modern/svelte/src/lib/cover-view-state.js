export const coverViewStateKey = 'hakuneko:cover-views:v1';

const scopes = new Set(['bookmarks', 'chapters']);
const modes = new Set(['table', 'covers']);

function readStoredViews(storage) {
  if (!storage || typeof storage.getItem !== 'function') return {};
  try {
    const parsed = JSON.parse(storage.getItem(coverViewStateKey) || '{}');
    return parsed && typeof parsed === 'object' ? parsed : {};
  } catch {
    return {};
  }
}

export function readCoverView(storage, scope) {
  if (!scopes.has(scope)) return 'table';
  const views = readStoredViews(storage);
  return modes.has(views[scope]) ? views[scope] : 'table';
}

export function saveCoverView(storage, scope, mode) {
  if (!scopes.has(scope) || !modes.has(mode)) return false;
  if (!storage || typeof storage.setItem !== 'function') return false;
  const views = readStoredViews(storage);
  views[scope] = mode;
  try {
    storage.setItem(coverViewStateKey, JSON.stringify(views));
    return true;
  } catch {
    return false;
  }
}
