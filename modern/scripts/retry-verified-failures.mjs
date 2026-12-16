import { constants } from 'node:fs';
import { copyFile, lstat, readFile, unlink, writeFile } from 'node:fs/promises';
import { basename, dirname, resolve } from 'node:path';
import { homedir, tmpdir } from 'node:os';
import { fileURLToPath } from 'node:url';

const defaultBaseURL = process.env.HAKUNEKO_URL || 'http://127.0.0.1:4077';
const queueLimit = 500;
const retryArchiveDir = resolve(homedir(), '.local/state/codex/hakuneko-faulty-source-audit-20261215');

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

export async function archiveAndRemoveRetryPlan({ planPath, archivePath, archiveDir = retryArchiveDir }) {
  const source = privatePlanPath(planPath);
  const archive = resolve(archivePath || '');
  const allowedArchiveDir = resolve(archiveDir);
  if (dirname(archive) !== allowedArchiveDir || !/^retry-plan-[a-z0-9-]+\.json$/i.test(basename(archive))) {
    throw new Error(`retry-plan archive must be named retry-plan-*.json directly under ${allowedArchiveDir}`);
  }

  const sourceStat = await lstat(source);
  if (!sourceStat.isFile() || sourceStat.isSymbolicLink()) throw new Error('retry plan must be a regular, non-symlink file');
  const sourceContents = await readFile(source);
  let plan;
  try {
    plan = JSON.parse(sourceContents.toString('utf8'));
  } catch {
    throw new Error('retry plan is not valid JSON; keeping the /tmp file');
  }
  if (plan?.schemaVersion !== 1 || !plan.connector || !plan.errorPrefix || !Array.isArray(plan.candidates) || plan.candidates.length === 0 ||
      plan.candidates.some((item) => item.connector !== plan.connector || !item.mangaId || !item.chapterId || !String(item.error || '').startsWith(plan.errorPrefix))) {
    throw new Error('retry plan is incomplete or has an unsupported shape; keeping the /tmp file');
  }

  await copyFile(source, archive, constants.COPYFILE_EXCL);
  const archivedContents = await readFile(archive);
  if (!sourceContents.equals(archivedContents)) {
    throw new Error('archived retry plan did not verify; keeping both copies for recovery');
  }
  await unlink(source);
  return { planPath: source, archivePath: archive, bytes: sourceContents.length, connector: plan.connector, selected: plan.candidates.length };
}

async function getQueue(baseURL, query, fetchImpl) {
  const items = [];
  let expectedTotal = null;
  for (let page = 1; expectedTotal === null || items.length < expectedTotal; page++) {
    const url = new URL('/api/queue', baseURL);
    url.searchParams.set('q', query);
    url.searchParams.set('limit', String(queueLimit));
    url.searchParams.set('page', String(page));
    const response = await fetchImpl(url, { signal: AbortSignal.timeout(20000) });
    if (!response.ok) {
      throw new Error(`GET /api/queue returned HTTP ${response.status}: ${await response.text()}`);
    }
    const queue = await response.json();
    if (!Number.isInteger(queue.total) || !Array.isArray(queue.items)) {
      throw new Error('GET /api/queue returned an invalid queue shape');
    }
    if (expectedTotal === null) expectedTotal = queue.total;
    else if (queue.total !== expectedTotal) throw new Error(`queue query changed during pagination (${expectedTotal} to ${queue.total}); retry planning stopped`);
    if (items.length + queue.items.length > expectedTotal || (queue.items.length === 0 && items.length < expectedTotal)) {
      throw new Error(`queue query returned an incomplete page ${page}; retry planning stopped`);
    }
    items.push(...queue.items);
  }
  const unique = new Set(items.map(queueKey));
  if (unique.size !== items.length) throw new Error('queue changed during pagination and returned duplicate rows; retry planning stopped');
  return items;
}

function queueKey(item) {
  return `${item.connector}\0${item.mangaId}\0${item.chapterId}`;
}

export async function buildRetryPlan({ baseURL, connector, errorPrefix, errorContains = '', fetchImpl = fetch }) {
  baseURL = normalizeBaseURL(baseURL);
  connector = String(connector || '').trim();
  errorPrefix = String(errorPrefix || '').trim();
  errorContains = String(errorContains || '').trim();
  if (!connector || !errorPrefix) throw new Error('connector and error prefix are required');

  const query = errorContains || errorPrefix;
  const items = await getQueue(baseURL, query, fetchImpl);
  const candidates = items
    .filter((item) => item.connector === connector && item.state === 'error' && String(item.error || '').startsWith(errorPrefix) && (!errorContains || String(item.error || '').includes(errorContains)))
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
    errorContains,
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
    if (item.connector !== plan.connector || !item.mangaId || !item.chapterId || !String(item.error || '').startsWith(plan.errorPrefix) ||
      (plan.errorContains && !String(item.error || '').includes(plan.errorContains))) {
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

  const query = plan.errorContains || plan.errorPrefix;
  const currentItems = await getQueue(baseURL, query, fetchImpl);
  const currentByKey = new Map(currentItems.map((item) => [queueKey(item), item]));
  let stillFailed = 0;
  for (const candidate of plan.candidates) {
    const current = currentByKey.get(queueKey(candidate));
    const error = String(current?.error || '');
    if (current?.state === 'error' && error.startsWith(plan.errorPrefix) && (!plan.errorContains || error.includes(plan.errorContains))) stillFailed++;
  }
  return { selected: plan.candidates.length, retried, alreadyMoved, stillFailed, noLongerFailed: plan.candidates.length - stillFailed };
}

async function main(args) {
  const [mode, ...values] = args;
  if (mode === 'plan') {
    const [connector, errorPrefix, errorContains, rawPath] = values;
    const path = privatePlanPath(rawPath);
    const plan = await buildRetryPlan({ baseURL: defaultBaseURL, connector, errorPrefix, errorContains });
    await writeFile(path, `${JSON.stringify(plan, null, 2)}\n`, { flag: 'wx', mode: 0o600 });
    process.stdout.write(`${JSON.stringify({ planPath: path, connector: plan.connector, errorPrefix: plan.errorPrefix, errorContains: plan.errorContains, queryRows: plan.queryRows, selected: plan.candidates.length, sample: plan.candidates.slice(0, 5) }, null, 2)}\n`);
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
  if (mode === 'archive-clean') {
    const [planPath, archivePath] = values;
    const result = await archiveAndRemoveRetryPlan({ planPath, archivePath });
    process.stdout.write(`${JSON.stringify(result, null, 2)}\n`);
    return;
  }
  throw new Error('usage: retry-verified-failures.mjs plan <connector> <error-prefix> <error-contains> <plan-path> | apply <plan-path> | archive-clean <plan-path> <archive-path>');
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2)).catch((error) => {
    process.stderr.write(`${error.message}\n`);
    process.exitCode = 1;
  });
}
