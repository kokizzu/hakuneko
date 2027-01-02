import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import { mkdtemp, mkdir, readFile, rm, stat, writeFile } from 'node:fs/promises';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { deflateSync } from 'node:zlib';
import { fileURLToPath } from 'node:url';
import { readBookmarkViewState, saveBookmarkViewState } from '../svelte/src/lib/bookmark-state.js';
import { chapterNeighborsDescending, chapterPositionDescending, loadReaderPreferences, resolveReaderLayout, saveReaderPreferences, sortChapters } from '../svelte/src/lib/reader-state.js';

const numericChapters = ['Chapter 0', 'Chapter 1', 'Chapter 10', 'Chapter 11', 'Chapter 2', 'Chapter 20'].map((title) => ({ id: title, title }));
assert.deepEqual(sortChapters(numericChapters, 'ascending').map((chapter) => chapter.title), ['Chapter 0', 'Chapter 1', 'Chapter 2', 'Chapter 10', 'Chapter 11', 'Chapter 20']);
assert.deepEqual(chapterPositionDescending(numericChapters, 'Chapter 2'), { position: 4, total: 6 }, 'the chapter index follows numeric descending order');
assert.deepEqual(chapterNeighborsDescending(numericChapters, 'Chapter 10').previousChapter?.title, 'Chapter 2', 'previous chapter moves older from descending order');
assert.deepEqual(chapterNeighborsDescending(numericChapters, 'Chapter 10').nextChapter?.title, 'Chapter 11', 'next chapter moves newer from descending order');
const readerPreferenceStorage = { value: null, getItem() { return this.value; }, setItem(_key, value) { this.value = value; } };
assert.deepEqual(loadReaderPreferences(readerPreferenceStorage), { pageWidth: 92, pageGap: 8, layout: 'auto', waitForAnimation: true, autoNextEnabled: false, autoNextDelayMs: 1000 });
saveReaderPreferences(readerPreferenceStorage, { pageWidth: 102, pageGap: 12, layout: 'double-rtl', waitForAnimation: false });
assert.deepEqual(loadReaderPreferences(readerPreferenceStorage), { pageWidth: 102, pageGap: 12, layout: 'double-rtl', waitForAnimation: false, autoNextEnabled: false, autoNextDelayMs: 1000 });
assert.deepEqual(loadReaderPreferences({ getItem: () => '{bad json' }), { pageWidth: 92, pageGap: 8, layout: 'auto', waitForAnimation: true, autoNextEnabled: false, autoNextDelayMs: 1000 });
assert.equal(loadReaderPreferences({ getItem: () => '{"continuous":true}' }).layout, 'scroll', 'previous continuous-scroll setting migrates to the new layout selector');
assert.equal(resolveReaderLayout('auto', 2.1, 1600, 900), 'scroll', 'automatic mode uses a continuous stack for tall webtoon pages');
assert.equal(resolveReaderLayout('auto', 1.4, 1600, 900, 1.4), 'double-rtl', 'automatic manga spreads use right-to-left reading order');
assert.equal(resolveReaderLayout('auto', 0.72, 1600, 900, 1.4), 'single', 'a landscape page stays single on a landscape screen');
assert.equal(resolveReaderLayout('auto', 1.4, 1600, 900, 0.72), 'single', 'automatic mode does not pair a portrait and landscape page');
assert.equal(resolveReaderLayout('auto', 1.4, 800, 1200), 'single', 'automatic mode uses a single page on portrait screens');
const bookmarkState = { query: 'alpha', connector: 'nhentai', downloaded: 'full', reading: 'finished', sortKey: 'lastDownloaded', sortDirection: 'desc', page: 3 };
const bookmarkPreferenceStorage = { value: null, getItem() { return this.value; }, setItem(_key, value) { this.value = value; } };
saveBookmarkViewState(bookmarkState, bookmarkPreferenceStorage);
assert.deepEqual(readBookmarkViewState('', bookmarkPreferenceStorage), bookmarkState, 'bookmark filters and sorting round-trip through local storage');
assert.deepEqual(readBookmarkViewState('?connector=fixture', bookmarkPreferenceStorage), { ...bookmarkState, connector: 'fixture' }, 'a source shortcut overrides its connector and preserves stored filters and sorting');

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const binary = path.join(root, 'build', 'hakuneko-go');
const webDir = path.join(root, 'svelte', 'dist');
const temporary = await mkdtemp(path.join(os.tmpdir(), 'hakuneko-browser-check-'));
let server;
let serverLog = '';

function browserCommand() {
  const failures = [];
  for (const name of ['chromium', 'chromium-browser', 'google-chrome', 'google-chrome-stable', 'firefox']) {
    const result = spawnSync('which', [name], { encoding: 'utf8' });
    if (result.status === 0 && result.stdout.trim()) {
      const binary = result.stdout.trim();
      const firefox = name === 'firefox';
      const profile = path.join(temporary, `${name}-probe-profile`);
      mkdirSync(profile, { recursive: true });
      const probe = firefox
        ? spawnSync(binary, ['--headless', '-profile', profile, '--screenshot', path.join(temporary, 'browser-probe.png'), '--window-size', '32,32', 'about:blank'], { encoding: 'utf8', timeout: 10000 })
        : spawnSync(binary, ['--headless', '--no-sandbox', '--disable-gpu', `--user-data-dir=${profile}`, '--dump-dom', 'about:blank'], { encoding: 'utf8', timeout: 10000 });
      if (probe.status === 0 && (firefox || probe.stdout.includes('<html'))) return { name, path: binary, firefox };
      failures.push(`${name}: ${(probe.stderr || probe.stdout || probe.error?.message || 'headless probe failed').trim()}`);
    }
  }
  throw new Error(`No usable Chromium, Chrome, or Firefox executable is available for headless verification.${failures.length ? `\n${failures.join('\n')}` : ''}`);
}

async function freePort() {
  const listener = net.createServer();
  await new Promise((resolve, reject) => {
    listener.once('error', reject);
    listener.listen(0, '127.0.0.1', resolve);
  });
  const { port } = listener.address();
  await new Promise((resolve, reject) => listener.close((error) => error ? reject(error) : resolve()));
  return port;
}

function crc32(data) {
  let crc = 0xffffffff;
  for (const byte of data) {
    crc ^= byte;
    for (let bit = 0; bit < 8; bit++) crc = (crc >>> 1) ^ (crc & 1 ? 0xedb88320 : 0);
  }
  return (crc ^ 0xffffffff) >>> 0;
}

function onePixelPNG() {
  const chunk = (name, data) => {
    const type = Buffer.from(name);
    const length = Buffer.alloc(4);
    length.writeUInt32BE(data.length);
    const checksum = Buffer.alloc(4);
    checksum.writeUInt32BE(crc32(Buffer.concat([type, data])));
    return Buffer.concat([length, type, data, checksum]);
  };
  const header = Buffer.alloc(13);
  header.writeUInt32BE(1, 0);
  header.writeUInt32BE(1, 4);
  header[8] = 8;
  header[9] = 6;
  return Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    chunk('IHDR', header),
    chunk('IDAT', deflateSync(Buffer.from([0, 255, 255, 255, 255]))),
    chunk('IEND', Buffer.alloc(0)),
  ]);
}

function zipFiles(files) {
  const localParts = [];
  const centralParts = [];
  let localOffset = 0;
  for (const { name, data } of files) {
    const filename = Buffer.from(name);
    const checksum = crc32(data);
    const local = Buffer.alloc(30 + filename.length);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt32LE(checksum, 14);
    local.writeUInt32LE(data.length, 18);
    local.writeUInt32LE(data.length, 22);
    local.writeUInt16LE(filename.length, 26);
    filename.copy(local, 30);
    localParts.push(local, data);

    const central = Buffer.alloc(46 + filename.length);
    central.writeUInt32LE(0x02014b50, 0);
    central.writeUInt16LE(20, 4);
    central.writeUInt16LE(20, 6);
    central.writeUInt32LE(checksum, 16);
    central.writeUInt32LE(data.length, 20);
    central.writeUInt32LE(data.length, 24);
    central.writeUInt16LE(filename.length, 28);
    filename.copy(central, 46);
    central.writeUInt32LE(localOffset, 42);
    centralParts.push(central);
    localOffset += local.length + data.length;
  }
  const centralDirectory = Buffer.concat(centralParts);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(files.length, 8);
  end.writeUInt16LE(files.length, 10);
  end.writeUInt32LE(centralDirectory.length, 12);
  end.writeUInt32LE(localOffset, 16);
  return Buffer.concat([...localParts, centralDirectory, end]);
}

