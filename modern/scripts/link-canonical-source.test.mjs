import assert from 'node:assert/strict';
import test from 'node:test';
import { applyCanonicalSourcePlan, buildCanonicalSourcePlan } from './link-canonical-source.mjs';

const baseURL = 'http://127.0.0.1:4077';
const input = {
  title: 'Example Manga',
  sourceConnector: 'mangadex',
  sourceMangaId: 'md-source',
  sourceURL: 'https://mangadex.org/title/md-source',
  targetConnector: 'mangahere',
  targetMangaId: 'mh-target',
  chapterIds: ['ch-downloaded', 'ch-queued', 'ch-failed', 'ch-pending', 'ch-unavailable'],
  expectedLanguage: 'en',
  importSourceIfMissing: true,
};

const source = (connector, mangaId, titleId, sourceTitle) => ({ connector, mangaId, titleId, sourceTitle });
const separateBookmarks = (sourcePresent = true) => ({
  items: [
    ...(sourcePresent ? [{ sources: [source('mangadex', 'md-source', 'source-title', 'Example Manga (MD)')] }] : []),
    { sources: [source('mangahere', 'mh-target', 'target-title', 'Example Manga')] },
  ],
  total: sourcePresent ? 2 : 1,
});
const chapter = (id, overrides = {}) => ({
  id,
  title: id,
  language: 'en',
  downloaded: false,
  queueState: null,
  queueError: '',
  pageCount: 0,
  ...overrides,
});
const chapterResponse = (chapters) => ({ chapters });
const jsonResponse = (body, status = 200) => new Response(JSON.stringify(body), {
  status,
  headers: { 'Content-Type': 'application/json' },
});

test('plan captures downloaded, queued, and error states for every selected chapter', async () => {
  const fetchImpl = async (url) => {
    const parsed = new URL(url);
    if (parsed.pathname === '/api/bookmarks') return jsonResponse(separateBookmarks());
    if (parsed.pathname === '/api/manga/chapters') return jsonResponse(chapterResponse([
      chapter('ch-downloaded', { downloaded: true, pageCount: 12 }),
      chapter('ch-queued', { queueState: 'queued' }),
      chapter('ch-failed', { queueState: 'error', queueError: 'request failed' }),
      chapter('ch-pending'),
      chapter('ch-unavailable', { downloadable: false }),
    ]));
    throw new Error(`unexpected request ${parsed.pathname}`);
  };

  const plan = await buildCanonicalSourcePlan({ baseURL, input, fetchImpl });

  assert.equal(plan.source.titleId, 'source-title');
  assert.equal(plan.target.titleId, 'target-title');
  assert.deepEqual(plan.chapterIds, input.chapterIds);
  assert.equal(plan.cachedChapterCount, 5);
  assert.deepEqual(plan.initiallyDownloadedChapterIds, ['ch-downloaded']);
  assert.deepEqual(plan.initiallyQueuedChapterIds, ['ch-queued']);
  assert.deepEqual(plan.initiallyFailedChapterIds, ['ch-failed']);
  assert.deepEqual(plan.initiallyQueueableChapterIds, ['ch-pending']);
  assert.equal(plan.chapters.find((item) => item.id === 'ch-unavailable').downloadable, false);
});

