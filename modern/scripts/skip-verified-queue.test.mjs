import assert from 'node:assert/strict';
import test from 'node:test';
import { applyQueueSkipPlan, buildQueueSkipPlan } from './skip-verified-queue.mjs';

const baseURL = 'http://127.0.0.1:4077';
const spec = {
  connector: 'comick',
  mangaId: 'PJ8eH6C_',
  mangaTitle: 'Arctic Cold War',
  queueQuery: 'Arctic Cold War',
  expectedErrorContains: 'ComicK returned no chapter page images',
  reason: 'Verified alternate is already downloaded.',
  chapterIds: ['failed-18', 'failed-19'],
};

function queueResponse(items) {
  return new Response(JSON.stringify({ total: items.length, items }), { status: 200, headers: { 'Content-Type': 'application/json' } });
}

function chapterResponse(chapters) {
  return new Response(JSON.stringify({ chapters }), { status: 200, headers: { 'Content-Type': 'application/json' } });
}

function failedRow(chapterId, title = `Ch. ${chapterId} (en) [Official]`) {
  return {
    connector: 'comick',
    mangaId: 'PJ8eH6C_',
    mangaTitle: 'Arctic Cold War',
    chapterId,
    title,
    language: 'en',
    state: 'error',
    error: `list pages for ${title}: ComicK returned no chapter page images`,
    updatedAt: '2026-12-19T06:00:00Z',
  };
}

test('skip plan captures only explicitly selected matching failed rows', async () => {
  const rows = [failedRow('failed-18'), failedRow('failed-19'), { ...failedRow('other'), connector: 'mangahere' }];
  const plan = await buildQueueSkipPlan({
    baseURL,
    input: [spec],
    fetchImpl: async () => queueResponse(rows),
  });

  assert.equal(plan.entries.length, 1);
  assert.equal(plan.entries[0].chapters.length, 2);
  assert.deepEqual(plan.entries[0].chapters.map((chapter) => chapter.chapterId), ['failed-18', 'failed-19']);
  assert.equal(plan.entries[0].chapters[0].error, rows[0].error);
});

test('skip plan refuses a missing ID, a different connector, or a different error', async () => {
  await assert.rejects(buildQueueSkipPlan({
    baseURL,
    input: [spec],
    fetchImpl: async () => queueResponse([failedRow('failed-18')]),
  }), /was not found/);

  const wrongConnector = { ...failedRow('failed-19'), connector: 'mangahere' };
  await assert.rejects(buildQueueSkipPlan({
    baseURL,
    input: [{ ...spec, chapterIds: ['failed-19'] }],
    fetchImpl: async () => queueResponse([wrongConnector]),
  }), /was not found/);

  const wrongError = { ...failedRow('failed-19'), error: 'download page 1 returned HTTP 403' };
  await assert.rejects(buildQueueSkipPlan({
    baseURL,
    input: [{ ...spec, chapterIds: ['failed-19'] }],
    fetchImpl: async () => queueResponse([wrongError]),
  }), /not an error matching/);
});

test('apply revalidates every planned row before sending a skip request', async () => {
  const plan = {
    schemaVersion: 1,
    baseURL,
    entries: [{
      connector: spec.connector,
      mangaId: spec.mangaId,
      mangaTitle: spec.mangaTitle,
      queueQuery: spec.queueQuery,
      expectedErrorContains: spec.expectedErrorContains,
      reason: spec.reason,
      chapters: [{ chapterId: 'failed-18', title: failedRow('failed-18').title, language: 'en', error: failedRow('failed-18').error, updatedAt: '2026-12-19T06:00:00Z' }],
    }],
  };
  let posts = 0;
  await assert.rejects(applyQueueSkipPlan({
    baseURL,
    plan,
    fetchImpl: async (url, options = {}) => {
      if (options.method === 'POST') posts++;
      if (new URL(url).pathname === '/api/manga/chapters') {
        return chapterResponse([{ id: 'failed-18', queueState: 'error', queueError: failedRow('failed-18').error }]);
      }
      return queueResponse([{ ...failedRow('failed-18'), state: 'queued', error: '' }]);
    },
  }), /changed since planning/);
  assert.equal(posts, 0);
});

test('apply refuses to skip rows absent from the cached chapter list', async () => {
  const plan = {
    schemaVersion: 1,
    baseURL,
    entries: [{
      connector: spec.connector,
      mangaId: spec.mangaId,
      mangaTitle: spec.mangaTitle,
      queueQuery: spec.queueQuery,
      expectedErrorContains: spec.expectedErrorContains,
      reason: spec.reason,
      chapters: [{ chapterId: 'failed-18', title: failedRow('failed-18').title, language: 'en', error: failedRow('failed-18').error, updatedAt: '2026-12-19T06:00:00Z' }],
    }],
  };
  let posts = 0;
  await assert.rejects(applyQueueSkipPlan({
    baseURL,
    plan,
    fetchImpl: async (url, options = {}) => {
      if (options.method === 'POST') posts++;
      if (new URL(url).pathname === '/api/manga/chapters') return chapterResponse([]);
      return queueResponse([failedRow('failed-18')]);
    },
  }), /cached chapter failed-18 changed since planning/);
  assert.equal(posts, 0);
});

test('apply groups IDs, records the skip reason, and verifies final skipped state', async () => {
  const rows = [failedRow('failed-18'), failedRow('failed-19')];
  const chapters = rows.map((row) => ({ id: row.chapterId, title: row.title, language: row.language, queueState: row.state, queueError: row.error }));
  let reason = '';
  const fetchImpl = async (url, options = {}) => {
    if (options.method === 'POST') {
      const payload = JSON.parse(options.body);
      assert.deepEqual(payload.chapterIds, ['failed-18', 'failed-19']);
      reason = payload.reason;
      for (const row of rows) {
        row.state = 'skipped';
        row.error = reason;
      }
      for (const chapter of chapters) {
        chapter.queueState = 'skipped';
        chapter.queueError = reason;
      }
      return new Response(JSON.stringify({ skipped: 2, unchanged: 0 }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (new URL(url).pathname === '/api/manga/chapters') return chapterResponse(chapters);
    return queueResponse(rows);
  };
  const plan = await buildQueueSkipPlan({ baseURL, input: [spec], fetchImpl });
  const result = await applyQueueSkipPlan({ baseURL, plan, fetchImpl });

  assert.deepEqual(result, { selected: 2, skipped: 2, verified: true, entries: [{ title: 'Arctic Cold War', selected: 2, skipped: 2 }] });
  assert.equal(reason, spec.reason);
});