async function waitForApp(url) {
  const deadline = Date.now() + 15000;
  while (Date.now() < deadline) {
    if (server.exitCode !== null) throw new Error(`HakuNeko exited early.\n${serverLog}`);
    try {
      const response = await fetch(`${url}/api/status`);
      if (response.ok) return response.json();
    } catch {}
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw new Error(`HakuNeko did not become ready.\n${serverLog}`);
}

async function waitForInitialScan(url) {
  const deadline = Date.now() + 10000;
  while (Date.now() < deadline) {
    const response = await fetch(`${url}/api/status`);
    const status = await response.json();
    if (status.scan?.state === 'complete') return status;
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  throw new Error('Automatic startup scan did not complete for the isolated empty library.');
}

function firefoxScreenshot(browser, url, screenshot, profile) {
  const result = spawnSync(browser.path, [
    '--headless', '-profile', profile, '--screenshot', screenshot, '--window-size', '1280,900', url,
  ], { encoding: 'utf8', timeout: 30000, maxBuffer: 2 * 1024 * 1024 });
  if (result.error) throw result.error;
  assert.equal(result.status, 0, `Firefox failed: ${result.stderr}`);
}

async function startChromium(browser, profile) {
  await mkdir(profile);
  const activePortFile = path.join(profile, 'DevToolsActivePort');
  const process = spawn(browser.path, [
    '--headless', '--disable-gpu', '--no-sandbox', '--disable-dev-shm-usage',
    '--disable-extensions', '--no-first-run', '--no-default-browser-check',
    '--remote-allow-origins=*', '--remote-debugging-port=0',
    `--user-data-dir=${profile}`, 'about:blank',
  ], { stdio: ['ignore', 'ignore', 'pipe'] });
  let errorLog = '';
  process.stderr.on('data', (chunk) => { errorLog += chunk.toString(); });

  let port;
  const deadline = Date.now() + 15000;
  while (Date.now() < deadline) {
    if (process.exitCode !== null) throw new Error(`${browser.name} exited during startup.\n${errorLog}`);
    try {
      port = Number((await readFile(activePortFile, 'utf8')).split('\n')[0]);
      if (Number.isInteger(port) && port > 0) break;
    } catch {}
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  assert.ok(port, `${browser.name} did not expose its DevTools endpoint.\n${errorLog}`);

  const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  const target = targets.find((item) => item.type === 'page');
  assert.ok(target?.webSocketDebuggerUrl, `${browser.name} did not expose a page target.`);
  const socket = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    const timeout = setTimeout(() => reject(new Error('Timed out connecting to browser DevTools.')), 10000);
    socket.addEventListener('open', () => { clearTimeout(timeout); resolve(); }, { once: true });
    socket.addEventListener('error', () => { clearTimeout(timeout); reject(new Error('Could not connect to browser DevTools.')); }, { once: true });
  });

  let nextID = 0;
  const pending = new Map();
  const browserEvents = [];
  socket.addEventListener('message', (event) => {
    const message = JSON.parse(event.data.toString());
    if (!message.id) {
      if (message.method === 'Runtime.exceptionThrown') browserEvents.push(JSON.stringify(message.params.exceptionDetails));
      if (message.method === 'Network.loadingFailed') browserEvents.push(`request failed: ${message.params.errorText}`);
      return;
    }
    const callback = pending.get(message.id);
    if (!callback) return;
    pending.delete(message.id);
    if (message.error) callback.reject(new Error(message.error.message));
    else callback.resolve(message.result);
  });

  const command = (method, params = {}) => new Promise((resolve, reject) => {
    const id = ++nextID;
    pending.set(id, { resolve, reject });
    socket.send(JSON.stringify({ id, method, params }));
  });
  const evaluate = async (expression) => {
    const response = await command('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
    if (response.exceptionDetails) throw new Error(response.exceptionDetails.text);
    return response.result?.value;
  };
  const bodyText = () => evaluate('document.body ? document.body.innerText : ""');

  await command('Network.enable');
  await command('Page.enable');
  await command('Runtime.enable');
  await command('Emulation.setDeviceMetricsOverride', { width: 1280, height: 1100, deviceScaleFactor: 1, mobile: false });
  return { process, socket, command, evaluate, bodyText, browserEvents };
}

async function waitForBody(browserSession, predicate, label) {
  const deadline = Date.now() + 15000;
  let body = '';
  while (Date.now() < deadline) {
    body = await browserSession.bodyText();
    if (predicate(body)) return body;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  const api = await browserSession.evaluate(`fetch('/api/status').then(async (response) => ({status: response.status, body: await response.text()})).catch((error) => ({error: String(error)}))`);
  throw new Error(`${label} did not render before timeout. Current page text:\n${body}\nBrowser fetch diagnostic: ${JSON.stringify(api)}\nBrowser events: ${browserSession.browserEvents.join(' | ')}`);
}

async function waitForReaderImages(browserSession, expectedIndices, label) {
  const deadline = Date.now() + 15000;
  let current = [];
  while (Date.now() < deadline) {
    current = await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerImage')).map((image) => ({ index: Number(image.dataset.pageIndex), loaded: image.complete && image.naturalWidth > 0 }))`);
    if (JSON.stringify(current.map((image) => image.index)) === JSON.stringify(expectedIndices) && current.every((image) => image.loaded)) return;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw new Error(`${label} did not load the expected reader images: ${JSON.stringify(current)}`);
}

async function waitForReaderIdle(browserSession, label) {
  const deadline = Date.now() + 3000;
  while (Date.now() < deadline) {
    if (!await browserSession.evaluate('Boolean(document.querySelector(".readerPageLoading"))')) return;
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  throw new Error(`${label} remained busy after the page swap completed`);
}

async function waitForBrowserValue(browserSession, expression, predicate, label, timeoutMs = 10000) {
  const deadline = Date.now() + timeoutMs;
  let value;
  while (Date.now() < deadline) {
    value = await browserSession.evaluate(expression);
    if (predicate(value)) return value;
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
  throw new Error(`${label} did not become ready; last=${JSON.stringify(value)}`);
}

async function waitForReaderSwipe(browserSession, targetSide, label) {
  const expectedAnimation = targetSide === 'left' ? 'readerSwipeRevealLeft' : 'readerSwipeRevealRight';
  const deadline = Date.now() + 3000;
  let transition = null;
  while (Date.now() < deadline) {
    transition = await browserSession.evaluate(`(() => {
      const viewport = document.querySelector('.readerSwipeViewport');
      const track = viewport?.querySelector('.readerSwipeTrack');
      if (!viewport || !track) return null;
      return {
        targetSide: viewport.dataset.targetSide,
        animationName: getComputedStyle(track).animationName,
        panels: [...track.querySelectorAll('.readerSwipePanel')].map((panel) => {
          const images = [...panel.querySelectorAll('.readerSwipeImage')];
          const painted = images.map((image) => {
            const bounds = image.getBoundingClientRect();
            const width = Math.min(bounds.width, bounds.height * image.naturalWidth / image.naturalHeight);
            const left = bounds.left + (bounds.width - width) / 2;
            return { left, right: left + width };
          }).sort((left, right) => left.left - right.left);
          return {
            role: panel.dataset.transitionRole,
            pages: images.map((image) => Number(image.dataset.pageIndex)),
            left: panel.getBoundingClientRect().left,
            pageGap: painted.length === 2 ? Math.round((painted[1].left - painted[0].right) * 100) / 100 : null,
          };
        }),
      };
    })()`);
    if (transition?.targetSide === targetSide && transition.animationName === expectedAnimation) return transition;
    await new Promise((resolve) => setTimeout(resolve, 15));
  }
  throw new Error(`${label} did not start a swipe toward the ${targetSide}: ${JSON.stringify(transition)}`);
}

async function waitForProgressStatus(browserSession, status) {
  const deadline = Date.now() + 10000;
  let current = '';
  while (Date.now() < deadline) {
    current = await browserSession.evaluate(`fetch('/api/manga/chapters?connector=fixture&mangaId=alpha').then((response) => response.json()).then((result) => result.lastRead?.status || '')`);
    if (current === status) return;
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  throw new Error(`reading progress status remained ${current || 'empty'}; wanted ${status}`);
}

try {
  const browser = browserCommand();
  const port = await freePort();
  const url = `http://127.0.0.1:${port}`;
  const dataDir = path.join(temporary, 'data');
  const downloadDir = path.join(temporary, 'downloads');
  await mkdir(dataDir);
  const mangaDirectory = path.join(downloadDir, 'Manga Alpha');
  await mkdir(mangaDirectory, { recursive: true });
  const legacyBookmarks = path.join(temporary, 'bookmarks.json');
  await writeFile(legacyBookmarks, JSON.stringify([{
    title: { connector: 'Fixture', manga: 'Manga Alpha' },
    key: { connector: 'fixture', manga: 'alpha' },
  }]));
  const onePixelPNGData = onePixelPNG();
  await writeFile(path.join(mangaDirectory, 'Chapter 1.cbz'), zipFiles([
    { name: '0001.png', data: onePixelPNGData },
    { name: '0002.png', data: onePixelPNGData },
  ]));

  const env = {
    ...process.env,
    HAKUNEKO_ADDR: `127.0.0.1:${port}`,
    HAKUNEKO_DATA_DIR: dataDir,
    HAKUNEKO_DOWNLOAD_DIR: downloadDir,
    HAKUNEKO_LEGACY_BOOKMARKS: legacyBookmarks,
    HAKUNEKO_LEGACY_SETTINGS: path.join(temporary, 'no-legacy-settings.json'),
    HAKUNEKO_WEB_DIR: webDir,
  };
  delete env.HAKUNEKO_AUTO_SCAN;
  server = spawn(binary, [], { cwd: root, env, stdio: ['ignore', 'pipe', 'pipe'] });
  server.stdout.on('data', (chunk) => { serverLog += chunk.toString(); });
  server.stderr.on('data', (chunk) => { serverLog += chunk.toString(); });

  const initial = await waitForApp(url);
  assert.equal(initial.databaseMode, 'go-only');
  for (const [route, entry] of [['/', 'index'], ['/bookmarks.html', 'bookmarks'], ['/settings.html', 'settings'], ['/manga.html', 'manga'], ['/reader.html', 'reader']]) {
    const response = await fetch(new URL(route, url));
    assert.equal(response.status, 200, `${route} returns its built HTML`);
    const html = await response.text();
    const version = html.match(/\/assets\/app\.css\?v=([a-f0-9]{12})/i)?.[1];
    assert.ok(version, `${route} includes a content version for the stylesheet`);
    assert.ok(html.includes(`/assets/${entry}.js?v=${version}`), `${route} loads a matching versioned entry point`);
    const asset = await fetch(new URL(`/assets/${entry}.js?v=${version}`, url));
    assert.equal(asset.status, 200, `${route} versioned entry point is available`);
  }
  const completed = await waitForInitialScan(url);
  assert.equal(completed.scan.state, 'complete');
  assert.equal(completed.scan.total, 1);
  assert.equal(completed.scannerCoverage.unsupported, 1);
  assert.equal(completed.bookmarks.downloadedChapters, 1);

  if (browser.firefox) {
    const dashboardScreenshot = path.join(temporary, 'dashboard.png');
    const settingsScreenshot = path.join(temporary, 'settings.png');
    const mangaScreenshot = path.join(temporary, 'manga.png');
    const readerScreenshot = path.join(temporary, 'reader.png');
    const dashboardProfile = path.join(temporary, 'firefox-dashboard-profile');
    const settingsProfile = path.join(temporary, 'firefox-settings-profile');
    const mangaProfile = path.join(temporary, 'firefox-manga-profile');
    const readerProfile = path.join(temporary, 'firefox-reader-profile');
    await mkdir(dashboardProfile);
    await mkdir(settingsProfile);
    await mkdir(mangaProfile);
    await mkdir(readerProfile);
    firefoxScreenshot(browser, `${url}/`, dashboardScreenshot, dashboardProfile);
    firefoxScreenshot(browser, `${url}/settings.html`, settingsScreenshot, settingsProfile);
    firefoxScreenshot(browser, `${url}/manga.html?connector=fixture&mangaId=alpha`, mangaScreenshot, mangaProfile);
    firefoxScreenshot(browser, `${url}/reader.html?connector=fixture&mangaId=alpha&titleKey=chapter%201%20lang%20en`, readerScreenshot, readerProfile);
    assert.ok((await stat(dashboardScreenshot)).size > 1000, 'Firefox rendered a non-empty dashboard screenshot');
    assert.ok((await stat(settingsScreenshot)).size > 1000, 'Firefox rendered a non-empty settings screenshot');
    assert.ok((await stat(mangaScreenshot)).size > 1000, 'Firefox rendered the manga chapter list');
    assert.ok((await stat(readerScreenshot)).size > 1000, 'Firefox rendered the manga reader');
    process.stdout.write('Firefox headless dashboard, settings, manga, and reader renders passed.\n');
  } else {
    const browserSession = await startChromium(browser, path.join(temporary, 'chrome-profile'));
    try {
      await browserSession.command('Page.navigate', { url: `${url}/` });
      const dashboard = await waitForBody(browserSession, (body) => body.includes('English and Indonesian chapters'), 'Dashboard');
      assert.match(dashboard, /Overview/, 'dashboard heading is rendered');
      assert.match(dashboard, /Scan bookmarks now/, 'manual scan control is rendered');
      assert.match(dashboard, /complete/, 'startup scan status is rendered');
      const coverageTooltip = await browserSession.evaluate('document.querySelector(".coverageInfo")?.title || ""');
      assert.match(coverageTooltip, /Not scanned yet:.*Fixture \(1\)/s, 'compact connector tooltip includes unsupported sources');

      await browserSession.command('Page.navigate', { url: `${url}/settings.html` });
      const settings = await waitForBody(browserSession, (body) => body.includes('SCANNER STATUS'), 'Settings');
      assert.match(settings, /English and Indonesian chapters/, 'settings explains the supported languages');
      assert.match(settings, /Connector retry delay/, 'settings exposes the connector retry delay');
      assert.match(settings, /Rate-limit skip window/, 'settings exposes a separate per-title rate-limit skip window');
      assert.match(settings, /Default: 24 hours/, 'settings shows the 24-hour rate-limit skip default');
      assert.equal(await browserSession.evaluate('document.querySelector("#rateLimitSkipHours")?.value'), '24');
      assert.match(settings, /336 hours \(14 days\)/, 'settings shows the 14-day default');
      assert.equal(await browserSession.evaluate('document.querySelector("#connectorRetryHours")?.value'), '336');
      assert.match(settings, /Parallel chapter downloads/, 'settings exposes parallel automatic downloads');
      assert.match(settings, /rotates across sources and runs at most one chapter per source/, 'settings explains source rotation');
      assert.equal(await browserSession.evaluate('document.querySelector("#maxConcurrentDownloads")?.value'), '16', 'parallel download default is sixteen');
      const databaseSettings = await waitForBody(browserSession, (body) => body.includes('Database size and table rows') && body.includes('Database + WAL'), 'Database storage details');
      assert.match(databaseSettings, /Database file/);
      assert.match(databaseSettings, /WAL file/);
      const databaseRows = await browserSession.evaluate('Array.from(document.querySelectorAll(".databaseTable tbody tr")).map((row) => row.innerText).join("\\n")');
      assert.match(databaseRows, /bookmarks/);
      assert.ok(await browserSession.evaluate('document.querySelectorAll(".databaseTable tbody tr").length > 0'), 'settings lists per-table row counts and allocated sizes');
      await browserSession.evaluate(`(() => {
        const input = document.querySelector('#connectorRetryHours');
        input.value = '24';
        input.dispatchEvent(new Event('input', { bubbles: true }));
        document.querySelector('.retrySettingForm').requestSubmit();
      })()`);
      const savedSettings = await waitForBody(browserSession, (body) => body.includes('Connector retry delay saved.'), 'Saved connector retry setting');
      assert.match(savedSettings, /Connector retry delay saved/);
      assert.equal(await browserSession.evaluate("fetch('/api/settings').then((response) => response.json()).then((settings) => settings.connectorRetryHours)"), 24);
      await browserSession.evaluate(`(() => {
        const input = document.querySelector('#rateLimitSkipHours');
        input.value = '6';
        input.dispatchEvent(new Event('input', { bubbles: true }));
        document.querySelector('.rateLimitSettingForm').requestSubmit();
      })()`);
      const savedRateLimitSettings = await waitForBody(browserSession, (body) => body.includes('Rate-limit skip window saved.'), 'Saved rate-limit skip setting');
      assert.match(savedRateLimitSettings, /Rate-limit skip window saved/);
      const savedHours = await browserSession.evaluate("fetch('/api/settings').then((response) => response.json())");
      assert.equal(savedHours.connectorRetryHours, 24, 'saving the rate-limit window preserves connector retry settings');
      assert.equal(savedHours.rateLimitSkipHours, 6, 'rate-limit skip setting persists independently');
      await browserSession.evaluate(`(() => {
        const input = document.querySelector('#maxConcurrentDownloads');
        input.value = '2';
        input.dispatchEvent(new Event('input', { bubbles: true }));
        document.querySelector('.downloadConcurrencySettingForm').requestSubmit();
      })()`);
      const savedConcurrency = await waitForBody(browserSession, (body) => body.includes('Concurrent download limit saved.'), 'Saved download concurrency setting');
      assert.match(savedConcurrency, /Concurrent download limit saved/);
      const savedDownloadSettings = await browserSession.evaluate("fetch('/api/settings').then((response) => response.json())");
      assert.equal(savedDownloadSettings.maxConcurrentDownloads, 2, 'parallel download limit persists through the settings API');

      await browserSession.command('Page.addScriptToEvaluateOnNewDocument', { source: `(() => {
        const originalFetch = window.fetch.bind(window);
        const downloadStartedAt = Date.now() - 10000;
        window.__connectorHealthFaultTest = new URL(location.href).searchParams.has('faultyConnectorTest');
        window.__legacyApiTest = new URL(location.href).searchParams.has('legacyApiTest');
        window.__catalogMultiTest = new URL(location.href).searchParams.has('catalogMultiTest');
        window.__chapterCacheFirstTest = new URL(location.href).searchParams.has('chapterCacheFirstTest');
        window.__failedChapterTest = new URL(location.href).searchParams.has('failedChapterTest');
        if (new URL(location.href).searchParams.has('catalogLegacySelectionTest')) {
          localStorage.removeItem('hakuneko:catalog-sources:v2');
          localStorage.setItem('hakuneko:catalog-sources:v1', '["mangadex"]');
        }
        let queueItems = [
          { connector: 'fixture', mangaId: 'alpha', mangaTitle: 'Manga Alpha', chapterId: 'chapter-2', title: 'Chapter 2', language: 'en', state: 'queued', updatedAt: '2026-12-05T01:00:00Z' },
          { connector: 'fixture', mangaId: 'alpha', mangaTitle: 'Manga Alpha', chapterId: 'chapter-3', title: 'Chapter 3', language: 'id', state: 'downloading', updatedAt: '2026-12-05T01:01:00Z' },
          { connector: 'alpha', mangaId: 'alpha-title', mangaTitle: 'Alpha Title', chapterId: 'chapter-7', title: 'Chapter 7', language: 'en', state: 'downloading', updatedAt: '2026-12-05T01:01:01Z' },
          { connector: 'beta', mangaId: 'beta-title', mangaTitle: 'Beta Title', chapterId: 'chapter-8', title: 'Chapter 8', language: 'en', state: 'downloading', updatedAt: '2026-12-05T01:01:02Z' },
          { connector: 'gamma', mangaId: 'gamma-title', mangaTitle: 'Gamma Title', chapterId: 'chapter-9', title: 'Chapter 9', language: 'id', state: 'downloading', updatedAt: '2026-12-05T01:01:03Z' },
          { connector: 'fixture', mangaId: 'alpha', mangaTitle: 'Manga Alpha', chapterId: 'chapter-4', title: 'Chapter 4', language: 'en', state: 'error', error: 'HTTP 404: page not found', updatedAt: '2026-12-05T01:02:00Z' },
        ];
        function queueConnectorSummary() {
          const grouped = new Map();
          for (const item of queueItems.filter((entry) => ['queued', 'downloading'].includes(entry.state))) {
            const source = grouped.get(item.connector) || { connector: item.connector, queuedChapters: 0, queuedTitles: 0, downloading: 0, titles: new Set() };
            if (item.state === 'queued') {
              source.queuedChapters++;
              source.titles.add(item.mangaId);
            } else source.downloading++;
            grouped.set(item.connector, source);
          }
          return [...grouped.values()]
            .map(({ titles, ...source }) => ({ ...source, queuedTitles: titles.size }))
            .sort((left, right) => right.queuedChapters - left.queuedChapters || left.connector.localeCompare(right.connector));
        }
        window.fetch = async (...args) => {
          const requestURL = String(args[0]);
          if (requestURL.includes('/api/status') && window.__statusErrorTest) {
            return new Response('operation timed out', { status: 500 });
          }
          if (requestURL.includes('/api/sources') && window.__catalogMultiTest) {
            return new Response(JSON.stringify({ items: [
              { id: 'mangadex', name: 'MangaDex', searchable: true },
              { id: 'catalogfixture', name: 'Catalog Fixture', searchable: true },
              { id: 'komiku', name: 'Komiku', searchable: false },
            ] }), { status: 200, headers: { 'Content-Type': 'application/json' } });
          }
          if (requestURL.includes('/api/bookmarks?') && window.__legacyApiTest) {
            const response = await originalFetch(...args);
            const result = await response.json();
            result.downloadedReady = undefined;
            result.items = [{
              connector: 'nhentai',
              connectorName: 'nHentai',
              mangaId: 'https://nhentai.net/g/458849/',
              title: '[Fanbox] [Mikemono Yuu] OneShota Manga P1-P3 (Mayoiga no Onee-san) [English] [syraku]',
              lastReadChapter: 'Oneshot',
              lastReadStatus: 'read',
              lastReadAt: '2026-12-08T08:00:00Z',
              downloadedChapters: 1,
              pageCountsReady: false,
            }, {
              connector: 'fixture',
              connectorName: 'Fixture',
              mangaId: 'new-chapter',
              title: 'New chapter fixture',
              lastReadChapter: 'Chapter 1',
              lastReadStatus: 'read',
              readingState: 'started',
              lastReadAt: '2026-12-08T09:00:00Z',
            }];
            result.total = 2;
            return new Response(JSON.stringify(result), { status: response.status, headers: { 'Content-Type': 'application/json' } });
          }
          if (requestURL.includes('/api/catalog/sync')) {
            const request = JSON.parse(args[1]?.body || '{}');
            const items = [{ id: 'catalog-' + request.connector, title: request.query + ' ' + request.connector + ' fixture', url: request.connector === 'mangadex' ? 'https://mangadex.org/title/catalog-1' : 'https://catalogfixture.example/manga/catalog-1' }];
            return new Response(JSON.stringify({ connector: request.connector, query: request.query, items, total: items.length, syncedAt: '2026-12-05T01:10:00Z' }), { status: 200, headers: { 'Content-Type': 'application/json' } });
          }
          if (requestURL.includes('/api/catalog?')) {
            const connector = new URL(requestURL, location.href).searchParams.get('connector') || 'mangadex';
            const items = window.__catalogMultiTest ? [{ id: 'cached-' + connector, title: 'Cached ' + connector + ' fixture', url: connector === 'mangadex' ? 'https://mangadex.org/title/catalog-1' : 'https://catalogfixture.example/manga/catalog-1' }] : [];
            return new Response(JSON.stringify({ items, total: items.length, syncedAt: items.length ? '2026-12-05T01:10:00Z' : '' }), { status: 200, headers: { 'Content-Type': 'application/json' } });
          }
          if (requestURL.includes('/api/queue/retry')) {
            const request = JSON.parse(args[1]?.body || '{}');
            queueItems = queueItems.map((item) => item.chapterId === request.chapterId ? { ...item, state: 'queued', error: '' } : item);
            return new Response(JSON.stringify({ retried: true }), { status: 200, headers: { 'Content-Type': 'application/json' } });
          }
          if (requestURL.includes('/api/manga/queue-chapters')) {
            const request = JSON.parse(args[1]?.body || '{}');
            let queued = 0;
            for (const chapterId of request.chapterIds || []) {
              if (queueItems.some((item) => item.chapterId === chapterId && ['queued', 'downloading'].includes(item.state))) continue;
              const title = chapterId === 'chapter-5' ? 'Chapter 5' : chapterId;
              queueItems.push({ connector: 'fixture', mangaId: 'alpha', mangaTitle: 'Manga Alpha', chapterId, title, language: 'en', state: 'queued', updatedAt: '2026-12-05T01:03:00Z' });
              queued++;
            }
            return new Response(JSON.stringify({ queued, requested: (request.chapterIds || []).length }), { status: 200, headers: { 'Content-Type': 'application/json' } });
          }
          if (requestURL.includes('/api/queue?')) {
            const params = new URL(requestURL, location.origin).searchParams;
            const query = (params.get('q') || '').toLowerCase();
            window.__queueQueries = [...(window.__queueQueries || []), query];
            if (query === '404') await new Promise((resolve) => setTimeout(resolve, 450));
            const matching = queueItems.filter((item) => [item.mangaTitle, item.title, item.connector, item.language, item.error || ''].join(' ').toLowerCase().includes(query));
            return new Response(JSON.stringify({
              items: matching,
              total: matching.length,
              page: Number(params.get('page') || 1),
              limit: Number(params.get('limit') || 25),
              counts: {
                pending: queueItems.filter((item) => item.state === 'queued').length,
                downloading: queueItems.filter((item) => item.state === 'downloading').length,
                failed: queueItems.filter((item) => item.state === 'error').length,
              },
              byConnector: queueConnectorSummary(),
              maxConcurrentDownloads: 16,
            }), { status: 200, headers: { 'Content-Type': 'application/json' } });
          }
          if (requestURL.includes('/api/manga/queue-status')) {
            const visibleQueueItems = queueItems.filter((item) => window.__failedChapterTest || item.state !== 'error');
            const items = Object.fromEntries(visibleQueueItems.map((item) => [item.chapterId, { state: item.state, error: item.error || '', title: item.title, language: item.language }]));
            return new Response(JSON.stringify({ items }), { status: 200, headers: { 'Content-Type': 'application/json' } });
          }
          if (requestURL.includes('/api/manga/chapters')) {
            const params = new URL(requestURL, location.href).searchParams;
            const cached = params.get('cached') === '1';
            window.__mangaChapterRequests = [...(window.__mangaChapterRequests || []), cached ? 'cached' : 'live'];
            if (window.__chapterCacheFirstTest && !cached) {
              window.__liveChapterRequestStartedAt = Date.now();
              await new Promise((resolve) => setTimeout(resolve, 1500));
            }
          }
          const response = await originalFetch(...args);
          if (requestURL.includes('/api/manga/chapters')) {
            const result = await response.clone().json();
            const navigationFixtureChapters = location.search.includes('navigation-fixture-') ? [{
              id: 'navigation-fixture-1', title: 'Navigation Fixture Chapter 1', language: 'en', titleKey: 'navigation fixture chapter 1 lang en',
              downloaded: false, downloadable: true, queueState: '',
            }, {
              id: 'navigation-fixture-2', title: 'Navigation Fixture Chapter 2', language: 'en', titleKey: 'navigation fixture chapter 2 lang en',
              downloaded: false, downloadable: true, queueState: '',
            }, {
              id: 'navigation-fixture-3', title: 'Navigation Fixture Chapter 3', language: 'en', titleKey: 'navigation fixture chapter 3 lang en',
              downloaded: false, downloadable: true, queueState: '',
            }] : [];
            const chapters = [...(result.chapters || []).map((chapter) => ({ ...chapter, pageCount: chapter.downloaded ? 42 : chapter.pageCount })), {
              id: 'chapter-2', title: 'Chapter 2', language: 'en', titleKey: 'chapter 2 lang en',
              downloaded: false, downloadable: false, queueState: 'queued',
            }, {
              id: 'chapter-5', title: 'Chapter 5', language: 'en', titleKey: 'chapter 5 lang en',
              downloaded: false, downloadable: true, queueState: '',
            }, {
              id: 'chapter-6', title: 'Chapter 6', language: 'id', titleKey: 'chapter 6 lang id',
              downloaded: false, downloadable: true, queueState: '',
            }, ...navigationFixtureChapters];
            const bookmark = {
              ...result.bookmark,
              title: 'The Adventurer Returns to Fulfill the Promise He Made to the Kingdom Years Ago',
              tags: ['Adventure and exploration', 'Fantasy', 'Action and mystery', 'Completed series'],
            };
            return new Response(JSON.stringify({ ...result, bookmark, chapters, total: chapters.length, downloadedCount: 1, availableCount: 3, downloadedPageCount: 42, pageCountsReady: true, sourceError: '', cacheUsed: false }), { status: response.status, headers: { 'Content-Type': 'application/json' } });
          }
          if (requestURL.includes('/api/reader/pages') && new URL(requestURL, location.origin).searchParams.get('chapterId')) {
            const chapterId = new URL(requestURL, location.origin).searchParams.get('chapterId');
            if (chapterId.startsWith('navigation-fixture-')) {
              const chapterNumber = chapterId.slice('navigation-fixture-'.length);
              const svg = (index) => 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="500" height="720"><rect width="100%" height="100%" fill="hsl(' + (Number(chapterNumber) * 75 + index * 31) % 360 + ' 55% 45%)"/></svg>');
              const pages = Array.from({ length: 3 }, (_, index) => ({ index, url: svg(index) }));
              return new Response(JSON.stringify({ title: 'Navigation Fixture Chapter ' + chapterNumber, mangaTitle: 'Manga Alpha', titleKey: 'navigation fixture chapter ' + chapterNumber + ' lang en', live: true, pages }), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            if (chapterId === 'spread-loop-fixture') {
              const svg = (index) => 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="500" height="720"><rect width="100%" height="100%" fill="hsl(' + (index * 31 % 360) + ' 55% 45%)"/></svg>');
              const pages = Array.from({ length: 60 }, (_, pageIndex) => ({ index: pageIndex + (pageIndex >= 40 ? 7 : 0), pageIndex, url: svg(pageIndex) }));
              return new Response(JSON.stringify({ title: 'Spread navigation fixture', live: true, pages }), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            if (chapterId === 'layout-fixture' || chapterId === 'family-with-benefits-fixture') {
              const svg = (width, height, color) => 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="' + width + '" height="' + height + '" viewBox="0 0 ' + width + ' ' + height + '"><rect width="100%" height="100%" fill="' + color + '"/></svg>');
              const sizes = chapterId === 'family-with-benefits-fixture'
                ? [[500, 720], [600, 1920], [500, 720], [500, 700], [500, 720], [500, 700]]
                : [[500, 720], [500, 700], [1000, 600], [500, 700], [500, 720], [500, 700]];
              const pages = sizes.map(([width, height], index) => ({ index, url: svg(width, height, ['#a22', '#2a2', '#22a', '#aa2', '#a2a', '#2aa'][index]) }));
              return new Response(JSON.stringify({ title: chapterId === 'family-with-benefits-fixture' ? 'Family with Benefits' : 'Reader layout fixture', live: true, pages }), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            if (chapterId === 'scroll-resume-fixture') {
              const portrait = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="500" height="720"><rect width="100%" height="100%" fill="#a22"/></svg>');
              const tall = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="500" height="2400"><rect width="100%" height="100%" fill="#2aa"/></svg>');
              const pages = Array.from({ length: 191 }, (_, index) => ({ index, url: index === 190 ? tall : portrait }));
              return new Response(JSON.stringify({ title: 'Scroll resume fixture', live: true, pages }), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            return new Response(JSON.stringify({ title: (chapterId === 'chapter-2' ? 'Chapter 2' : 'Chapter 5') + ' live preview', live: true, pages: [{ index: 0, url: 'data:image/gif;base64,R0lGODlhAQABAAAAACwAAAAAAQABAAA=' }] }), { status: 200, headers: { 'Content-Type': 'application/json' } });
          }
          if (requestURL.includes('/api/reader/preview-page')) {
            const image = Uint8Array.from(atob('R0lGODlhAQABAAAAACwAAAAAAQABAAA='), (character) => character.charCodeAt(0));
            return new Response(image, { status: 200, headers: { 'Content-Type': 'image/gif' } });
          }
          if (!requestURL.includes('/api/status')) return response;
          const status = await response.clone().json();
          status.queue = { pending: 1, downloading: 1, failed: 1 };
          status.scan.queued = 3;
          status.scan.oneshotSkipped = 2;
          status.scan.rateLimitSkipped = 2;
          status.scan.deferred = 3;
          status.downloads = [
            { active: true, connector: 'fixture', mangaId: 'alpha', mangaTitle: 'Manga Alpha', chapterId: 'chapter-3', chapterTitle: 'Chapter 3', language: 'id', phase: 'downloading pages', pagesDone: 3, pagesTotal: 8, startedAt: new Date(downloadStartedAt).toISOString() },
            { active: true, connector: 'alpha', mangaId: 'alpha-title', mangaTitle: 'Alpha Title', chapterId: 'chapter-7', chapterTitle: 'Chapter 7', language: 'en', phase: 'downloading pages', pagesDone: 4, pagesTotal: 10, startedAt: new Date(downloadStartedAt + 1000).toISOString() },
            { active: true, connector: 'beta', mangaId: 'beta-title', mangaTitle: 'Beta Title', chapterId: 'chapter-8', chapterTitle: 'Chapter 8', language: 'en', phase: 'downloading pages', pagesDone: 2, pagesTotal: 6, startedAt: new Date(downloadStartedAt + 2000).toISOString() },
            { active: true, connector: 'gamma', mangaId: 'gamma-title', mangaTitle: 'Chapter 9 title', chapterId: 'chapter-9', chapterTitle: 'Chapter 9', language: 'id', phase: 'listing pages', pagesDone: 0, pagesTotal: 0, startedAt: new Date(downloadStartedAt + 3000).toISOString() },
          ];
          status.download = status.downloads[0];
          status.diskUsage = {
            downloadedBytes: 1024 * 1024 * 48,
            downloadedReady: true,
            filesystemFreeBytes: 1024 * 1024 * 3600,
            filesystemTotalBytes: 1024 * 1024 * 8000,
            filesystemUsedBytes: 1024 * 1024 * 4400,
            filesystemReady: true,
            byConnector: [{ connector: 'fixture', titles: 1, chapters: 1, bytes: 1024 * 1024 * 48 }],
          };
          status.connectorOutcomes = window.__connectorHealthFaultTest
            ? [{ connector: 'fixture', outcome: 'error', category: 'timeout', count: 101, lastAt: '2026-12-05T01:00:00Z' }]
            : [
                { connector: 'fixture', outcome: 'error', category: '404', count: 2, lastAt: '2026-12-05T01:00:00Z' },
                { connector: 'fixture', outcome: 'ok', category: 'OK', count: 3, lastAt: '2026-12-05T01:05:00Z' },
              ];
          if (window.__legacyApiTest) {
            delete status.scan.oneshotSkipped;
            delete status.scan.rateLimitSkipped;
            delete status.scan.deferred;
            delete status.scannerCoverage;
            delete status.diskUsage;
            delete status.bookmarks.byConnector;
            delete status.bookmarks.connectors;
            delete status.connectorOutcomes;
          }
          return new Response(JSON.stringify(status), { status: response.status, headers: { 'Content-Type': 'application/json' } });
        };
      })();` });
      const legacyOverviewEvents = browserSession.browserEvents.length;
      await browserSession.command('Page.navigate', { url: `${url}/?legacyApiTest=1` });
      const legacyOverview = await waitForBody(browserSession, (body) => body.includes('0 oneshot skip'), 'Overview against a legacy status payload');
      assert.match(legacyOverview, /0 oneshot skip/, 'missing additive scan fields default to zero');
      assert.deepEqual(browserSession.browserEvents.slice(legacyOverviewEvents), [], 'legacy status fields do not throw frontend exceptions');
      const legacyBookmarkEvents = browserSession.browserEvents.length;
      await browserSession.command('Page.navigate', { url: `${url}/bookmarks.html?legacyApiTest=1` });
      const legacyBookmarks = await waitForBody(browserSession, (body) => body.includes('Page count unavailable'), 'Bookmarks against a legacy bookmark payload');
      assert.match(legacyBookmarks, /1\s*\/\s*1 chapters/, 'nHentai still displays its one-shot total when the older API omits it');
      assert.match(legacyBookmarks, /Page count unavailable\s*·\s*page counts pending/, 'an absent page-count field is not presented as a real zero');
      assert.doesNotMatch(legacyBookmarks, /0 pages/, 'unknown image counts are not shown as zero');
      const legacyOneShotProgress = await browserSession.evaluate(`(() => {
        const row = Array.from(document.querySelectorAll('tbody tr')).find((item) => item.textContent.includes('OneShota Manga P1-P3'));
        return { label: row?.querySelector('.readingStatusBadge')?.textContent.trim(), chapter: row?.querySelector('.lastReadChapter')?.textContent.trim() };
      })()`);
      assert.deepEqual(legacyOneShotProgress, { label: 'Finished', chapter: 'Oneshot' }, 'a read nHentai one-shot remains Finished when an older API omits readingState');
      const newChapterBadge = await browserSession.evaluate(`(() => {
        const row = Array.from(document.querySelectorAll('tbody tr')).find((item) => item.textContent.includes('New chapter fixture'));
        const badge = row?.querySelector('.readingStatusBadge');
        const style = badge ? getComputedStyle(badge) : null;
        return { text: badge?.textContent.trim(), className: badge?.className, background: style?.backgroundColor, color: style?.color };
      })()`);
      assert.equal(newChapterBadge.text, 'New chapter', 'new chapters have an explicit status label');
      assert.match(newChapterBadge.className, /newChapter/, 'new chapter status uses its own badge class');
      assert.equal(newChapterBadge.background, 'rgb(23, 61, 86)', 'new chapter status has a distinct dark blue background');
      assert.equal(newChapterBadge.color, 'rgb(216, 242, 255)', 'new chapter status text contrasts with its background');
      assert.deepEqual(browserSession.browserEvents.slice(legacyBookmarkEvents), [], 'legacy API payloads do not throw frontend exceptions');
      await browserSession.command('Page.navigate', { url: `${url}/?faultyConnectorTest=1` });
      const faultyOverview = await waitForBody(browserSession, (body) => body.includes('Broken only 1'), 'Overview connector health');
      assert.match(faultyOverview, /Broken only 1 · Both 0 · Successful only 0 · Never checked 0/);
      assert.equal(await browserSession.evaluate('document.querySelector(".connectorHealthFaulty")?.textContent?.trim()'), 'FAULTY', 'connectors with over 100 errors and no successes are marked faulty');
      assert.match(await browserSession.evaluate('document.querySelector(".connectorHealthFaulty")?.title || ""'), /101 recorded errors and no successful checks/);
      await browserSession.command('Page.navigate', { url: `${url}/` });
      const overview = await waitForBody(browserSession, (body) => body.includes('Both 1'), 'Overview connector health after the fault-state check');
      assert.match(overview, /Broken only 0 · Both 1 · Successful only 0 · Never checked 0/);
      assert.match(overview, /2 oneshot skip/, 'dashboard reports completed nHentai one-shots skipped by the scanner');
      assert.match(overview, /1 queued · 4 downloading · 1 failed/);
      assert.match(overview, /2 rate-limit skips · 3 retry deferred/);
      assert.match(overview, /Download queue/);
      assert.match(overview, /3\/8 pages/);
      assert.equal(await browserSession.evaluate('document.querySelectorAll(".currentDownload").length'), 4, 'overview lists progress for all four active chapters');
      const downloadElapsed = await browserSession.evaluate('Array.from(document.querySelectorAll("[data-testid=download-elapsed]")).map((label) => label.textContent.trim())');
      assert.equal(downloadElapsed.length, 4, 'elapsed duration appears for every active chapter');
      assert.ok(downloadElapsed.every((label) => /^Elapsed (?:\d+d )?(?:\d+h )?(?:\d+m )?\d+s$/.test(label)), `elapsed durations are readable (${JSON.stringify(downloadElapsed)})`);
      assert.match(overview, /Storage used and available/);
      assert.match(overview, /Library files/);
      assert.match(overview, /Filesystem used/);
      assert.match(overview, /Filesystem free/);
      assert.match(overview, /Storage by connector \(1\)/);
      assert.match(overview, /48(?:\.0)? MB stored/);
      assert.equal(await browserSession.evaluate('getComputedStyle(document.documentElement).getPropertyValue("--accent").trim()'), '#a896ff', 'the main accent uses a high-contrast violet instead of pale green');
      await browserSession.evaluate('document.querySelector(".storageByConnector").open = true');
      const connectorStorage = await browserSession.evaluate('document.querySelector(".connectorStorageTable tbody tr")?.innerText || ""');
      assert.match(connectorStorage, /Fixture/);
      assert.match(connectorStorage, /1\s+1\s+1\s+48\.0\s+100\.0%/);
      assert.match(await browserSession.evaluate('document.querySelector(".connectorStorageTotal")?.innerText || ""'), /All connectors\s+1\s+1\s+1\s+48\.0\s+100\.0%/i);
      assert.equal(await browserSession.evaluate('document.querySelectorAll(".queueTable tbody tr").length'), 6, 'overview lists persistent queue entries');
      const connectorSummary = await browserSession.evaluate('document.querySelector("[data-testid=queue-connector-summary]")?.innerText');
      assert.match(connectorSummary, /12 of 16 download slots free/);
      assert.match(connectorSummary, /0 idle connectors can start now · 4 downloads active across 4 sources/);
      assert.match(connectorSummary, /fixture · 1 title · 1 chapter · 1 active/);
      await browserSession.evaluate(`(() => {
        const input = document.querySelector('[aria-label="Search download queue"]');
        input.value = '404';
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      const filteredQueueBody = await waitForBody(browserSession, (body) => body.includes('1 matching items') && body.includes('Chapter 4'), 'Filtered download queue');
      assert.match(filteredQueueBody, /Chapter 4/);
      const filteredQueue = await browserSession.evaluate('Array.from(document.querySelectorAll(".queueTable tbody tr")).map((row) => row.innerText).join("\\n")');
      assert.match(filteredQueue, /Chapter 4/);
      assert.doesNotMatch(filteredQueue, /Chapter 2|Chapter 3/);
      assert.equal(await browserSession.evaluate('window.__queueQueries.includes("404")'), true, 'queue search sends the input value to the API');
      await browserSession.evaluate(`(() => {
        const input = document.querySelector('[aria-label="Search download queue"]');
        input.value = '404';
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      await new Promise((resolve) => setTimeout(resolve, 220));
      await browserSession.evaluate(`(() => {
        const input = document.querySelector('[aria-label="Search download queue"]');
        input.value = 'Chapter 2';
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      await new Promise((resolve) => setTimeout(resolve, 600));
      const latestSearchRows = await browserSession.evaluate('Array.from(document.querySelectorAll(".queueTable tbody tr")).map((row) => row.innerText).join("\\n")');
      assert.match(latestSearchRows, /Chapter 2/);
      assert.doesNotMatch(latestSearchRows, /Chapter 4/);
      await browserSession.evaluate(`(() => {
        const input = document.querySelector('[aria-label="Search download queue"]');
        input.value = '';
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      await waitForBody(browserSession, (body) => body.includes('6 matching items'), 'Reset queue search');
      assert.equal(await browserSession.evaluate('document.querySelectorAll(".sourceRow .connectorHealthMarker").length'), 2, 'Overview source rows show connector health markers');
      const sourceBookmarkURL = await browserSession.evaluate('document.querySelector(".sourceRow a")?.getAttribute("href") || ""');
      assert.match(sourceBookmarkURL, /bookmarks\.html\?connector=fixture/, 'Overview source links open the matching bookmark filter');
      if (process.env.HAKUNEKO_VERIFY_BROWSER_SCREENSHOTS !== '0') {
        const screenshot = await browserSession.command('Page.captureScreenshot', { format: 'png', captureBeyondViewport: false });
        const screenshotPath = path.join(root, 'docs', 'screenshots', 'overview.png');
        mkdirSync(path.dirname(screenshotPath), { recursive: true });
        await writeFile(screenshotPath, Buffer.from(screenshot.data, 'base64'));
      }
      await browserSession.evaluate('document.querySelector(".sourceRow a")?.click()');
      await waitForBody(browserSession, (body) => body.includes('Manga Alpha'), 'Filtered bookmarks from a source card');
      assert.equal(await browserSession.evaluate('location.search'), '', 'source shortcut state is consumed and saved locally instead of staying in the URL');
      assert.equal(await browserSession.evaluate('document.querySelector("[aria-label=\\"Filter by source\\"]")?.value'), 'fixture', 'the bookmarks source filter is preselected');
      await browserSession.command('Page.navigate', { url: `${url}/` });
      await waitForBody(browserSession, (body) => body.includes('Download queue'), 'Return to Overview after testing a source link');
      await browserSession.evaluate("window.__statusErrorTest = true; document.querySelector('.headingActions .quietButton').click()");
      const statusFailure = await waitForBody(browserSession, (body) => body.includes('Status update failed: operation timed out') && body.includes('Download queue'), 'Persistent status timeout message');
      assert.match(statusFailure, /Chapter scan/, 'the last good dashboard remains visible while status refresh fails');
      await browserSession.evaluate("window.__statusErrorTest = false; document.querySelector('.headingActions .quietButton').click()");
      await browserSession.evaluate("new Promise((resolve) => { const wait = () => { const button = document.querySelector('.headingActions .quietButton'); if (!button?.disabled) resolve(); else setTimeout(wait, 20); }; wait(); })");
      assert.match(await browserSession.bodyText(), /Status update failed: operation timed out/, 'one successful refresh does not blink the error away');
      await browserSession.evaluate('document.querySelector(".headingActions .quietButton").click()');
      const recoveredStatus = await waitForBody(browserSession, (body) => !body.includes('Status update failed: operation timed out') && body.includes('Download queue'), 'Stable status recovery');
      assert.match(recoveredStatus, /Chapter scan/);
		await browserSession.evaluate('document.querySelector(".retryButton")?.click()');
		await new Promise((resolve) => setTimeout(resolve, 250));
		assert.equal(await browserSession.evaluate('document.querySelector(".queueTable tbody tr:last-child .queueState")?.textContent.trim()'), 'queued', 'failed queue item can be retried');

      await browserSession.command('Page.navigate', { url: `${url}/bookmarks.html` });
      const bookmarks = await waitForBody(browserSession, (body) => body.includes('Manga Alpha') && body.includes('2 pages'), 'Bookmarks with downloaded page total');
      assert.match(bookmarks, /Manga Alpha/, 'bookmark title is rendered as a manga link');
      assert.match(bookmarks, /2 pages/, 'bookmark rows show the total downloaded pages');
      const bookmarkCoverLink = await browserSession.evaluate(`(() => {
        const row = document.querySelector('.bookmarkTable tbody tr');
        const cover = row?.querySelector('.coverThumbnail');
        const title = row?.querySelector('.mangaLink');
        const coverURL = cover?.getAttribute('data-cover-src');
        return { tag: cover?.tagName, href: cover?.getAttribute('href'), titleHref: title?.getAttribute('href'), cacheVersion: coverURL ? new URL(coverURL, location.href).searchParams.get('v') : null };
      })()`);
      assert.equal(bookmarkCoverLink.tag, 'A', 'bookmark cover is a normal navigation link');
      assert.equal(bookmarkCoverLink.href, bookmarkCoverLink.titleHref, 'bookmark cover opens the same chapter list as the title link');
      assert.equal(bookmarkCoverLink.cacheVersion, '4', 'cover URL uses the current cache-busting version');
      const coverBackfillButton = await browserSession.evaluate(`Array.from(document.querySelectorAll('.ratingHeadingActions button')).find((button) => button.textContent.includes('Backfill covers'))?.textContent.trim() || ''`);
      assert.equal(coverBackfillButton, 'Backfill covers', 'bookmarks offer an explicit downloaded-cover backfill action');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.ratingHeadingActions button')).find((button) => button.textContent.includes('Backfill covers'))?.click()`);
      const coverBackfillStatus = await waitForBody(browserSession, (body) => body.includes('Cover cache checked'), 'Downloaded cover backfill status');
      assert.match(coverBackfillStatus, /Cover cache checked/, 'the completed downloaded-cover backfill is visible');
      const coverBackfillResult = await browserSession.evaluate(`fetch('/api/manga/covers/backfill').then((response) => response.json()).then((payload) => payload.backfill)`);
      assert.equal(coverBackfillResult.state, 'complete', `local cover backfill finishes successfully: ${JSON.stringify(coverBackfillResult)}`);
      assert.equal(coverBackfillResult.processed, coverBackfillResult.total, 'local cover backfill processes every title');
      assert.ok(coverBackfillResult.cached + coverBackfillResult.alreadyCached > 0, "the fixture's downloaded archive supplies a cached cover");
      await browserSession.evaluate(`document.querySelector('.coverViewToggle button:last-child')?.click()`);
      await browserSession.evaluate('new Promise((resolve) => requestAnimationFrame(resolve))');
      const bookmarkCardCoverLink = await browserSession.evaluate(`(() => {
        const card = document.querySelector('.bookmarkCoverCard');
        const cover = card?.querySelector('.coverThumbnail');
        const bounds = cover?.getBoundingClientRect();
        return { tag: cover?.tagName, href: cover?.getAttribute('href'), titleHref: card?.querySelector('.mangaLink')?.getAttribute('href'), width: bounds?.width, height: bounds?.height };
      })()`);
      assert.equal(bookmarkCardCoverLink.tag, 'A', 'cover-mode bookmark cover is a normal navigation link');
      assert.equal(bookmarkCardCoverLink.href, bookmarkCardCoverLink.titleHref, 'cover-mode bookmark image opens the same chapter list');
      assert.equal(Math.round(bookmarkCardCoverLink.width), 128, 'cover-mode bookmark thumbnail is at least 128 CSS pixels wide');
      assert.equal(Math.round(bookmarkCardCoverLink.height), 192, 'cover-mode bookmark thumbnail is at least 128 CSS pixels tall');
      await browserSession.evaluate(`document.querySelector('.coverViewToggle button:first-child')?.click()`);
      await browserSession.evaluate('new Promise((resolve) => requestAnimationFrame(resolve))');
      assert.equal(await browserSession.evaluate('Array.from(document.querySelectorAll("[aria-label=\\"Filter by download status\\"] option")).some((option) => option.value === "none" && option.textContent.trim() === "Not downloaded")'), true, 'bookmarks offer a Not downloaded filter');
      assert.deepEqual(await browserSession.evaluate('Array.from(document.querySelectorAll("[aria-label=\\"Filter by reading status\\"] option")).map((option) => [option.value, option.textContent.trim()])'), [
        ['all', 'All reading states'], ['finished', 'Finished'], ['started', 'Started'], ['not-finished', 'Not Finished'], ['never-started', 'Never started'],
      ], 'bookmarks offer Finished, Started, Not Finished, and Never started reading filters');
      assert.equal(await browserSession.evaluate('document.querySelectorAll(".pager").length'), 2, 'bookmarks have pagination controls above and below the table');
      assert.match(bookmarks, /20\d{2}-\d{2}-\d{2}/, 'bookmark dates use YYYY-MM-DD');
      assert.match(bookmarks, /LAST DOWNLOADED/, 'bookmarks show the last downloaded column');
      assert.equal(await browserSession.evaluate('Array.from(document.querySelectorAll("table:not(.databaseTable) thead th")).some((cell) => cell.textContent.trim() === "Last read")'), true, 'bookmarks show last-read progress in its own column');
      assert.match(bookmarks, /20\d{2}-\d{2}-\d{2} \d{2}:\d{2}/, 'last downloaded timestamps use YYYY-MM-DD HH:MM');
      assert.match(bookmarks, /DOWNLOADED|DISK USAGE/);
      assert.equal(await browserSession.evaluate('Array.from(document.querySelectorAll("table:not(.databaseTable) thead th")).some((cell) => cell.textContent.trim() === "Disk usage")'), true, 'bookmarks show per-title storage size');
      assert.ok(await browserSession.evaluate('document.querySelectorAll("table:not(.databaseTable) tbody tr .usageCell").length >= 2'), 'bookmark rows show downloaded chapters and per-title storage');
      await browserSession.evaluate(`new Promise((resolve) => {
        const wait = () => {
          if (Array.from(document.querySelector('[aria-label="Filter by source"]')?.options || []).some((option) => option.value === 'fixture')) resolve();
          else setTimeout(wait, 25);
        };
        wait();
      })`);
      await browserSession.evaluate(`(() => {
        const search = document.querySelector('[placeholder="Search title or ID"]');
        search.value = 'Manga Alpha';
        search.dispatchEvent(new Event('input', { bubbles: true }));
        const source = document.querySelector('[aria-label="Filter by source"]');
        source.value = 'fixture';
        source.dispatchEvent(new Event('change', { bubbles: true }));
        const downloaded = document.querySelector('[aria-label="Filter by download status"]');
        downloaded.value = 'some';
        downloaded.dispatchEvent(new Event('change', { bubbles: true }));
      })()`);
      await new Promise((resolve) => setTimeout(resolve, 350));
      await browserSession.evaluate(`(() => {
        const sourceSort = Array.from(document.querySelectorAll('thead th .sortHeader')).find((button) => button.firstChild?.textContent.trim() === 'Source');
        if (!sourceSort) throw new Error('Source sort header is missing');
        sourceSort.click();
        sourceSort.click();
      })()`);
      await new Promise((resolve) => setTimeout(resolve, 100));
      assert.equal(await browserSession.evaluate('location.search'), '', 'bookmark preferences are not serialized into GET query parameters');
      const storedBookmarkStateBeforeRefresh = JSON.parse(await browserSession.evaluate('localStorage.getItem("hakuneko:bookmark-view:v1") || "{}"'));
      assert.deepEqual(storedBookmarkStateBeforeRefresh, {
        query: 'Manga Alpha', connector: 'fixture', downloaded: 'some',
        reading: 'all', sortKey: 'source', sortDirection: 'desc', page: 1,
      }, 'filters and sort order are saved together in local storage');
      await browserSession.command('Page.reload');
      await waitForBody(browserSession, (body) => body.includes('Manga Alpha'), 'Bookmarks after refresh');
      const persistedFilters = await browserSession.evaluate(`(() => ({
        query: document.querySelector('[placeholder="Search title or ID"]')?.value,
        connector: document.querySelector('[aria-label="Filter by source"]')?.value,
        downloaded: document.querySelector('[aria-label="Filter by download status"]')?.value,
        reading: document.querySelector('[aria-label="Filter by reading status"]')?.value,
      }))()`);
      assert.deepEqual(persistedFilters, { query: 'Manga Alpha', connector: 'fixture', downloaded: 'some', reading: 'all' }, 'search, reading and download filters survive page refresh');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('button.sortHeader')).find((button) => button.textContent.includes('Last downloaded'))?.click()`);
      await waitForBody(browserSession, (body) => body.includes('LAST DOWNLOADED'), 'Sort bookmarks by download time');
      assert.equal(await browserSession.evaluate('document.querySelector("th[aria-sort=descending] button.sortHeader")?.textContent.includes("Last downloaded")'), true, 'last-downloaded sort starts with newest first');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('button.sortHeader')).find((button) => button.textContent.includes('Last read'))?.click()`);
      assert.equal(await browserSession.evaluate('document.querySelector("th[aria-sort=descending] button.sortHeader")?.textContent.includes("Last read")'), true, 'last-read sort starts with newest first');
      const sourceIDLayout = await browserSession.evaluate(`(() => {
        const shell = document.querySelector('.pageShell');
        shell.style.width = '860px';
        const code = document.querySelector('table:not(.databaseTable) tbody tr .sourceIdCell code');
        if (code) code.textContent = 'source-id-segment-'.repeat(7);
        const wrap = document.querySelector('.tableWrap');
        const row = wrap.querySelector('tbody tr');
        return { scrollWidth: wrap.scrollWidth, clientWidth: wrap.clientWidth, tableWidth: wrap.querySelector('table')?.getBoundingClientRect().width, overflowWrap: code ? getComputedStyle(code).overflowWrap : '', cells: Array.from(row?.cells || []).map((cell) => ({ name: cell.className || cell.tagName, width: cell.getBoundingClientRect().width, contentWidth: cell.scrollWidth })) };
      })()`);
      assert.ok(sourceIDLayout.scrollWidth <= sourceIDLayout.clientWidth + 1, `long source IDs wrap without widening the bookmarks table: ${JSON.stringify(sourceIDLayout)}`);
      assert.equal(sourceIDLayout.overflowWrap, 'anywhere', 'source IDs break at arbitrary boundaries');
      const bookmarkRowMetrics = await browserSession.evaluate(`(() => {
        const row = document.querySelector('table:not(.databaseTable) tbody tr');
        return { height: row?.getBoundingClientRect().height || 0, wrap: { clientWidth: document.querySelector('.tableWrap')?.clientWidth, scrollWidth: document.querySelector('.tableWrap')?.scrollWidth }, cells: Array.from(row?.cells || []).map((cell) => ({ className: cell.className, width: cell.getBoundingClientRect().width, height: cell.getBoundingClientRect().height, text: cell.innerText.slice(0, 90) })) };
      })()`);
      assert.ok(bookmarkRowMetrics.height <= 90, `bookmark table rows remain compact with a long source ID (${JSON.stringify(bookmarkRowMetrics)})`);
      const bookmarkStripeColors = await browserSession.evaluate(`(() => {
        const body = document.querySelector('table:not(.databaseTable) tbody');
        const duplicate = body.firstElementChild.cloneNode(true);
        body.append(duplicate);
        const colors = Array.from(body.children).slice(0, 2).map((row) => getComputedStyle(row).backgroundColor);
        duplicate.remove();
        return colors;
      })()`);
      assert.notEqual(bookmarkStripeColors[0], bookmarkStripeColors[1], 'bookmark rows alternate dark backgrounds');
      const markers = await browserSession.evaluate(`Array.from(document.querySelectorAll('.connectorHealthMarker')).map((item) => ({text: item.textContent.trim(), title: item.title}))`);
      assert.equal(markers.length, 2, 'connector error and OK indicators are rendered in the library');
      assert.match(markers.find((item) => item.text === '!')?.title || '', /x2 404/);
      assert.match(markers.find((item) => item.text === '✓')?.title || '', /x3 OK/);

      await browserSession.evaluate(`(() => {
        window.__bookmarkFetchBeforeTimeoutTest = window.fetch;
        window.fetch = (input, options = {}) => {
          if (String(input).includes('/api/bookmarks?')) return new Promise((resolve, reject) => {
            const abort = () => reject(new DOMException('The request timed out.', 'AbortError'));
            if (options.signal?.aborted) abort();
            else options.signal?.addEventListener('abort', abort, { once: true });
          });
          return window.__bookmarkFetchBeforeTimeoutTest(input, options);
        };
        const input = document.querySelector('[placeholder="Search title or ID"]');
        input.value = 'timeout check';
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      const bookmarkTimeout = await waitForBody(browserSession, (body) => body.includes('Bookmark request timed out after 10 seconds.'), 'Bookmark timeout error');
      assert.match(bookmarkTimeout, /Bookmark request timed out after 10 seconds/);
      assert.notEqual(await browserSession.evaluate('document.querySelector(".emptyCell")?.innerText || ""'), 'Loading bookmarks…', 'bookmark loading does not stay stuck after a request timeout');
      await browserSession.evaluate(`(() => {
        window.fetch = window.__bookmarkFetchBeforeTimeoutTest;
        const input = document.querySelector('[placeholder="Search title or ID"]');
        input.value = '';
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      await waitForBody(browserSession, (body) => body.includes('Manga Alpha'), 'Recovered bookmark list');

      await browserSession.evaluate("document.querySelector('.sourceDirectory').open = true");
      const sourceDirectory = await waitForBody(browserSession, (body) => body.includes('MangaDex') && body.includes('Asura Scans'), 'Source directory');
      assert.match(sourceDirectory, /Browse \d+ supported manga sources/);
      await browserSession.evaluate(`(() => {
        const tag = Array.from(document.querySelectorAll('.sourceDirectory > .sourceTagList button.sourceTag')).find((button) => button.textContent.trim() === 'id');
        tag?.click();
      })()`);
      const indonesianSources = await browserSession.evaluate("document.querySelector('.sourceDirectoryList')?.innerText || ''");
      assert.match(indonesianSources, /Komiku/, 'language tags filter the source directory');
      assert.doesNotMatch(indonesianSources, /Asura Scans/, 'source tags require a match');
      await browserSession.evaluate(`(() => {
        document.querySelector('.mangaURLImport').open = true;
        const input = document.querySelector('#mangaURLText');
        input.value = 'https://unknown.example/title/a';
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      await browserSession.evaluate('new Promise((resolve) => setTimeout(resolve, 50))');
      assert.equal(await browserSession.evaluate('document.querySelector(".mangaURLActions .primaryButton")?.disabled'), false, 'URL import is enabled after entering text');
      await browserSession.evaluate('document.querySelector(".mangaURLActions .primaryButton")?.click()');
      const importReport = await waitForBody(browserSession, (body) => body.includes('invalid 1'), 'URL import report');
      assert.match(importReport, /invalid 1/, 'unsupported clipboard links are reported without being added');

      await browserSession.command('Page.navigate', { url: `${url}/bookmarks.html?catalogMultiTest=1&catalogLegacySelectionTest=1` });
      await waitForBody(browserSession, (body) => body.includes('Search and sync multiple manga site catalogs'), 'Catalog section');
      await browserSession.evaluate("document.querySelector('.mangaCatalog').open = true");
      const catalogSources = await waitForBody(browserSession, (body) => body.includes('Search is available for 2 indexed sites'), 'Catalog source capabilities');
      assert.match(catalogSources, /Choose one or more of the 3 indexed sites/);
      assert.match(catalogSources, /Select all searchable \(2\)/);
      assert.equal(await browserSession.evaluate("document.querySelectorAll('.catalogSourceChoices input').length"), 3, 'all indexed sites appear in the source picker');
      assert.equal(await browserSession.evaluate("document.querySelectorAll('.catalogSourceChoices input:disabled').length"), 1, 'only the site without a verified adapter is disabled');
      assert.equal(await browserSession.evaluate("document.querySelectorAll('.catalogSourceChoices input:checked').length"), 2, 'a legacy MangaDex-only preference migrates to all searchable sources');
      assert.equal(await browserSession.evaluate("localStorage.getItem('hakuneko:catalog-sources:v2')"), '["mangadex","catalogfixture"]', 'the expanded default is persisted under the new preference key');
      assert.equal(await browserSession.evaluate("document.querySelector('.catalogSourceChoices input:disabled').checked"), false, 'unsearchable indexed sites remain unselected');
      assert.match(catalogSources, /Komiku/);
      await browserSession.evaluate("document.querySelectorAll('.catalogSourceHeading .quietButton')[1]?.click()");
      await browserSession.command('Page.navigate', { url: `${url}/bookmarks.html?catalogMultiTest=1` });
      await waitForBody(browserSession, (body) => body.includes('Search and sync multiple manga site catalogs'), 'Catalog section after source-selection refresh');
      await browserSession.evaluate("document.querySelector('.mangaCatalog').open = true");
      await waitForBody(browserSession, (body) => body.includes('Search is available for 2 indexed sites'), 'Catalog source selection after refresh');
      assert.equal(await browserSession.evaluate("document.querySelectorAll('.catalogSourceChoices input:checked').length"), 0, 'clearing the source selection persists across refresh');
      await browserSession.evaluate("document.querySelector('.catalogSourceHeading .quietButton')?.click()");
      await browserSession.evaluate(`(() => {
        const input = document.querySelector('.catalogSearchForm input');
        input.value = 'Alpha';
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      await browserSession.evaluate('new Promise((resolve) => setTimeout(resolve, 50))');
      await browserSession.evaluate('document.querySelector(".catalogSearchForm .primaryButton")?.click()');
      const catalogView = await waitForBody(browserSession, (body) => body.includes('Synced 2 sources; 2 titles found.') && body.includes('Alpha mangadex fixture') && body.includes('Alpha catalogfixture fixture'), 'Multi-source catalog search and sync');
      assert.match(catalogView, /Open MangaDex/, 'MangaDex results link to the upstream title');
      assert.match(catalogView, /Open Catalog Fixture/, 'other selected source results link to their upstream title');
      await browserSession.evaluate('document.querySelector(".catalogSearchForm .quietButton")?.click()');
      const cachedCatalogView = await waitForBody(browserSession, (body) => body.includes('Loaded cached results from 2 sources.') && body.includes('Cached mangadex fixture') && body.includes('Cached catalogfixture fixture'), 'Multi-source cached catalog search');
      assert.match(cachedCatalogView, /Open Catalog Fixture/, 'cached results retain their source identity');

      await browserSession.command('Page.navigate', { url: `${url}/manga.html?connector=fixture&mangaId=alpha` });
      const manga = await waitForBody(browserSession, (body) => body.includes('Chapter 1'), 'Manga chapter list');
      assert.match(manga, /Downloaded/, 'downloaded chapters appear in the manga list');
      assert.match(manga, /Queued/, 'queued chapter status appears beside the chapter title');
      assert.match(manga, /Read/, 'downloaded chapters have a reader link');

      await browserSession.command('Page.navigate', { url: `${url}/manga.html?connector=fixture&mangaId=alpha&chapterCacheFirstTest=1` });
      const cachedManga = await waitForBody(browserSession, (body) => body.includes('Chapter 1') && body.includes('Refreshing the live chapter list'), 'Cached chapter list before slow live refresh');
      assert.match(cachedManga, /Downloaded/, 'saved chapter statuses appear while the source refresh is still pending');
      const cachedFirstTiming = await browserSession.evaluate(`({
        requests: window.__mangaChapterRequests || [],
        liveElapsed: Date.now() - (window.__liveChapterRequestStartedAt || Date.now()),
      })`);
      assert.deepEqual(cachedFirstTiming.requests, ['cached', 'live'], 'the page loads SQLite chapters before requesting the live source');
      assert.ok(cachedFirstTiming.liveElapsed < 1200, `saved chapters render while live refresh is delayed (${cachedFirstTiming.liveElapsed} ms)`);
      const refreshedCachedManga = await waitForBody(browserSession, (body) => !body.includes('Refreshing the live chapter list') && body.includes('Chapter 1'), 'Cached chapter list after live refresh completes');
      assert.match(refreshedCachedManga, /Downloaded/, 'the chapter list remains visible after the live refresh completes');

      await browserSession.command('Page.navigate', { url: `${url}/manga.html?connector=fixture&mangaId=alpha` });
      await waitForBody(browserSession, (body) => body.includes('Chapter 1'), 'Restored manga chapter list');
      const downloadedSummary = await browserSession.evaluate('document.querySelector(".chapterTotals")?.innerText.replace(/\\s+/g, " ").trim() || ""');
      assert.match(downloadedSummary, /Downloaded 1\/4 chapters · 42 pages/, 'manga list shows downloaded chapter progress and total pages');
      const mangaHeaderLayout = await browserSession.evaluate(`(() => {
        const rect = (selector) => {
          const box = document.querySelector(selector)?.getBoundingClientRect();
          return box ? { top: box.top, bottom: box.bottom, width: box.width } : null;
        };
        const title = rect('.mangaHeadingTitle');
        const tags = rect('.mangaTagList');
        const actions = rect('.mangaHeadingActions');
        return { width: document.querySelector('.pageShell')?.getBoundingClientRect().width || 0, title, tags, actions };
      })()`);
      assert.ok(mangaHeaderLayout.title && mangaHeaderLayout.title.width >= mangaHeaderLayout.width * 0.95, `long manga title spans the header width (${mangaHeaderLayout.title?.width}px of ${mangaHeaderLayout.width}px)`);
      assert.ok(mangaHeaderLayout.tags && mangaHeaderLayout.tags.top >= mangaHeaderLayout.title.bottom - 1, 'tags occupy a separate full-width row below the title');
      assert.ok(mangaHeaderLayout.actions && mangaHeaderLayout.actions.top >= mangaHeaderLayout.tags.bottom - 1, 'action buttons occupy a separate row below the tags');
      assert.match(await browserSession.evaluate('document.querySelector(".chapterAvailability.pageCount")?.textContent || ""'), /42 pages/, 'downloaded chapter row shows its page count');
      assert.match(manga, /Queue matching/, 'manga list can queue all chapters matching its filters');
      assert.match(manga, /Filter chapters/, 'manga list can filter chapter titles');
       assert.match(manga, /Read first chapter · Chapter 1/, 'title page offers the first chapter');
       assert.match(manga, /Continue reading · Chapter 1/, 'continue falls back to the first chapter before reading progress exists');
      await browserSession.command('Page.navigate', { url: `${url}/manga.html?connector=fixture&mangaId=alpha&failedChapterTest=1` });
      await waitForBody(browserSession, (body) => body.includes('Failed chapters') && /Chapter 4[\s\S]*Read/.test(body), 'Failed chapter table');
      const failedChapterRows = await browserSession.evaluate(`Array.from(document.querySelectorAll('.failedChapterTable tbody tr')).map((row) => ({
        cells: Array.from(row.cells).map((cell) => cell.innerText.trim()),
        href: row.querySelector('a')?.getAttribute('href') || '',
        text: row.innerText,
      }))`);
      assert.deepEqual(failedChapterRows.map(({ cells }) => cells), [['Chapter 4', 'Read']], 'the separate failed table shows only the chapter name and read action');
      assert.match(failedChapterRows[0].href, /reader\.html\?connector=fixture&mangaId=alpha&chapterId=chapter-4&page=1/, 'failed chapter Read links directly to its reader route');
      assert.doesNotMatch(failedChapterRows[0].text, /404|error|retry|connector/i, 'the failed table does not add error or connector details');
      assert.equal(await browserSession.evaluate('document.querySelectorAll(".mangaChapterTable thead th").length'), 4, 'manga chapter table shows connector, chapter, language, and action columns');
      assert.match(await browserSession.evaluate('document.querySelector(".chapterTitleLink")?.getAttribute("href") || ""'), /reader\.html/, 'downloaded chapter title opens the reader');
      const chapterCoverActions = await browserSession.evaluate(`(() => Array.from(document.querySelectorAll('.mangaChapterTable tbody tr')).map((row) => {
        const action = row.querySelector('.chapterActionCell .actionLink');
        return { action: action?.textContent.trim(), coverTag: row.querySelector('.coverThumbnail')?.tagName, coverHref: row.querySelector('.coverThumbnail')?.getAttribute('href'), actionHref: action?.getAttribute('href') };
      }).filter((item) => item.action))()`);
      const chapterTableCoverSources = await browserSession.evaluate(`Array.from(document.querySelectorAll('.mangaChapterTable tbody .coverThumbnail')).map((cover) => {
        const url = new URL(cover.dataset.coverSrc, location.href);
        return { url: url.href, chapterId: url.searchParams.get('chapterId'), titleKey: url.searchParams.get('titleKey') };
      })`);
      assert.ok(chapterTableCoverSources.length > 1, 'chapter table fixture has multiple cover thumbnails');
      const chapterTableCoverIdentities = chapterTableCoverSources.map((item) => item.chapterId ? `id:${item.chapterId}` : item.titleKey ? `key:${item.titleKey}` : '');
      assert.ok(chapterTableCoverIdentities.every(Boolean), 'every table thumbnail is keyed to its chapter by ID or title key');
      assert.equal(new Set(chapterTableCoverIdentities).size, chapterTableCoverSources.length, 'table thumbnails use a distinct chapter identity for every row');
      assert.equal(new Set(chapterTableCoverSources.map((item) => item.url)).size, chapterTableCoverSources.length, 'table rows request distinct chapter-cover URLs');
      for (const actionName of ['Read', 'Preview']) {
        const item = chapterCoverActions.find((candidate) => candidate.action === actionName);
        assert.ok(item, `fixture includes a chapter ${actionName.toLowerCase()} action`);
        assert.equal(item.coverTag, 'A', `${actionName} chapter cover is a normal navigation link`);
        assert.equal(item.coverHref, item.actionHref, `chapter cover follows the same ${actionName.toLowerCase()} link`);
      }
      await browserSession.evaluate(`document.querySelector('.coverViewToggle button:last-child')?.click()`);
      await browserSession.evaluate('new Promise((resolve) => requestAnimationFrame(resolve))');
      const chapterGridCoverSources = await browserSession.evaluate(`Array.from(document.querySelectorAll('.chapterCoverGrid .coverThumbnail')).map((cover) => {
        const url = new URL(cover.dataset.coverSrc, location.href);
        return { url: url.href, chapterSpecific: url.searchParams.has('chapterId') };
      })`);
      assert.ok(chapterGridCoverSources.filter((item) => item.chapterSpecific).length > 1, 'Covers mode retains chapter-specific covers for chapters with source IDs');
      const chapterCardActions = await browserSession.evaluate(`(() => Array.from(document.querySelectorAll('.chapterCoverCard')).map((card) => {
        const action = card.querySelector('.chapterCoverActions .actionLink');
        const cover = card.querySelector('.coverThumbnail');
        const bounds = cover?.getBoundingClientRect();
        return { action: action?.textContent.trim(), coverTag: cover?.tagName, coverHref: cover?.getAttribute('href'), actionHref: action?.getAttribute('href'), width: bounds?.width, height: bounds?.height };
      }).filter((item) => item.action))()`);
      for (const actionName of ['Read', 'Preview']) {
        const item = chapterCardActions.find((candidate) => candidate.action === actionName);
        assert.ok(item, `cover-mode fixture includes a chapter ${actionName.toLowerCase()} action`);
        assert.equal(item.coverTag, 'A', `cover-mode ${actionName.toLowerCase()} chapter cover is a normal navigation link`);
        assert.equal(item.coverHref, item.actionHref, `cover-mode chapter cover follows the same ${actionName.toLowerCase()} link`);
        assert.equal(Math.round(item.width), 128, `cover-mode chapter ${actionName.toLowerCase()} thumbnail is at least 128 CSS pixels wide`);
        assert.equal(Math.round(item.height), 192, `cover-mode chapter ${actionName.toLowerCase()} thumbnail is at least 128 CSS pixels tall`);
      }
      await browserSession.evaluate(`document.querySelector('.coverViewToggle button:first-child')?.click()`);
      await browserSession.evaluate('new Promise((resolve) => requestAnimationFrame(resolve))');
      assert.equal(await browserSession.evaluate('document.querySelector(".tableWrap").scrollWidth <= document.querySelector(".tableWrap").clientWidth + 1'), true, 'manga chapter actions fit without horizontal scrolling');
      await browserSession.evaluate(`(() => {
        const input = document.querySelector('[aria-label="Search chapters"]');
        input.value = 'Chapter 5';
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      await new Promise((resolve) => setTimeout(resolve, 150));
      let filteredChapters = await browserSession.evaluate('Array.from(document.querySelectorAll(".mangaChapterTable tbody tr")).map((row) => row.innerText).join("\\n")');
      assert.match(filteredChapters, /Chapter 5/);
      assert.doesNotMatch(filteredChapters, /Chapter 2|Chapter 1/);
      await browserSession.evaluate(`document.querySelector('.markerButton').click()`);
       const markedChapter = await waitForBody(browserSession, (body) => body.includes('Started'), 'Saved started marker');
       assert.match(markedChapter, /Chapter 5/);
       assert.match(markedChapter, /Mark as read/, 'chapter rows offer a manual read action');
       assert.match(await browserSession.evaluate('document.querySelector(".chapterAvailability.lastRead")?.textContent || ""'), /Started Chapter 5 page 1/, 'started progress displays its saved page');
       assert.match(await browserSession.evaluate('document.querySelector(".chapterAvailability.lastRead")?.getAttribute("href") || ""'), /page=1/, 'clicking the Started page marker resumes at that page');
       assert.match(await browserSession.evaluate('Array.from(document.querySelectorAll(".mangaHeadingActions a")).find((link) => link.textContent.includes("Continue reading"))?.textContent || ""'), /Continue reading · Chapter 5/);
      await browserSession.evaluate(`(async () => {
        const response = await fetch('/api/reader/progress', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ connector: 'fixture', mangaId: 'alpha', chapterId: 'chapter-5', titleKey: 'chapter 5 lang en', title: 'Chapter 5', status: 'started', page: 7 }),
        });
        if (!response.ok) throw new Error('Could not set the saved-page fixture');
      })()`);
      await browserSession.command('Page.navigate', { url: `${url}/manga.html?connector=fixture&mangaId=alpha` });
      await waitForBody(browserSession, (body) => body.includes('Started Chapter 5 page 7'), 'Saved later resume page');
      assert.match(await browserSession.evaluate('document.querySelector(".chapterTitleLink")?.getAttribute("href") || ""'), /page=1/, 'the chapter Read button starts from page one');
      assert.match(await browserSession.evaluate('Array.from(document.querySelectorAll(".mangaChapterTable tbody tr")).find((row) => row.innerText.includes("Chapter 5"))?.querySelector(".chapterActions a")?.getAttribute("href") || ""'), /chapterId=chapter-5.*page=1/, 'the current chapter preview starts from page one instead of the saved page');
      assert.match(await browserSession.evaluate('document.querySelector(".chapterAvailability.lastRead")?.getAttribute("href") || ""'), /page=7/, 'the separate Started marker continues from the saved page');
      assert.match(await browserSession.evaluate('Array.from(document.querySelectorAll(".mangaHeadingActions a")).find((link) => link.textContent.includes("Continue reading"))?.getAttribute("href") || ""'), /page=7/, 'Continue reading retains the saved page');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.mangaChapterTable tbody tr')).find((row) => row.innerText.includes('Chapter 5'))?.querySelector('[data-action="chapter-read"]')?.click()`);
      const manuallyReadChapter = await waitForBody(browserSession, (body) => body.includes('Finished') && body.includes('Started Chapter 5 page 7'), 'Manual chapter read state without moving the resume marker');
      assert.match(manuallyReadChapter, /Chapter 5/);
      assert.match(await browserSession.evaluate('document.querySelector(".chapterAvailability.lastRead")?.textContent || ""'), /Started Chapter 5 page 7/, 'marking a chapter read leaves the last-read page unchanged');
      const startedPageURL = await browserSession.evaluate('document.querySelector(".chapterAvailability.lastRead")?.getAttribute("href") || ""');
      await browserSession.command('Page.navigate', { url: `${url}${startedPageURL}` });
      const resumedReader = await waitForBody(browserSession, (body) => body.includes('Page 1 of 1 · live preview'), 'Started page reader link');
      assert.doesNotMatch(resumedReader, /Reading progress (?:could not be saved|request failed)/, 'following the Started page link saves progress successfully');
      await browserSession.command('Page.navigate', { url: `${url}/manga.html?connector=fixture&mangaId=alpha` });
      await waitForBody(browserSession, (body) => body.includes('Finished') && body.includes('Chapter 5'), 'Manga list after resuming a started page');
      const livePreviewURL = await browserSession.evaluate('Array.from(document.querySelectorAll(".chapterActions a")).find((link) => link.href.includes("chapterId=chapter-5"))?.getAttribute("href") || ""');
      assert.match(livePreviewURL, /chapterId=chapter-5/, 'un-downloaded chapters can be previewed online');
      await browserSession.command('Page.navigate', { url: `${url}${livePreviewURL}` });
      const liveReader = await waitForBody(browserSession, (body) => body.includes('live preview'), 'Live manga preview');
      assert.match(liveReader, /Previous chapter/);
       assert.match(liveReader, /Automatic/);
       assert.match(liveReader, /Double page · left to right/);
      assert.match(liveReader, /Page 1 of 1 · live preview/);
      await browserSession.evaluate(`document.querySelector('[aria-label="Increase page size"]').click()`);
      assert.match(await browserSession.evaluate('document.querySelector(".readerPageControls").innerText'), /102%/);
      await browserSession.evaluate(`document.querySelector('[aria-label="Increase page spacing"]').click()`);
      assert.match(await browserSession.evaluate(`document.querySelector('[aria-label="Page spacing"]').innerText`), /12px/);
        await browserSession.evaluate(`(() => {
          const selector = document.querySelector('[aria-label="Reader page layout"]');
          selector.value = 'scroll';
          selector.dispatchEvent(new Event('change', { bubbles: true }));
        })()`);
        assert.equal(await browserSession.evaluate('JSON.parse(localStorage.getItem("hakuneko:reader-preferences:v1")).layout'), 'scroll', 'continuous mode persists through the layout dropdown');
      await waitForBrowserValue(
        browserSession,
        '!document.querySelector(".readerChapterControls button")?.disabled',
        (enabled) => enabled === true,
        'previous chapter navigation control',
      );
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerChapterControls button')).find((button) => button.textContent.includes('Previous chapter')).click()`);
      const previousReader = await waitForBody(browserSession, (body) => body.includes('Chapter 2 live preview'), 'Previous chapter navigation');
      assert.match(previousReader, /Next chapter/);
       assert.match(await browserSession.evaluate('document.querySelector(".readerPageControls").innerText'), /102%/);
       assert.match(await browserSession.evaluate('document.querySelector(".readerPageControls").innerText'), /Gap 12px/);
        assert.equal(await browserSession.evaluate('document.querySelector("[aria-label=\\"Reader page layout\\"]").value'), 'scroll');

       await browserSession.command('Page.navigate', { url: `${url}/bookmarks.html` });
       const savedLibraryProgress = await waitForBody(browserSession, (body) => body.includes('Finished') && body.includes('Chapter 2 live preview'), 'Completed library chapter');
       assert.match(savedLibraryProgress, /Finished[\s\S]*Chapter 2 live preview/);
       assert.match(await browserSession.evaluate('document.querySelector(".lastReadCell .readingProgressLink")?.getAttribute("href") || ""'), /page=1/, 'finished label links to the saved last page');
       assert.equal(await browserSession.evaluate('document.querySelector(".lastReadCell .readingStatusBadge")?.classList.contains("finished")'), true, 'finished reading progress has a distinct status style');
       assert.match(await browserSession.evaluate('document.querySelector(".lastReadCell")?.innerText || ""'), /Finished[\s\S]*Chapter 2 live preview[\s\S]*20\d{2}-\d{2}-\d{2} \d{2}:\d{2}/, 'last-read column shows status, chapter title, and timestamp');
        await browserSession.evaluate(`(() => {
          const filter = document.querySelector('[aria-label="Filter by reading status"]');
          filter.value = 'finished';
          filter.dispatchEvent(new Event('change', { bubbles: true }));
        })()`);
        assert.match(await waitForBody(browserSession, (body) => body.includes('Finished') && body.includes('Chapter 2 live preview'), 'Finished bookmark filter'), /Manga Alpha/);
        await browserSession.evaluate(`(() => {
          const filter = document.querySelector('[aria-label="Filter by reading status"]');
          filter.value = 'started';
          filter.dispatchEvent(new Event('change', { bubbles: true }));
        })()`);
        await waitForBody(browserSession, (body) => body.includes('No matching bookmarks.'), 'Started bookmark filter');
        await browserSession.evaluate(`(() => {
          const filter = document.querySelector('[aria-label="Filter by reading status"]');
          filter.value = 'not-finished';
          filter.dispatchEvent(new Event('change', { bubbles: true }));
        })()`);
        await waitForBody(browserSession, (body) => body.includes('No matching bookmarks.'), 'Not Finished bookmark filter');
        await browserSession.evaluate(`(() => {
          const filter = document.querySelector('[aria-label="Filter by reading status"]');
          filter.value = 'never-started';
          filter.dispatchEvent(new Event('change', { bubbles: true }));
        })()`);
        await waitForBody(browserSession, (body) => body.includes('No matching bookmarks.'), 'Never started bookmark filter');
        await browserSession.evaluate(`(() => {
          const filter = document.querySelector('[aria-label="Filter by reading status"]');
          filter.value = 'all';
          filter.dispatchEvent(new Event('change', { bubbles: true }));
        })()`);
        await waitForBody(browserSession, (body) => body.includes('Finished') && body.includes('Chapter 2 live preview'), 'All reading states filter');
        assert.match(savedLibraryProgress, /Fully downloaded/);
        assert.ok(await browserSession.evaluate('document.querySelectorAll(".sortHeader").length === 8'), 'bookmark columns expose sortable headers');
        await browserSession.evaluate(`Array.from(document.querySelectorAll('thead th .sortHeader')).find((button) => button.firstChild?.textContent.trim() === 'Source')?.click()`);
        await new Promise((resolve) => setTimeout(resolve, 80));
        assert.equal(await browserSession.evaluate(`Array.from(document.querySelectorAll('thead th')).find((cell) => cell.querySelector('.sortHeader')?.firstChild?.textContent.trim() === 'Source')?.getAttribute('aria-sort')`), 'ascending', 'first source-header click sorts ascending');
        await browserSession.evaluate(`Array.from(document.querySelectorAll('thead th .sortHeader')).find((button) => button.firstChild?.textContent.trim() === 'Source')?.click()`);
        await new Promise((resolve) => setTimeout(resolve, 80));
        assert.equal(await browserSession.evaluate(`Array.from(document.querySelectorAll('thead th')).find((cell) => cell.querySelector('.sortHeader')?.firstChild?.textContent.trim() === 'Source')?.getAttribute('aria-sort')`), 'descending', 'second source-header click reverses sort direction');
        await browserSession.evaluate(`(() => {
          const filter = document.querySelector('[aria-label="Filter by download status"]');
          filter.value = 'full';
          filter.dispatchEvent(new Event('change', { bubbles: true }));
        })()`);
        await new Promise((resolve) => setTimeout(resolve, 250));
        assert.equal(await browserSession.evaluate('document.querySelector("[aria-label=\\"Filter by download status\\"]").value'), 'full', 'fully downloaded filter can be selected');

        await browserSession.evaluate(`(() => {
          const search = document.querySelector('[placeholder="Search title or ID"]');
          search.value = 'Manga Alpha';
          search.dispatchEvent(new Event('input', { bubbles: true }));
          const source = document.querySelector('[aria-label="Filter by source"]');
          source.value = 'fixture';
          source.dispatchEvent(new Event('change', { bubbles: true }));
          const downloaded = document.querySelector('[aria-label="Filter by download status"]');
          downloaded.value = 'some';
          downloaded.dispatchEvent(new Event('change', { bubbles: true }));
        })()`);
        await new Promise((resolve) => setTimeout(resolve, 250));
        assert.equal(await browserSession.evaluate('location.search'), '', 'bookmark preferences are not serialized into GET query parameters');
        const storedBookmarkStateBeforeReturn = JSON.parse(await browserSession.evaluate('localStorage.getItem("hakuneko:bookmark-view:v1") || "{}"'));
        assert.deepEqual(storedBookmarkStateBeforeReturn, {
          query: 'Manga Alpha', connector: 'fixture', downloaded: 'some',
          reading: 'all', sortKey: 'source', sortDirection: 'desc', page: 1,
        }, 'filters and sort order are saved together in local storage');

        await browserSession.command('Page.navigate', { url: `${url}/manga.html?connector=fixture&mangaId=alpha` });
        await waitForBody(browserSession, (body) => body.includes('Queue matching'), 'Manga return-navigation fixture');
        assert.match(await browserSession.bodyText(), /Unbookmark \+ delete this title/, 'manga page exposes title removal');
        await browserSession.evaluate(`document.querySelector('.mangaTitleRemoval .dangerButton').click()`);
        await waitForBody(browserSession, (body) => body.includes('Unbookmark and delete Manga Alpha'), 'Manga title-removal review');
        assert.equal(await browserSession.evaluate('document.querySelector("#mangaRemovalReason")?.maxLength'), 1000, 'manga removal reason field is shown and limited to 1000 characters');
        assert.equal(await browserSession.evaluate('Array.from(document.querySelectorAll(".removalActions .dangerButton")).find((button) => button.textContent.includes("Unbookmark"))?.disabled'), true, 'removal stays disabled until a reason is entered');
        await browserSession.evaluate(`document.querySelector('.removalActions .quietButton').click()`);
        const yourLibraryHref = await browserSession.evaluate('document.querySelector(".eyebrow .textLink")?.getAttribute("href") || ""');
        const yourLibraryURL = new URL(yourLibraryHref, url);
        assert.equal(yourLibraryURL.pathname, '/bookmarks.html', 'Your library link returns to the bookmark list');
        assert.equal(yourLibraryURL.searchParams.get('connector'), 'fixture', 'Your library link carries the selected connector');
        assert.equal(yourLibraryURL.searchParams.get('sort'), 'source', 'Your library link carries the selected sort');
        assert.equal(yourLibraryURL.searchParams.get('direction'), 'desc', 'Your library link carries the sort direction');
        assert.equal(yourLibraryURL.searchParams.get('downloaded'), 'some', 'Your library link carries the download filter');
        assert.equal(yourLibraryURL.searchParams.get('reading'), 'all', 'Your library link carries the reading filter');
        assert.equal(yourLibraryURL.searchParams.get('q'), 'Manga Alpha', 'Your library link carries the search');
        const yourLibraryState = JSON.parse(await browserSession.evaluate('localStorage.getItem("hakuneko:bookmark-view:v1") || "{}"'));
        assert.equal(yourLibraryState.query, 'Manga Alpha', 'Your library state restores the saved search');
        assert.equal(yourLibraryState.connector, 'fixture', 'Your library state restores the selected source');
        assert.equal(yourLibraryState.downloaded, 'some', 'Your library state restores the download filter');
        assert.equal(yourLibraryState.sortKey, 'source', 'Your library state restores the selected sort');
        assert.equal(yourLibraryState.sortDirection, 'desc', 'Your library state restores sort direction');
        await browserSession.evaluate(`document.querySelector('.eyebrow .textLink').click()`);
        await waitForBody(browserSession, (body) => body.includes('Manga Alpha'), 'Your library return');
        assert.equal(await browserSession.evaluate('document.querySelector("[placeholder=\\"Search title or ID\\"]").value'), 'Manga Alpha', 'Your Library restores the saved search from local storage');
        assert.equal(await browserSession.evaluate('document.querySelector("[aria-label=\\"Filter by source\\"]").value'), 'fixture', 'Your Library restores the saved connector from local storage');
        assert.equal(await browserSession.evaluate('document.querySelector("[aria-label=\\"Filter by download status\\"]").value'), 'some', 'Your Library restores the saved download filter from local storage');
        assert.equal(await browserSession.evaluate(`Array.from(document.querySelectorAll('thead th')).find((cell) => cell.querySelector('.sortHeader')?.firstChild?.textContent.trim() === 'Source')?.getAttribute('aria-sort')`), 'descending', 'Your Library restores the saved sort direction from local storage');

        await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&titleKey=chapter%201%20lang%20en` });
        await waitForBody(browserSession, (body) => body.includes('Page 1 of 2'), 'Reader return-navigation fixture');
        await browserSession.evaluate(`document.querySelector('.readerToolbarPrimary .actionLink').click()`);
        await waitForBody(browserSession, (body) => body.includes('Queue matching'), 'Chapters navigation return');
        await browserSession.evaluate(`Array.from(document.querySelectorAll('.topbar nav a')).find((link) => link.textContent.trim() === 'Bookmarks').click()`);
        await waitForBody(browserSession, (body) => body.includes('No matching bookmarks.') || body.includes('Manga Alpha'), 'Library navigation return');
        assert.equal(await browserSession.evaluate('document.querySelector("[placeholder=\\"Search title or ID\\"]").value'), 'Manga Alpha', 'search survives Reader → Chapters → Bookmarks');
        assert.equal(await browserSession.evaluate('document.querySelector("[aria-label=\\"Filter by source\\"]").value'), 'fixture', 'source filter survives Reader → Chapters → Bookmarks');
        assert.equal(await browserSession.evaluate('document.querySelector("[aria-label=\\"Filter by download status\\"]").value'), 'some', 'download filter survives Reader → Chapters → Bookmarks');
        assert.equal(await browserSession.evaluate(`Array.from(document.querySelectorAll('thead th')).find((cell) => cell.querySelector('.sortHeader')?.firstChild?.textContent.trim() === 'Source')?.getAttribute('aria-sort')`), 'descending', 'sort order survives Reader → Chapters → Bookmarks');

        await browserSession.evaluate(`localStorage.removeItem('hakuneko:bookmark-view:v1')`);
        await browserSession.command('Page.navigate', { url: `${url}/bookmarks.html?connector=fixture&sort=source&direction=desc` });
        await waitForBody(browserSession, (body) => body.includes('Manga Alpha'), 'Source shortcut bookmark entry');
        const shortcutState = JSON.parse(await browserSession.evaluate('localStorage.getItem("hakuneko:bookmark-view:v1") || "{}"'));
        assert.equal(shortcutState.connector, 'fixture', 'source shortcut is persisted before any filter interaction');
        assert.equal(shortcutState.sortKey, 'source', 'source shortcut preserves the incoming sort');
        assert.equal(shortcutState.sortDirection, 'desc', 'source shortcut preserves the incoming sort direction');
        await browserSession.command('Page.navigate', { url: `${url}/manga.html?connector=fixture&mangaId=alpha` });
        await waitForBody(browserSession, (body) => body.includes('Queue matching'), 'Source shortcut manga return');
        const shortcutReturn = await browserSession.evaluate(`(() => {
          const href = document.querySelector('.eyebrow .textLink')?.getAttribute('href') || '';
          return Object.fromEntries(new URL(href, location.origin).searchParams.entries());
        })()`);
        assert.equal(shortcutReturn.connector, 'fixture', 'Your library carries the connector from a source shortcut');
        assert.equal(shortcutReturn.sort, 'source', 'Your library carries sort from a source shortcut');
        assert.equal(shortcutReturn.direction, 'desc', 'Your library carries sort direction from a source shortcut');
        await browserSession.evaluate(`document.querySelector('.eyebrow .textLink').click()`);
        await waitForBody(browserSession, (body) => body.includes('Manga Alpha'), 'Source shortcut library return');
        assert.equal(await browserSession.evaluate('document.querySelector("[aria-label=\\"Filter by source\\"]").value'), 'fixture', 'source shortcut return restores its connector');
        assert.equal(await browserSession.evaluate(`Array.from(document.querySelectorAll('thead th')).find((cell) => cell.querySelector('.sortHeader')?.firstChild?.textContent.trim() === 'Source')?.getAttribute('aria-sort')`), 'descending', 'source shortcut return restores its sort direction');

      await browserSession.command('Page.navigate', { url: `${url}/manga.html?connector=fixture&mangaId=alpha` });
      await waitForBody(browserSession, (body) => body.includes('Queue matching'), 'Manga queue controls');
      await browserSession.evaluate(`(() => {
        const input = document.querySelector('[aria-label="Search chapters"]');
        input.value = 'Chapter 5';
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      await new Promise((resolve) => setTimeout(resolve, 150));
      await browserSession.evaluate(`Array.from(document.querySelectorAll('button')).find((item) => item.textContent.includes('Queue matching')).click()`);
      const queuedChapter = await waitForBody(browserSession, (body) => body.includes('1 chapter added to the download queue'), 'Queued chapter confirmation');
      assert.match(queuedChapter, /Chapter 5/);
      await browserSession.evaluate(`(() => {
        const input = document.querySelector('[aria-label="Search chapters"]');
        input.value = '';
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      await new Promise((resolve) => setTimeout(resolve, 1800));
      assert.match(await browserSession.evaluate('Array.from(document.querySelectorAll(".mangaChapterTable tbody tr")).find((row) => row.innerText.includes("Chapter 5"))?.innerText || ""'), /Queued/);
      const stripeColors = await browserSession.evaluate(`(() => {
        const body = document.querySelector('.mangaChapterTable tbody');
        const duplicate = body.firstElementChild.cloneNode(true);
        body.append(duplicate);
        const colors = Array.from(body.children).slice(0, 2).map((row) => getComputedStyle(row).backgroundColor);
        duplicate.remove();
        return colors;
      })()`);
      assert.notEqual(stripeColors[0], stripeColors[1], 'chapter rows alternate dark backgrounds');
      const mangaClip = await browserSession.evaluate(`(() => {
        const screenshotStyle = document.createElement('style');
        screenshotStyle.textContent = '.topbar{display:none!important}.pageShell{padding-top:6px!important;padding-bottom:8px!important}.queueMessage{display:none!important}';
        document.head.append(screenshotStyle);
        const content = document.querySelector('.mangaChapterTable').getBoundingClientRect();
        return { x: 0, y: 0, width: document.documentElement.clientWidth, height: Math.min(700, Math.ceil(content.bottom + 10)) };
      })()`);
      if (process.env.HAKUNEKO_VERIFY_BROWSER_SCREENSHOTS !== '0') {
        const mangaScreenshot = await browserSession.command('Page.captureScreenshot', {
          format: 'png',
          captureBeyondViewport: false,
          clip: { x: 0, y: 0, width: mangaClip.width, height: mangaClip.height, scale: 1 },
        });
        const mangaScreenshotPath = path.join(root, 'docs', 'screenshots', 'manga.png');
        mkdirSync(path.dirname(mangaScreenshotPath), { recursive: true });
        await writeFile(mangaScreenshotPath, Buffer.from(mangaScreenshot.data, 'base64'));
      }

      await browserSession.command('Emulation.setDeviceMetricsOverride', { width: 800, height: 1200, deviceScaleFactor: 1, mobile: false });
      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 8, layout: 'single' }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&titleKey=chapter%201%20lang%20en` });
      const reader = await waitForBody(browserSession, (body) => body.includes('Page 1 of 2'), 'Manga reader');
      assert.match(reader, /Chapter 1/, 'reader shows the selected chapter title');
      assert.match(reader, /Manga Alpha \| Chapter 1/, 'reader shows the manga title before the chapter title');
      assert.match(reader, /Previous page/, 'reader exposes page navigation');
      assert.equal(await browserSession.evaluate('document.querySelector("input[aria-label=\\"Auto next page\\"]")?.checked'), false, 'automatic page advance is off by default');
      assert.equal(await browserSession.evaluate('document.querySelector("input[aria-label=\\"Auto-next delay in milliseconds\\"]")?.value'), '1000', 'the delay starts at one second');
      assert.equal(await browserSession.evaluate('document.querySelector("input[aria-label=\\"Auto-next delay in milliseconds\\"]")?.disabled'), false, 'the delay control remains editable while auto-next is off');
      await browserSession.evaluate(`(() => {
        const delay = document.querySelector('input[aria-label="Auto-next delay in milliseconds"]');
        delay.value = '1700';
        delay.dispatchEvent(new Event('change', { bubbles: true }));
      })()`);
      assert.equal(await browserSession.evaluate('document.querySelector("input[aria-label=\\"Auto-next delay in milliseconds\\"]")?.value'), '1700', 'the delay can be changed while auto-next is off');
      assert.equal(await browserSession.evaluate('JSON.parse(localStorage.getItem("hakuneko:reader-preferences:v1")).autoNextDelayMs'), 1700, 'the delay change persists while auto-next is off');
      const autoNextShortcut = await browserSession.evaluate(`(() => {
        const checkbox = document.querySelector('input[aria-label="Auto next page"]');
        checkbox.focus();
        const event = new KeyboardEvent('keydown', { key: 'a', bubbles: true, cancelable: true });
        checkbox.dispatchEvent(event);
        return { focused: document.activeElement === checkbox, prevented: event.defaultPrevented };
      })()`);
      assert.equal(autoNextShortcut.focused, true, 'the auto-next checkbox keeps focus for keyboard shortcuts');
      const autoNextDeadline = Date.now() + 2000;
      let autoNextChecked = false;
      while (Date.now() < autoNextDeadline) {
        autoNextChecked = await browserSession.evaluate('document.querySelector("input[aria-label=\\"Auto next page\\"]")?.checked === true');
        if (autoNextChecked) break;
        await new Promise((resolve) => setTimeout(resolve, 25));
      }
      assert.equal(autoNextChecked, true, 'A toggles auto-next on while its checkbox is focused');
      assert.equal(autoNextShortcut.prevented, true, 'A is handled as a reader shortcut instead of a control input');
      await browserSession.evaluate(`(() => {
        const delay = document.querySelector('input[aria-label="Auto-next delay in milliseconds"]');
        delay.value = '5000';
        delay.dispatchEvent(new Event('change', { bubbles: true }));
      })()`);
      await browserSession.evaluate(`document.querySelector('input[aria-label="Auto next page"]').focus()`);
      const autoNextArrow = await browserSession.evaluate(`(() => {
        const checkbox = document.querySelector('input[aria-label="Auto next page"]');
        const event = new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true });
        checkbox.dispatchEvent(event);
        return { focused: document.activeElement === checkbox, prevented: event.defaultPrevented };
      })()`);
      assert.equal(autoNextArrow.focused, true, 'page navigation does not steal checkbox focus');
      assert.equal(autoNextArrow.prevented, true, 'right arrow is handled by the reader while the checkbox is focused');
      await waitForBody(browserSession, (body) => body.includes('Page 2 of 2'), 'Right arrow works with the auto-next checkbox focused');
      await waitForReaderIdle(browserSession, 'Right-arrow navigation while auto-next is focused');
      await browserSession.evaluate(`(() => {
        const checkbox = document.querySelector('input[aria-label="Auto next page"]');
        checkbox.focus();
        const event = new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true, cancelable: true });
        checkbox.dispatchEvent(event);
      })()`);
      await waitForBody(browserSession, (body) => body.includes('Page 1 of 2'), 'Left arrow works with the auto-next checkbox focused');
      await waitForReaderIdle(browserSession, 'Left-arrow navigation while auto-next is focused');
      await browserSession.evaluate(`(() => {
        const checkbox = document.querySelector('input[aria-label="Auto next page"]');
        checkbox.focus();
        checkbox.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', bubbles: true, cancelable: true }));
      })()`);
      const autoNextOffDeadline = Date.now() + 2000;
      let autoNextOff = false;
      while (Date.now() < autoNextOffDeadline) {
        autoNextOff = await browserSession.evaluate('document.querySelector("input[aria-label=\\"Auto next page\\"]")?.checked === false');
        if (autoNextOff) break;
        await new Promise((resolve) => setTimeout(resolve, 25));
      }
      assert.equal(autoNextOff, true, 'A toggles auto-next off while its checkbox is focused');
      assert.equal(await browserSession.evaluate('document.querySelector("input[aria-label=\\"Wait for swipe animation\\"]")?.checked'), true, 'swipe animation waits by default');
      await browserSession.evaluate('document.querySelector("input[aria-label=\\"Wait for swipe animation\\"]")?.click()');
      assert.equal(await browserSession.evaluate('JSON.parse(localStorage.getItem("hakuneko:reader-preferences:v1")).waitForAnimation'), false, 'disabling swipe waiting persists');
      await browserSession.evaluate('document.querySelector("input[aria-label=\\"Wait for swipe animation\\"]")?.click()');
      assert.equal(await browserSession.evaluate('JSON.parse(localStorage.getItem("hakuneko:reader-preferences:v1")).waitForAnimation'), true, 'enabling swipe waiting persists');
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=layout-fixture&page=1` });
      await waitForBody(browserSession, (body) => body.includes('Page 1 of 6'), 'Auto-next reader fixture');
      await browserSession.evaluate(`(() => {
        document.querySelector('input[aria-label="Auto next page"]').click();
        const delay = document.querySelector('input[aria-label="Auto-next delay in milliseconds"]');
        delay.value = '5100';
        delay.dispatchEvent(new Event('change', { bubbles: true }));
      })()`);
      assert.equal(await browserSession.evaluate('JSON.parse(localStorage.getItem("hakuneko:reader-preferences:v1")).autoNextEnabled'), true, 'auto-next toggle persists when enabled');
      assert.equal(await browserSession.evaluate('document.querySelector("input[aria-label=\\"Auto-next delay in milliseconds\\"]")?.disabled'), false, 'the delay control is enabled with auto-next');
      assert.equal(await browserSession.evaluate('document.querySelector("input[aria-label=\\"Auto-next delay in milliseconds\\"]")?.value'), '5000', 'the delay is clamped to the 5000 ms maximum');
      assert.equal(await browserSession.evaluate('JSON.parse(localStorage.getItem("hakuneko:reader-preferences:v1")).autoNextDelayMs'), 5000, 'the clamped delay persists');
      await browserSession.evaluate(`(() => {
        const delay = document.querySelector('input[aria-label="Auto-next delay in milliseconds"]');
        delay.value = '1000';
        delay.dispatchEvent(new Event('change', { bubbles: true }));
      })()`);
      await waitForBody(browserSession, (body) => body.includes('Page 2 of 6'), 'Auto-next advances after the delay and swipe transition');
      await browserSession.evaluate('document.querySelector("input[aria-label=\\"Auto next page\\"]")?.click()');
      await new Promise((resolve) => setTimeout(resolve, 1100));
      assert.match(await browserSession.evaluate('document.querySelector(".readerPagePosition")?.textContent || ""'), /^Page 2 of 6/, 'turning auto-next off stops further page advances');
      assert.equal(await browserSession.evaluate('JSON.parse(localStorage.getItem("hakuneko:reader-preferences:v1")).autoNextEnabled'), false, 'turning auto-next off persists');

      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 8, layout: 'single', waitForAnimation: false, autoNextEnabled: true, autoNextDelayMs: 100 }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=layout-fixture&page=5` });
      await waitForBody(browserSession, (body) => body.includes('Page 5 of 6'), 'Auto-next before the final page');
      await waitForBody(browserSession, (body) => body.includes('Page 6 of 6'), 'Auto-next reaches the final page');
      await browserSession.evaluate(`new Promise((resolve, reject) => {
        const started = Date.now();
        const check = () => {
          if (!document.querySelector('input[aria-label="Auto next page"]')?.checked) resolve();
          else if (Date.now() - started > 10000) reject(new Error('Auto-next stayed enabled after reaching the bottom of the final page.'));
          else setTimeout(check, 25);
        };
        check();
      })`);
      assert.equal(await browserSession.evaluate('document.querySelector("input[aria-label=\\"Auto next page\\"]")?.checked'), false, 'auto-next unchecks itself on the last page');
      assert.equal(await browserSession.evaluate('JSON.parse(localStorage.getItem("hakuneko:reader-preferences:v1")).autoNextEnabled'), false, 'auto-next being disabled at the last page persists');

      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 8, layout: 'scroll', waitForAnimation: false, autoNextEnabled: true, autoNextDelayMs: 700 }))`);
      await browserSession.command('Emulation.setDeviceMetricsOverride', { width: 800, height: 600, deviceScaleFactor: 1, mobile: false });
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=layout-fixture&page=1` });
      await waitForBody(browserSession, (body) => body.includes('Page 1 of 6'), 'Continuous-scroll auto-next fixture');
      const continuousAutoScroll = await browserSession.evaluate(`new Promise((resolve, reject) => {
        const started = Date.now();
        const check = () => {
          const stack = document.querySelector('.readerStack');
          const metrics = { stackTop: stack?.scrollTop || 0, pageTop: window.scrollY, page: document.querySelector('.readerPagePosition')?.textContent.trim(), stackPages: stack?.querySelectorAll('.readerImage').length || 0 };
          if (metrics.stackTop > 100 || metrics.pageTop > 100) resolve(metrics);
          else if (Date.now() - started > 5000) reject(new Error('Continuous-scroll auto-next did not scroll the reader.'));
          else setTimeout(check, 25);
        };
        check();
      })`);
      assert.match(continuousAutoScroll.page, /^Page 1 of 6/, `continuous auto-next scrolls through the current view before changing its visible page (${JSON.stringify(continuousAutoScroll)})`);
      assert.equal(continuousAutoScroll.stackPages, 6, 'continuous auto-next leaves all manga pages in the continuous reader stack');

      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 8, layout: 'single', waitForAnimation: false, autoNextEnabled: true, autoNextDelayMs: 500 }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=family-with-benefits-fixture&page=2` });
      await waitForBody(browserSession, (body) => body.includes('Page 2 of 6'), 'Tall single-page auto-next fixture');
      const tallAutoScroll = await browserSession.evaluate(`new Promise((resolve, reject) => {
        const started = Date.now();
        const check = () => {
          const stage = document.querySelector('.readerStage');
          const metrics = { stageTop: stage?.scrollTop || 0, pageTop: window.scrollY, page: document.querySelector('.readerPagePosition')?.textContent.trim() };
          if (metrics.stageTop > 100 || metrics.pageTop > 100) resolve(metrics);
          else if (Date.now() - started > 5000) reject(new Error('Auto-next did not scroll the tall page.'));
          else setTimeout(check, 25);
        };
        check();
      })`);
      assert.match(tallAutoScroll.page, /^Page 2 of 6/, `auto-next stays on a vertically scrollable page while scrolling it (${JSON.stringify(tallAutoScroll)})`);
      await waitForBody(browserSession, (body) => body.includes('Page 3 of 6'), 'Auto-next advances after scrolling the tall page to its bottom');
      await browserSession.evaluate('document.querySelector("input[aria-label=\\"Auto next page\\"]")?.click()');

      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&titleKey=chapter%201%20lang%20en` });
      await waitForBody(browserSession, (body) => body.includes('Page 1 of 2'), 'Return to the reading progress fixture');
      await waitForProgressStatus(browserSession, 'started');
      const progressLayout = await browserSession.evaluate('document.querySelector("select[aria-label=\\\"Reader page layout\\\"]")?.value || "missing"');
      assert.equal(progressLayout, 'single', `progress test reads one page at a time (found ${progressLayout})`);
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      await waitForBody(browserSession, (body) => body.includes('Page 2 of 2'), 'Final manga page');
      await waitForProgressStatus(browserSession, 'read');
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&titleKey=chapter%201%20lang%20en` });
      await waitForBody(browserSession, (body) => body.includes('Page 2 of 2'), 'Last seen page resume');

      await browserSession.command('Emulation.setDeviceMetricsOverride', { width: 1880, height: 430, deviceScaleFactor: 1, mobile: false });
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&titleKey=chapter%201%20lang%20en` });
      const compactReader = await waitForBody(browserSession, (body) => body.includes('of 2'), 'Manga reader');
      assert.match(compactReader, /Chapter 1/, 'reader shows the selected chapter title');
      const toolbarRows = await browserSession.evaluate(`(() => {
        const primary = document.querySelector('.readerToolbarPrimary');
        const secondary = document.querySelector('.readerToolbarSecondary');
        const row = (element) => {
          const items = [...element.querySelectorAll('button, a, select, .readerControlValue')];
          const rects = items.map((item) => item.getBoundingClientRect());
          const centers = rects.map((rect) => rect.top + rect.height / 2);
          return { top: element.getBoundingClientRect().top, height: element.getBoundingClientRect().height, itemCenterRange: Math.max(...centers) - Math.min(...centers) };
        };
        return { primary: row(primary), secondary: row(secondary), toolbarHeight: document.querySelector('.readerToolbar').getBoundingClientRect().height };
      })()`);
      assert.ok(toolbarRows.primary.height <= 48, `reader primary toolbar fits one row: ${JSON.stringify(toolbarRows)}`);
      assert.ok(toolbarRows.secondary.height <= 48, `reader page controls fit one row: ${JSON.stringify(toolbarRows)}`);
      assert.ok(toolbarRows.primary.itemCenterRange <= 4, `reader chapter controls align on one line: ${JSON.stringify(toolbarRows)}`);
      assert.ok(toolbarRows.secondary.itemCenterRange <= 4, `reader page controls align on one line: ${JSON.stringify(toolbarRows)}`);
      assert.ok(toolbarRows.toolbarHeight <= 100, `reader toolbar fits exactly two compact rows: ${JSON.stringify(toolbarRows)}`);
      const readerControlSizes = await browserSession.evaluate(`(() => {
        const back = document.querySelector('.readerToolbarPrimary .actionLink').getBoundingClientRect();
        const button = document.querySelector('.readerChapterControls button').getBoundingClientRect();
        const select = document.querySelector('.readerLayoutControl select').getBoundingClientRect();
        const nextPage = Array.from(document.querySelectorAll('.readerPageControls button')).find((item) => item.textContent.includes('Next page')).getBoundingClientRect();
        const position = document.querySelector('.readerPagePosition').getBoundingClientRect();
        return { heights: [back.height, button.height, select.height], nextPageRight: nextPage.right, positionLeft: position.left };
      })()`);
      assert.ok(Math.max(...readerControlSizes.heights) - Math.min(...readerControlSizes.heights) <= 1, `reader buttons and dropdown have consistent heights (${JSON.stringify(readerControlSizes)})`);
      assert.ok(Math.max(...readerControlSizes.heights) <= 28, `reader buttons and dropdown use compact vertical padding (${JSON.stringify(readerControlSizes)})`);
      assert.ok(readerControlSizes.positionLeft >= readerControlSizes.nextPageRight - 1, 'page counter appears after the Next page control');
      let imageWidth = 0;
      const imageDeadline = Date.now() + 5000;
      while (!imageWidth && Date.now() < imageDeadline) {
        imageWidth = await browserSession.evaluate('document.querySelector(".readerImage")?.naturalWidth || 0');
        if (!imageWidth) await new Promise((resolve) => setTimeout(resolve, 50));
      }
      assert.equal(imageWidth, 1, 'reader loads the page image from the local CBZ archive');
      const readerLayout = await browserSession.evaluate('document.querySelector("select[aria-label=\\"Reader page layout\\"]")');
      assert.ok(readerLayout, 'reader exposes a layout dropdown');
      await browserSession.evaluate(`(() => {
        const select = document.querySelector('select[aria-label="Reader page layout"]');
        select.value = 'double-rtl';
        select.dispatchEvent(new Event('change', { bubbles: true }));
      })()`);
      assert.equal(await browserSession.evaluate('JSON.parse(localStorage.getItem("hakuneko:reader-preferences:v1")).layout'), 'double-rtl', 'right-to-left double-page mode persists');
      assert.match(await browserSession.evaluate('document.body.innerText'), /Double page · right to left/);

      await browserSession.command('Emulation.setDeviceMetricsOverride', { width: 800, height: 600, deviceScaleFactor: 1, mobile: false });
      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 8, layout: 'single' }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=layout-fixture&page=1` });
      await waitForBody(browserSession, (body) => body.includes('Page 1 of 6'), 'Single-page reader before delayed navigation');
      await waitForReaderImages(browserSession, [0], 'Single-page reader before delayed navigation');
      await browserSession.evaluate(`(() => {
        const NativeImage = window.Image;
        window.__nativeReaderImage = NativeImage;
        const source = Object.getOwnPropertyDescriptor(HTMLImageElement.prototype, 'src');
        window.__delayNextReaderImage = true;
        window.Image = function () {
          const image = new NativeImage();
          Object.defineProperty(image, 'src', {
            configurable: true,
            get() { return source.get.call(this); },
            set(value) {
              if (window.__delayNextReaderImage) {
                window.__delayNextReaderImage = false;
                window.__releaseReaderImage = () => source.set.call(this, value);
                return;
              }
              source.set.call(this, value);
            },
          });
          return image;
        };
      })()`);
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      await new Promise((resolve) => setTimeout(resolve, 100));
      const delayedNavigation = await browserSession.evaluate(`({
        loading: Boolean(document.querySelector('.readerPageLoading')),
        loadingBesideLayout: Boolean(document.querySelector('.readerAnimationControl + .readerPageLoading')),
        page: document.querySelector('.readerPagePosition')?.textContent.trim(),
        visiblePages: Array.from(document.querySelectorAll('.readerImage')).map((image) => Number(image.dataset.pageIndex)),
      })`);
      assert.equal(delayedNavigation.loading, true, `page preloading shows a loading indicator (${JSON.stringify(delayedNavigation)})`);
      assert.equal(delayedNavigation.loadingBesideLayout, true, 'page loading indicator appears beside the layout dropdown');
      assert.match(delayedNavigation.page, /^Page 1 of 6/, 'the current page remains selected while the next image loads');
      assert.deepEqual(delayedNavigation.visiblePages, [0], 'the current image remains visible until its replacement is ready');
      await browserSession.evaluate('window.__releaseReaderImage()');
      await waitForBody(browserSession, (body) => body.includes('Page 2 of 6'), 'Single-page reader after delayed navigation');
      await waitForReaderImages(browserSession, [1], 'Single-page reader after delayed navigation');
      const loadingDeadline = Date.now() + 2000;
      while (await browserSession.evaluate('Boolean(document.querySelector(".readerPageLoading"))') && Date.now() < loadingDeadline) await new Promise((resolve) => setTimeout(resolve, 25));
      assert.equal(await browserSession.evaluate('Boolean(document.querySelector(".readerPageLoading"))'), false, 'page loading indicator clears after the replacement image renders');
      await browserSession.evaluate('window.Image = window.__nativeReaderImage || window.Image');

      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=layout-fixture&page=1` });
      await waitForBody(browserSession, (body) => body.includes('Page 1 of 6'), 'Reader before rendered-image swap');
      await waitForReaderImages(browserSession, [0], 'Reader before rendered-image swap');
      await browserSession.evaluate(`(() => {
        const original = Element.prototype.setAttribute;
        let delayed = false;
        Element.prototype.setAttribute = function (name, value) {
          if (!delayed && this instanceof HTMLImageElement && name === 'src' && this.getAttribute('data-page-index') === '1') {
            delayed = true;
            window.__releaseRenderedReaderImage = () => original.call(this, name, value);
            return;
          }
          return original.call(this, name, value);
        };
        window.__nativeSetAttribute = original;
      })()`);
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      const retainedFrameDeadline = Date.now() + 3000;
      let retainedFrame = null;
      while (Date.now() < retainedFrameDeadline) {
        retainedFrame = await browserSession.evaluate(`(() => {
          const viewport = document.querySelector('.readerSwipeViewport');
          const current = viewport?.querySelector('[data-transition-role="current"]');
          const incoming = viewport?.querySelector('[data-transition-role="incoming"]');
          return viewport && current && incoming ? {
            targetSide: viewport.dataset.targetSide,
            position: document.querySelector('.readerPagePosition')?.textContent.trim(),
            currentPages: [...current.querySelectorAll('.readerSwipeImage')].map((image) => Number(image.dataset.pageIndex)),
            incomingPages: [...incoming.querySelectorAll('.readerSwipeImage')].map((image) => Number(image.dataset.pageIndex)),
            currentLoaded: [...current.querySelectorAll('.readerSwipeImage')].every((image) => image.complete && image.naturalWidth > 0),
            incomingLoaded: [...incoming.querySelectorAll('.readerSwipeImage')].every((image) => image.complete && image.naturalWidth > 0),
            currentLeft: current.getBoundingClientRect().left,
            incomingLeft: incoming.getBoundingClientRect().left,
          } : null;
        })()`);
        if (retainedFrame?.incomingPages.includes(1)) break;
        await new Promise((resolve) => setTimeout(resolve, 15));
      }
      assert.ok(retainedFrame, 'a spread track is staged while the incoming page decodes');
      assert.equal(retainedFrame.targetSide, 'right', 'left-to-right next places the incoming page to the right');
      assert.match(retainedFrame.position, /^Page 1 of 6/, 'the current page remains selected while the incoming image decodes');
      assert.deepEqual(retainedFrame.currentPages, [0], 'the current page remains in the visible panel');
      assert.deepEqual(retainedFrame.incomingPages, [1], 'the next page is staged in the incoming panel');
      assert.equal(retainedFrame.currentLoaded, true, 'the current panel remains painted while the next image decodes');
      assert.equal(retainedFrame.incomingLoaded, false, 'the incoming panel waits for the delayed page image');
      assert.ok(retainedFrame.incomingLeft >= retainedFrame.currentLeft, `left-to-right next stages the next page on the right (${JSON.stringify(retainedFrame)})`);
      assert.equal(await browserSession.evaluate('Boolean(window.__releaseRenderedReaderImage)'), true, 'the incoming image is waiting at the controlled decoder');
      await browserSession.evaluate('window.__releaseRenderedReaderImage()');
      const ltrNextSwipe = await waitForReaderSwipe(browserSession, 'right', 'Left-to-right next-page navigation');
      assert.deepEqual(ltrNextSwipe.panels.map((panel) => panel.role), ['current', 'incoming'], 'left-to-right next places the incoming panel after the current panel');
      assert.deepEqual(ltrNextSwipe.panels.map((panel) => panel.pages), [[0], [1]], 'left-to-right next places page 2 to the right of page 1');
      assert.equal(ltrNextSwipe.animationName, 'readerSwipeRevealRight', 'left-to-right next shifts the track left to reveal the right panel');
      await waitForReaderIdle(browserSession, 'Left-to-right next-page navigation');
      await waitForBody(browserSession, (body) => body.includes('Page 2 of 6'), 'Left-to-right next page');
      await waitForReaderImages(browserSession, [1], 'Reader after delayed track animation');
      assert.equal(await browserSession.evaluate('Boolean(document.querySelector(".readerSwipeViewport"))'), false, 'the spread track is removed after the animation completes');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Previous page')).click()`);
      const ltrPreviousSwipe = await waitForReaderSwipe(browserSession, 'left', 'Left-to-right previous-page navigation');
      assert.deepEqual(ltrPreviousSwipe.panels.map((panel) => panel.role), ['incoming', 'current'], 'left-to-right previous places the incoming panel before the current panel');
      assert.deepEqual(ltrPreviousSwipe.panels.map((panel) => panel.pages), [[0], [1]], 'left-to-right previous places page 1 to the left of page 2');
      assert.equal(ltrPreviousSwipe.animationName, 'readerSwipeRevealLeft', 'left-to-right previous shifts the track right to reveal the left panel');
      await waitForReaderIdle(browserSession, 'Left-to-right previous-page navigation');
      await waitForBody(browserSession, (body) => body.includes('Page 1 of 6'), 'Left-to-right previous page');
      await browserSession.evaluate('Element.prototype.setAttribute = window.__nativeSetAttribute');

      await browserSession.command('Emulation.setDeviceMetricsOverride', { width: 1880, height: 1080, deviceScaleFactor: 1, mobile: false });
      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 0, layout: 'auto' }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=layout-fixture&page=1` });
      await waitForBody(browserSession, (body) => body.includes('Pages 1–2 of 6'), 'Aligned double-page opening spread');
      assert.deepEqual(await browserSession.evaluate('Array.from(document.querySelectorAll(".readerImage")).map((image) => Number(image.dataset.pageIndex))'), [1, 0], 'Japanese manga spreads show the right page first, then the left page');
      assert.deepEqual(await browserSession.evaluate('Array.from(document.querySelectorAll(".readerPageControls button")).slice(0, 2).map((button) => button.textContent.trim())'), ['Next page', 'Previous page'], 'right-to-left navigation places Next page on the left');
      const spreadFit = await browserSession.evaluate(`(() => {
        const shell = document.querySelector('.readerShell');
        const toolbar = document.querySelector('.readerToolbar').getBoundingClientRect();
        const stage = document.querySelector('.readerStage');
        const stageBounds = stage.getBoundingClientRect();
        const images = [...stage.querySelectorAll('.readerImage')];
        const imageBounds = images.map((image) => image.getBoundingClientRect());
        const painted = images.map((image, index) => {
          const bounds = imageBounds[index];
          const width = Math.min(bounds.width, bounds.height * image.naturalWidth / image.naturalHeight);
          const left = bounds.left + (bounds.width - width) / 2;
          return { left, right: left + width };
        }).sort((left, right) => left.left - right.left);
        return {
          viewportHeight: window.innerHeight,
          shellHeight: shell.getBoundingClientRect().height,
          shellDisplay: getComputedStyle(shell).display,
          shellDirection: getComputedStyle(shell).flexDirection,
          toolbarBottom: toolbar.bottom,
          stageTop: stageBounds.top,
          stageBottom: stageBounds.bottom,
          stageClientHeight: stage.clientHeight,
          stageScrollHeight: stage.scrollHeight,
          imageBottoms: imageBounds.map((bounds) => bounds.bottom),
          pageGap: painted[1].left - painted[0].right,
        };
      })()`);
      assert.equal(spreadFit.shellHeight, spreadFit.viewportHeight, `double-page reader fills the available window height (${JSON.stringify(spreadFit)})`);
      assert.equal(spreadFit.shellDisplay, 'flex', `double-page reader reserves the toolbar then fills the remaining window (${JSON.stringify(spreadFit)})`);
      assert.equal(spreadFit.shellDirection, 'column', `reader toolbar and spread stack vertically (${JSON.stringify(spreadFit)})`);
      assert.ok(spreadFit.stageTop >= spreadFit.toolbarBottom - 1, `spread starts below the toolbar (${JSON.stringify(spreadFit)})`);
      assert.ok(spreadFit.stageBottom <= spreadFit.viewportHeight + 1, `spread stays inside the window (${JSON.stringify(spreadFit)})`);
      assert.ok(spreadFit.imageBottoms.every((bottom) => bottom <= spreadFit.stageBottom + 1), `both pages fit the remaining reader height (${JSON.stringify(spreadFit)})`);
      assert.ok(spreadFit.stageScrollHeight <= spreadFit.stageClientHeight + 1, `double-page reader does not add a vertical scrollbar (${JSON.stringify(spreadFit)})`);
      assert.ok(Math.abs(spreadFit.pageGap) <= 0.5, `zero-gap preference removes the visible gap between portrait page images (${JSON.stringify(spreadFit)})`);
      const altLeftShortcut = await browserSession.evaluate(`(() => {
        const event = new KeyboardEvent('keydown', { key: 'ArrowLeft', altKey: true, bubbles: true, cancelable: true });
        window.dispatchEvent(event);
        return { prevented: event.defaultPrevented, position: document.querySelector('.readerPagePosition')?.textContent.trim() };
      })()`);
      assert.equal(altLeftShortcut.prevented, false, 'the reader leaves Alt+Left available for browser Back');
      assert.match(altLeftShortcut.position, /^Pages 1–2 of 6/, 'Alt+Left does not change the reader page');
      await browserSession.evaluate(`window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true }))`);
      const rtlNextSwipe = await waitForReaderSwipe(browserSession, 'left', 'Right-to-left next-page navigation');
      assert.deepEqual(rtlNextSwipe.panels.map((panel) => panel.role), ['incoming', 'current'], 'right-to-left next stages the incoming spread to the left of the current spread');
      assert.equal(rtlNextSwipe.animationName, 'readerSwipeRevealLeft', 'right-to-left next shifts the track right to reveal the left spread');
      assert.ok(rtlNextSwipe.panels.filter((panel) => panel.pageGap !== null).every((panel) => Math.abs(panel.pageGap) <= 0.5), `right-to-left swipe panels keep a zero gap between pages (${JSON.stringify(rtlNextSwipe.panels)})`);
      await waitForReaderIdle(browserSession, 'Left-arrow navigation');
      await waitForBody(browserSession, (body) => body.includes('Page 3 of 6'), 'Left arrow advances in right-to-left mode');
      await browserSession.evaluate(`window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }))`);
      const rtlPreviousSwipe = await waitForReaderSwipe(browserSession, 'right', 'Right-to-left previous-page navigation');
      assert.deepEqual(rtlPreviousSwipe.panels.map((panel) => panel.role), ['current', 'incoming'], 'right-to-left previous stages the incoming spread to the right of the current spread');
      assert.equal(rtlPreviousSwipe.animationName, 'readerSwipeRevealRight', 'right-to-left previous shifts the track left to reveal the right spread');
      assert.ok(rtlPreviousSwipe.panels.filter((panel) => panel.pageGap !== null).every((panel) => Math.abs(panel.pageGap) <= 0.5), `right-to-left previous panels keep a zero gap between pages (${JSON.stringify(rtlPreviousSwipe.panels)})`);
      await waitForReaderIdle(browserSession, 'Right-arrow navigation');
      await waitForBody(browserSession, (body) => body.includes('Pages 1–2 of 6'), 'Right arrow returns to the previous right-to-left spread');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      await waitForBody(browserSession, (body) => body.includes('Page 3 of 6'), 'Standalone landscape page');
      await waitForReaderIdle(browserSession, 'Navigation to the standalone landscape page');
      const landscapePage = await browserSession.evaluate(`(() => {
        const image = document.querySelector('.readerImage');
        const bounds = image.getBoundingClientRect();
        const toolbarBottom = document.querySelector('.readerToolbar').getBoundingClientRect().bottom;
        return { index: Number(image.dataset.pageIndex), naturalRatio: image.naturalWidth / image.naturalHeight, renderedRatio: bounds.width / bounds.height, count: document.querySelectorAll('.readerImage').length, imageTop: bounds.top, imageBottom: bounds.bottom, toolbarBottom, viewportHeight: window.innerHeight, fitSolo: document.querySelector('.readerShell').classList.contains('readerFitSolo') };
      })()`);
      assert.equal(landscapePage.index, 2, 'the landscape page remains between the two portrait spreads');
      assert.equal(landscapePage.count, 1, 'a landscape page is not paired or clipped beside a portrait page');
      assert.ok(Math.abs(landscapePage.naturalRatio - landscapePage.renderedRatio) < 0.02, `landscape page keeps its full aspect ratio (${JSON.stringify(landscapePage)})`);
      assert.equal(landscapePage.fitSolo, true, `a standalone page in automatic spread mode uses height-fit layout (${JSON.stringify(landscapePage)})`);
      assert.ok(landscapePage.imageTop >= landscapePage.toolbarBottom - 1 && landscapePage.imageBottom <= landscapePage.viewportHeight + 1, `a standalone non-manhwa page fits below the toolbar and inside the viewport (${JSON.stringify(landscapePage)})`);
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      await waitForBody(browserSession, (body) => body.includes('Pages 4–5 of 6'), 'Double-page spread after a standalone page');
      await waitForReaderIdle(browserSession, 'Navigation from the standalone page to a spread');
      assert.deepEqual(await browserSession.evaluate('Array.from(document.querySelectorAll(".readerImage")).map((image) => Number(image.dataset.pageIndex))'), [4, 3], 'next navigation resumes with the aligned portrait pair in right-to-left reading order');
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=family-with-benefits-fixture` });
      await waitForBody(browserSession, (body) => body.includes('Family with Benefits') && body.includes('Page 1 of 6'), 'Family with Benefits opening page');
      await waitForReaderImages(browserSession, [0], 'Family with Benefits opening page');
      assert.deepEqual(await browserSession.evaluate('Array.from(document.querySelectorAll(".readerImage")).map((image) => Number(image.dataset.pageIndex))'), [0], 'a long following manhwa page is not paired with page 1');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      await waitForBody(browserSession, (body) => body.includes('Page 2 of 6'), 'Long manhwa page');
      await waitForReaderIdle(browserSession, 'Navigation to the long manhwa page');
      assert.equal(await browserSession.evaluate('Boolean(document.querySelector(".readerStack"))'), true, 'the long second manhwa page uses continuous scrolling');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      await waitForBody(browserSession, (body) => body.includes('Pages 3–4 of 6'), 'Next from the long second page');
      await waitForReaderIdle(browserSession, 'Navigation from the long page to the next spread');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      await waitForBody(browserSession, (body) => body.includes('Pages 5–6 of 6'), 'Next from page 3 advances instead of returning to page 1');
      assert.ok(!await browserSession.evaluate('document.body.innerText.includes("Pages 1–2 of 6")'), 'long-page navigation does not jump back to the opening spread');

      await browserSession.command('Emulation.setDeviceMetricsOverride', { width: 800, height: 600, deviceScaleFactor: 1, mobile: false });
      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 8, layout: 'auto' }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=scroll-resume-fixture&page=191` });
      await waitForBody(browserSession, (body) => body.includes('Page 191 of 191'), 'Resume directly at the final long page');
      let resumedLongPage = {};
      const resumedDeadline = Date.now() + 15000;
      while (Date.now() < resumedDeadline) {
        resumedLongPage = await browserSession.evaluate(`(() => {
        const image = document.querySelector('.readerStack .readerImage[data-page-index="190"]');
        const bounds = image?.getBoundingClientRect();
        return { scrollMode: Boolean(document.querySelector('.readerStack')), loaded: Boolean(image?.complete && image.naturalWidth > 0), visible: Boolean(bounds && bounds.top < innerHeight && bounds.bottom > 0), index: Number(image?.dataset.pageIndex), page: (document.querySelector('.readerPagePosition')?.textContent.trim() || '').replace(' · live preview', '') };
        })()`);
        if (resumedLongPage.scrollMode && resumedLongPage.loaded && resumedLongPage.visible) break;
        await new Promise((resolve) => setTimeout(resolve, 50));
      }
      assert.deepEqual(resumedLongPage, { scrollMode: true, loaded: true, visible: true, index: 190, page: 'Page 191 of 191' }, 'resuming a long page scrolls that page into view');
      assert.equal(await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page'))?.disabled`), true, 'the last long page has no next page to wrap to');
      await new Promise((resolve) => setTimeout(resolve, 500));
      const settledLongPage = await browserSession.evaluate('document.querySelector(".readerPagePosition")?.textContent.trim().replace(" · live preview", "")');
      assert.equal(settledLongPage, 'Page 191 of 191', 'late image loading does not shift the reading position to an early page');
      const beforeLongPageDown = await browserSession.evaluate('({ top: window.scrollY, page: document.querySelector(".readerPagePosition")?.textContent.trim() })');
      await browserSession.command('Input.dispatchKeyEvent', { type: 'keyDown', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
      await browserSession.command('Input.dispatchKeyEvent', { type: 'keyUp', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
      await new Promise((resolve) => setTimeout(resolve, 100));
      const afterLongPageDown = await browserSession.evaluate('({ top: window.scrollY, page: document.querySelector(".readerPagePosition")?.textContent.trim() })');
      assert.ok(afterLongPageDown.top > beforeLongPageDown.top, `PageDown scrolls inside the resumed long page (${JSON.stringify({ before: beforeLongPageDown, after: afterLongPageDown })})`);
      assert.equal(afterLongPageDown.page.replace(' · live preview', ''), 'Page 191 of 191', 'PageDown does not jump from the resumed final page to an early page');

      await browserSession.command('Emulation.setDeviceMetricsOverride', { width: 1920, height: 1080, deviceScaleFactor: 1, mobile: false });
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=scroll-resume-fixture&page=189` });
      await waitForBody(browserSession, (body) => body.includes('Pages 189–190 of 191'), 'Spread before entering the final long page');
      await waitForReaderImages(browserSession, [189, 188], 'Spread before the final long page');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      await waitForBody(browserSession, (body) => body.includes('Page 191 of 191'), 'Advance from pages 189–190 to the final long page');
      await waitForReaderIdle(browserSession, 'Transition from the final spread to continuous scrolling');
      let finalPageTransition = {};
      const finalPageTransitionDeadline = Date.now() + 15000;
      while (Date.now() < finalPageTransitionDeadline) {
        finalPageTransition = await browserSession.evaluate(`(() => {
          const image = document.querySelector('.readerStack .readerImage[data-page-index="190"]');
          const bounds = image?.getBoundingClientRect();
          return { scrollMode: Boolean(document.querySelector('.readerStack')), loaded: Boolean(image?.complete && image.naturalWidth > 0), visible: Boolean(bounds && bounds.top < innerHeight && bounds.bottom > 0), index: Number(image?.dataset.pageIndex), page: (document.querySelector('.readerPagePosition')?.textContent.trim() || '').replace(' · live preview', '') };
        })()`);
        if (finalPageTransition.scrollMode && finalPageTransition.loaded && finalPageTransition.visible) break;
        await new Promise((resolve) => setTimeout(resolve, 50));
      }
      assert.deepEqual(finalPageTransition, { scrollMode: true, loaded: true, visible: true, index: 190, page: 'Page 191 of 191' }, 'changing from the preceding spread to the final long page keeps page 191 in view');
      await new Promise((resolve) => setTimeout(resolve, 300));
      assert.equal(await browserSession.evaluate('document.querySelector(".readerPagePosition")?.textContent.trim().replace(" · live preview", "")'), 'Page 191 of 191', 'late image loading does not reset the final-page transition');
      const beforeTransitionPageDown = await browserSession.evaluate('({ top: window.scrollY, page: document.querySelector(".readerPagePosition")?.textContent.trim() })');
      await browserSession.command('Input.dispatchKeyEvent', { type: 'keyDown', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
      await browserSession.command('Input.dispatchKeyEvent', { type: 'keyUp', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
      await new Promise((resolve) => setTimeout(resolve, 100));
      const afterTransitionPageDown = await browserSession.evaluate('({ top: window.scrollY, page: document.querySelector(".readerPagePosition")?.textContent.trim() })');
      assert.ok(afterTransitionPageDown.top > beforeTransitionPageDown.top, `PageDown scrolls inside the newly entered long page (${JSON.stringify({ before: beforeTransitionPageDown, after: afterTransitionPageDown })})`);
      assert.equal(afterTransitionPageDown.page.replace(' · live preview', ''), 'Page 191 of 191', 'PageDown after entering page 191 does not jump to page 13 or another earlier page');

      await browserSession.command('Emulation.setDeviceMetricsOverride', { width: 1920, height: 1080, deviceScaleFactor: 1, mobile: false });
      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 0, layout: 'auto' }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=spread-loop-fixture&page=39` });
      await waitForBody(browserSession, (body) => body.includes('Pages 39–40 of 60'), 'Late-page spread before next-page navigation');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      const lateSpreadSwipe = await waitForReaderSwipe(browserSession, 'left', 'Right-to-left next spread navigation');
      assert.deepEqual(lateSpreadSwipe.panels.map((panel) => panel.role), ['incoming', 'current'], 'right-to-left next puts the incoming spread to the left of the current spread');
      assert.deepEqual(lateSpreadSwipe.panels.map((panel) => panel.pages), [[41, 40], [39, 38]], `the p41/p40 spread enters from the left of p39/p38 (${JSON.stringify(lateSpreadSwipe)})`);
      assert.ok(lateSpreadSwipe.panels.filter((panel) => panel.pageGap !== null).every((panel) => Math.abs(panel.pageGap) <= 0.5), `late-page swipe panels keep their page images touching (${JSON.stringify(lateSpreadSwipe.panels)})`);
      await waitForBody(browserSession, (body) => body.includes('Pages 41–42 of 60'), 'Next page after spread 39–40');
      await waitForReaderIdle(browserSession, 'Navigation after spread 39–40');
      assert.ok(!await browserSession.evaluate('document.body.innerText.includes("Pages 1–2 of 60")'), 'late spread navigation never loops back to page 1');
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=spread-loop-fixture&page=50` });
      await waitForBody(browserSession, (body) => body.includes('Pages 50–51 of 60'), 'Spread 50–51 before its next page');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      const page52Swipe = await waitForReaderSwipe(browserSession, 'left', 'Right-to-left next spread after pages 50–51');
      assert.deepEqual(page52Swipe.panels.map((panel) => panel.pages), [[52, 51], [50, 49]], `page 52's spread enters from the left of pages 50–51 (${JSON.stringify(page52Swipe)})`);
      assert.ok(page52Swipe.panels.filter((panel) => panel.pageGap !== null).every((panel) => Math.abs(panel.pageGap) <= 0.5), `the page 52 swipe does not introduce a center gap (${JSON.stringify(page52Swipe.panels)})`);
      assert.equal(page52Swipe.animationName, 'readerSwipeRevealLeft', 'page 52 enters from the left as the reader advances in RTL');
      await waitForBody(browserSession, (body) => body.includes('Pages 52–53 of 60'), 'Next spread after pages 50–51');
      await waitForReaderIdle(browserSession, 'Navigation after pages 50–51');
      const lateSpreadImages = await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerImage')).map((image) => {
        const pageIndex = Number(image.dataset.pageIndex);
        const source = image.currentSrc || image.src;
        const decodedSource = source.startsWith('data:') ? decodeURIComponent(source.slice(source.indexOf(',') + 1)) : '';
        const hue = pageIndex * 31 % 360;
        return { pageIndex, sourceMatchesPage: decodedSource.includes('hsl(' + hue + ' 55% 45%)') };
      })`);
      assert.deepEqual(lateSpreadImages, [{ pageIndex: 52, sourceMatchesPage: true }, { pageIndex: 51, sourceMatchesPage: true }], `pages 52–53 render their own archive entries in right-to-left order (${JSON.stringify(lateSpreadImages)})`);
      assert.ok(!await browserSession.evaluate('document.body.innerText.includes("Pages 1–2 of 60")'), 'next spread after pages 50–51 never loops back to page 1');

      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 0, layout: 'double-ltr', waitForAnimation: true }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=spread-loop-fixture&page=39` });
      await waitForBody(browserSession, (body) => body.includes('Pages 39–40 of 60'), 'Left-to-right spread before next-page navigation');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      const ltrSpreadSwipe = await waitForReaderSwipe(browserSession, 'right', 'Left-to-right next spread navigation');
      assert.deepEqual(ltrSpreadSwipe.panels.map((panel) => panel.role), ['current', 'incoming'], 'left-to-right next keeps the current spread left of the incoming spread');
      assert.ok(ltrSpreadSwipe.panels.every((panel) => panel.pages.length === 2 && Math.abs(panel.pageGap) <= 0.5), `left-to-right spread animation keeps both pairs touching at zero gap (${JSON.stringify(ltrSpreadSwipe.panels)})`);
      assert.equal(ltrSpreadSwipe.animationName, 'readerSwipeRevealRight', 'left-to-right next shifts the track left to reveal the incoming spread');
      await waitForBody(browserSession, (body) => body.includes('Pages 41–42 of 60'), 'Next left-to-right spread');
      await waitForReaderIdle(browserSession, 'Left-to-right spread animation');

      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 0, layout: 'auto', waitForAnimation: true }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=spread-loop-fixture&page=39` });
      await waitForBody(browserSession, (body) => body.includes('Pages 39–40 of 60'), 'Right-to-left slideshow hold test');
      assert.equal(await browserSession.evaluate('document.querySelector("input[aria-label=\\"Wait for swipe animation\\"]")?.checked'), true, 'the slideshow hold test has swipe waiting enabled');
      await browserSession.evaluate(`new Promise((resolve) => {
        const position = document.querySelector('.readerPagePosition');
        const positions = [];
        const observer = new MutationObserver(() => positions.push(position.textContent.trim()));
        observer.observe(position, { childList: true, characterData: true, subtree: true });
        let repeats = 0;
        const timer = setInterval(() => {
          window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true, repeat: true }));
          if (++repeats >= 90) {
            clearInterval(timer);
            observer.disconnect();
            window.__swipeHoldPositions = positions;
            resolve();
          }
        }, 30);
      })`);
      await waitForReaderIdle(browserSession, 'Swipe slideshow held-key navigation');
      const heldPositions = await browserSession.evaluate('window.__swipeHoldPositions.map((position) => Number(position.match(/^Pages (\\d+)/)?.[1])).filter(Number.isInteger)');
      assert.ok(heldPositions.length >= 2, `holding ArrowLeft advances through multiple spreads (${JSON.stringify(heldPositions)})`);
      assert.ok(heldPositions.every((page, index) => index === 0 || page === heldPositions[index - 1] + 2), `the checked animation does not skip spreads while ArrowLeft is held (${JSON.stringify(heldPositions)})`);

      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 8, layout: 'auto', waitForAnimation: false }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=spread-loop-fixture&page=39` });
      await waitForBody(browserSession, (body) => body.includes('Pages 39–40 of 60'), 'Reader with swipe waiting disabled');
      assert.equal(await browserSession.evaluate('document.querySelector("input[aria-label=\\"Wait for swipe animation\\"]")?.checked'), false, 'the disabled swipe setting loads from saved preferences');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      await waitForBody(browserSession, (body) => body.includes('Pages 41–42 of 60'), 'Fast navigation without swipe waiting');
      assert.equal(await browserSession.evaluate('Boolean(document.querySelector(".readerSwipeViewport"))'), false, 'disabling swipe waiting skips the rail animation');

      await browserSession.command('Emulation.setDeviceMetricsOverride', { width: 800, height: 600, deviceScaleFactor: 1, mobile: false });
      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 8, layout: 'single' }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=layout-fixture&page=2` });
      await waitForBody(browserSession, (body) => body.includes('Page 2 of 6'), 'Tall single-page reader before PageDown');
      await waitForReaderImages(browserSession, [1], 'Tall single-page reader before PageDown');
      const scrollBeforePageDown = await browserSession.evaluate(`(() => {
        const stage = document.querySelector('.readerStage');
        return {
          top: window.scrollY,
          max: document.documentElement.scrollHeight - window.innerHeight,
          stageTop: stage?.scrollTop || 0,
          stageMax: stage ? stage.scrollHeight - stage.clientHeight : 0,
          page: document.querySelector('.readerPagePosition')?.textContent.trim(),
        };
      })()`);
      assert.ok(scrollBeforePageDown.max > 0 || scrollBeforePageDown.stageMax > 0, `the tall single page can scroll (${JSON.stringify(scrollBeforePageDown)})`);
      await browserSession.command('Input.dispatchKeyEvent', { type: 'keyDown', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
      await browserSession.command('Input.dispatchKeyEvent', { type: 'keyUp', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
      await new Promise((resolve) => setTimeout(resolve, 100));
      const scrollAfterPageDown = await browserSession.evaluate(`(() => {
        const stage = document.querySelector('.readerStage');
        return {
          top: window.scrollY,
          stageTop: stage?.scrollTop || 0,
          page: document.querySelector('.readerPagePosition')?.textContent.trim(),
        };
      })()`);
      assert.ok(scrollAfterPageDown.top > scrollBeforePageDown.top || scrollAfterPageDown.stageTop > scrollBeforePageDown.stageTop, `PageDown scrolls the current image first (${JSON.stringify({ before: scrollBeforePageDown, after: scrollAfterPageDown })})`);
      assert.match(scrollAfterPageDown.page, /^Page 2 of 6/, 'PageDown does not advance while the current page still has scrollable content');
      await browserSession.evaluate(`(() => {
        const stage = document.querySelector('.readerStage');
        if (stage) stage.scrollTo(0, stage.scrollHeight);
        window.scrollTo(0, document.documentElement.scrollHeight);
      })()`);
      await new Promise((resolve) => setTimeout(resolve, 100));
      await browserSession.command('Input.dispatchKeyEvent', { type: 'keyDown', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
      await browserSession.command('Input.dispatchKeyEvent', { type: 'keyUp', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
      await waitForBody(browserSession, (body) => body.includes('Page 3 of 6'), 'PageDown advances after reaching the bottom of the current page');
      await browserSession.command('Emulation.setDeviceMetricsOverride', { width: 1880, height: 1080, deviceScaleFactor: 1, mobile: false });
      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 8, layout: 'auto' }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=layout-fixture&page=1` });
      await waitForBody(browserSession, (body) => body.includes('Pages 1–2 of 6'), 'Restore the mixed-aspect reader fixture');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      await waitForBody(browserSession, (body) => body.includes('Page 3 of 6'), 'Restore the standalone landscape page');
      await waitForReaderIdle(browserSession, 'Restoring the standalone landscape page');
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Next page')).click()`);
      await waitForBody(browserSession, (body) => body.includes('Pages 4–5 of 6'), 'Restore the aligned portrait spread');
      await browserSession.command('Emulation.setDeviceMetricsOverride', { width: 3199, height: 430, deviceScaleFactor: 1, mobile: false });
      await waitForBody(browserSession, (body) => body.includes('Pages 4–5 of 6'), 'Short landscape double-page spread');
      const shortSpreadFit = await browserSession.evaluate(`(() => {
        const shell = document.querySelector('.readerShell');
        const stage = document.querySelector('.readerStage');
        return {
          viewportHeight: window.innerHeight,
          shellHeight: shell.getBoundingClientRect().height,
          stageBottom: stage.getBoundingClientRect().bottom,
          stageClientHeight: stage.clientHeight,
          stageScrollHeight: stage.scrollHeight,
          imageBottoms: [...stage.querySelectorAll('.readerImage')].map((image) => image.getBoundingClientRect().bottom),
        };
      })()`);
      assert.equal(shortSpreadFit.shellHeight, shortSpreadFit.viewportHeight, `short landscape reader still fills the available window (${JSON.stringify(shortSpreadFit)})`);
      assert.ok(shortSpreadFit.stageBottom <= shortSpreadFit.viewportHeight + 1, `short landscape spread stays in the viewport (${JSON.stringify(shortSpreadFit)})`);
      assert.ok(shortSpreadFit.stageScrollHeight <= shortSpreadFit.stageClientHeight + 1, `short landscape spread does not require vertical scrolling (${JSON.stringify(shortSpreadFit)})`);
      assert.ok(shortSpreadFit.imageBottoms.every((bottom) => bottom <= shortSpreadFit.stageBottom + 1), `short landscape pages fit below the toolbar (${JSON.stringify(shortSpreadFit)})`);

      await browserSession.command('Emulation.setDeviceMetricsOverride', { width: 1880, height: 1080, deviceScaleFactor: 1, mobile: false });
      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 8, layout: 'double-rtl', waitForAnimation: false }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=navigation-fixture-2&page=3` });
      await waitForBody(browserSession, (body) => body.includes('Navigation Fixture Chapter 2') && body.includes('Page 3 of 3'), 'RTL chapter-boundary fixture at final page');
      await waitForBrowserValue(browserSession, 'document.querySelectorAll(".readerChapterControls button").length === 2 && document.querySelector(".readerChapterPosition")?.textContent.trim() === "2/7" && !document.querySelector(".readerPageControls button:first-child")?.disabled', (ready) => ready, 'RTL chapter neighbors and position');
      const rtlChapterPositions = await browserSession.evaluate(`(() => ({
        buttons: Object.fromEntries([...document.querySelectorAll('.readerChapterControls button')].map((button) => [button.textContent.trim(), button.getBoundingClientRect().left])),
        index: document.querySelector('.readerChapterPosition')?.getBoundingClientRect().toJSON(),
        label: document.querySelector('.readerChapterPosition')?.getAttribute('aria-label'),
      }))()`);
      assert.ok(rtlChapterPositions.buttons['Next chapter'] < rtlChapterPositions.buttons['Previous chapter'], `RTL chapter controls mirror the page controls (${JSON.stringify(rtlChapterPositions)})`);
      assert.equal(rtlChapterPositions.label, 'Chapter 2 of 7', 'RTL chapter index exposes a descriptive accessible label');
      assert.ok(rtlChapterPositions.buttons['Next chapter'] < rtlChapterPositions.index.left && rtlChapterPositions.index.right < rtlChapterPositions.buttons['Previous chapter'], `RTL chapter index sits between the chapter buttons (${JSON.stringify(rtlChapterPositions)})`);
      await browserSession.command('Input.dispatchKeyEvent', { type: 'keyDown', key: 'ArrowLeft', code: 'ArrowLeft', windowsVirtualKeyCode: 37, nativeVirtualKeyCode: 37 });
      await browserSession.command('Input.dispatchKeyEvent', { type: 'keyUp', key: 'ArrowLeft', code: 'ArrowLeft', windowsVirtualKeyCode: 37, nativeVirtualKeyCode: 37 });
      await waitForBody(browserSession, (body) => body.includes('Navigation Fixture Chapter 3') && body.includes('Pages 1–2 of 3'), 'RTL next-page shortcut crosses to the next chapter first page');

      await browserSession.evaluate(`localStorage.setItem('hakuneko:reader-preferences:v1', JSON.stringify({ pageWidth: 92, pageGap: 8, layout: 'double-ltr', waitForAnimation: false }))`);
      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&chapterId=navigation-fixture-3&page=1` });
      await waitForBody(browserSession, (body) => body.includes('Navigation Fixture Chapter 3') && body.includes('Pages 1–2 of 3'), 'LTR chapter-boundary fixture at first page');
      await waitForBrowserValue(browserSession, 'document.querySelectorAll(".readerChapterControls button").length === 2 && document.querySelector(".readerChapterPosition")?.textContent.trim() === "1/7"', (ready) => ready, 'LTR chapter neighbors and position');
      const ltrChapterPositions = await browserSession.evaluate(`(() => ({
        buttons: Object.fromEntries([...document.querySelectorAll('.readerChapterControls button')].map((button) => [button.textContent.trim(), button.getBoundingClientRect().left])),
        index: document.querySelector('.readerChapterPosition')?.getBoundingClientRect().toJSON(),
      }))()`);
      assert.ok(ltrChapterPositions.buttons['Previous chapter'] < ltrChapterPositions.buttons['Next chapter'], `LTR chapter controls keep previous then next positions (${JSON.stringify(ltrChapterPositions)})`);
      assert.ok(ltrChapterPositions.buttons['Previous chapter'] < ltrChapterPositions.index.left && ltrChapterPositions.index.right < ltrChapterPositions.buttons['Next chapter'], `LTR chapter index sits between the chapter buttons (${JSON.stringify(ltrChapterPositions)})`);
      await browserSession.evaluate(`Array.from(document.querySelectorAll('.readerPageControls button')).find((button) => button.textContent.includes('Previous page')).click()`);
      await waitForBody(browserSession, (body) => body.includes('Navigation Fixture Chapter 2') && body.includes('Page 3 of 3'), 'previous-page button crosses to the previous chapter last page');

      process.stdout.write(`${browser.name} headless overview, settings, queue search/retry, manga filters/batch queue, live preview, reader controls, and disk usage checks passed.\n`);
    } finally {
      browserSession.socket.close();
      if (browserSession.process.exitCode === null) {
        browserSession.process.kill('SIGTERM');
        await new Promise((resolve) => browserSession.process.once('exit', resolve));
      }
    }
  }
} finally {
  if (server && server.exitCode === null) {
    server.kill('SIGTERM');
    await new Promise((resolve) => server.once('exit', resolve));
  }
  await rm(temporary, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
}
