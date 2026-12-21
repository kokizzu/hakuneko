import { link, mkdir, readFile, unlink, writeFile } from 'node:fs/promises';
import { basename, dirname, resolve } from 'node:path';
import { homedir } from 'node:os';
import { fileURLToPath } from 'node:url';

const defaultBaseURL = process.env.HAKUNEKO_URL || 'http://127.0.0.1:4077';
const planDirectory = resolve(homedir(), '.local/state/codex/hakuneko-canonical-source');

function normalizeBaseURL(value) {
  const url = new URL(value);
  return url.toString().replace(/\/$/, '');
}

function durablePlanPath(value) {
  const path = resolve(value || '');
  if (dirname(path) !== planDirectory || !/^canonical-source-plan-[a-z0-9-]+\.json$/i.test(basename(path))) {
    throw new Error(`canonical-source plan must be named canonical-source-plan-*.json directly under ${planDirectory}`);
  }
  return path;
}

async function getJSON(url, fetchImpl) {
  const response = await fetchImpl(url, { signal: AbortSignal.timeout(60000) });
  const text = await response.text();
  if (!response.ok) throw new Error(`GET ${new URL(url).pathname} returned HTTP ${response.status}: ${text}`);
  try {
    return JSON.parse(text);
  } catch {
    throw new Error(`GET ${new URL(url).pathname} returned invalid JSON`);
  }
}

async function postJSON(url, body, fetchImpl) {
  const response = await fetchImpl(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal: AbortSignal.timeout(120000),
  });
  const text = await response.text();
  if (!response.ok) throw new Error(`POST ${new URL(url).pathname} returned HTTP ${response.status}: ${text}`);
  try {
    return JSON.parse(text);
  } catch {
    throw new Error(`POST ${new URL(url).pathname} returned invalid JSON`);
  }
}

function validateInput(input) {
  if (!input || typeof input.title !== 'string' || !input.title.trim() ||
      typeof input.sourceConnector !== 'string' || !input.sourceConnector.trim() ||
      typeof input.sourceMangaId !== 'string' || !input.sourceMangaId.trim() ||
      typeof input.targetConnector !== 'string' || !input.targetConnector.trim() ||
      typeof input.targetMangaId !== 'string' || !input.targetMangaId.trim() ||
      input.sourceConnector === input.targetConnector && input.sourceMangaId === input.targetMangaId ||
      !Array.isArray(input.chapterIds) || input.chapterIds.length === 0 || input.chapterIds.length > 1000 ||
      input.chapterIds.some((id) => typeof id !== 'string' || !id.trim()) ||
      new Set(input.chapterIds).size !== input.chapterIds.length) {
    throw new Error('input needs a title, distinct source and target, and 1–1000 unique chapter IDs');
  }
  const expectedLanguage = input.expectedLanguage || 'en';
  if (typeof expectedLanguage !== 'string' || !expectedLanguage.trim()) throw new Error('expectedLanguage must be a non-empty language code');
  const importSourceIfMissing = input.importSourceIfMissing === true;
  let sourceURL = input.sourceURL || '';
  if (sourceURL) {
    const url = new URL(sourceURL);
    if (url.protocol !== 'https:') throw new Error('sourceURL must use HTTPS');
    sourceURL = url.toString();
  }
  if (importSourceIfMissing && !sourceURL) throw new Error('sourceURL is required when importSourceIfMissing is true');
  if (input.importSourceIfMissing != null && typeof input.importSourceIfMissing !== 'boolean') {
    throw new Error('importSourceIfMissing must be a boolean');
  }
  return {
    ...input,
    title: input.title.trim(),
    expectedLanguage: expectedLanguage.trim(),
    sourceURL,
    importSourceIfMissing,
  };
}

async function getBookmarks(baseURL, query, fetchImpl) {
  const items = [];
  let expectedTotal = null;
  const limit = 500;
  for (let page = 1; expectedTotal === null || items.length < expectedTotal; page++) {
    const url = new URL('/api/bookmarks', baseURL);
    url.searchParams.set('q', query);
    url.searchParams.set('limit', String(limit));
    url.searchParams.set('page', String(page));
    const result = await getJSON(url, fetchImpl);
    if (!Number.isInteger(result.total) || !Array.isArray(result.items)) throw new Error('GET /api/bookmarks returned an invalid bookmark list');
    if (expectedTotal === null) expectedTotal = result.total;
    else if (result.total !== expectedTotal) throw new Error(`bookmark query changed during pagination (${expectedTotal} to ${result.total}); source linking stopped`);
    if (items.length + result.items.length > expectedTotal || (result.items.length === 0 && items.length < expectedTotal)) {
      throw new Error(`bookmark query returned an incomplete page ${page}; source linking stopped`);
    }
    items.push(...result.items);
  }
  return items;
}

