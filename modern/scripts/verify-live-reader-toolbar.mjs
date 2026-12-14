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
      readFile(path.join(cssDir, 'reader-toolbar-hotfix.css'), 'utf8').catch((error) => {
        if (error.code === 'ENOENT') return '';
        throw error;
      }),
    ]);
    const fixturePath = path.join(profile, 'reader-toolbar-fixture.html');
    const fixture = `<!doctype html><html><head><meta charset="utf-8"><style>html,body{margin:0;min-height:100%;}*{box-sizing:border-box}</style><style>${appCSS}</style><style>${toolbarCSS}</style></head><body><main class="readerShell readerFitSpread"><header class="readerToolbar"><div class="readerToolbarPrimary"><a class="quietButton actionLink">← Chapters</a><div class="readerTitle"><strong>XES FANTASIA ~Excess Fantasia ver1.0~ (decensored)</strong></div><div class="readerControls readerChapterControls"><button class="quietButton">Previous chapter</button><button class="quietButton">Next chapter</button></div></div><div class="readerToolbarSecondary"><div class="readerControls readerPageControls"><button class="quietButton">Previous page</button><button class="quietButton">Next page</button><span class="readerPagePosition">Pages 1–2 of 142</span><button class="quietButton" aria-label="Decrease page size">−</button><span class="readerControlValue">92%</span><button class="quietButton" aria-label="Increase page size">+</button><button class="quietButton" aria-label="Decrease page spacing">Gap −</button><span class="readerControlValue" aria-label="Page spacing">Gap 0px</span><button class="quietButton" aria-label="Increase page spacing">Gap +</button><label class="readerLayoutControl">Layout<select aria-label="Reader page layout"><option>Automatic</option></select></label></div></div></header><section id="zero-gap-spread" class="readerStage readerSpread" style="--reader-width:92%;--reader-gap:0px"><div class="readerImage" style="height:1000px;background:#d34"></div><div class="readerImage" style="height:1000px;background:#38c"></div></section></main></body></html>`;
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

  const delayBefore = await evaluate(`(() => {
    const enabled = document.querySelector('input[aria-label="Auto next page"]');
    const delay = document.querySelector('input[aria-label="Auto-next delay in milliseconds"]');
    return { autoNext: enabled?.checked, disabled: delay?.disabled, value: delay?.value };
  })()`);
  assert.equal(delayBefore.autoNext, false, `Auto-next starts off in a fresh browser profile: ${JSON.stringify(delayBefore)}`);
  assert.equal(delayBefore.disabled, false, `Auto-next delay remains enabled while auto-next is off: ${JSON.stringify(delayBefore)}`);
  await evaluate(`(() => {
    const delay = document.querySelector('input[aria-label="Auto-next delay in milliseconds"]');
    delay.focus();
    delay.select();
  })()`);
  await command('Input.insertText', { text: '1700' });
  await command('Input.dispatchKeyEvent', { type: 'keyDown', key: 'Tab', code: 'Tab', windowsVirtualKeyCode: 9, nativeVirtualKeyCode: 9 });
  await command('Input.dispatchKeyEvent', { type: 'keyUp', key: 'Tab', code: 'Tab', windowsVirtualKeyCode: 9, nativeVirtualKeyCode: 9 });
  const delayAfter = await evaluate(`(() => ({
    autoNext: document.querySelector('input[aria-label="Auto next page"]')?.checked,
    disabled: document.querySelector('input[aria-label="Auto-next delay in milliseconds"]')?.disabled,
    value: document.querySelector('input[aria-label="Auto-next delay in milliseconds"]')?.value,
    saved: JSON.parse(localStorage.getItem('hakuneko:reader-preferences:v1') || '{}').autoNextDelayMs,
  }))()`);
  assert.equal(delayAfter.autoNext, false, `Editing delay does not turn auto-next on: ${JSON.stringify(delayAfter)}`);
  assert.equal(delayAfter.disabled, false, `Delay remains enabled after editing while auto-next is off: ${JSON.stringify(delayAfter)}`);
  assert.equal(delayAfter.value, '1700', `Delay accepts normal keyboard input while auto-next is off: ${JSON.stringify(delayAfter)}`);
  assert.equal(delayAfter.saved, 1700, `Delay persists after editing while auto-next is off: ${JSON.stringify(delayAfter)}`);
  console.log(`Live auto-next delay editing passed while off: ${JSON.stringify(delayAfter)}`);

  const spreadMetrics = await evaluate(`(async () => {
    document.querySelector('#zero-gap-spread')?.remove();
    const host = document.createElement('main');
    host.className = 'readerShell readerFitSpread';
    host.style.cssText = 'height:240px;width:3000px;position:fixed;top:0;left:0;visibility:hidden;pointer-events:none';
    const toolbar = document.createElement('header');
    toolbar.className = 'readerToolbar';
    toolbar.style.cssText = 'height:40px;flex:0 0 40px';
    const spread = document.createElement('section');
    spread.id = 'zero-gap-visual-test';
    spread.className = 'readerStage readerSpread';
    spread.style.cssText = '--reader-width:92%;--reader-gap:0px;flex:1 1 auto;min-height:0';
    for (const color of ['#d34', '#38c']) {
      const page = document.createElement('img');
      page.className = 'readerImage';
      page.src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="500" height="720"><rect width="100%" height="100%" fill="' + color + '"/></svg>');
      spread.append(page);
    }
    host.append(toolbar, spread);
    document.body.append(host);
    const images = [...spread.querySelectorAll('.readerImage')];
    await Promise.all(images.map((image) => image.decode()));
    const visibleGap = () => {
      const painted = images.map((image) => {
        const bounds = image.getBoundingClientRect();
        const width = Math.min(bounds.width, bounds.height * image.naturalWidth / image.naturalHeight);
        const left = bounds.left + (bounds.width - width) / 2;
        return { left, right: left + width, top: bounds.top, bottom: bounds.bottom };
      }).sort((left, right) => left.left - right.left);
      return {
        gap: Math.round((painted[1].left - painted[0].right) * 100) / 100,
        top: Math.min(...painted.map((page) => page.top)),
        bottom: Math.max(...painted.map((page) => page.bottom)),
      };
    };
    spread.style.setProperty('--reader-gap', '8px');
    const positiveGap = visibleGap().gap;
    spread.style.setProperty('--reader-gap', '0px');
    const zeroGap = visibleGap();
    const pageBoxes = images.map((image) => image.getBoundingClientRect()).sort((left, right) => left.left - right.left);
    const bounds = spread.getBoundingClientRect();
    const styles = getComputedStyle(spread);
    return {
      display: styles.display,
      columnGap: styles.columnGap,
      pageGap: zeroGap.gap,
      positiveGap,
      boxGap: Math.round((pageBoxes[1].left - pageBoxes[0].right) * 100) / 100,
      stageHeight: spread.clientHeight,
      stageScrollHeight: spread.scrollHeight,
      pageTop: zeroGap.top,
      pageBottom: zeroGap.bottom,
      stageTop: bounds.top,
      stageBottom: bounds.bottom,
    };
  })()`);
  assert.equal(spreadMetrics.display, 'flex', `Reader spread keeps the two pages adjacent in a natural-size layout: ${JSON.stringify(spreadMetrics)}`);
  assert.equal(spreadMetrics.columnGap, '0px', `zero page-gap preference produces zero CSS column gap: ${JSON.stringify(spreadMetrics)}`);
  assert.ok(Math.abs(spreadMetrics.pageGap) <= 0.5, `zero page-gap preference leaves no visible gap between page images: ${JSON.stringify(spreadMetrics)}`);
  assert.ok(Math.abs(spreadMetrics.positiveGap - 8) <= 0.5, `positive page-gap preference leaves the requested visible gap: ${JSON.stringify(spreadMetrics)}`);
  assert.ok(spreadMetrics.stageScrollHeight <= spreadMetrics.stageHeight + 1, `a portrait spread does not create a vertical scrollbar: ${JSON.stringify(spreadMetrics)}`);
  assert.ok(spreadMetrics.pageTop >= spreadMetrics.stageTop && spreadMetrics.pageBottom <= spreadMetrics.stageBottom, `both portrait pages fit the available reader height: ${JSON.stringify(spreadMetrics)}`);
  console.log(`Reader zero-gap spread passed: ${JSON.stringify(spreadMetrics)}`);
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
