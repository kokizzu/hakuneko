import assert from 'node:assert/strict';
import test from 'node:test';
import { applyRetryPlan, buildRetryPlan } from './retry-verified-failures.mjs';

test('retry plan keeps only failed rows matching the exact connector and error prefix', async () => {
  const fetchImpl = async (url) => {
    const query = new URL(String(url));
    assert.equal(query.searchParams.get('q'), 'no page images found');
    assert.equal(query.searchParams.get('page'), '1');
    return new Response(JSON.stringify({
      total: 3,
      items: [
        { connector: 'mangaraw', mangaId: '/a', mangaTitle: 'Alpha', chapterId: '/a/1', title: 'Chapter 1', state: 'error', error: 'no page images found for 1' },
        { connector: 'mangaraw', mangaId: '/a', mangaTitle: 'Alpha', chapterId: '/a/2', title: 'Chapter 2', state: 'queued', error: '' },
        { connector: 'mangafreak', mangaId: '/b', mangaTitle: 'Beta', chapterId: '/b/1', title: 'Chapter 1', state: 'error', error: 'no page images found for 1' },
      ],
    }), { status: 200, headers: { 'Content-Type': 'application/json' } });
  };

  const plan = await buildRetryPlan({
    baseURL: 'http://127.0.0.1:4077',
    connector: 'mangaraw',
    errorPrefix: 'no page images found',
    fetchImpl,
  });

  assert.equal(plan.candidates.length, 1);
  assert.equal(plan.candidates[0].chapterId, '/a/1');
});

test('retry plan paginates complete matching snapshots beyond one API page', async () => {
  const allItems = Array.from({ length: 501 }, (_, index) => ({
    connector: 'mangahere',
    mangaId: '/manga/alpha',
    mangaTitle: 'Alpha',
    chapterId: `/chapter/${index + 1}`,
    title: `Chapter ${index + 1}`,
    state: 'error',
    error: `no page images found for ${index + 1}`,
  }));
  const fetchImpl = async (url) => {
    const query = new URL(String(url));
    const page = Number(query.searchParams.get('page'));
    const offset = (page - 1) * 500;
    return new Response(JSON.stringify({ total: allItems.length, items: allItems.slice(offset, offset + 500) }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  };

  const plan = await buildRetryPlan({
    baseURL: 'http://127.0.0.1:4077',
    connector: 'mangahere',
    errorPrefix: 'no page images found',
    fetchImpl,
  });

  assert.equal(plan.queryRows, 501);
  assert.equal(plan.candidates.length, 501);
  assert.equal(plan.candidates[500].chapterId, '/chapter/501');
});

test('retry plan narrows a connector group by text contained in the error', async () => {
  const fetchImpl = async (url) => {
    assert.equal(new URL(String(url)).searchParams.get('q'), 'context deadline exceeded');
    return new Response(JSON.stringify({
      total: 3,
      items: [
        { connector: 'asurascans', mangaId: '/a', mangaTitle: 'Alpha', chapterId: '/a/1', title: 'Chapter 1', state: 'error', error: 'download page 10: timeout: context deadline exceeded' },
        { connector: 'asurascans', mangaId: '/a', mangaTitle: 'Alpha', chapterId: '/a/2', title: 'Chapter 2', state: 'error', error: 'download page 1: HTTP 403' },
        { connector: 'mangatown', mangaId: '/b', mangaTitle: 'Beta', chapterId: '/b/1', title: 'Chapter 1', state: 'error', error: 'download page 1: context deadline exceeded' },
      ],
    }), { status: 200, headers: { 'Content-Type': 'application/json' } });
  };

  const plan = await buildRetryPlan({
    baseURL: 'http://127.0.0.1:4077',
    connector: 'asurascans',
    errorPrefix: 'download page',
    errorContains: 'context deadline exceeded',
    fetchImpl,
  });

  assert.equal(plan.candidates.length, 1);
  assert.equal(plan.errorContains, 'context deadline exceeded');
  assert.equal(plan.candidates[0].chapterId, '/a/1');
});

test('retry plan stops when the queue changes between pages', async () => {
  let calls = 0;
  const fetchImpl = async (url) => {
    calls++;
    const page = new URL(String(url)).searchParams.get('page');
    return new Response(JSON.stringify({
      total: page === '1' ? 501 : 500,
      items: page === '1' ? Array.from({ length: 500 }, (_, index) => ({
        connector: 'mangahere', mangaId: '/manga/alpha', mangaTitle: 'Alpha',
        chapterId: `/chapter/${index + 1}`, title: `Chapter ${index + 1}`,
        state: 'error', error: `no page images found for ${index + 1}`,
      })) : [],
    }), { status: 200, headers: { 'Content-Type': 'application/json' } });
  };

  await assert.rejects(buildRetryPlan({
    baseURL: 'http://127.0.0.1:4077',
    connector: 'mangahere',
    errorPrefix: 'no page images found',
    fetchImpl,
  }), /queue query changed during pagination/);
  assert.equal(calls, 2);
});

test('apply retries only planned chapter IDs and reports resolved queue states', async () => {
  const requests = [];
  const fetchImpl = async (url, options = {}) => {
    if (options.method === 'POST') {
      const payload = JSON.parse(options.body);
      requests.push(payload.chapterId);
      return payload.chapterId === '/a/1'
        ? new Response('{"retried":true}', { status: 200 })
        : new Response('{"error":"chapter is no longer in the failed queue"}', { status: 409 });
    }
    return new Response(JSON.stringify({
      total: 1,
      items: [{ connector: 'mangaraw', mangaId: '/a', chapterId: '/a/1', state: 'queued', error: '' }],
    }), { status: 200, headers: { 'Content-Type': 'application/json' } });
  };

  const result = await applyRetryPlan({
    baseURL: 'http://127.0.0.1:4077',
    plan: {
      schemaVersion: 1,
      baseURL: 'http://127.0.0.1:4077',
      connector: 'mangaraw',
      errorPrefix: 'no page images found',
      candidates: [
        { connector: 'mangaraw', mangaId: '/a', chapterId: '/a/1', error: 'no page images found for 1' },
        { connector: 'mangaraw', mangaId: '/a', chapterId: '/a/2', error: 'no page images found for 2' },
      ],
    },
    fetchImpl,
  });

  assert.deepEqual(requests, ['/a/1', '/a/2']);
  assert.equal(result.retried, 1);
  assert.equal(result.alreadyMoved, 1);
  assert.equal(result.stillFailed, 0);
  assert.equal(result.noLongerFailed, 2);
});