function findSource(bookmarks, connector, mangaId) {
  const matches = [];
  for (const item of bookmarks) {
    for (const source of item.sources || []) {
      if (source.connector === connector && source.mangaId === mangaId) {
        matches.push({ ...source });
      }
    }
  }
  if (matches.length > 1) throw new Error(`bookmark source ${connector} ${mangaId} appears in multiple canonical titles`);
  return matches[0] || null;
}

async function findSourceByID(baseURL, connector, mangaId, fetchImpl) {
  const bookmarks = await getBookmarks(baseURL, mangaId, fetchImpl);
  return findSource(bookmarks, connector, mangaId);
}

async function getChapters(baseURL, connector, mangaId, cached, fetchImpl) {
  const url = new URL('/api/manga/chapters', baseURL);
  url.searchParams.set('connector', connector);
  url.searchParams.set('mangaId', mangaId);
  url.searchParams.set('cached', cached ? '1' : '0');
  const result = await getJSON(url, fetchImpl);
  if (!Array.isArray(result.chapters)) throw new Error('GET /api/manga/chapters returned an invalid chapter list');
  return result.chapters;
}

function chapterMap(chapters) {
  const byID = new Map();
  for (const chapter of chapters) {
    if (byID.has(chapter.id)) throw new Error(`source chapter list has duplicate ID ${chapter.id}`);
    byID.set(chapter.id, chapter);
  }
  return byID;
}

export async function buildCanonicalSourcePlan({ baseURL, input, fetchImpl = fetch }) {
  baseURL = normalizeBaseURL(baseURL);
  input = validateInput(input);
  const bookmarks = await getBookmarks(baseURL, input.title, fetchImpl);
  let source = findSource(bookmarks, input.sourceConnector, input.sourceMangaId);
  let target = findSource(bookmarks, input.targetConnector, input.targetMangaId);
  if (!source) source = await findSourceByID(baseURL, input.sourceConnector, input.sourceMangaId, fetchImpl);
  if (!target) target = await findSourceByID(baseURL, input.targetConnector, input.targetMangaId, fetchImpl);
  if (!target) throw new Error(`target bookmark ${input.targetConnector} ${input.targetMangaId} was not found`);
  if (!source && !input.importSourceIfMissing) throw new Error(`source bookmark ${input.sourceConnector} ${input.sourceMangaId} was not found`);

  const cached = source ? await getChapters(baseURL, input.sourceConnector, input.sourceMangaId, true, fetchImpl) : [];
  const byID = chapterMap(cached);
  const chapters = input.chapterIds.map((id) => {
    const chapter = byID.get(id);
    if (!chapter) return { id, title: '', language: input.expectedLanguage, downloaded: false, queueState: '', queueError: '', cached: false };
    return {
      id,
      title: String(chapter.title || ''),
      language: String(chapter.language || ''),
      downloaded: chapter.downloaded === true,
      downloadable: chapter.downloadable !== false,
      queueState: String(chapter.queueState || ''),
      queueError: String(chapter.queueError || ''),
      cached: true,
    };
  });

  return {
    schemaVersion: 1,
    createdAt: new Date().toISOString(),
    baseURL,
    title: input.title,
    expectedLanguage: input.expectedLanguage,
    source: {
      connector: input.sourceConnector,
      mangaId: input.sourceMangaId,
      url: input.sourceURL,
      importIfMissing: input.importSourceIfMissing,
      titleId: source?.titleId || '',
      sourceTitle: source?.sourceTitle || '',
    },
    target: {
      connector: input.targetConnector,
      mangaId: input.targetMangaId,
      titleId: target.titleId || '',
      sourceTitle: target.sourceTitle || '',
    },
    chapters,
    chapterIds: [...input.chapterIds],
    cachedChapterCount: chapters.filter((chapter) => chapter.cached).length,
    initiallyDownloadedChapterIds: chapters.filter((chapter) => chapter.downloaded).map((chapter) => chapter.id),
    initiallyQueuedChapterIds: chapters.filter((chapter) => ['queued', 'downloading'].includes(chapter.queueState)).map((chapter) => chapter.id),
    initiallyFailedChapterIds: chapters.filter((chapter) => chapter.queueState === 'error').map((chapter) => chapter.id),
    initiallyQueueableChapterIds: chapters.filter((chapter) => chapter.cached && !chapter.downloaded && !chapter.queueState && chapter.downloadable).map((chapter) => chapter.id),
  };
}

