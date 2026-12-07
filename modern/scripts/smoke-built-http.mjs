import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const runner = path.join(root, 'scripts', 'run-web.sh');
const legacyBookmarks = path.join(os.homedir(), '.config', 'hakuneko-desktop', 'hakuneko.bookmarks');
const tempDir = await mkdtemp(path.join(os.tmpdir(), 'hakuneko-smoke-'));
const downloadDir = path.join(tempDir, 'downloads');
const settingsPath = path.join(tempDir, 'legacy-settings.json');
await writeFile(settingsPath, JSON.stringify({ baseDirectory: downloadDir }));

const listener = net.createServer();
listener.listen(0, '127.0.0.1');
await once(listener, 'listening');
const { port } = listener.address();
await new Promise((resolve, reject) => listener.close(error => error ? reject(error) : resolve()));

const child = spawn('sh', [runner], {
  cwd: root,
  env: {
    ...process.env,
    HAKUNEKO_ADDR: `127.0.0.1:${port}`,
    HAKUNEKO_AUTO_SCAN: 'false',
    HAKUNEKO_QUEUE_WORKER: 'false',
    HAKUNEKO_DATA_DIR: path.join(tempDir, 'data'),
    HAKUNEKO_LEGACY_BOOKMARKS: legacyBookmarks,
    HAKUNEKO_LEGACY_SETTINGS: settingsPath,
    HAKUNEKO_WEB_DIR: path.join(root, 'svelte', 'dist'),
  },
  stdio: ['ignore', 'pipe', 'pipe'],
});

let logs = '';
child.stdout.setEncoding('utf8').on('data', chunk => { logs += chunk; });
child.stderr.setEncoding('utf8').on('data', chunk => { logs += chunk; });

async function waitForStatus() {
  const address = `http://127.0.0.1:${port}`;
  for (let attempt = 0; attempt < 100; attempt++) {
    if (child.exitCode !== null) throw new Error(`Go app exited before readiness:\n${logs}`);
    try {
      const response = await fetch(`${address}/api/status`);
      if (response.ok) return { address, status: await response.json() };
    } catch {
      // The listener can take a moment to bind after the child starts.
    }
    await new Promise(resolve => setTimeout(resolve, 100));
  }
  throw new Error(`Go app did not become ready:\n${logs}`);
}

try {
  const { address, status } = await waitForStatus();
  assert.match(logs, /download queue worker disabled/);
  assert.equal(status.databaseMode, 'go-only');
  assert.equal(status.bookmarks?.bookmarks, 1507);
  assert.equal(status.scannerCoverage?.supported, 1507);
  assert.equal(status.scannerCoverage?.unsupported, 0);

  const overview = await fetch(`${address}/`);
  assert.equal(overview.status, 200);
  assert.match(await overview.text(), /\/assets\/index\.js/);
  const bookmarks = await fetch(`${address}/bookmarks.html`);
  assert.equal(bookmarks.status, 200);
  assert.match(await bookmarks.text(), /\/assets\/bookmarks\.js/);

  const queueResponse = await fetch(`${address}/api/queue?q=chapter`);
  assert.equal(queueResponse.status, 200);
  const queue = await queueResponse.json();
  assert.ok(Array.isArray(queue.items));
  assert.equal(typeof queue.counts.pending, 'number');
  assert.equal(typeof queue.counts.downloading, 'number');
  assert.equal(typeof queue.counts.failed, 'number');
  const queueStates = await fetch(`${address}/api/manga/queue-status?connector=fixture&mangaId=missing`);
  assert.equal(queueStates.status, 200);
  assert.deepEqual((await queueStates.json()).items, {});
  const sourcesResponse = await fetch(`${address}/api/sources`);
  assert.equal(sourcesResponse.status, 200);
  const sources = await sourcesResponse.json();
  assert.ok(sources.items.length >= 50, 'the source directory exposes the registered Go manga connectors');
  assert.ok(sources.items.some((source) => source.id === 'mangadex' && source.searchable), 'MangaDex advertises catalog search');
  const catalogResponse = await fetch(`${address}/api/catalog?connector=mangadex&q=fixture`);
  assert.equal(catalogResponse.status, 200);
  const catalog = await catalogResponse.json();
  assert.deepEqual(catalog.items, []);
  assert.equal(catalog.syncedAt, '', 'an unsynced source catalog has no timestamp');
  const importResponse = await fetch(`${address}/api/bookmarks/import-urls`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ text: 'https://unknown.example/title/fixture' }),
  });
  assert.equal(importResponse.status, 200);
  const importReport = await importResponse.json();
  assert.equal(importReport.added, 0);
  assert.equal(importReport.invalid.length, 1);
  const bookmarkPage = await (await fetch(`${address}/api/bookmarks?limit=1`)).json();
  assert.equal(typeof bookmarkPage.items[0].downloadedBytes, 'number');
  assert.equal(typeof bookmarkPage.items[0].downloadedChapters, 'number');

  console.log(JSON.stringify({
    address,
    databaseMode: status.databaseMode,
    bookmarks: status.bookmarks.bookmarks,
    registered: status.scannerCoverage.supported,
    unsupported: status.scannerCoverage.unsupported,
    queue: queue.counts,
    pages: ['/', '/bookmarks.html'],
  }));
} finally {
  if (child.exitCode === null) {
    child.kill('SIGTERM');
    await Promise.race([once(child, 'exit'), new Promise(resolve => setTimeout(resolve, 3000))]);
  }
  if (child.exitCode === null) child.kill('SIGKILL');
  await rm(tempDir, { recursive: true, force: true });
}
