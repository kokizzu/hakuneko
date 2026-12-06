import { readFile, writeFile } from 'node:fs/promises';
import { basename, dirname, resolve } from 'node:path';
import { tmpdir } from 'node:os';
import { fileURLToPath } from 'node:url';

const defaultBaseURL = process.env.HAKUNEKO_URL || 'http://127.0.0.1:4077';
const queueLimit = 500;

function normalizeBaseURL(value) {
  const url = new URL(value);
  return url.toString().replace(/\/$/, '');
}

function privatePlanPath(value) {
  const path = resolve(value || '');
  if (dirname(path) !== tmpdir() || !basename(path).startsWith('hakuneko-retry-')) {
    throw new Error(`retry plan must be a named file directly under ${tmpdir()}`);
  }
  return path;
}

async function getQueue(baseURL, connector, fetchImpl) {
  const url = new URL('/api/queue', baseURL);
  url.searchParams.set('q', connector);
  url.searchParams.set('limit', String(queueLimit));
  const response = await fetchImpl(url, { signal: AbortSignal.timeout(20000) });
  if (!response.ok) {
    throw new Error(`GET /api/queue returned HTTP ${response.status}: ${await response.text()}`);
  }
  const queue = await response.json();
  if (!Number.isInteger(queue.total) || !Array.isArray(queue.items)) {
    throw new Error('GET /api/queue returned an invalid queue shape');
  }
  if (queue.total > queueLimit || queue.items.length !== queue.total) {
    throw new Error(`connector ${connector} has ${queue.total} visible queue rows; retry planning is limited to ${queueLimit} rows for a stable snapshot`);
  }
  return queue.items;
}

function queueKey(item) {
  return `${item.connector}\0${item.mangaId}\0${item.chapterId}`;
}

export async function buildRetryPlan({ baseURL, connector, errorPrefix, fetchImpl = fetch }) {
  baseURL = normalizeBaseURL(baseURL);
  connector = String(connector || '').trim();
  errorPrefix = String(errorPrefix || '').trim();
  if (!connector || !errorPrefix) throw new Error('connector and error prefix are required');

  const items = await getQueue(baseURL, connector, fetchImpl);
  const candidates = items
    .filter((item) => item.connector === connector && item.state === 'error' && String(item.error || '').startsWith(errorPrefix))
    .map(({ connector: itemConnector, mangaId, mangaTitle, chapterId, title, language, error, updatedAt }) => ({
      connector: itemConnector, mangaId, mangaTitle, chapterId, title, language, error, updatedAt,
    }))
    .sort((left, right) => String(left.mangaTitle || '').localeCompare(String(right.mangaTitle || '')) ||
      String(left.title || '').localeCompare(String(right.title || ''), undefined, { numeric: true }) || left.chapterId.localeCompare(right.chapterId));

  const unique = new Set(candidates.map(queueKey));
  if (unique.size !== candidates.length) throw new Error(`queue search returned duplicate failed rows for ${connector}`);
  if (candidates.length === 0) throw new Error(`no failed queue rows match ${connector} and ${JSON.stringify(errorPrefix)}`);

  return {
    schemaVersion: 1,
    createdAt: new Date().toISOString(),
    baseURL,
    connector,
    errorPrefix,
    queryRows: items.length,
    candidates,
  };
}

export async function applyRetryPlan({ baseURL, plan, fetchImpl = fetch }) {
  baseURL = normalizeBaseURL(baseURL);
  if (plan?.schemaVersion !== 1 || !Array.isArray(plan.candidates) || plan.candidates.length === 0) {
    throw new Error('retry plan is empty or has an unsupported schema');
  }
  if (normalizeBaseURL(plan.baseURL) !== baseURL) throw new Error('retry plan belongs to a different HakuNeko server');
  if (!plan.connector || !plan.errorPrefix) throw new Error('retry plan is missing connector or error prefix');

  const seen = new Set();
  for (const item of plan.candidates) {
    if (item.connector !== plan.connector || !item.mangaId || !item.chapterId || !String(item.error || '').startsWith(plan.errorPrefix)) {
      throw new Error('retry plan contains an item outside its connector/error selection');
    }
    const key = queueKey(item);
    if (seen.has(key)) throw new Error('retry plan contains duplicate chapter IDs');
    seen.add(key);
  }

  let retried = 0;
  let alreadyMoved = 0;
  for (const item of plan.candidates) {
    let response;
    try {
      response = await fetchImpl(new URL('/api/queue/retry', baseURL), {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ connector: item.connector, mangaId: item.mangaId, chapterId: item.chapterId }),
        signal: AbortSignal.timeout(20000),
      });
    } catch (error) {
      throw new Error(`retry stopped after ${retried} accepted and ${alreadyMoved} already moved: ${error.message}`);
    }
    if (response.ok) {
      retried++;
    } else if (response.status === 409) {
      alreadyMoved++;
    } else {
      const detail = await response.text();
      throw new Error(`retry stopped after ${retried} accepted and ${alreadyMoved} already moved; ${item.chapterId} returned HTTP ${response.status}: ${detail}`);
    }
  }

  const currentItems = await getQueue(baseURL, plan.connector, fetchImpl);
  const currentByKey = new Map(currentItems.map((item) => [queueKey(item), item]));
  let queued = 0;
  let downloading = 0;
  let stillFailed = 0;
  let notListed = 0;
  for (const candidate of plan.candidates) {
    const current = currentByKey.get(queueKey(candidate));
    if (!current) notListed++;
    else if (current.state === 'queued') queued++;
    else if (current.state === 'downloading') downloading++;
    else if (current.state === 'error') stillFailed++;
  }
  return { selected: plan.candidates.length, retried, alreadyMoved, queued, downloading, stillFailed, notListed };
}

async function main(args) {
  const [mode, ...values] = args;
  if (mode === 'plan') {
    const [connector, errorPrefix, rawPath] = values;
    const path = privatePlanPath(rawPath);
    const plan = await buildRetryPlan({ baseURL: defaultBaseURL, connector, errorPrefix });
    await writeFile(path, `${JSON.stringify(plan, null, 2)}\n`, { flag: 'wx', mode: 0o600 });
    process.stdout.write(`${JSON.stringify({ planPath: path, connector: plan.connector, errorPrefix: plan.errorPrefix, queryRows: plan.queryRows, selected: plan.candidates.length, sample: plan.candidates.slice(0, 5) }, null, 2)}\n`);
    return;
  }
  if (mode === 'apply') {
    const [rawPath] = values;
    const path = privatePlanPath(rawPath);
    const plan = JSON.parse(await readFile(path, 'utf8'));
    const result = await applyRetryPlan({ baseURL: defaultBaseURL, plan });
    process.stdout.write(`${JSON.stringify({ planPath: path, connector: plan.connector, errorPrefix: plan.errorPrefix, ...result }, null, 2)}\n`);
    return;
  }
  throw new Error('usage: retry-verified-failures.mjs plan <connector> <error-prefix> <plan-path> | apply <plan-path>');
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2)).catch((error) => {
    process.stderr.write(`${error.message}\n`);
    process.exitCode = 1;
  });
}
