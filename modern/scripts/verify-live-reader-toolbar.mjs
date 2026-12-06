import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';

const baseURL = process.env.HAKUNEKO_VERIFY_URL || 'http://127.0.0.1:4077';
const browserNames = ['google-chrome', 'google-chrome-stable', 'chromium', 'chromium-browser'];
const browserPath = browserNames
  .map((name) => spawnSync('which', [name], { encoding: 'utf8' }))
  .find((result) => result.status === 0 && result.stdout.trim())?.stdout.trim();
assert.ok(browserPath, 'No headless Chrome or Chromium executable is available.');

const profile = await mkdtemp(path.join(os.tmpdir(), 'hakuneko-live-reader-'));
const chrome = spawn(browserPath, [
  '--headless', '--disable-gpu', '--no-sandbox', '--disable-dev-shm-usage',
  '--remote-allow-origins=*', '--remote-debugging-port=0', `--user-data-dir=${profile}`, 'about:blank',
], { stdio: ['ignore', 'ignore', 'pipe'] });
let chromeLog = '';
chrome.stderr.on('data', (chunk) => { chromeLog += chunk.toString(); });

let socket;
try {
  const deadline = Date.now() + 15000;
  let port = 0;
  while (Date.now() < deadline) {
    try {
      port = Number((await readFile(path.join(profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0]);
      if (port > 0) break;
    } catch {}
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  assert.ok(port, `Chrome DevTools did not start. ${chromeLog}`);

  const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  const target = targets.find((item) => item.type === 'page');
  assert.ok(target?.webSocketDebuggerUrl, 'Chrome did not expose a page target.');
  socket = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    const timeout = setTimeout(() => reject(new Error('Timed out connecting to Chrome DevTools.')), 10000);
    socket.addEventListener('open', () => { clearTimeout(timeout); resolve(); }, { once: true });
    socket.addEventListener('error', () => { clearTimeout(timeout); reject(new Error('Could not connect to Chrome DevTools.')); }, { once: true });
  });

  let nextID = 0;
  const pending = new Map();
  socket.addEventListener('message', (event) => {
    const message = JSON.parse(event.data.toString());
    if (!message.id) return;
    const request = pending.get(message.id);
    if (!request) return;
    pending.delete(message.id);
    message.error ? request.reject(new Error(message.error.message)) : request.resolve(message.result);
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

  await command('Page.enable');
  await command('Runtime.enable');
  await command('Emulation.setDeviceMetricsOverride', { width: 3199, height: 430, deviceScaleFactor: 1, mobile: false });
  let readerURL;
  if (process.env.HAKUNEKO_READER_CSS_DIR) {
    const cssDir = process.env.HAKUNEKO_READER_CSS_DIR;
    const [appCSS, toolbarCSS] = await Promise.all([
      readFile(path.join(cssDir, 'app.css'), 'utf8'),
      readFile(path.join(cssDir, 'reader-toolbar-hotfix.css'), 'utf8'),
    ]);
    const fixturePath = path.join(profile, 'reader-toolbar-fixture.html');
    const fixture = `<!doctype html><html><head><meta charset="utf-8"><style>html,body{margin:0;min-height:100%;}*{box-sizing:border-box}</style><style>${appCSS}</style><style>${toolbarCSS}</style></head><body><main class="readerShell"><header class="readerToolbar"><div class="readerToolbarPrimary"><a class="quietButton actionLink">← Chapters</a><div class="readerTitle"><strong>XES FANTASIA ~Excess Fantasia ver1.0~ (decensored)</strong></div><div class="readerControls readerChapterControls"><button class="quietButton">Previous chapter</button><button class="quietButton">Next chapter</button></div></div><div class="readerToolbarSecondary"><div class="readerControls readerPageControls"><button class="quietButton">Previous page</button><button class="quietButton">Next page</button><span class="readerPagePosition">Pages 1–2 of 142</span><button class="quietButton" aria-label="Decrease page size">−</button><span class="readerControlValue">92%</span><button class="quietButton" aria-label="Increase page size">+</button><button class="quietButton" aria-label="Decrease page spacing">Gap −</button><span class="readerControlValue" aria-label="Page spacing">Gap 8px</span><button class="quietButton" aria-label="Increase page spacing">Gap +</button><label class="readerLayoutControl">Layout<select aria-label="Reader page layout"><option>Automatic</option></select></label></div></div></header><section class="readerStage"></section></main></body></html>`;
    await writeFile(fixturePath, fixture);
    readerURL = `file://${fixturePath}`;
  } else {
    const url = new URL('/reader.html?connector=toolbar-fixture&mangaId=toolbar-fixture&chapterId=not-found', baseURL);
    const pageResponse = await fetch(url);
    assert.equal(pageResponse.status, 200, `Reader page unavailable at ${url}`);
    readerURL = url.toString();
  }
  await command('Page.navigate', { url: readerURL });

  let metrics;
  const pageDeadline = Date.now() + 15000;
  while (Date.now() < pageDeadline) {
    metrics = await evaluate(`(() => {
      const toolbar = document.querySelector('.readerToolbar');
      const pageControls = document.querySelector('.readerPageControls');
      if (!toolbar || !pageControls || !pageControls.querySelector('select') || document.readyState !== 'complete') return null;
      const children = [...toolbar.children, ...pageControls.children].filter((element) => getComputedStyle(element).display !== 'none');
      const boxes = children.map((element) => {
        const rect = element.getBoundingClientRect();
        return { top: rect.top, bottom: rect.bottom };
      }).sort((left, right) => left.top - right.top);
      const rows = [];
      for (const box of boxes) {
        const row = rows.at(-1);
        if (!row || box.top > row.bottom + 2) rows.push({ top: box.top, bottom: box.bottom });
        else row.bottom = Math.max(row.bottom, box.bottom);
      }
      const controlBoxes = [...pageControls.children].map((element) => element.getBoundingClientRect());
      const controlCenters = controlBoxes.map((rect) => rect.top + rect.height / 2);
      const controlRows = controlCenters.reduce((rows, center) => rows.some((existing) => Math.abs(existing - center) <= 2) ? rows : [...rows, center], []);
      const back = document.querySelector('.readerToolbarPrimary .actionLink').getBoundingClientRect();
      const chapterButton = document.querySelector('.readerChapterControls button').getBoundingClientRect();
      const layoutSelect = document.querySelector('.readerLayoutControl select').getBoundingClientRect();
      const nextPage = [...pageControls.querySelectorAll('button')].find((button) => button.textContent.includes('Next page')).getBoundingClientRect();
      const pagePosition = document.querySelector('.readerPagePosition').getBoundingClientRect();
      return {
        rows: rows.length,
        height: toolbar.getBoundingClientRect().height,
        controlRows: controlRows.length,
        controlHeight: pageControls.getBoundingClientRect().height,
        itemCenterRange: Math.max(...controlCenters) - Math.min(...controlCenters),
        pageOverflow: pageControls.scrollWidth - pageControls.clientWidth,
        controlHeights: [back.height, chapterButton.height, layoutSelect.height],
        nextPageRight: nextPage.right,
        pagePositionLeft: pagePosition.left,
      };
    })()`);
    if (metrics?.rows) break;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  assert.equal(metrics?.rows, 2, `Reader toolbar did not fit two rows: ${JSON.stringify(metrics)}`);
  assert.equal(metrics?.controlRows, 1, `Reader page controls wrapped onto more than one row: ${JSON.stringify(metrics)}`);
  assert.ok(metrics.height <= 100, `Reader toolbar was taller than two compact rows: ${JSON.stringify(metrics)}`);
  assert.ok(metrics.controlHeight <= 40, `Reader page controls were taller than one compact row: ${JSON.stringify(metrics)}`);
  assert.ok(metrics.itemCenterRange <= 4, `Reader page controls did not align on one line: ${JSON.stringify(metrics)}`);
  assert.ok(Math.max(...metrics.controlHeights) - Math.min(...metrics.controlHeights) <= 1, `Reader buttons and dropdown heights differ: ${JSON.stringify(metrics)}`);
  assert.ok(metrics.pagePositionLeft >= metrics.nextPageRight - 1, `Reader page counter does not follow Next page: ${JSON.stringify(metrics)}`);
  assert.ok(metrics.pageOverflow <= 1, `Reader controls unexpectedly overflow the wide viewport: ${JSON.stringify(metrics)}`);
  console.log(`Live reader toolbar passed at 3199×430: ${JSON.stringify(metrics)}`);
} finally {
  socket?.close();
  if (chrome.exitCode === null) {
    await new Promise((resolve) => {
      chrome.once('close', resolve);
      chrome.kill('SIGTERM');
    });
  }
  await rm(profile, { recursive: true, force: true });
}