test('apply links the source and queues only chapters still missing at apply time', async () => {
  const plan = await buildCanonicalSourcePlan({
    baseURL,
    input,
    fetchImpl: async (url) => {
      const parsed = new URL(url);
      if (parsed.pathname === '/api/bookmarks') return jsonResponse(separateBookmarks());
      if (parsed.pathname === '/api/manga/chapters') return jsonResponse(chapterResponse([
        chapter('ch-downloaded', { downloaded: true, pageCount: 12 }),
        chapter('ch-queued', { queueState: 'queued' }),
        chapter('ch-failed', { queueState: 'error', queueError: 'request failed' }),
        chapter('ch-pending'),
      ]));
      throw new Error(`unexpected request ${parsed.pathname}`);
    },
  });
  let linked = false;
  const calls = [];
  const fetchImpl = async (url, options = {}) => {
    const parsed = new URL(url);
    const method = options.method || 'GET';
    calls.push({ path: parsed.pathname, method, body: options.body ? JSON.parse(options.body) : null });
    if (parsed.pathname === '/api/bookmarks' && method === 'GET') {
      return jsonResponse(linked ? {
        items: [{ sources: [source('mangadex', 'md-source', 'target-title', 'Example Manga (MD)'), source('mangahere', 'mh-target', 'target-title', 'Example Manga')] }],
        total: 1,
      } : separateBookmarks());
    }
    if (parsed.pathname === '/api/manga/chapters' && method === 'GET') return jsonResponse(chapterResponse([
      chapter('ch-downloaded', { downloaded: true, pageCount: 12 }),
      chapter('ch-queued', { queueState: 'queued' }),
      chapter('ch-failed', { queueState: 'error', queueError: 'request failed' }),
      chapter('ch-pending'),
      chapter('ch-unavailable', { downloadable: false }),
    ]));
    if (parsed.pathname === '/api/bookmarks/link-source' && method === 'POST') {
      linked = true;
      return jsonResponse({ linked: true, canonicalTitle: 'Example Manga' });
    }
    if (parsed.pathname === '/api/manga/queue-chapters' && method === 'POST') {
      assert.deepEqual(JSON.parse(options.body).chapterIds, ['ch-pending']);
      return jsonResponse({ queued: 1, requested: 1 });
    }
    throw new Error(`unexpected request ${method} ${parsed.pathname}`);
  };

  const result = await applyCanonicalSourcePlan({ baseURL, plan, fetchImpl });

  assert.equal(result.linked, true);
  assert.equal(result.queued, 1);
  assert.equal(result.alreadyDownloaded, 1);
  assert.equal(result.alreadyQueued, 1);
  assert.equal(result.failedNotRetried, 1);
  assert.equal(result.notDownloadable, 1);
  assert.equal(calls.filter((call) => call.path === '/api/bookmarks/link-source').length, 1);
  assert.equal(calls.filter((call) => call.path === '/api/manga/queue-chapters').length, 1);
});

test('apply refreshes cached unavailable chapters before deciding they cannot be queued', async () => {
  const selectedInput = { ...input, chapterIds: ['ch-pending'] };
  const plan = await buildCanonicalSourcePlan({
    baseURL,
    input: selectedInput,
    fetchImpl: async (url) => {
      const parsed = new URL(url);
      if (parsed.pathname === '/api/bookmarks') return jsonResponse(separateBookmarks());
      if (parsed.pathname === '/api/manga/chapters') {
        return jsonResponse(chapterResponse([chapter('ch-pending', { downloadable: false })]));
      }
      throw new Error(`unexpected request ${parsed.pathname}`);
    },
  });
  let linked = false;
  const chapterRequests = [];
  const fetchImpl = async (url, options = {}) => {
    const parsed = new URL(url);
    const method = options.method || 'GET';
    if (parsed.pathname === '/api/bookmarks' && method === 'GET') {
      return jsonResponse(linked ? {
        items: [{ sources: [source('mangadex', 'md-source', 'target-title', 'Example Manga (MD)'), source('mangahere', 'mh-target', 'target-title', 'Example Manga')] }],
        total: 1,
      } : separateBookmarks());
    }
    if (parsed.pathname === '/api/manga/chapters' && method === 'GET') {
      const cached = parsed.searchParams.get('cached') === '1';
      chapterRequests.push(cached);
      return jsonResponse(chapterResponse([chapter('ch-pending', { downloadable: cached ? false : true })]));
    }
    if (parsed.pathname === '/api/bookmarks/link-source' && method === 'POST') {
      linked = true;
      return jsonResponse({ linked: true, canonicalTitle: 'Example Manga' });
    }
    if (parsed.pathname === '/api/manga/queue-chapters' && method === 'POST') {
      assert.deepEqual(JSON.parse(options.body).chapterIds, ['ch-pending']);
      return jsonResponse({ queued: 1, requested: 1 });
    }
    throw new Error(`unexpected request ${method} ${parsed.pathname}`);
  };

  const result = await applyCanonicalSourcePlan({ baseURL, plan, fetchImpl });

  assert.deepEqual(chapterRequests, [true, false]);
  assert.equal(result.queued, 1);
  assert.equal(result.notDownloadable, 0);
});

