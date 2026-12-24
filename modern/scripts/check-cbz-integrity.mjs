#!/usr/bin/env node
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, realpathSync, renameSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';

const [inputPath, reportPath] = process.argv.slice(2);
if (!inputPath || !reportPath) {
  console.error('Usage: make check-cbz-integrity CBZ_INTEGRITY_INPUT=... CBZ_INTEGRITY_REPORT=...');
  process.exit(2);
}

const input = JSON.parse(readFileSync(inputPath, 'utf8'));
if (typeof input.root !== 'string' || !Array.isArray(input.archiveErrors)) {
  throw new Error('input must contain a root and an archiveErrors array');
}
const root = realpathSync(input.root);
const seen = new Set();
const items = [];

for (const row of input.archiveErrors) {
  if (!row || typeof row.archivePath !== 'string' || row.archivePath.trim() === '') {
    throw new Error('each archive error must contain a non-empty archivePath');
  }
  const archivePath = path.isAbsolute(row.archivePath) ? path.resolve(row.archivePath) : path.resolve(root, row.archivePath);
  const relativePath = path.relative(root, archivePath);
  if (relativePath === '..' || relativePath.startsWith(`..${path.sep}`) || path.isAbsolute(relativePath)) {
    throw new Error(`archive path escapes the inventory root: ${row.archivePath}`);
  }
  if (seen.has(archivePath)) throw new Error(`duplicate archive path in input: ${row.archivePath}`);
  seen.add(archivePath);

  const item = { archivePath, inventoryError: row.error || '' };
  try {
    const resolvedPath = realpathSync(archivePath);
    const resolvedRelativePath = path.relative(root, resolvedPath);
    if (resolvedRelativePath === '..' || resolvedRelativePath.startsWith(`..${path.sep}`) || path.isAbsolute(resolvedRelativePath)) {
      item.status = 'outside-root';
      item.error = 'resolved archive path escapes the inventory root';
      items.push(item);
      continue;
    }
    const info = statSync(resolvedPath);
    if (!info.isFile()) {
      item.status = 'not-file';
      item.error = 'archive path is not a regular file';
      items.push(item);
      continue;
    }
    item.bytes = info.size;
    const result = spawnSync('unzip', ['-t', resolvedPath], { encoding: 'utf8', stdio: ['ignore', 'ignore', 'pipe'] });
    if (result.error) {
      item.status = 'tool-error';
      item.error = result.error.message;
    } else if (result.status === 0) {
      item.status = 'valid-zip';
    } else {
      item.status = 'invalid-zip';
      item.exitCode = result.status;
      item.error = (result.stderr || `unzip -t exited with ${result.status}`).trim().slice(0, 1200);
    }
  } catch (error) {
    item.status = error.code === 'ENOENT' ? 'missing' : 'check-error';
    item.error = String(error.message || error).slice(0, 1200);
  }
  items.push(item);
}

const counts = items.reduce((summary, item) => {
  summary[item.status] = (summary[item.status] || 0) + 1;
  return summary;
}, {});
const report = {
  version: 1,
  generatedAt: new Date().toISOString(),
  inputPath: path.resolve(inputPath),
  root,
  counts,
  items,
};
const output = path.resolve(reportPath);
if (existsSync(output)) throw new Error(`refusing to overwrite an existing report: ${output}`);
mkdirSync(path.dirname(output), { recursive: true });
const temporary = `${output}.tmp-${process.pid}`;
writeFileSync(temporary, `${JSON.stringify(report, null, 2)}\n`, { flag: 'wx', mode: 0o600 });
renameSync(temporary, output);
console.log(`tested ${items.length} exact archives: ${JSON.stringify(counts)}; report ${output}`);
