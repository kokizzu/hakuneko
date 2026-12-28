#!/usr/bin/env node
import { spawnSync } from 'node:child_process';
import { closeSync, existsSync, mkdirSync, openSync, readFileSync, readSync, realpathSync, renameSync, statSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

export function detectArchiveFormat(archivePath) {
  const descriptor = openSync(archivePath, 'r');
  const header = Buffer.alloc(8);
  let length;
  try {
    length = readSync(descriptor, header, 0, header.length, 0);
  } finally {
    closeSync(descriptor);
  }
  const bytes = header.subarray(0, length);
  if (bytes.subarray(0, 7).equals(Buffer.from([0x52, 0x61, 0x72, 0x21, 0x1a, 0x07, 0x00]))) return 'rar4';
  if (bytes.subarray(0, 8).equals(Buffer.from([0x52, 0x61, 0x72, 0x21, 0x1a, 0x07, 0x01, 0x00]))) return 'rar5';
  if (bytes.subarray(0, 4).equals(Buffer.from([0x50, 0x4b, 0x03, 0x04]))
    || bytes.subarray(0, 4).equals(Buffer.from([0x50, 0x4b, 0x05, 0x06]))
    || bytes.subarray(0, 4).equals(Buffer.from([0x50, 0x4b, 0x07, 0x08]))) return 'zip';
  return 'unknown';
}

export function runArchiveIntegrityCheck(archivePath, spawn = spawnSync) {
  const archiveFormat = detectArchiveFormat(archivePath);
  const rar = archiveFormat === 'rar4' || archiveFormat === 'rar5';
  const tool = rar ? '7z' : 'unzip';
  const args = rar ? ['t', '-bd', '-y', archivePath] : ['-t', archivePath];
  const result = spawn(tool, args, { encoding: 'utf8', stdio: ['ignore', 'ignore', 'pipe'], timeout: 120000 });
  const item = { archiveFormat, integrityTool: tool };
  if (result.error) {
    item.status = 'tool-error';
    item.error = result.error.message;
  } else if (result.status === 0) {
    item.status = rar ? 'valid-rar' : 'valid-zip';
  } else {
    item.status = rar ? 'invalid-rar' : 'invalid-zip';
    item.exitCode = result.status;
    item.error = (result.stderr || `${tool} integrity test exited with ${result.status}`).trim().slice(0, 1200);
  }
  return item;
}

function main(inputPath, reportPath) {
  if (!inputPath || !reportPath) {
    console.error('Usage: make check-cbz-integrity CBZ_INTEGRITY_INPUT=... CBZ_INTEGRITY_REPORT=...');
    process.exitCode = 2;
    return;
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
      Object.assign(item, runArchiveIntegrityCheck(resolvedPath));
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
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(...process.argv.slice(2));
}
