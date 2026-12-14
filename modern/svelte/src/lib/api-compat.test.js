import assert from 'node:assert/strict';
import test from 'node:test';
import { normalizeBookmarkPage, normalizeQueuePayload, normalizeStatusPayload } from './api-compat.js';

test('legacy status responses fill newer dashboard fields with safe defaults', () => {
  const status = normalizeStatusPayload({
    bookmarks: { bookmarks: 12, connectors: 3, downloadedChapters: 9, byConnector: [{ id: 'source', count: 12 }] },
    scan: { state: 'running', checked: 5, total: 12, queued: 4, errors: 2 },
  });

  assert.equal(status.scan.oneshotSkipped, 0);
  assert.equal(status.scan.rateLimitSkipped, 0);
  assert.equal(status.scan.deferred, 0);
  assert.equal(status.scan.checked, 5);
  assert.deepEqual(status.scannerCoverage.unsupportedSources, []);
  assert.deepEqual(status.connectorOutcomes, []);
  assert.equal(status.diskUsage.downloadedBytes, 0);
  assert.deepEqual(status.diskUsage.byConnector, []);
});

test('malformed status sections normalize without throwing and preserve explicit false values', () => {
  const status = normalizeStatusPayload({
    bookmarks: null,
    scan: { state: null, checked: 'bad', total: null, oneshotSkipped: 7 },
    scannerCoverage: { unsupported: '2', unsupportedSources: null },
    diskUsage: { filesystemReady: false, refreshing: true },
    connectorOutcomes: null,
  });

  assert.equal(status.scan.state, 'unknown');
  assert.equal(status.scan.checked, 0);
  assert.equal(status.scan.oneshotSkipped, 7);
  assert.equal(status.scannerCoverage.unsupported, 2);
  assert.deepEqual(status.scannerCoverage.unsupportedSources, []);
  assert.equal(status.diskUsage.filesystemReady, false);
  assert.equal(status.diskUsage.refreshing, true);
  assert.deepEqual(status.bookmarks.byConnector, []);
  assert.deepEqual(status.connectorOutcomes, []);
});

test('bookmark pages keep absent counts unknown and enforce the nHentai one-shot total', () => {
  const result = normalizeBookmarkPage({
    items: [
      { connector: 'nhentai', mangaId: 'https://nhentai.net/g/1/', title: 'Example', downloadedChapters: 1, pageCountsReady: false },
      { connector: 'mangadex', mangaId: 'other', title: 'Unknown counts', rating: '8.75', ratingCount: '1200', ratingMalId: '42', ratingSourceUrl: 'https://myanimelist.net/manga/42' },
    ],
    total: 2,
    page: 1,
  });

  assert.equal(result.downloadedReady, true, 'legacy responses do not trigger endless readiness polling');
  assert.equal(result.items[0].title, 'Example');
  assert.equal(result.items[0].downloadedChapters, 1);
  assert.equal(result.items[0].knownChapters, 1, 'nHentai galleries have one one-shot chapter even when the old API omits the total');
  assert.equal(result.items[0].downloadedPages, null, 'an absent page count is not a real zero');
  assert.equal(result.items[0].pendingPageCounts, null, 'an absent pending count remains unknown');
  assert.equal(result.items[0].downloadedBytes, 0);
  assert.deepEqual(result.items[0].tags, []);
  assert.equal(result.items[1].knownChapters, null);
  assert.equal(result.items[1].downloadedPages, null);
  assert.equal(result.items[1].rating, 8.75);
  assert.equal(result.items[1].ratingCount, 1200);
  assert.equal(result.items[1].ratingMalId, '42');
});

test('queue responses normalize missing counts and connector summaries', () => {
  const result = normalizeQueuePayload({
    items: [{ connector: 'nhentai', mangaId: 'one', title: 'Oneshot' }],
    byConnector: [{ connector: 'nhentai', queuedChapters: 3 }],
  });

  assert.deepEqual(result.counts, { pending: 0, downloading: 0, failed: 0 });
  assert.equal(result.byConnector[0].queuedChapters, 3);
  assert.equal(result.byConnector[0].queuedTitles, 0);
  assert.equal(result.byConnector[0].downloading, 0);
  assert.equal(result.maxConcurrentDownloads, 16);
});
