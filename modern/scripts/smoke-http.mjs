const base = process.env.HAKUNEKO_BASE_URL || 'http://127.0.0.1:4077';

async function get(path) {
  const response = await fetch(new URL(path, base));
  if (!response.ok) throw new Error(`${path} returned HTTP ${response.status}`);
  return response;
}

const statusResponse = await get('/api/status');
const status = await statusResponse.json();
if (status.databaseMode !== 'go-only') throw new Error('status did not report Go-only database writes');
const bookmarkTotal = status.bookmarks?.bookmarks;
if (!Number.isInteger(bookmarkTotal) || bookmarkTotal < 1) throw new Error(`invalid bookmark total: ${bookmarkTotal}`);
const coverage = status.scannerCoverage;
if ((coverage?.supported || 0) + (coverage?.unsupported || 0) !== status.bookmarks.bookmarks) {
  throw new Error('connector coverage does not account for every bookmark');
}
if (coverage.supported / status.bookmarks.bookmarks < 0.9) throw new Error('connector coverage fell below 90%');

const bookmarkResponse = await get('/api/bookmarks?page=1&limit=2');
const bookmarks = await bookmarkResponse.json();
const expectedBookmarkPageSize = Math.min(2, bookmarks.total || 0);
if (!Number.isInteger(bookmarks.total) || bookmarks.total < 1 || bookmarks.total > bookmarkTotal || !Array.isArray(bookmarks.items) || bookmarks.items.length !== expectedBookmarkPageSize) {
  throw new Error(`bookmark list endpoint returned an unexpected result: source bookmarks=${bookmarkTotal}, canonical titles=${bookmarks.total}, items=${bookmarks.items?.length}, expected items=${expectedBookmarkPageSize}`);
}

const overview = await get('/');
if (!(await overview.text()).includes('/assets/index.js')) throw new Error('overview MPA shell was not served');
const bookmarkPage = await get('/bookmarks.html');
if (!(await bookmarkPage.text()).includes('/assets/bookmarks.js')) throw new Error('bookmark MPA shell was not served');

console.log(JSON.stringify({
  base,
  databaseMode: status.databaseMode,
  bookmarks: status.bookmarks.bookmarks,
  supportedBookmarks: coverage.supported,
  unsupportedBookmarks: coverage.unsupported,
  unsupportedSources: coverage.unsupportedSources.map(({ id, name, count }) => ({ id, name, count })),
  pages: ['/', '/bookmarks.html'],
}));
