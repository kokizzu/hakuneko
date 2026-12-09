import { mkdir, readFile, rename, writeFile } from 'node:fs/promises';
import { dirname } from 'node:path';

const [mode, inputPath, outputPath] = process.argv.slice(2);
const baseURL = (process.env.HAKUNEKO_BASE_URL || 'http://127.0.0.1:4077').replace(/\/$/, '');

function fail(message) {
  console.error(message);
  process.exitCode = 1;
}

async function getJSON(path) {
  const response = await fetch(`${baseURL}${path}`, { signal: AbortSignal.timeout(30000) });
  const text = await response.text();
  if (!response.ok) throw new Error(`GET ${path} returned ${response.status}: ${text}`);
  try {
    return JSON.parse(text);
  } catch (error) {
    throw new Error(`GET ${path} returned invalid JSON: ${error.message}`);
  }
}

async function postJSON(path, body) {
  const response = await fetch(`${baseURL}${path}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal: AbortSignal.timeout(120000),
  });
  const text = await response.text();
  if (!response.ok) throw new Error(`POST ${path} returned ${response.status}: ${text}`);
  try {
    return JSON.parse(text);
  } catch (error) {
    throw new Error(`POST ${path} returned invalid JSON: ${error.message}`);
  }
}

function sortedFiles(files) {
  if (!Array.isArray(files) || files.some((file) => typeof file !== 'string')) {
    throw new Error('file list must be an array of paths');
  }
  return [...files].sort();
}

async function atomicJSON(path, value) {
  await mkdir(dirname(path), { recursive: true });
  const temporaryPath = `${path}.tmp-${process.pid}`;
  await writeFile(temporaryPath, `${JSON.stringify(value, null, 2)}\n`, { mode: 0o600 });
  await rename(temporaryPath, path);
}

async function makePlan(specPath, planPath) {
  const spec = JSON.parse(await readFile(specPath, 'utf8'));
  if (!Array.isArray(spec) || spec.length === 0) throw new Error('input must be a non-empty JSON array');
  const entries = [];
  for (const item of spec) {
    if (!item || typeof item.connector !== 'string' || typeof item.mangaId !== 'string' || typeof item.reason !== 'string' || !item.reason.trim()) {
      throw new Error('each input entry needs connector, mangaId, and a non-empty reason');
    }
    const query = new URLSearchParams({ connector: item.connector, mangaId: item.mangaId });
    const preview = await getJSON(`/api/bookmarks/removal-preview?${query}`);
    if (preview.connector !== item.connector || preview.mangaId !== item.mangaId || typeof preview.title !== 'string') {
      throw new Error(`removal preview did not match ${item.connector} ${item.mangaId}`);
    }
    entries.push({
      connector: item.connector,
      mangaId: item.mangaId,
      title: preview.title,
      reason: item.reason.trim(),
      expectedFiles: sortedFiles(preview.files),
    });
  }
  const plan = { schemaVersion: 1, createdAt: new Date().toISOString(), baseURL, entries };
  await atomicJSON(planPath, plan);
  console.log(JSON.stringify({ planPath, baseURL, entries: entries.map(({ connector, mangaId, title, reason, expectedFiles }) => ({ connector, mangaId, title, reason, files: expectedFiles.length, expectedFiles })) }, null, 2));
}

async function applyPlan(planPath) {
  const plan = JSON.parse(await readFile(planPath, 'utf8'));
  if (plan.schemaVersion !== 1 || plan.baseURL !== baseURL || !Array.isArray(plan.entries) || plan.entries.length === 0) {
    throw new Error('plan schema or base URL does not match this running HakuNeko instance');
  }

  const reviewed = [];
  for (const entry of plan.entries) {
    const query = new URLSearchParams({ connector: entry.connector, mangaId: entry.mangaId });
    const preview = await getJSON(`/api/bookmarks/removal-preview?${query}`);
    if (preview.title !== entry.title || JSON.stringify(sortedFiles(preview.files)) !== JSON.stringify(sortedFiles(entry.expectedFiles))) {
      throw new Error(`bookmark or file list changed since the plan for ${entry.title}; generate and review a fresh plan`);
    }
    reviewed.push(entry);
  }

  const results = [];
  for (const entry of reviewed) {
    const result = await postJSON('/api/bookmarks/detach', {
      connector: entry.connector,
      mangaId: entry.mangaId,
      reason: entry.reason,
      expectedFiles: sortedFiles(entry.expectedFiles),
    });
    if (!result.detached || JSON.stringify(sortedFiles(result.preservedFiles)) !== JSON.stringify(sortedFiles(entry.expectedFiles))) {
      throw new Error(`detach response did not confirm preservation of the reviewed files for ${entry.title}`);
    }
    results.push(result);
    console.log(JSON.stringify({ detached: result.title, preservedChapters: result.preservedChapters, lastReadStatus: result.lastReadStatus, lastReadPage: result.lastReadPage, preservedFiles: result.preservedFiles.length }));
  }
  console.log(JSON.stringify({ completed: results.length, planPath }));
}

if (mode === 'plan' && inputPath && outputPath) {
  await makePlan(inputPath, outputPath).catch((error) => fail(error.message));
} else if (mode === 'apply' && inputPath && !outputPath) {
  await applyPlan(inputPath).catch((error) => fail(error.message));
} else {
  fail('usage: node detach-bookmarks.mjs plan INPUT.json PLAN.json | apply PLAN.json');
}