test('apply imports a missing source with scanning disabled before linking or queueing', async () => {
  const missingSourceInput = { ...input, chapterIds: ['ch-pending'] };
  const plan = await buildCanonicalSourcePlan({
    baseURL,
    input: missingSourceInput,
    fetchImpl: async (url) => {
      const parsed = new URL(url);
      if (parsed.pathname === '/api/bookmarks') return jsonResponse(separateBookmarks(false));
      throw new Error(`unexpected request ${parsed.pathname}`);
    },
  });
  let sourcePresent = false;
  let linked = false;
  const calls = [];
  const fetchImpl = async (url, options = {}) => {
    const parsed = new URL(url);
    const method = options.method || 'GET';
    const body = options.body ? JSON.parse(options.body) : null;
    calls.push({ path: parsed.pathname, method, body });
    if (parsed.pathname === '/api/bookmarks' && method === 'GET') {
      if (parsed.searchParams.get('q') === 'md-source') {
        return jsonResponse(sourcePresent ? {
          items: [{ sources: [source('mangadex', 'md-source', 'source-title', 'md-source')] }],
          total: 1,
        } : { items: [], total: 0 });
      }
      return jsonResponse(linked ? {
        items: [{ sources: [source('mangadex', 'md-source', 'target-title', 'Example Manga (MD)'), source('mangahere', 'mh-target', 'target-title', 'Example Manga')] }],
        total: 1,
      } : separateBookmarks(false));
    }
    if (parsed.pathname === '/api/bookmarks/import-urls' && method === 'POST') {
      sourcePresent = true;
      return jsonResponse({ requested: 1, recognized: 1, added: 1, skipped: 0, invalid: [], scanStarted: false });
    }
    if (parsed.pathname === '/api/manga/chapters' && method === 'GET') {
      return jsonResponse(chapterResponse(parsed.searchParams.get('cached') === '1' ? [] : [chapter('ch-pending')]));
    }
    if (parsed.pathname === '/api/bookmarks/link-source' && method === 'POST') {
      linked = true;
      return jsonResponse({ linked: true, canonicalTitle: 'Example Manga' });
    }
    if (parsed.pathname === '/api/manga/queue-chapters' && method === 'POST') return jsonResponse({ queued: 1, requested: 1 });
    throw new Error(`unexpected request ${method} ${parsed.pathname}`);
  };

  const result = await applyCanonicalSourcePlan({ baseURL, plan, fetchImpl });

  const importCall = calls.find((call) => call.path === '/api/bookmarks/import-urls');
  assert.equal(importCall.body.scan, false);
  assert.equal(importCall.body.text, input.sourceURL);
  assert.equal(result.sourceImported, true);
  assert.equal(result.queued, 1);
});

test('apply reports the source import rejection detail and makes no link or queue request', async () => {
  const missingSourceInput = { ...input, chapterIds: ['ch-pending'] };
  const plan = await buildCanonicalSourcePlan({
    baseURL,
    input: missingSourceInput,
    fetchImpl: async (url) => {
      const parsed = new URL(url);
      if (parsed.pathname === '/api/bookmarks') return jsonResponse(separateBookmarks(false));
      throw new Error(`unexpected request ${parsed.pathname}`);
    },
  });
  const calls = [];
  const fetchImpl = async (url, options = {}) => {
    const parsed = new URL(url);
    const method = options.method || 'GET';
    calls.push({ path: parsed.pathname, method });
    if (parsed.pathname === '/api/bookmarks' && method === 'GET') return jsonResponse(separateBookmarks(false));
    if (parsed.pathname === '/api/bookmarks/import-urls' && method === 'POST') {
      return jsonResponse({
        requested: 1,
        recognized: 0,
        added: 0,
        skipped: 0,
        invalid: [{ url: input.sourceURL, error: 'no Go connector is registered for this manga URL' }],
        scanStarted: false,
      });
    }
    throw new Error(`unexpected request ${method} ${parsed.pathname}`);
  };

  await assert.rejects(
    applyCanonicalSourcePlan({ baseURL, plan, fetchImpl }),
    /no Go connector is registered for this manga URL/,
  );
  assert.equal(calls.some((call) => call.path === '/api/bookmarks/link-source'), false);
  assert.equal(calls.some((call) => call.path === '/api/manga/queue-chapters'), false);
});

