import { link, mkdir, readFile, unlink, writeFile } from 'node:fs/promises';
import { basename, dirname, resolve } from 'node:path';
import { homedir } from 'node:os';
import { fileURLToPath } from 'node:url';

const defaultBaseURL = process.env.HAKUNEKO_URL || 'http://127.0.0.1:4077';
const queueLimit = 500;
const planDirectory = resolve(homedir(), '.local/state/codex/hakuneko-queue-skip');

function normalizeBaseURL(value) {
  const url = new URL(value);
  return url.toString().replace(/\/$/, '');
}

function durablePlanPath(value) {
  const path = resolve(value || '');
  if (dirname(path) !== planDirectory || !/^queue-skip-[a-z0-9-]+\.json$/i.test(basename(path))) {
    throw new Error(`queue skip plan must be named queue-skip-*.json directly under ${planDirectory}`);
  }
  return path;
}

function queueKey(item) {
  return `${item.connector}\0${item.mangaId}\0${item.chapterId}`;
}

async function getJSON(url, fetchImpl) {
  const response = await fetchImpl(url, { signal: AbortSignal.timeout(30000) });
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

async function getQueue(baseURL, query, fetchImpl) {
  const items = [];
  let expectedTotal = null;
  for (let page = 1; expectedTotal === null || items.length < expectedTotal; page++) {
    const url = new URL('/api/queue', baseURL);
    url.searchParams.set('q', query);
    url.searchParams.set('limit', String(queueLimit));
    url.searchParams.set('page', String(page));
    const queue = await getJSON(url, fetchImpl);
    if (!Number.isInteger(queue.total) || !Array.isArray(queue.items)) {
      throw new Error('GET /api/queue returned an invalid queue shape');
    }
    if (expectedTotal === null) expectedTotal = queue.total;
    else if (queue.total !== expectedTotal) {
      throw new Error(`queue query changed during pagination (${expectedTotal} to ${queue.total}); skip planning stopped`);
    }
    if (items.length + queue.items.length > expectedTotal || (queue.items.length === 0 && items.length < expectedTotal)) {
      throw new Error(`queue query returned an incomplete page ${page}; skip planning stopped`);
    }
    items.push(...queue.items);
  }
  if (new Set(items.map(queueKey)).size !== items.length) throw new Error('queue query returned duplicate rows');
  return items;
}

async function getCachedChapters(baseURL, entry, fetchImpl) {
  const url = new URL('/api/manga/chapters', baseURL);
  url.searchParams.set('connector', entry.connector);
  url.searchParams.set('mangaId', entry.mangaId);
  url.searchParams.set('cached', '1');
  const result = await getJSON(url, fetchImpl);
  if (!Array.isArray(result.chapters)) throw new Error('GET /api/manga/chapters returned an invalid chapter list');
  return result.chapters;
}

function validateSpec(item) {
  const expectedState = item?.expectedState ?? 'error';
  if (!item || typeof item.connector !== 'string' || !item.connector.trim() ||
      typeof item.mangaId !== 'string' || !item.mangaId.trim() ||
      typeof item.mangaTitle !== 'string' || !item.mangaTitle.trim() ||
      typeof item.queueQuery !== 'string' || !item.queueQuery.trim() ||
      !['error', 'queued'].includes(expectedState) ||
      (expectedState === 'error' && (typeof item.expectedErrorContains !== 'string' || !item.expectedErrorContains.trim())) ||
      (expectedState === 'queued' && item.expectedErrorContains != null && item.expectedErrorContains !== '') ||
      typeof item.reason !== 'string' || !item.reason.trim() || item.reason.length > 1000 ||
      !Array.isArray(item.chapterIds) || item.chapterIds.length === 0 || item.chapterIds.length > 1000 ||
      item.chapterIds.some((id) => typeof id !== 'string' || !id.trim())) {
    throw new Error('each queue skip entry needs connector, mangaId, mangaTitle, queueQuery, a supported expectedState, reason, and 1–1000 chapterIds');
  }
  if (new Set(item.chapterIds).size !== item.chapterIds.length) throw new Error(`queue skip entry has duplicate chapter IDs for ${item.mangaTitle}`);
}

export async function buildQueueSkipPlan({ baseURL, input, fetchImpl = fetch }) {
  baseURL = normalizeBaseURL(baseURL);
  if (!Array.isArray(input) || input.length === 0) throw new Error('queue skip input must be a non-empty JSON array');

  const allKeys = new Set();
  const entries = [];
  for (const item of input) {
    validateSpec(item);
    const expectedState = item.expectedState ?? 'error';
    const expectedErrorContains = item.expectedErrorContains ?? '';
    const rows = await getQueue(baseURL, item.queueQuery, fetchImpl);
    const rowByKey = new Map(rows.map((row) => [queueKey(row), row]));
    const chapters = [];
    for (const chapterId of item.chapterIds) {
      const key = queueKey({ connector: item.connector, mangaId: item.mangaId, chapterId });
      if (allKeys.has(key)) throw new Error(`queue skip input repeats chapter ${chapterId}`);
      allKeys.add(key);
      const row = rowByKey.get(key);
      if (!row) throw new Error(`planned chapter ${chapterId} was not found by queue search for ${item.mangaTitle}`);
      if (row.state !== expectedState) throw new Error(`planned chapter ${chapterId} is not a ${expectedState} row for ${item.mangaTitle}`);
      if (expectedState === 'error' && !String(row.error || '').includes(expectedErrorContains)) {
        throw new Error(`planned chapter ${chapterId} is not an error matching the expected text for ${item.mangaTitle}`);
      }
      if (expectedState === 'queued' && String(row.error || '') !== '') {
        throw new Error(`planned chapter ${chapterId} is queued with an unexpected error for ${item.mangaTitle}`);
      }
      if (row.mangaTitle !== item.mangaTitle) throw new Error(`planned chapter ${chapterId} title changed from ${item.mangaTitle}`);
      chapters.push({
        chapterId: row.chapterId,
        title: row.title,
        language: row.language,
        error: String(row.error || ''),
        updatedAt: row.updatedAt,
      });
    }
    entries.push({
      connector: item.connector,
      mangaId: item.mangaId,
      mangaTitle: item.mangaTitle,
      queueQuery: item.queueQuery,
      expectedState,
      expectedErrorContains,
      reason: item.reason.trim(),
      chapters,
    });
  }

  return { schemaVersion: 1, createdAt: new Date().toISOString(), baseURL, entries };
}

function validatePlan(plan, baseURL) {
  if (plan?.schemaVersion !== 1 || !Array.isArray(plan.entries) || plan.entries.length === 0) {
    throw new Error('queue skip plan is empty or has an unsupported schema');
  }
  if (normalizeBaseURL(plan.baseURL) !== baseURL) throw new Error('queue skip plan belongs to a different HakuNeko server');
  const seen = new Set();
  for (const entry of plan.entries) {
    const expectedState = entry.expectedState ?? 'error';
    if (!entry.connector || !entry.mangaId || !entry.mangaTitle || !entry.queueQuery ||
        !['error', 'queued'].includes(expectedState) ||
        (expectedState === 'error' && !entry.expectedErrorContains) ||
        (expectedState === 'queued' && entry.expectedErrorContains) ||
        !entry.reason || entry.reason.length > 1000 ||
        !Array.isArray(entry.chapters) || entry.chapters.length === 0 || entry.chapters.length > 1000) {
      throw new Error('queue skip plan contains an incomplete entry');
    }
    for (const chapter of entry.chapters) {
      if (!chapter.chapterId || !chapter.title ||
          (expectedState === 'error' && (!chapter.error || !chapter.error.includes(entry.expectedErrorContains))) ||
          (expectedState === 'queued' && chapter.error !== '')) {
        throw new Error('queue skip plan contains an incomplete or unexpected chapter');
      }
      const key = queueKey({ connector: entry.connector, mangaId: entry.mangaId, chapterId: chapter.chapterId });
      if (seen.has(key)) throw new Error(`queue skip plan contains duplicate chapter ${chapter.chapterId}`);
      seen.add(key);
    }
  }
}

export async function applyQueueSkipPlan({ baseURL, plan, fetchImpl = fetch }) {
  baseURL = normalizeBaseURL(baseURL);
  validatePlan(plan, baseURL);

  const queries = new Map();
  for (const entry of plan.entries) {
    if (!queries.has(entry.queueQuery)) queries.set(entry.queueQuery, await getQueue(baseURL, entry.queueQuery, fetchImpl));
  }
  const cachedChapters = new Map();
  for (const entry of plan.entries) {
    const expectedState = entry.expectedState ?? 'error';
    const rowByKey = new Map(queries.get(entry.queueQuery).map((row) => [queueKey(row), row]));
    const sourceKey = `${entry.connector}\0${entry.mangaId}`;
    if (!cachedChapters.has(sourceKey)) {
      cachedChapters.set(sourceKey, await getCachedChapters(baseURL, entry, fetchImpl));
    }
    const chapterByID = new Map(cachedChapters.get(sourceKey).map((chapter) => [chapter.id, chapter]));
    for (const chapter of entry.chapters) {
      const row = rowByKey.get(queueKey({ connector: entry.connector, mangaId: entry.mangaId, chapterId: chapter.chapterId }));
      if (row?.state !== expectedState || String(row.error || '') !== chapter.error || row.updatedAt !== chapter.updatedAt ||
          row.mangaTitle !== entry.mangaTitle || row.title !== chapter.title) {
        throw new Error(`queue row ${chapter.chapterId} changed since planning; no skips were applied`);
      }
      const cached = chapterByID.get(chapter.chapterId);
      if (!cached || cached.queueState !== expectedState || String(cached.queueError || '') !== chapter.error) {
        throw new Error(`cached chapter ${chapter.chapterId} changed since planning; no skips were applied`);
      }
    }
  }

  const results = [];
  for (const entry of plan.entries) {
    const chapterIds = entry.chapters.map((chapter) => chapter.chapterId);
    const result = await postJSON(new URL('/api/queue/skip', baseURL), {
      connector: entry.connector,
      mangaId: entry.mangaId,
      chapterIds,
      reason: entry.reason,
    }, fetchImpl);
    if (result.skipped !== chapterIds.length || result.unchanged !== 0) {
      throw new Error(`skip accepted ${result.skipped} of ${chapterIds.length} planned rows for ${entry.mangaTitle}; verify live queue before retrying`);
    }
    results.push({ title: entry.mangaTitle, selected: chapterIds.length, skipped: result.skipped });
  }

  for (const entry of plan.entries) {
    const chapters = await getCachedChapters(baseURL, entry, fetchImpl);
    const chapterByID = new Map(chapters.map((chapter) => [chapter.id, chapter]));
    for (const chapter of entry.chapters) {
      const cached = chapterByID.get(chapter.chapterId);
      if (cached?.queueState !== 'skipped' || cached.queueError !== entry.reason) {
        throw new Error(`skipped chapter ${chapter.chapterId} did not verify with the recorded reason`);
      }
    }
  }
  return { selected: results.reduce((sum, item) => sum + item.selected, 0), skipped: results.reduce((sum, item) => sum + item.skipped, 0), verified: true, entries: results };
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
    const input = JSON.parse(await readFile(inputPath, 'utf8'));
    const plan = await buildQueueSkipPlan({ baseURL: defaultBaseURL, input });
    await writePlan(path, plan);
    process.stdout.write(`${JSON.stringify({ planPath: path, selected: plan.entries.reduce((sum, entry) => sum + entry.chapters.length, 0), entries: plan.entries.map((entry) => ({ connector: entry.connector, mangaId: entry.mangaId, title: entry.mangaTitle, chapters: entry.chapters.length, sample: entry.chapters.slice(0, 5) })) }, null, 2)}\n`);
    return;
  }
  if (mode === 'apply') {
    const [rawPlanPath] = values;
    const path = durablePlanPath(rawPlanPath);
    const plan = JSON.parse(await readFile(path, 'utf8'));
    const result = await applyQueueSkipPlan({ baseURL: defaultBaseURL, plan });
    process.stdout.write(`${JSON.stringify({ planPath: path, ...result }, null, 2)}\n`);
    return;
  }
  throw new Error('usage: skip-verified-queue.mjs plan INPUT.json PLAN.json | apply PLAN.json');
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2)).catch((error) => {
    process.stderr.write(`${error.message}\n`);
    process.exitCode = 1;
  });
}
