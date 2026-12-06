import assert from 'node:assert/strict';
import test from 'node:test';
import { applyRetryPlan, buildRetryPlan } from './retry-verified-failures.mjs';

test('retry plan keeps only failed rows matching the exact connector and error prefix', async () => {
  const fetchImpl = async (url) => {
    assert.match(String(url), /\/api\/queue\?/);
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
  assert.equal(result.queued, 1);
  assert.equal(result.stillFailed, 0);
  assert.equal(result.notListed, 1);
});
