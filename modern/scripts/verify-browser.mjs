import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import { mkdtemp, mkdir, readFile, rm, stat } from 'node:fs/promises';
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
  await mkdir(downloadDir);

  const env = {
    ...process.env,
    HAKUNEKO_ADDR: `127.0.0.1:${port}`,
    HAKUNEKO_DATA_DIR: dataDir,
    HAKUNEKO_DOWNLOAD_DIR: downloadDir,
    HAKUNEKO_LEGACY_BOOKMARKS: path.join(temporary, 'no-legacy-bookmarks.json'),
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
  assert.equal(completed.scan.total, 0);

  if (browser.firefox) {
    const dashboardScreenshot = path.join(temporary, 'dashboard.png');
    const settingsScreenshot = path.join(temporary, 'settings.png');
    const dashboardProfile = path.join(temporary, 'firefox-dashboard-profile');
    const settingsProfile = path.join(temporary, 'firefox-settings-profile');
    await mkdir(dashboardProfile);
    await mkdir(settingsProfile);
    firefoxScreenshot(browser, `${url}/`, dashboardScreenshot, dashboardProfile);
    firefoxScreenshot(browser, `${url}/settings.html`, settingsScreenshot, settingsProfile);
    assert.ok((await stat(dashboardScreenshot)).size > 1000, 'Firefox rendered a non-empty dashboard screenshot');
    assert.ok((await stat(settingsScreenshot)).size > 1000, 'Firefox rendered a non-empty settings screenshot');
    process.stdout.write('Firefox headless dashboard and settings renders passed.\n');
  } else {
    const browserSession = await startChromium(browser, path.join(temporary, 'chrome-profile'));
    try {
      await browserSession.command('Page.navigate', { url: `${url}/` });
      const dashboard = await waitForBody(browserSession, (body) => body.includes('English and Indonesian chapters'), 'Dashboard');
      assert.match(dashboard, /Overview/, 'dashboard heading is rendered');
      assert.match(dashboard, /Scan bookmarks now/, 'manual scan control is rendered');
      assert.match(dashboard, /complete/, 'startup scan status is rendered');

      await browserSession.command('Page.navigate', { url: `${url}/settings.html` });
      const settings = await waitForBody(browserSession, (body) => body.includes('SCANNER STATUS'), 'Settings');
      assert.match(settings, /English and Indonesian chapters/, 'settings explains the supported languages');
      process.stdout.write(`${browser.name} headless dashboard and settings checks passed; startup scan completed.\n`);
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
