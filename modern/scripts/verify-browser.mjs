import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import { mkdtemp, mkdir, readFile, rm, stat, writeFile } from 'node:fs/promises';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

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

function singleFileZip(name, data) {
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

  const central = Buffer.alloc(46 + filename.length);
  central.writeUInt32LE(0x02014b50, 0);
  central.writeUInt16LE(20, 4);
  central.writeUInt16LE(20, 6);
  central.writeUInt32LE(checksum, 16);
  central.writeUInt32LE(data.length, 20);
  central.writeUInt32LE(data.length, 24);
  central.writeUInt16LE(filename.length, 28);
  filename.copy(central, 46);

  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(1, 8);
  end.writeUInt16LE(1, 10);
  end.writeUInt32LE(central.length, 12);
  end.writeUInt32LE(local.length + data.length, 16);
  return Buffer.concat([local, data, central, end]);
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
  const onePixelPNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/p4sAAAAASUVORK5CYII=', 'base64');
  await writeFile(path.join(mangaDirectory, 'Chapter 1.cbz'), singleFileZip('0001.png', onePixelPNG));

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

      await browserSession.command('Page.addScriptToEvaluateOnNewDocument', { source: `(() => {
        const originalFetch = window.fetch.bind(window);
        window.fetch = async (...args) => {
          const response = await originalFetch(...args);
          if (!String(args[0]).includes('/api/status')) return response;
          const status = await response.clone().json();
          status.connectorOutcomes = [
            { connector: 'fixture', outcome: 'error', category: '404', count: 2, lastAt: '2026-12-05T01:00:00Z' },
            { connector: 'fixture', outcome: 'ok', category: 'OK', count: 3, lastAt: '2026-12-05T01:05:00Z' },
          ];
          return new Response(JSON.stringify(status), { status: response.status, headers: { 'Content-Type': 'application/json' } });
        };
      })();` });
      await browserSession.command('Page.navigate', { url: `${url}/bookmarks.html` });
      const bookmarks = await waitForBody(browserSession, (body) => body.includes('Manga Alpha'), 'Bookmarks');
      assert.match(bookmarks, /Manga Alpha/, 'bookmark title is rendered as a manga link');
      const markers = await browserSession.evaluate(`Array.from(document.querySelectorAll('.connectorHealthMarker')).map((item) => ({text: item.textContent.trim(), title: item.title}))`);
      assert.equal(markers.length, 2, 'connector error and OK indicators are rendered in the library');
      assert.match(markers.find((item) => item.text === '!')?.title || '', /x2 404/);
      assert.match(markers.find((item) => item.text === '✓')?.title || '', /x3 OK/);

      await browserSession.command('Page.navigate', { url: `${url}/manga.html?connector=fixture&mangaId=alpha` });
      const manga = await waitForBody(browserSession, (body) => body.includes('Chapter 1'), 'Manga chapter list');
      assert.match(manga, /Downloaded/, 'downloaded chapters appear in the manga list');
      assert.match(manga, /Read/, 'downloaded chapters have a reader link');

      await browserSession.command('Page.navigate', { url: `${url}/reader.html?connector=fixture&mangaId=alpha&titleKey=chapter%201%20lang%20en` });
      const reader = await waitForBody(browserSession, (body) => body.includes('Page 1 of 1'), 'Manga reader');
      assert.match(reader, /Chapter 1/, 'reader shows the selected chapter title');
      let imageWidth = 0;
      const imageDeadline = Date.now() + 5000;
      while (!imageWidth && Date.now() < imageDeadline) {
        imageWidth = await browserSession.evaluate('document.querySelector(".readerImage")?.naturalWidth || 0');
        if (!imageWidth) await new Promise((resolve) => setTimeout(resolve, 50));
      }
      assert.equal(imageWidth, 1, 'reader loads the page image from the local CBZ archive');
      process.stdout.write(`${browser.name} headless dashboard, library health, chapter list, and CBZ reader checks passed.\n`);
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
  await rm(temporary, { recursive: true, force: true });
}
