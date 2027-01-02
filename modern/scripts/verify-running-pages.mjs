import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { mkdtemp, mkdir, readFile, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';

const baseURL = process.env.HAKUNEKO_URL || 'http://127.0.0.1:4077';
const readerURL = process.env.HAKUNEKO_READER_URL || '';
const requestedMangaURL = process.env.HAKUNEKO_MANGA_URL?.trim() || '';
const requestedMangaView = process.env.HAKUNEKO_MANGA_VIEW?.trim() || 'table';
const expectedFailedChapterCountText = process.env.HAKUNEKO_EXPECT_FAILED_CHAPTERS?.trim() || '';
const expectedFailedChapterCount = expectedFailedChapterCountText ? Number(expectedFailedChapterCountText) : null;
if (expectedFailedChapterCount !== null && (!Number.isInteger(expectedFailedChapterCount) || expectedFailedChapterCount < 0)) {
  throw new Error('HAKUNEKO_EXPECT_FAILED_CHAPTERS must be a non-negative integer');
}
const requestedBookmarkQuery = process.env.HAKUNEKO_BOOKMARK_QUERY?.trim() || '';
const requestedCatalogQuery = process.env.HAKUNEKO_CATALOG_QUERY?.trim() || '';
const expectedCatalogSources = (process.env.HAKUNEKO_CATALOG_EXPECT_SOURCES || '')
  .split(',')
  .map((source) => source.trim())
  .filter(Boolean);
const verifyChapterCoverImages = process.env.HAKUNEKO_VERIFY_CHAPTER_COVER_IMAGES === '1';
const requestedBookmarkTitle = process.env.HAKUNEKO_BOOKMARK_EXPECT_TITLE?.trim() || requestedBookmarkQuery;
const expectedBookmarkConnectors = (process.env.HAKUNEKO_BOOKMARK_EXPECT_CONNECTORS || '')
  .split(',')
  .map((connector) => connector.trim())
  .filter(Boolean);
let mangaRoute = '';
if (requestedMangaURL) {
  const candidate = new URL(requestedMangaURL, baseURL);
  if (candidate.origin !== new URL(baseURL).origin || candidate.pathname !== '/manga.html') {
    throw new Error('HAKUNEKO_MANGA_URL must be a same-origin /manga.html URL');
  }
  if (!['table', 'covers'].includes(requestedMangaView)) {
    throw new Error('HAKUNEKO_MANGA_VIEW must be table or covers');
  }
  mangaRoute = candidate.toString();
}
const readerStartPage = Number(process.env.HAKUNEKO_READER_START_PAGE || 0);
const auditAllPriorPages = process.env.HAKUNEKO_READER_AUDIT_ALL_PRIOR === '1';
const temporary = await mkdtemp(path.join(os.tmpdir(), 'hakuneko-live-pages-'));
let browserProcess;
let socket;
let browserLog = '';
let activePageLabel = '';
let missingCoverMangaId = '';
let missingCoverHTTPStatus = null;

async function chromiumPath() {
  for (const name of ['chromium', 'chromium-browser', 'google-chrome', 'google-chrome-stable']) {
    const result = spawnSync('which', [name], { encoding: 'utf8' });
    if (result.status !== 0 || !result.stdout.trim()) continue;
    const binary = result.stdout.trim();
    const probeProfile = path.join(temporary, `${name}-probe-profile`);
    await mkdir(probeProfile);
    const probe = spawnSync(binary, [
      '--headless', '--no-sandbox', '--disable-gpu', `--user-data-dir=${probeProfile}`, '--dump-dom', 'about:blank',
    ], { encoding: 'utf8', timeout: 10000, maxBuffer: 1024 * 1024 });
    if (probe.status === 0 && probe.stdout.includes('<html')) return binary;
  }
  throw new Error('No Chromium or Chrome executable is available for live-page verification.');
}

async function waitUntil(read, predicate, label, timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs;
  let value;
  while (Date.now() < deadline) {
    value = await read();
    if (predicate(value)) return value;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw new Error(`${label} did not become ready before timeout; last=${JSON.stringify(value)}`);
}

try {
  const statusResponse = await fetch(new URL('/api/status', baseURL), { signal: AbortSignal.timeout(10000) });
  assert.equal(statusResponse.status, 200, 'running app status endpoint returns HTTP 200');
  const bookmarksResponse = await fetch(new URL('/api/bookmarks?page=1&limit=1', baseURL), { signal: AbortSignal.timeout(10000) });
  assert.equal(bookmarksResponse.status, 200, 'running app bookmark endpoint returns HTTP 200');

  const profile = path.join(temporary, 'profile');
  await mkdir(profile);
  browserProcess = spawn(await chromiumPath(), [
    '--headless', '--no-sandbox', '--disable-gpu', '--disable-dev-shm-usage',
    '--disable-extensions', '--no-first-run', '--no-default-browser-check',
    '--remote-allow-origins=*', '--remote-debugging-port=0',
    `--user-data-dir=${profile}`, 'about:blank',
  ], { stdio: ['ignore', 'ignore', 'pipe'] });
  browserProcess.stderr.on('data', (chunk) => { browserLog += chunk.toString(); });

  const portFile = path.join(profile, 'DevToolsActivePort');
  const portText = await waitUntil(async () => {
    if (browserProcess.exitCode !== null) throw new Error(`Headless browser exited during startup (${browserProcess.exitCode}). ${browserLog}`);
    try { return (await readFile(portFile, 'utf8')).split('\n')[0]; } catch { return ''; }
  }, (value) => Number(value) > 0, 'headless browser startup');
  const port = Number(portText.trim());
  const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  const target = targets.find((item) => item.type === 'page');
  assert.ok(target?.webSocketDebuggerUrl, 'headless browser exposes a page target');
  socket = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('Timed out connecting to Chromium DevTools.')), 10000);
    socket.addEventListener('open', () => { clearTimeout(timer); resolve(); }, { once: true });
    socket.addEventListener('error', () => { clearTimeout(timer); reject(new Error('Could not connect to Chromium DevTools.')); }, { once: true });
  });

  let nextID = 0;
  const pending = new Map();
  const errors = [];
  const requestOwners = new Map();
  const completedPaths = new Set();
  socket.addEventListener('message', (event) => {
    const message = JSON.parse(event.data.toString());
    if (!message.id) {
      if (message.method === 'Network.responseReceived') {
        try {
          const responseURL = new URL(message.params.response.url);
          if (responseURL.pathname === '/api/manga/cover' && responseURL.searchParams.get('mangaId') === missingCoverMangaId) {
            missingCoverHTTPStatus = message.params.response.status;
          }
        } catch {}
      }
      if (message.method === 'Network.requestWillBeSent') {
        try {
          requestOwners.set(message.params.requestId, {
            label: activePageLabel,
            path: new URL(message.params.request.url).pathname,
          });
        } catch {}
      }
      if (message.method === 'Network.loadingFinished') {
        const owner = requestOwners.get(message.params.requestId);
        if (owner?.label === activePageLabel) completedPaths.add(owner.path);
        requestOwners.delete(message.params.requestId);
      }
      if (message.method === 'Runtime.exceptionThrown') {
        const details = message.params.exceptionDetails;
        const description = details.exception?.description || details.exception?.value || details.text || 'JavaScript exception';
        const location = details.url ? ` at ${details.url}:${details.lineNumber ?? 0}:${details.columnNumber ?? 0}` : '';
        errors.push({ label: activePageLabel, message: `${description}${location}`.slice(0, 1000) });
      }
      if (message.method === 'Runtime.consoleAPICalled' && message.params.type === 'error') {
        errors.push({ label: activePageLabel, message: message.params.args.map((arg) => arg.value ?? arg.description ?? '').filter(Boolean).join(' ').slice(0, 400) || 'console.error' });
      }
      if (message.method === 'Network.loadingFailed') {
        const owner = requestOwners.get(message.params.requestId);
        if (owner?.label === activePageLabel) completedPaths.add(owner.path);
        requestOwners.delete(message.params.requestId);
        errors.push({ label: activePageLabel, message: `request failed: ${message.params.errorText}` });
      }
      return;
    }
    const waiting = pending.get(message.id);
    if (!waiting) return;
    pending.delete(message.id);
    if (message.error) waiting.reject(new Error(message.error.message));
    else waiting.resolve(message.result);
  });
  const command = (method, params = {}) => new Promise((resolve, reject) => {
    const id = ++nextID;
    pending.set(id, { resolve, reject });
    socket.send(JSON.stringify({ id, method, params }));
  });
  const evaluate = async (expression) => {
    const result = await command('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
    if (result.exceptionDetails) throw new Error(result.exceptionDetails.text);
    return result.result?.value;
  };

  await command('Network.enable');
  await command('Runtime.enable');
  await command('Page.enable');
  if (readerURL) {
    await command('Emulation.setDeviceMetricsOverride', { width: 1920, height: 1080, deviceScaleFactor: 1, mobile: false });
    await command('Page.addScriptToEvaluateOnNewDocument', {
      source: `(() => {
        const fetchOriginal = window.fetch.bind(window);
        const readerParams = new URLSearchParams(window.location.search);
        const startPage = ${Number.isInteger(readerStartPage) && readerStartPage > 0 ? readerStartPage : 0};
        window.fetch = (input, init) => {
          const url = new URL(typeof input === 'string' ? input : input.url, location.href);
          if (url.pathname !== '/api/reader/progress') return fetchOriginal(input, init);
          const method = (init?.method || input?.method || 'GET').toUpperCase();
          if (method === 'POST' || startPage > 0) {
            return Promise.resolve(new Response(JSON.stringify({ progress: { connector: readerParams.get('connector'), mangaId: readerParams.get('mangaId'), titleKey: readerParams.get('titleKey'), chapterId: readerParams.get('chapterId'), chapterTitle: 'Oneshot', page: startPage || 1, status: 'started' } }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
          }
          return fetchOriginal(input, init);
        };
      })();`,
    });
  }
  if (mangaRoute) {
    await command('Page.addScriptToEvaluateOnNewDocument', {
      source: `(() => {
        try {
          const key = 'hakuneko:cover-views:v1';
          const views = JSON.parse(localStorage.getItem(key) || '{}');
          views.chapters = ${JSON.stringify(requestedMangaView)};
          localStorage.setItem(key, JSON.stringify(views));
        } catch {}
      })();`,
    });
  }
  const pages = mangaRoute ? [
    {
      route: mangaRoute,
      label: 'manga',
      api: ['/api/manga/chapters'],
      ready: (body) => /Showing\s+[\d,]+\s+of\s+[\d,]+\s+chapters\./.test(body),
    },
  ] : requestedBookmarkQuery || requestedCatalogQuery ? [
    { route: '/bookmarks.html', label: 'bookmarks', api: ['/api/status', '/api/sources', '/api/bookmarks'], ready: (body) => body.includes('Showing') && !body.includes('Loading bookmarks…') },
  ] : [
    { route: '/', label: 'overview', api: ['/api/status', '/api/queue'], ready: (body) => body.includes('Overview') },
    { route: '/bookmarks.html', label: 'bookmarks', api: ['/api/status', '/api/sources', '/api/bookmarks'], ready: (body) => body.includes('Showing') && !body.includes('Loading bookmarks…') },
    { route: '/settings.html', label: 'settings', api: ['/api/status', '/api/settings', '/api/database/usage'], ready: (body) => body.includes('Database size and table rows') },
    { route: '/manga.html', label: 'manga', api: ['/api/manga/chapters'], ready: (body) => body.length > 80 },
    { route: readerURL ? new URL(readerURL, baseURL).toString() : '/reader.html', label: 'reader', api: ['/api/reader/pages'], ready: (body) => body.length > 80 },
  ];
  for (const page of pages) {
    activePageLabel = page.label;
    completedPaths.clear();
    const navigationStartedAt = Date.now();
    if (page.label === 'reader' && readerURL) {
      await command('Network.setCacheDisabled', { cacheDisabled: true });
    }
    if (page.label === 'bookmarks') {
      await command('Emulation.setDeviceMetricsOverride', { width: 1600, height: 900, deviceScaleFactor: 1, mobile: false });
    }
    await command('Page.navigate', { url: new URL(page.route, baseURL).toString() });
    let body;
    try {
      body = await waitUntil(() => evaluate('document.body?.innerText || ""'), page.ready, `${page.label} page render`);
    } catch (error) {
      const diagnostic = await evaluate(`(() => {
        const body = document.body?.innerText || '';
        return {
          bodyLength: body.length,
          appChildren: document.querySelector('#app')?.children.length || 0,
          hasLoadingBookmarks: body.includes('Loading bookmarks'),
          hasShowingSummary: body.includes('Showing'),
          searchFieldPresent: Boolean(document.querySelector('[placeholder="Search title or ID"]')),
          tableRowCount: document.querySelectorAll('#app table tbody tr').length,
          alertCount: document.querySelectorAll('#app [role="alert"]').length,
        };
      })()`);
      const pageErrors = errors.filter((item) => item.label === page.label).map((item) => item.message);
      throw new Error(`${error.message} DOM=${JSON.stringify(diagnostic)} browserErrors=${JSON.stringify(pageErrors)}`);
    }
    const chapterViewReadyAt = Date.now();
    try {
      await waitUntil(async () => [...completedPaths], (paths) => page.api.every((apiPath) => paths.includes(apiPath)), `${page.label} API responses`);
    } catch (error) {
      const pageErrors = errors.filter((item) => item.label === page.label).map((item) => item.message);
      throw new Error(`${error.message} completedAPI=${JSON.stringify([...completedPaths])} browserErrors=${JSON.stringify(pageErrors)}`);
    }
    await new Promise((resolve) => setTimeout(resolve, 100));
    body = await evaluate('document.body?.innerText || ""');
    const mounted = await evaluate('Boolean(document.querySelector("#app")?.children.length)');
    assert.ok(mounted, `${page.label} page mounted its application view`);
    const pageErrors = errors.filter((item) => item.label === page.label).map((item) => item.message);
    assert.deepEqual(pageErrors, [], `${page.label} page has no JavaScript or resource errors`);
    if (page.label === 'bookmarks' && requestedBookmarkQuery) {
      const searchReady = await evaluate(`(() => {
        const input = document.querySelector('input[placeholder="Search title or ID"]');
        if (!input) return false;
        input.value = ${JSON.stringify(requestedBookmarkQuery)};
        input.dispatchEvent(new Event('input', { bubbles: true }));
        return true;
      })()`);
      assert.equal(searchReady, true, 'bookmark search input is available');
      const expectedTitle = requestedBookmarkTitle.toLocaleLowerCase();
      const bookmark = await waitUntil(
        () => evaluate(`(() => {
          const row = [...document.querySelectorAll('.bookmarkTable tbody tr')].find((candidate) => {
            const title = candidate.querySelector('.mangaLink')?.textContent.trim().toLocaleLowerCase() || '';
            return title.includes(${JSON.stringify(expectedTitle)});
          });
          if (!row) return null;
          return {
            title: row.querySelector('.mangaLink')?.textContent.trim() || '',
            connectors: [...row.querySelectorAll('.bookmarkSourceList .sourcePill')].map((pill) => pill.textContent.trim()),
          };
        })()`),
        Boolean,
        `filtered bookmark ${requestedBookmarkTitle}`,
        15000,
      );
      for (const expectedConnector of expectedBookmarkConnectors) {
        assert.ok(
          bookmark.connectors.some((connector) => connector.toLocaleLowerCase().includes(expectedConnector.toLocaleLowerCase())),
          `bookmark ${JSON.stringify(bookmark.title)} displays connector ${JSON.stringify(expectedConnector)}: ${JSON.stringify(bookmark.connectors)}`,
        );
      }
      process.stdout.write(`bookmarks filtered row: title=${JSON.stringify(bookmark.title)}; connectors=${bookmark.connectors.join(', ') || 'none'}; expected=${expectedBookmarkConnectors.join(', ') || 'not supplied'}\n`);
      if (!requestedCatalogQuery) continue;
    }
    if (page.label === 'bookmarks' && requestedCatalogQuery) {
      assert.ok(expectedCatalogSources.length, 'HAKUNEKO_CATALOG_EXPECT_SOURCES must name the cached source(s)');
      await evaluate("document.querySelector('.mangaCatalog').open = true");
      await waitUntil(() => evaluate('document.body?.innerText || ""'), (body) => body.includes('Search and sync multiple manga site catalogs'), 'catalog search section');
      const selectedSources = await evaluate(`(() => {
        const wanted = new Set(${JSON.stringify(expectedCatalogSources.map((source) => source.toLocaleLowerCase()))});
        const labels = [...document.querySelectorAll('.catalogSourceChoices label')];
        for (const label of labels) {
          const name = label.querySelector('span')?.textContent.trim() || '';
          const input = label.querySelector('input[type="checkbox"]');
          if (!input) continue;
          const shouldSelect = wanted.has(name.toLocaleLowerCase());
          if (shouldSelect && input.disabled) throw new Error('Catalog source ' + name + ' is disabled');
          if (input.checked !== shouldSelect) input.click();
        }
        return labels
          .filter((label) => label.querySelector('input[type="checkbox"]')?.checked)
          .map((label) => label.querySelector('span')?.textContent.trim() || '');
      })()`);
      assert.deepEqual(
        [...selectedSources].sort((left, right) => left.localeCompare(right)),
        [...expectedCatalogSources].sort((left, right) => left.localeCompare(right)),
        'only the requested searchable catalog sources are selected',
      );
      await evaluate(`(() => {
        const input = document.querySelector('.catalogSearchForm input');
        if (!input) throw new Error('Catalog search input is missing');
        input.value = ${JSON.stringify(requestedCatalogQuery)};
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      await evaluate('new Promise((resolve) => setTimeout(resolve, 50))');
      await evaluate('document.querySelector(".catalogSearchForm .quietButton")?.click()');
      const cachedCatalog = await waitUntil(
        () => evaluate('document.body?.innerText || ""'),
        (body) => body.includes(`Loaded cached results from ${expectedCatalogSources.length} sources.`)
          && expectedCatalogSources.every((source) => body.includes(`Open ${source}`)),
        `cached catalog results for ${requestedCatalogQuery}`,
      );
      assert.match(cachedCatalog, /Search and sync multiple manga site catalogs/);
      process.stdout.write(`cached catalog search: query=${JSON.stringify(requestedCatalogQuery)}; sources=${expectedCatalogSources.join(', ')}; result links rendered\n`);
      continue;
    }
    if (page.label === 'manga' && mangaRoute) {
      const chapterView = await evaluate(`(() => {
        const navigation = performance.getEntriesByType('navigation')[0];
        const resources = performance.getEntriesByType('resource');
        const chapterRequests = resources
          .filter((entry) => {
            try { return new URL(entry.name).pathname === '/api/manga/chapters'; } catch { return false; }
          })
          .map((entry) => Math.round(entry.duration));
        const thumbnails = [...document.querySelectorAll('.coverThumbnail')];
        const coverRequests = thumbnails.map((thumbnail) => {
          const coverURL = new URL(thumbnail.dataset.coverSrc, location.href);
          return {
            url: coverURL.href,
            chapterId: coverURL.searchParams.get('chapterId') || '',
            titleKey: coverURL.searchParams.get('titleKey') || '',
          };
        });
        const images = thumbnails.flatMap((thumbnail) => [...thumbnail.querySelectorAll('img')]);
        const visibleImages = images.filter((image) => {
          const bounds = image.getBoundingClientRect();
          return bounds.top < innerHeight && bounds.bottom > 0;
        });
        const apiRequests = resources
          .filter((entry) => {
            try { return new URL(entry.name).pathname.startsWith('/api/manga/'); } catch { return false; }
          })
          .map((entry) => ({ path: new URL(entry.name).pathname, ms: Math.round(entry.duration) }));
        const chapterHeaders = [...document.querySelectorAll('.mangaChapterTable thead th')].map((header) => header.textContent.trim());
        const chapterConnectors = [...document.querySelectorAll('.mangaChapterTable tbody tr td:first-child .sourcePill')].map((cell) => cell.textContent.trim());
        return {
          title: document.querySelector('.mangaHeadingTitle')?.textContent.trim() || '',
          result: document.querySelector('.chapterResultCount')?.textContent.trim() || '',
          view: [...document.querySelectorAll('.coverViewToggle button')].find((button) => button.getAttribute('aria-pressed') === 'true')?.textContent.trim() || '',
          tableRows: document.querySelectorAll('.mangaChapterTable tbody tr').length,
          chapterHeaders,
          chapterConnectors,
          coverCards: document.querySelectorAll('.chapterCoverCard').length,
          thumbnails: thumbnails.length,
          coverRequests,
          coverImages: images.length,
          visibleCoverImages: visibleImages.length,
          loadedVisibleCoverImages: visibleImages.filter((image) => image.complete && image.naturalWidth > 0).length,
          chapterRequestMs: chapterRequests,
          apiRequests,
          domContentLoadedMs: navigation ? Math.round(navigation.domContentLoadedEventEnd) : null,
          loadEventMs: navigation ? Math.round(navigation.loadEventEnd) : null,
          refreshing: [...document.querySelectorAll('[role="status"]')].some((element) => element.textContent.includes('Refreshing the live chapter list')),
        };
      })()`);
      assert.equal(chapterView.view.toLowerCase(), requestedMangaView, `chapter page opened in requested ${requestedMangaView} view: ${JSON.stringify(chapterView)}`);
      assert.ok(chapterView.tableRows > 0 || chapterView.coverCards > 0, `chapter view rendered rows or cards: ${JSON.stringify(chapterView)}`);
      const coverIdentities = chapterView.coverRequests.map((item) => item.chapterId ? `id:${item.chapterId}` : item.titleKey ? `key:${item.titleKey}` : '');
      assert.ok(coverIdentities.every(Boolean), `each chapter thumbnail request has a chapter identity: ${JSON.stringify(chapterView.coverRequests)}`);
      assert.equal(new Set(coverIdentities).size, chapterView.coverRequests.length, `each chapter requests its own thumbnail: ${JSON.stringify(chapterView.coverRequests)}`);
      if (verifyChapterCoverImages) {
        const coverResponses = await evaluate(`Promise.all([...document.querySelectorAll('.mangaChapterTable tbody .coverThumbnail, .chapterCoverCard .coverThumbnail')].slice(0, 10).map(async (cover) => {
          const url = new URL(cover.dataset.coverSrc, location.href);
          const response = await fetch(url);
          const bytes = new Uint8Array(await response.arrayBuffer());
          const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
          const sha256 = [...digest].map((value) => value.toString(16).padStart(2, '0')).join('');
          return { chapterId: url.searchParams.get('chapterId'), titleKey: url.searchParams.get('titleKey'), status: response.status, contentType: response.headers.get('content-type') || '', bytes: bytes.byteLength, sha256 };
        }))`);
        assert.ok(coverResponses.length > 0, 'live chapter cover verification found chapter thumbnail requests');
        assert.ok(coverResponses.every((item) => item.status === 200 && item.contentType.startsWith('image/')), `live chapter thumbnails return image data: ${JSON.stringify(coverResponses)}`);
        const coverFingerprints = coverResponses.map((item) => `${item.titleKey || item.chapterId}: ${item.bytes} bytes sha256=${item.sha256.slice(0, 16)}`);
        process.stdout.write(`chapter cover responses: ${coverResponses.length} unique requests returned HTTP 200 images; ${coverFingerprints.join('; ')}\n`);
      }
      if (requestedMangaView === 'table') {
        assert.equal(chapterView.chapterHeaders[0], 'Connector', `chapter table starts with the connector column: ${JSON.stringify(chapterView.chapterHeaders)}`);
        assert.equal(chapterView.chapterConnectors.length, chapterView.tableRows, `each chapter row displays its source connector: ${JSON.stringify(chapterView.chapterConnectors)}`);
      }
      if (expectedFailedChapterCount !== null) {
        const failedChapterView = await waitUntil(
          () => evaluate(`(() => {
            const section = document.querySelector('.failedChapterCard');
            return {
              heading: section?.querySelector('h2')?.textContent.trim() || '',
              headers: [...(section?.querySelectorAll('thead th') || [])].map((header) => header.textContent.trim()),
              rows: [...(section?.querySelectorAll('tbody tr') || [])].map((row) => {
                const cells = [...row.querySelectorAll('td')];
                const link = cells[1]?.querySelector('a');
                return { cellCount: cells.length, title: cells[0]?.textContent.trim() || '', action: link?.textContent.trim() || '', href: link?.href || '' };
              }),
            };
          })()`),
          (result) => result.rows.length === expectedFailedChapterCount,
          `failed-chapter table with ${expectedFailedChapterCount} rows`,
          15000,
        );
        assert.equal(failedChapterView.heading, 'Failed chapters', 'failed chapters have a separate section');
        assert.deepEqual(failedChapterView.headers, ['Chapter', 'Read'], 'failed table shows only chapter name and read action');
        const mangaQuery = new URL(mangaRoute).searchParams;
        for (const row of failedChapterView.rows) {
          assert.equal(row.cellCount, 2, `failed row has only chapter and read cells: ${JSON.stringify(row)}`);
          assert.ok(row.title, `failed row has a chapter title: ${JSON.stringify(row)}`);
          assert.equal(row.action, 'Read', `failed row exposes a direct Read link: ${JSON.stringify(row)}`);
          const readURL = new URL(row.href, baseURL);
          assert.equal(readURL.pathname, '/reader.html', `failed row opens the reader: ${JSON.stringify(row)}`);
          assert.equal(readURL.searchParams.get('connector'), mangaQuery.get('connector'), `failed reader link keeps its connector: ${JSON.stringify(row)}`);
          assert.equal(readURL.searchParams.get('mangaId'), mangaQuery.get('mangaId'), `failed reader link keeps its manga identity: ${JSON.stringify(row)}`);
          assert.ok(readURL.searchParams.get('chapterId') || readURL.searchParams.get('titleKey'), `failed reader link carries chapter identity: ${JSON.stringify(row)}`);
        }
        process.stdout.write(`failed chapter table: ${failedChapterView.rows.length} rows; Chapter and Read columns; all links open the matching reader chapter\n`);
      }
      process.stdout.write(`manga first chapter view: ${chapterViewReadyAt - navigationStartedAt}ms; title=${JSON.stringify(chapterView.title)}; ${chapterView.result}; view=${chapterView.view}; rows=${chapterView.tableRows}; connectors=${chapterView.chapterConnectors.join(',') || 'n/a'}; cards=${chapterView.coverCards}; thumbnails=${chapterView.thumbnails}; images=${chapterView.loadedVisibleCoverImages}/${chapterView.visibleCoverImages} visible (${chapterView.coverImages} total); chapter API ms=${chapterView.chapterRequestMs.join(',') || 'pending'}; manga API=${chapterView.apiRequests.map((request) => `${request.path}:${request.ms}ms`).join(',') || 'none'}; DOMContentLoaded=${chapterView.domContentLoadedMs}ms; load=${chapterView.loadEventMs}ms; refreshing=${chapterView.refreshing}\n`);
    }
    if (page.label === 'bookmarks') {
      const bookmarkLink = await evaluate(`(() => {
        const row = document.querySelector('.bookmarkTable tbody tr');
        const cover = row?.querySelector('.coverThumbnail');
        const title = row?.querySelector('.mangaLink');
        const coverURL = cover?.getAttribute('data-cover-src');
        return { tag: cover?.tagName, href: cover?.getAttribute('href'), titleHref: title?.getAttribute('href'), mangaId: coverURL ? new URL(coverURL, location.href).searchParams.get('mangaId') : null, cacheVersion: coverURL ? new URL(coverURL, location.href).searchParams.get('v') : null };
      })()`);
      assert.ok(bookmarkLink, 'bookmark table renders a row for cover-link verification');
      assert.equal(bookmarkLink.tag, 'A', 'bookmark table cover is a normal navigation link');
      assert.equal(bookmarkLink.href, bookmarkLink.titleHref, 'bookmark cover opens the same chapter list as its title link');
      assert.equal(bookmarkLink.cacheVersion, '4', 'bookmark cover uses the refreshed browser cache key');
      const thumbnail = await evaluate(`(() => {
        const cover = document.querySelector('.coverThumbnail--row');
        if (!cover) return null;
        cover.scrollIntoView({ block: 'center' });
        const bounds = cover.getBoundingClientRect();
        return { width: bounds.width, height: bounds.height };
      })()`);
      assert.ok(thumbnail, 'bookmark table renders a cover thumbnail');
      assert.equal(Math.round(thumbnail.width), 40, 'bookmark table cover is 40 CSS pixels wide');
      assert.equal(Math.round(thumbnail.height), 56, 'bookmark table cover is 56 CSS pixels tall');
      await waitUntil(
        () => evaluate(`(() => {
          const image = document.querySelector('.coverThumbnail--row > img');
          return Boolean(image?.complete && image.naturalWidth > 0);
        })()`),
        Boolean,
        'bookmark cover image load',
        95000,
      );
      await evaluate(`(() => {
        const cover = document.querySelector('.coverThumbnail--row');
        cover.dispatchEvent(new MouseEvent('mouseenter', { bubbles: false, view: window }));
        cover.dispatchEvent(new MouseEvent('mousemove', { bubbles: true, view: window }));
      })()`);
      const preview = await waitUntil(
        () => evaluate(`(() => {
          const element = document.querySelector('.coverThumbnail--row .coverHoverPreview');
          if (!element) return null;
          const bounds = element.getBoundingClientRect();
          const image = element.querySelector('img');
          return { position: getComputedStyle(element).position, width: bounds.width, height: bounds.height, maxImageHeight: Number.parseFloat(getComputedStyle(image).maxHeight), viewportHeight: window.innerHeight };
        })()`),
        Boolean,
        'bookmark cover hover preview',
      );
      assert.equal(preview.position, 'fixed', 'hover preview is not clipped by the table');
      assert.ok(preview.width > thumbnail.width && preview.height > thumbnail.height, `hover preview is larger than its row thumbnail: ${JSON.stringify({ thumbnail, preview })}`);
      assert.ok(preview.maxImageHeight <= preview.viewportHeight * 0.8 + 1, `hover preview respects the 80vh height cap: ${JSON.stringify(preview)}`);
      assert.ok(preview.maxImageHeight >= preview.viewportHeight * 0.79, `hover preview uses approximately 80vh: ${JSON.stringify(preview)}`);
      process.stdout.write(`bookmarks cover: ${thumbnail.width}×${thumbnail.height} row thumbnail; ${preview.width}×${preview.height} hover preview\n`);
      const coverCacheControl = await evaluate(`fetch(document.querySelector('.coverThumbnail--row').dataset.coverSrc).then((response) => response.headers.get('cache-control'))`);
      assert.equal(coverCacheControl, 'private, no-cache', 'cover requests revalidate so refreshed cover.jpg files appear immediately');

      await evaluate(`(() => {
        const input = document.querySelector('input[placeholder="Search title or ID"]');
        input.value = '';
        input.dispatchEvent(new Event('input', { bubbles: true }));
        document.querySelector('.coverViewToggle button:last-child')?.click();
      })()`);
      await evaluate(`document.querySelectorAll('.bookmarkCoverCard')[2]?.querySelector('.coverThumbnail')?.scrollIntoView({ block: 'center', inline: 'center' })`);
      await waitUntil(
        () => evaluate(`(() => {
          const image = document.querySelectorAll('.bookmarkCoverCard')[2]?.querySelector('.coverThumbnail > img');
          return Boolean(image?.complete && image.naturalWidth > 0);
        })()`),
        Boolean,
        'third bookmark cover image load',
        95000,
      );
      await evaluate(`(() => {
        const cover = document.querySelectorAll('.bookmarkCoverCard')[2]?.querySelector('.coverThumbnail');
        if (!cover) return;
        cover.dispatchEvent(new MouseEvent('mouseenter', { bubbles: false, view: window }));
        cover.dispatchEvent(new MouseEvent('mousemove', { bubbles: true, view: window }));
      })()`);
      const thirdCoverHover = await waitUntil(
        () => evaluate(`(() => {
          const cover = document.querySelectorAll('.bookmarkCoverCard')[2]?.querySelector('.coverThumbnail');
          const preview = cover?.querySelector('.coverHoverPreview');
          if (!cover || !preview) return null;
          const coverRect = cover.getBoundingClientRect();
          const previewRect = preview.getBoundingClientRect();
          return {
            cover: { left: coverRect.left, right: coverRect.right, top: coverRect.top, width: coverRect.width, height: coverRect.height },
            preview: { left: previewRect.left, right: previewRect.right, top: previewRect.top, width: previewRect.width, height: previewRect.height },
            viewport: { width: window.innerWidth, height: window.innerHeight },
          };
        })()`),
        Boolean,
        'third bookmark cover hover preview',
      );
      const adjacentGap = thirdCoverHover.preview.right <= thirdCoverHover.cover.left
        ? thirdCoverHover.cover.left - thirdCoverHover.preview.right
        : thirdCoverHover.preview.left >= thirdCoverHover.cover.right
          ? thirdCoverHover.preview.left - thirdCoverHover.cover.right
          : Number.POSITIVE_INFINITY;
      assert.ok(thirdCoverHover.preview.left >= 8, `third cover preview stays inside the left viewport edge: ${JSON.stringify(thirdCoverHover)}`);
      assert.ok(thirdCoverHover.preview.right <= thirdCoverHover.viewport.width - 8, `third cover preview stays inside the right viewport edge: ${JSON.stringify(thirdCoverHover)}`);
      assert.ok(adjacentGap >= 0 && adjacentGap <= 24, `third cover preview stays beside its thumbnail: ${JSON.stringify({ adjacentGap, ...thirdCoverHover })}`);
      process.stdout.write(`bookmarks covers view: third cover preview stays adjacent (${Math.round(adjacentGap)}px gap)\n`);
      await evaluate(`document.querySelector('.coverViewToggle button[aria-pressed="false"]')?.click()`);

      const replacementBookmark = await evaluate(`fetch('/api/bookmarks?q=139236&limit=5&page=1').then((response) => response.json()).then((result) => result.items?.find((item) => item.mangaId === 'https://nhentai.net/g/139236/') ? { connector: 'nhentai', mangaId: 'https://nhentai.net/g/139236/' } : null)`);
      assert.ok(replacementBookmark, 'live bookmark list includes the verified missing-cover 139236 fixture');
      assert.notEqual(replacementBookmark.mangaId, bookmarkLink.mangaId, 'missing-cover fixture differs from the initially loaded bookmark');
      if (replacementBookmark) {
        missingCoverMangaId = replacementBookmark.mangaId;
        await command('Network.setCacheDisabled', { cacheDisabled: true });
        await evaluate(`(() => {
          const input = document.querySelector('input[placeholder="Search title or ID"]');
          input.value = ${JSON.stringify(replacementBookmark.mangaId)};
          input.dispatchEvent(new Event('input', { bubbles: true }));
        })()`);
        const replacementCover = await waitUntil(
          () => evaluate(`(() => {
            const cover = document.querySelector('.bookmarkTable tbody tr .coverThumbnail');
            if (!cover) return null;
            const coverURL = new URL(cover.getAttribute('data-cover-src'), location.href);
            const image = cover.querySelector('img');
            const activeView = [...document.querySelectorAll('.coverViewToggle button')].find((button) => button.getAttribute('aria-pressed') === 'true')?.textContent.trim() || '';
            return {
              connector: coverURL.searchParams.get('connector'),
              mangaId: coverURL.searchParams.get('mangaId'),
              imageSource: image?.getAttribute('src') || '',
              imageKey: image?.dataset.coverSrc || '',
              imageComplete: Boolean(image?.complete),
              imageNaturalWidth: image?.naturalWidth || 0,
              activeView,
              missing: Boolean(cover.querySelector('.coverMissing')),
              hasHoverPreview: Boolean(cover.querySelector('.coverHoverPreview')),
            };
          })()`),
          (value) => value?.connector === replacementBookmark.connector && value?.mangaId === replacementBookmark.mangaId && value.missing && missingCoverHTTPStatus === 404,
          'missing-cover placeholder after bookmark search changes',
          15000,
        );
        assert.equal(missingCoverHTTPStatus, 404, 'the replacement cover request received the real live HTTP 404');
        assert.equal(replacementCover.imageSource, '', 'a missing replacement cover does not retain the previous image');
        assert.equal(replacementCover.imageKey, '', 'a missing replacement cover removes the old image element');
        assert.equal(replacementCover.hasHoverPreview, false, 'a missing replacement cover cannot show the previous hover preview');
        await command('Network.setCacheDisabled', { cacheDisabled: false });
        process.stdout.write(`bookmarks missing cover: live HTTP ${missingCoverHTTPStatus} replaced the previous image with the placeholder\n`);
      }
    }
    if (page.label === 'reader' && readerURL) {
      const readerData = await evaluate(`(async () => {
        const params = new URLSearchParams(window.location.search);
        const response = await fetch('/api/reader/pages?' + params.toString());
        if (!response.ok) throw new Error('reader page list returned HTTP ' + response.status);
        const result = await response.json();
        const progressQuery = new URLSearchParams({ connector: params.get('connector'), mangaId: params.get('mangaId') });
        const progressResponse = await fetch('/api/reader/progress?' + progressQuery.toString());
        if (!progressResponse.ok) throw new Error('reader progress returned HTTP ' + progressResponse.status);
        const progressResult = await progressResponse.json();
        const startPage = Number(params.get('page') || progressResult.progress?.page || 3);
        const expectedStart = result.pages?.[startPage - 1]?.pageIndex ?? result.pages?.[startPage - 1]?.index;
        if (!Number.isInteger(expectedStart)) throw new Error('requested start page ' + startPage + ' is missing from the archive');
        return { startPage, expectedStart, count: result.pages.length, pages: result.pages };
      })()`);

      const currentState = await waitUntil(
        () => evaluate(`(() => {
          const position = document.querySelector('.readerPagePosition')?.textContent.trim() || '';
          const stageImages = [...document.querySelectorAll('.readerStage > .readerImage')];
          const scrollImages = [...document.querySelectorAll('.readerStack > .readerImage')];
          const targetImage = scrollImages.find((image) => Number(image.dataset.pageIndex) === ${readerData.expectedStart});
          const targetBounds = targetImage?.getBoundingClientRect();
          const visible = stageImages.length ? stageImages : (targetImage ? [targetImage] : []);
          const next = [...document.querySelectorAll('.readerPageControls button')].find((button) => button.textContent.trim() === 'Next page');
          return {
            position,
            layout: scrollImages.length ? 'scroll' : 'paged',
            visible: visible.map((image) => ({ index: Number(image.dataset.pageIndex), loaded: image.complete && image.naturalWidth > 0 })),
            targetInViewport: Boolean(targetBounds && targetBounds.top < innerHeight && targetBounds.bottom > 0),
            nextDisabled: Boolean(next?.disabled),
            loading: Boolean(document.querySelector('.readerPageLoading')),
          };
        })()`),
        (state) => /^Pages? \d+/.test(state.position) && state.visible.length > 0 && state.visible.every((image) => image.loaded) && !state.loading && (state.layout !== 'scroll' || state.targetInViewport),
        'initial reader page images',
        45000,
      );
      const currentPosition = currentState.position;
      const currentIndices = currentState.visible.map((image) => image.index).sort((left, right) => left - right);
      const currentFirstPage = Number(currentPosition.match(/^Pages? (\d+)/)?.[1]);
      assert.ok(currentIndices.includes(readerData.expectedStart), `Reader did not display requested page ${readerData.startPage} (${readerData.expectedStart}); visible=${JSON.stringify(currentState)}`);
      const expectedNextStart = readerData.pages.find((page) => (page.pageIndex ?? page.index) === Math.max(...currentIndices) + 1)?.pageIndex ?? readerData.pages.find((page) => page.index === Math.max(...currentIndices) + 1)?.index;
      if (process.env.HAKUNEKO_READER_DEBUG === '1') process.stdout.write(`reader before next: ${JSON.stringify({ currentState, currentIndices, expectedNextStart })}\n`);
      let nextState;
      let nextPosition = currentPosition;
      let nextIndices = currentIndices;
      if (currentState.layout === 'scroll' && !currentState.nextDisabled) {
        const beforeScroll = await evaluate(`(() => {
          const stage = document.querySelector('.readerStage');
          const stack = document.querySelector('.readerStack');
          return {
            position: document.querySelector('.readerPagePosition')?.textContent.trim() || '',
            window: window.scrollY,
            windowMax: Math.max(0, document.documentElement.scrollHeight - innerHeight),
            stage: stage?.scrollTop || 0,
            stageMax: stage ? Math.max(0, stage.scrollHeight - stage.clientHeight) : 0,
            stack: stack?.scrollTop || 0,
            stackMax: stack ? Math.max(0, stack.scrollHeight - stack.clientHeight) : 0,
          };
        })()`);
        const canScroll = beforeScroll.windowMax > beforeScroll.window + 1 || beforeScroll.stageMax > beforeScroll.stage + 1 || beforeScroll.stackMax > beforeScroll.stack + 1;
        if (canScroll) {
          await command('Input.dispatchKeyEvent', { type: 'keyDown', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
          await command('Input.dispatchKeyEvent', { type: 'keyUp', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
          const afterScroll = await waitUntil(
            () => evaluate(`(() => {
              const stage = document.querySelector('.readerStage');
              const stack = document.querySelector('.readerStack');
              return {
                position: document.querySelector('.readerPagePosition')?.textContent.trim() || '',
                window: window.scrollY,
                stage: stage?.scrollTop || 0,
                stack: stack?.scrollTop || 0,
                imageIndices: [...document.querySelectorAll('.readerStack .readerImage')].filter((image) => {
                  const bounds = image.getBoundingClientRect();
                  return bounds.top < innerHeight && bounds.bottom > 0;
                }).map((image) => Number(image.dataset.pageIndex)),
              };
            })()`),
            (state) => state.window > beforeScroll.window || state.stage > beforeScroll.stage || state.stack > beforeScroll.stack,
            'PageDown scrolls the current long page before advancing',
          );
          assert.equal(afterScroll.position, currentPosition, `PageDown scrolls the current long page without advancing the page marker: ${JSON.stringify({ beforeScroll, afterScroll })}`);
          process.stdout.write(`reader PageDown: scrolled within ${currentPosition}; page marker did not advance\n`);
        }
      }
      if (currentState.nextDisabled) {
        assert.equal(Number.isInteger(expectedNextStart), false, `disabled Next page has no following archive entry (${JSON.stringify({ currentPosition, expectedNextStart })})`);
        if (currentState.layout === 'scroll') {
          const before = await evaluate('({ window: window.scrollY, stack: document.querySelector(".readerStack")?.scrollTop || 0 })');
          await command('Input.dispatchKeyEvent', { type: 'keyDown', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
          await command('Input.dispatchKeyEvent', { type: 'keyUp', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
          nextState = await waitUntil(
            () => evaluate(`(() => {
              const image = document.querySelector('.readerStack .readerImage[data-page-index="${readerData.expectedStart}"]');
              const bounds = image?.getBoundingClientRect();
              return { position: document.querySelector('.readerPagePosition')?.textContent.trim() || '', index: Number(image?.dataset.pageIndex), loaded: Boolean(image?.complete && image.naturalWidth > 0), inViewport: Boolean(bounds && bounds.top < innerHeight && bounds.bottom > 0), window: window.scrollY, stack: document.querySelector('.readerStack')?.scrollTop || 0 };
            })()`),
            (state) => state.loaded && state.inViewport && Math.max(state.window, state.stack) > Math.max(before.window, before.stack),
            'PageDown within the resumed final long page',
          );
          assert.equal(nextState.position, currentPosition, `PageDown stays on the resumed final page instead of jumping to an early page: ${JSON.stringify(nextState)}`);
          assert.equal(nextState.index, readerData.expectedStart, `the visible page remains the requested final page: ${JSON.stringify(nextState)}`);
          nextIndices = [nextState.index];
        } else {
          await command('Input.dispatchKeyEvent', { type: 'keyDown', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
          await command('Input.dispatchKeyEvent', { type: 'keyUp', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
          await new Promise((resolve) => setTimeout(resolve, 100));
          nextState = await evaluate(`(() => ({
            position: document.querySelector('.readerPagePosition')?.textContent.trim() || '',
            nextDisabled: Boolean([...document.querySelectorAll('.readerPageControls button')].find((button) => button.textContent.trim() === 'Next page')?.disabled),
            visible: [...document.querySelectorAll('.readerStage > .readerImage')].map((image) => Number(image.dataset.pageIndex)),
          }))()`);
          assert.equal(nextState.position, currentPosition, `PageDown on a non-scrollable final page does not wrap to an early page: ${JSON.stringify(nextState)}`);
          assert.equal(nextState.nextDisabled, true, `the final page has no next archive entry: ${JSON.stringify(nextState)}`);
          assert.deepEqual(nextState.visible.sort((left, right) => left - right), currentIndices, `the same final page remains visible: ${JSON.stringify(nextState)}`);
          nextIndices = currentIndices;
        }
      } else {
        assert.ok(Number.isInteger(expectedNextStart), `there is no archive entry after ${currentPosition}`);
        await evaluate(`(() => {
          const NativeImage = window.Image;
          const source = Object.getOwnPropertyDescriptor(HTMLImageElement.prototype, 'src');
          window.__nativeReaderImage = NativeImage;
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
        await evaluate(`(() => {
          const button = [...document.querySelectorAll('.readerPageControls button')].find((item) => item.textContent.trim() === 'Next page');
          if (!button || button.disabled) throw new Error('Next page is unavailable from ' + ${JSON.stringify(currentPosition)});
          button.click();
        })()`);
        const heldImageState = await waitUntil(
          () => evaluate(`(() => {
            const stageImages = [...document.querySelectorAll('.readerStage > .readerImage')];
            return {
              position: document.querySelector('.readerPagePosition')?.textContent.trim() || '',
              loading: Boolean(document.querySelector('.readerPageLoading')),
              releaseReady: typeof window.__releaseReaderImage === 'function',
              transitionVisible: Boolean(document.querySelector('.readerSwipeViewport')),
              visible: stageImages.map((image) => {
                const bounds = image.getBoundingClientRect();
                return {
                  index: Number(image.dataset.pageIndex),
                  loaded: image.complete && image.naturalWidth > 0,
                  visible: Number(getComputedStyle(image).opacity) > 0 && bounds.width > 0 && bounds.height > 0,
                };
              }),
            };
          })()`),
          (state) => state.releaseReady && state.loading && state.visible.length > 0,
          'cold next-page image held before paint',
          15000,
        );
        assert.equal(heldImageState.position, currentPosition, `reader position stays on the old spread while the cold next image is held: ${JSON.stringify(heldImageState)}`);
        assert.deepEqual(heldImageState.visible.map((image) => image.index).sort((left, right) => left - right), currentIndices, `the old spread remains in the stage while the cold next image is held: ${JSON.stringify(heldImageState)}`);
        assert.ok(heldImageState.visible.every((image) => image.loaded && image.visible), `the old spread remains painted while the cold next image is held: ${JSON.stringify(heldImageState)}`);
        assert.equal(heldImageState.transitionVisible, false, `the swipe overlay is not shown before its incoming image is ready: ${JSON.stringify(heldImageState)}`);
        process.stdout.write(`reader cold first-forward: retained loaded spread ${currentIndices.join(',')} while next image was held; released before paint\n`);
        await evaluate('window.__releaseReaderImage(); window.Image = window.__nativeReaderImage');
        if (process.env.HAKUNEKO_READER_DEBUG === '1') {
          const immediate = await evaluate(`(() => ({ position: document.querySelector('.readerPagePosition')?.textContent.trim() || '', loading: Boolean(document.querySelector('.readerPageLoading')), stage: [...document.querySelectorAll('.readerStage > .readerImage')].map((image) => Number(image.dataset.pageIndex)), stack: [...document.querySelectorAll('.readerStack > .readerImage')].length, window: window.scrollY }))()`);
          process.stdout.write(`reader immediately after next: ${JSON.stringify(immediate)}\n`);
        }
        nextState = await waitUntil(
          () => evaluate(`(() => {
            const stageImages = [...document.querySelectorAll('.readerStage > .readerImage')];
            const scrollImages = [...document.querySelectorAll('.readerStack > .readerImage')];
            const target = scrollImages.find((image) => Number(image.dataset.pageIndex) === ${expectedNextStart});
            const bounds = target?.getBoundingClientRect();
            const visible = stageImages.length ? stageImages : (bounds && bounds.top < innerHeight && bounds.bottom > 0 ? [target] : []);
            return { position: document.querySelector('.readerPagePosition')?.textContent.trim() || '', layout: scrollImages.length ? 'scroll' : 'paged', visible: visible.map((image) => ({ index: Number(image.dataset.pageIndex), loaded: image.complete && image.naturalWidth > 0 })), targetInViewport: stageImages.length > 0 || Boolean(bounds && bounds.top < innerHeight && bounds.bottom > 0), loading: Boolean(document.querySelector('.readerPageLoading')), fallback: Boolean(document.querySelector('.readerFallbackFrame')) };
          })()`),
          (state) => Number(state.position.match(/^Pages? (\d+)/)?.[1]) > currentFirstPage && state.visible.length > 0 && state.visible.every((image) => image.loaded) && state.targetInViewport && !state.loading && !state.fallback,
          'reader next-page navigation',
          60000,
        );
        nextPosition = nextState.position;
        nextIndices = nextState.visible.map((image) => image.index).sort((left, right) => left - right);
        assert.ok(Number(nextPosition.match(/^Pages? (\d+)/)?.[1]) > currentFirstPage, `Next from ${currentPosition} wrapped backward: ${nextPosition}`);
        assert.ok(Number.isInteger(expectedNextStart) && nextIndices.includes(expectedNextStart), `Next from ${currentPosition} did not display the next archive entry ${expectedNextStart}: ${JSON.stringify(nextState)}`);
        if (nextState.layout === 'scroll' && expectedNextStart === (readerData.pages.at(-1)?.pageIndex ?? readerData.pages.at(-1)?.index)) {
          const before = await evaluate('({ window: window.scrollY, stack: document.querySelector(".readerStack")?.scrollTop || 0 })');
          await command('Input.dispatchKeyEvent', { type: 'keyDown', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
          await command('Input.dispatchKeyEvent', { type: 'keyUp', key: 'PageDown', code: 'PageDown', windowsVirtualKeyCode: 34, nativeVirtualKeyCode: 34 });
          nextState = await waitUntil(
            () => evaluate(`(() => {
              const image = document.querySelector('.readerStack .readerImage[data-page-index="${expectedNextStart}"]');
              const bounds = image?.getBoundingClientRect();
              return { position: document.querySelector('.readerPagePosition')?.textContent.trim() || '', index: Number(image?.dataset.pageIndex), loaded: Boolean(image?.complete && image.naturalWidth > 0), inViewport: Boolean(bounds && bounds.top < innerHeight && bounds.bottom > 0), window: window.scrollY, stack: document.querySelector('.readerStack')?.scrollTop || 0 };
            })()`),
            (state) => state.loaded && state.inViewport && Math.max(state.window, state.stack) > Math.max(before.window, before.stack),
            'PageDown within the newly entered final long page',
          );
          assert.equal(nextState.position, nextPosition, `PageDown within the final long page must not jump backward: ${JSON.stringify(nextState)}`);
          assert.equal(nextState.index, expectedNextStart, `the visible page remains the final archive entry: ${JSON.stringify(nextState)}`);
        }
      }

      const archiveEntries = readerData.pages.map((item) => ({ pageIndex: item.pageIndex ?? item.index, archiveIndex: item.index }));
      const earliestVisiblePage = Math.min(...currentIndices);
      const comparisonPages = archiveEntries.filter((page) => page.pageIndex < earliestVisiblePage && (auditAllPriorPages || page.pageIndex < 8));
      const imageAudit = await evaluate(`(async () => {
        const params = new URLSearchParams(window.location.search);
        const archiveEntries = ${JSON.stringify(archiveEntries)};
        const pixelSignature = (image) => {
          const canvas = document.createElement('canvas');
          canvas.width = 64;
          canvas.height = 64;
          const context = canvas.getContext('2d', { willReadFrequently: true });
          context.drawImage(image, 0, 0, 64, 64);
          const pixels = context.getImageData(0, 0, 64, 64).data;
          let hash = 2166136261;
          for (const value of pixels) hash = Math.imul(hash ^ value, 16777619);
          return (hash >>> 0).toString(16);
        };
        const fetchImage = async (index) => {
          const query = new URLSearchParams({ connector: params.get('connector'), mangaId: params.get('mangaId'), titleKey: params.get('titleKey'), index: String(index) });
          const response = await fetch('/api/reader/page?' + query.toString());
          if (!response.ok) throw new Error('archive page ' + index + ' returned HTTP ' + response.status);
          const image = new Image();
          image.src = URL.createObjectURL(await response.blob());
          await image.decode();
          URL.revokeObjectURL(image.src);
          return image;
        };
        const visible = [...document.querySelectorAll('.readerStage > .readerImage')];
        if (!visible.length) {
          const scrollTarget = [...document.querySelectorAll('.readerStack .readerImage')].find((image) => Number(image.dataset.pageIndex) === ${readerData.expectedStart});
          if (scrollTarget) visible.push(scrollTarget);
        }
        const rendered = await Promise.all(visible.map(async (image) => {
          const pageIndex = Number(image.dataset.pageIndex);
          const entry = archiveEntries.find((item) => item.pageIndex === pageIndex);
          const requestedIndex = new URL(image.currentSrc || image.src, location.href).searchParams.get('index');
          return { pageIndex, requestedIndex, archiveIndex: entry?.archiveIndex, signature: pixelSignature(image), archiveSignature: entry ? pixelSignature(await fetchImage(entry.archiveIndex)) : '' };
        }));
        const compared = await Promise.all(${JSON.stringify(comparisonPages)}.map(async (page) => ({ pageIndex: page.pageIndex, signature: pixelSignature(await fetchImage(page.archiveIndex)) })));
        return { rendered, comparedCount: compared.length, duplicates: rendered.flatMap((page) => compared.filter((item) => item.pageIndex !== page.pageIndex && item.signature === page.signature).map((item) => ({ page: page.pageIndex, repeatsEarlierPage: item.pageIndex }))) };
      })()`);
      assert.ok(imageAudit.rendered.every((image) => image.archiveIndex !== undefined && image.requestedIndex === String(image.archiveIndex) && image.signature === image.archiveSignature), `the visible spread does not match its raw archive entry responses: ${JSON.stringify(imageAudit)}`);
      const sourceDuplicates = imageAudit.duplicates.length ? `; source image duplicate(s) ${JSON.stringify(imageAudit.duplicates)}` : '';
      process.stdout.write(`reader navigation: ${currentPosition} → ${nextPosition}; archive entries ${currentIndices.join(',')} → ${nextIndices.join(',')}; image URLs and pixels match the archive; compared ${imageAudit.comparedCount} earlier page(s)${sourceDuplicates}\n`);
    }
    process.stdout.write(`${page.label}: rendered (${body.length} characters), no browser errors\n`);
  }
  if (readerURL) {
    const history = await command('Page.getNavigationHistory');
    const currentEntry = history.entries?.[history.currentIndex];
    const previousEntry = history.entries?.[history.currentIndex - 1];
    assert.ok(previousEntry && new URL(previousEntry.url).pathname === '/manga.html', `the reader has a browser-history entry before it (${JSON.stringify({ currentEntry, previousEntry })})`);
    const altLeftPrevented = await evaluate(`(() => {
      const event = new KeyboardEvent('keydown', { key: 'ArrowLeft', code: 'ArrowLeft', altKey: true, bubbles: true, cancelable: true });
      window.dispatchEvent(event);
      return event.defaultPrevented;
    })()`);
    assert.equal(altLeftPrevented, false, 'the reader leaves Alt+Left unprevented for the browser');
    await evaluate('history.back()');
    const backPath = await waitUntil(() => evaluate('location.pathname'), (pathname) => pathname === '/manga.html', 'browser back navigation');
    assert.equal(backPath, '/manga.html', 'the previous browser-history entry remains reachable from the reader');
    process.stdout.write('Alt+Left passes through unprevented; previous browser entry is /manga.html\n');
  }
} catch (error) {
  if (browserProcess?.exitCode !== null && browserProcess?.exitCode !== undefined) {
    process.stderr.write(browserLog);
  }
  throw error;
} finally {
  socket?.close();
  if (browserProcess && browserProcess.exitCode === null) {
    browserProcess.kill('SIGTERM');
    await new Promise((resolve) => browserProcess.once('exit', resolve));
  }
  await rm(temporary, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
}
