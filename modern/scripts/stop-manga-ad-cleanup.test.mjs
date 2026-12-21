import assert from 'node:assert/strict';
import test from 'node:test';
import { findMatchingCleanupWorkers, isMatchingCleanupWorker, stopMatchingCleanupWorker } from './stop-manga-ad-cleanup.mjs';

const expected = {
  plan: '/home/kyz/.local/state/codex/hakuneko-ad-cleanup/cleanup-plan-alt-667-resume-20261221.json',
  database: '/home/kyz/.local/share/hakuneko-go/library.sqlite',
  root: '/media/kyz/sshflashtor/Manga',
  inventory: '/home/kyz/.local/state/codex/hakuneko-ad-cleanup/inventory-plan-alt-667-20261221.json',
};
const worker = (overrides = {}) => ({
  comm: 'manga-ad-cleanup',
  cmdline: [
    '/tmp/build/manga-ad-cleanup', '--mode', 'apply',
    '--database', expected.database,
    '--root', expected.root,
    '--inventory', expected.inventory,
    '--plan', expected.plan,
  ],
  ...overrides,
});

test('cleanup worker matching requires the exact binary mode and all four task paths', () => {
  assert.equal(isMatchingCleanupWorker(worker(), expected), true);
  assert.equal(isMatchingCleanupWorker(worker({ comm: 'go' }), expected), false);
  assert.equal(isMatchingCleanupWorker(worker({ cmdline: worker().cmdline.map((arg) => arg === expected.plan ? '/tmp/other-plan.json' : arg) }), expected), false);
  assert.equal(isMatchingCleanupWorker(worker({ cmdline: worker().cmdline.map((arg) => arg === 'apply' ? 'plan' : arg) }), expected), false);
});

test('process scan returns only the worker whose live command line matches every path', async () => {
  const files = new Map([
    ['/fake-proc/757396/comm', 'manga-ad-cleanup\n'],
    ['/fake-proc/757396/cmdline', Buffer.from(`${worker().cmdline.join('\0')}\0`)],
    ['/fake-proc/757397/comm', 'manga-ad-cleanup\n'],
    ['/fake-proc/757397/cmdline', Buffer.from(`${worker({ cmdline: worker().cmdline.map((arg) => arg === expected.plan ? '/tmp/other-plan.json' : arg) }).cmdline.join('\0')}\0`)],
    ['/fake-proc/757398/comm', 'hakuneko-go\n'],
  ]);
  const result = await findMatchingCleanupWorkers({
    procRoot: '/fake-proc',
    expected,
    readdirImpl: async () => [
      { name: '757396', isDirectory: () => true },
      { name: '757397', isDirectory: () => true },
      { name: '757398', isDirectory: () => true },
      { name: 'not-a-pid', isDirectory: () => true },
    ],
    readFileImpl: async (path) => {
      if (!files.has(path)) throw Object.assign(new Error('not found'), { code: 'ENOENT' });
      return files.get(path);
    },
  });
  assert.deepEqual(result, [757396]);
});

test('stop sends SIGTERM to exactly one worker for the reviewed plan', async () => {
  const signals = [];
  const pid = await stopMatchingCleanupWorker({
    expected,
    findWorkers: async (options) => {
      assert.deepEqual(options.expected, expected);
      return [757396];
    },
    signalProcess: (targetPid, signal) => signals.push({ targetPid, signal }),
  });
  assert.equal(pid, 757396);
  assert.deepEqual(signals, [{ targetPid: 757396, signal: 'SIGTERM' }]);
});

test('stop refuses no-match and ambiguous process scans', async () => {
  for (const workers of [[], [757396, 757397]]) {
    await assert.rejects(
      stopMatchingCleanupWorker({ expected, findWorkers: async () => workers, signalProcess: () => assert.fail('must not signal') }),
      workers.length === 0 ? /no cleanup apply worker matches/ : /refusing to stop an ambiguous cleanup run/,
    );
  }
});