function validatePlan(plan, baseURL) {
  if (plan?.schemaVersion !== 1 || normalizeBaseURL(plan.baseURL) !== baseURL ||
      typeof plan.title !== 'string' || !plan.title || typeof plan.expectedLanguage !== 'string' || !plan.expectedLanguage ||
      !plan.source?.connector || !plan.source?.mangaId || !plan.target?.connector || !plan.target?.mangaId ||
      !Array.isArray(plan.chapterIds) || plan.chapterIds.length === 0 || plan.chapterIds.length > 1000 ||
      new Set(plan.chapterIds).size !== plan.chapterIds.length || !Array.isArray(plan.chapters) ||
      plan.chapters.length !== plan.chapterIds.length) {
    throw new Error('canonical-source plan is incomplete or belongs to a different HakuNeko server');
  }
  const chapterIds = new Set(plan.chapters.map((chapter) => chapter.id));
  if (chapterIds.size !== plan.chapterIds.length || plan.chapterIds.some((id) => !chapterIds.has(id))) {
    throw new Error('canonical-source plan has mismatched chapter IDs');
  }
  if (!plan.source.titleId && (!plan.source.importIfMissing || !plan.source.url)) {
    throw new Error('canonical-source plan has no source bookmark and no scan-disabled import URL');
  }
}

export async function applyCanonicalSourcePlan({ baseURL, plan, fetchImpl = fetch }) {
  baseURL = normalizeBaseURL(baseURL);
  validatePlan(plan, baseURL);
  let bookmarks = await getBookmarks(baseURL, plan.title, fetchImpl);
  let source = findSource(bookmarks, plan.source.connector, plan.source.mangaId);
  let target = findSource(bookmarks, plan.target.connector, plan.target.mangaId);
  if (!source) source = await findSourceByID(baseURL, plan.source.connector, plan.source.mangaId, fetchImpl);
  if (!target) target = await findSourceByID(baseURL, plan.target.connector, plan.target.mangaId, fetchImpl);
  if (!target || (plan.target.titleId && target.titleId !== plan.target.titleId)) {
    throw new Error('target bookmark changed since planning; no source link or queue request was sent');
  }
  let sourceImported = false;
  if (!source) {
    if (!plan.source.importIfMissing || !plan.source.url) throw new Error('source bookmark disappeared since planning; no source link or queue request was sent');
    const imported = await postJSON(new URL('/api/bookmarks/import-urls', baseURL), { text: plan.source.url, scan: false }, fetchImpl);
    if (imported.recognized !== 1 || (imported.invalid || []).length > 0) {
      const reasons = (Array.isArray(imported.invalid) ? imported.invalid : [])
        .map((item) => String(item?.error || '').trim())
        .filter(Boolean);
      const detail = reasons.length > 0 ? `: ${reasons.join('; ')}` : '';
      throw new Error(`source URL was not imported as one valid bookmark${detail}; no source link or chapter queue was sent`);
    }
    if (imported.scanStarted === true) throw new Error('source import unexpectedly started an automatic scan; inspect the live queue before continuing');
    sourceImported = imported.added === 1;
    bookmarks = await getBookmarks(baseURL, plan.title, fetchImpl);
    source = findSource(bookmarks, plan.source.connector, plan.source.mangaId);
    target = findSource(bookmarks, plan.target.connector, plan.target.mangaId);
    if (!source) source = await findSourceByID(baseURL, plan.source.connector, plan.source.mangaId, fetchImpl);
    if (!target) target = await findSourceByID(baseURL, plan.target.connector, plan.target.mangaId, fetchImpl);
  }
  if (!source || !target) throw new Error('source or target bookmark is missing after source import; no chapter queue was sent');
  if (!plan.source.titleId && !sourceImported && source.titleId !== target.titleId) {
    throw new Error('source appeared in a separate canonical title after planning; re-plan before linking or queueing');
  }
  if (plan.source.titleId && source.titleId !== plan.source.titleId && source.titleId !== target.titleId) {
    throw new Error('source bookmark moved to a different canonical title since planning; no source link or queue request was sent');
  }

  let chapters = await getChapters(baseURL, plan.source.connector, plan.source.mangaId, true, fetchImpl);
  const cachedByID = chapterMap(chapters);
  const needsRefresh = plan.chapterIds.some((id) => {
    const chapter = cachedByID.get(id);
    if (!chapter) return true;
    return chapter.downloadable === false && chapter.downloaded !== true &&
      !['queued', 'downloading'].includes(chapter.queueState);
  });
  if (needsRefresh) {
    chapters = await getChapters(baseURL, plan.source.connector, plan.source.mangaId, false, fetchImpl);
  }
  const byID = chapterMap(chapters);
  const selected = [];
  for (const planned of plan.chapters) {
    const chapter = byID.get(planned.id);
    if (!chapter) throw new Error(`chapter ${planned.id} not found in the refreshed source chapter list; no source link or queue request was sent`);
    const language = String(chapter.language || '');
    if (language !== plan.expectedLanguage) throw new Error(`chapter ${planned.id} language changed to ${language || 'unknown'}; no source link or queue request was sent`);
    if (planned.cached && planned.title && chapter.title !== planned.title) {
      throw new Error(`chapter ${planned.id} title changed since planning; no source link or queue request was sent`);
    }
    selected.push(chapter);
  }

  const queueChapterIds = [];
  let alreadyDownloaded = 0;
  let alreadyQueued = 0;
  let failedNotRetried = 0;
  let notDownloadable = 0;
  for (const chapter of selected) {
    if (chapter.downloaded === true) alreadyDownloaded++;
    else if (['queued', 'downloading'].includes(chapter.queueState)) alreadyQueued++;
    else if (chapter.queueState === 'error') failedNotRetried++;
    else if (chapter.downloadable === false) notDownloadable++;
    else queueChapterIds.push(chapter.id);
  }

  let linkedNow = false;
  if (source.titleId !== target.titleId) {
    await postJSON(new URL('/api/bookmarks/link-source', baseURL), {
      sourceConnector: plan.source.connector,
      sourceMangaId: plan.source.mangaId,
      targetConnector: plan.target.connector,
      targetMangaId: plan.target.mangaId,
    }, fetchImpl);
    linkedNow = true;
    bookmarks = await getBookmarks(baseURL, plan.title, fetchImpl);
    source = findSource(bookmarks, plan.source.connector, plan.source.mangaId);
    target = findSource(bookmarks, plan.target.connector, plan.target.mangaId);
    if (!source) source = await findSourceByID(baseURL, plan.source.connector, plan.source.mangaId, fetchImpl);
    if (!target) target = await findSourceByID(baseURL, plan.target.connector, plan.target.mangaId, fetchImpl);
    if (!source || !target || source.titleId !== target.titleId) throw new Error('source link request returned but canonical bookmark verification failed; inspect the live library before retrying');
  }

  let queued = 0;
  if (queueChapterIds.length > 0) {
    const result = await postJSON(new URL('/api/manga/queue-chapters', baseURL), {
      connector: plan.source.connector,
      mangaId: plan.source.mangaId,
      chapterIds: queueChapterIds,
    }, fetchImpl);
    if (!Number.isInteger(result.queued) || !Number.isInteger(result.requested) || result.requested !== queueChapterIds.length) {
      throw new Error('chapter queue request returned an invalid count; inspect the live queue before retrying');
    }
    queued = result.queued;
  }

  return {
    title: plan.title,
    sourceImported,
    linked: source.titleId === target.titleId,
    linkedNow,
    selected: plan.chapterIds.length,
    queued,
    queueRequested: queueChapterIds.length,
    alreadyDownloaded,
    alreadyQueued,
    failedNotRetried,
    notDownloadable,
  };
}