test('plan and apply find an imported source by ID when its parsed title is only an opaque ID', async () => {
  const selectedInput = { ...input, chapterIds: ['ch-pending'] };
  const sourceOnly = { items: [{ sources: [source('mangadex', 'md-source', 'source-title', 'md-source')] }], total: 1 };
  let linked = false;
  const calls = [];
  const fetchImpl = async (url, options = {}) => {
    const parsed = new URL(url);
    const method = options.method || 'GET';
    calls.push({ query: parsed.searchParams.get('q') || '', path: parsed.pathname, method });
    if (parsed.pathname === '/api/bookmarks' && method === 'GET') {
      if (parsed.searchParams.get('q') === 'md-source') return jsonResponse(sourceOnly);
      if (linked) return jsonResponse({
        items: [{ sources: [source('mangadex', 'md-source', 'target-title', 'md-source'), source('mangahere', 'mh-target', 'target-title', 'Example Manga')] }],
        total: 1,
      });
      return jsonResponse(separateBookmarks(false));
    }
    if (parsed.pathname === '/api/manga/chapters' && method === 'GET') {
      return jsonResponse(chapterResponse(parsed.searchParams.get('cached') === '1' ? [] : [chapter('ch-pending')]));
    }
    if (parsed.pathname === '/api/bookmarks/link-source' && method === 'POST') {
      linked = true;
      return jsonResponse({ linked: true, canonicalTitle: 'Example Manga' });
    }
    if (parsed.pathname === '/api/manga/queue-chapters' && method === 'POST') return jsonResponse({ queued: 1, requested: 1 });
    throw new Error(`unexpected request ${method} ${parsed.pathname}`);
  };

  const plan = await buildCanonicalSourcePlan({ baseURL, input: selectedInput, fetchImpl });
  assert.equal(plan.source.titleId, 'source-title');
  assert.equal(plan.cachedChapterCount, 0);
  const result = await applyCanonicalSourcePlan({ baseURL, plan, fetchImpl });

  assert.equal(result.sourceImported, false);
  assert.equal(result.linkedNow, true);
  assert.equal(result.queued, 1);
  assert.equal(calls.filter((call) => call.path === '/api/bookmarks/import-urls').length, 0);
  assert.equal(calls.filter((call) => call.path === '/api/bookmarks/link-source').length, 1);
});

test('apply refuses to link when a planned English chapter is absent from the refreshed source list', async () => {
  const plan = await buildCanonicalSourcePlan({
    baseURL,
    input: { ...input, chapterIds: ['ch-pending'] },
    fetchImpl: async (url) => {
      const parsed = new URL(url);
      if (parsed.pathname === '/api/bookmarks') return jsonResponse(separateBookmarks());
      if (parsed.pathname === '/api/manga/chapters') return jsonResponse(chapterResponse([chapter('ch-pending')]));
      throw new Error(`unexpected request ${parsed.pathname}`);
    },
  });
  const calls = [];
  const fetchImpl = async (url, options = {}) => {
    const parsed = new URL(url);
    calls.push({ path: parsed.pathname, method: options.method || 'GET' });
    if (parsed.pathname === '/api/bookmarks') return jsonResponse(separateBookmarks());
    if (parsed.pathname === '/api/manga/chapters') return jsonResponse(chapterResponse([]));
    throw new Error(`unexpected request ${parsed.pathname}`);
  };

  await assert.rejects(applyCanonicalSourcePlan({ baseURL, plan, fetchImpl }), /not found in the refreshed source chapter list/);
  assert.equal(calls.some((call) => call.method === 'POST'), false);
});