async function writePlan(path, plan) {
  await mkdir(dirname(path), { recursive: true });
  const temporaryPath = `${path}.tmp-${process.pid}`;
  await writeFile(temporaryPath, `${JSON.stringify(plan, null, 2)}\n`, { flag: 'wx', mode: 0o600 });
  try {
    await link(temporaryPath, path);
  } finally {
    await unlink(temporaryPath).catch(() => {});
  }
}

async function main(args) {
  const [mode, ...values] = args;
  if (mode === 'plan') {
    const [inputPath, rawPlanPath] = values;
    const path = durablePlanPath(rawPlanPath);
    const input = JSON.parse(await readFile(resolve(inputPath || ''), 'utf8'));
    const plan = await buildCanonicalSourcePlan({ baseURL: defaultBaseURL, input });
    await writePlan(path, plan);
    process.stdout.write(`${JSON.stringify({
      planPath: path,
      title: plan.title,
      source: plan.source,
      target: plan.target,
      selected: plan.chapterIds.length,
      cached: plan.cachedChapterCount,
      alreadyDownloaded: plan.initiallyDownloadedChapterIds.length,
      alreadyQueued: plan.initiallyQueuedChapterIds.length,
      alreadyFailed: plan.initiallyFailedChapterIds.length,
    }, null, 2)}\n`);
    return;
  }
  if (mode === 'apply') {
    const [rawPlanPath] = values;
    const path = durablePlanPath(rawPlanPath);
    const plan = JSON.parse(await readFile(path, 'utf8'));
    const result = await applyCanonicalSourcePlan({ baseURL: defaultBaseURL, plan });
    process.stdout.write(`${JSON.stringify({ planPath: path, ...result }, null, 2)}\n`);
    return;
  }
  throw new Error('usage: link-canonical-source.mjs plan INPUT.json PLAN.json | apply PLAN.json');
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2)).catch((error) => {
    process.stderr.write(`${error.message}\n`);
    process.exitCode = 1;
  });
}
