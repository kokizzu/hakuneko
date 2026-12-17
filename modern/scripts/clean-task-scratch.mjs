import { constants } from 'node:fs';
import { createHash, randomUUID } from 'node:crypto';
import { chmod, copyFile, lstat, mkdir, readFile, readdir, realpath, rename, rm, rmdir, unlink, utimes, writeFile } from 'node:fs/promises';
import { basename, dirname, join, resolve } from 'node:path';
import { homedir } from 'node:os';
import { fileURLToPath } from 'node:url';

const maxFiles = 256;
const maxArchiveFiles = 512;
const maxBytes = 100 * 1024 * 1024;
const archiveRoot = join(homedir(), '.local', 'state', 'codex');

function validateScratchDir(rawPath) {
  if (!rawPath || !rawPath.startsWith('/')) throw new Error('scratch directory must be an absolute path');
  const scratchDir = resolve(rawPath);
  if (scratchDir !== rawPath || dirname(scratchDir) !== '/tmp' || !/^(hakuneko|codex)-[A-Za-z0-9._-]+$/.test(basename(scratchDir))) {
    throw new Error('refusing scratch path outside a direct /tmp/hakuneko-* or /tmp/codex-* directory');
  }
  return scratchDir;
}

function validatePlanPath(rawPath, scratchDir) {
  if (!rawPath || !rawPath.startsWith('/')) throw new Error('cleanup plan must be an absolute path');
  const planPath = resolve(rawPath);
  if (planPath !== rawPath || planPath === scratchDir || planPath.startsWith(`${scratchDir}/`)) {
    throw new Error('cleanup plan must be outside the scratch directory');
  }
  return planPath;
}

async function inventory(scratchDir) {
  const directory = await lstat(scratchDir);
  if (!directory.isDirectory() || directory.isSymbolicLink()) throw new Error('refusing missing, non-directory, or symlinked scratch path');
  const names = (await readdir(scratchDir)).sort();
  if (names.length > maxFiles) throw new Error(`refusing scratch directory with more than ${maxFiles} entries`);
  let totalBytes = 0;
  const files = [];
  for (const name of names) {
    if (name === '.' || name === '..' || name.includes('/') || name.includes('\\')) throw new Error('refusing unexpected scratch entry name');
    const path = join(scratchDir, name);
    const metadata = await lstat(path);
    if (!metadata.isFile() || metadata.isSymbolicLink()) throw new Error(`refusing non-regular scratch entry: ${name}`);
    totalBytes += metadata.size;
    if (totalBytes > maxBytes) throw new Error(`refusing scratch directory larger than ${maxBytes} bytes`);
    const contents = await readFile(path);
    files.push({ name, bytes: metadata.size, sha256: createHash('sha256').update(contents).digest('hex') });
  }
  return files;
}

export async function planScratchCleanup({ scratchDir: rawScratchDir, planPath: rawPlanPath }) {
  const scratchDir = validateScratchDir(rawScratchDir);
  const planPath = validatePlanPath(rawPlanPath, scratchDir);
  const files = await inventory(scratchDir);
  await mkdir(dirname(planPath), { recursive: true, mode: 0o700 });
  const plan = { schemaVersion: 1, scratchDir, files };
  await writeFile(planPath, `${JSON.stringify(plan, null, 2)}\n`, { flag: 'wx', mode: 0o600 });
  return { planPath, scratchDir, files, totalBytes: files.reduce((sum, file) => sum + file.bytes, 0) };
}

export async function applyScratchCleanup({ scratchDir: rawScratchDir, planPath: rawPlanPath }) {
  const scratchDir = validateScratchDir(rawScratchDir);
  const planPath = validatePlanPath(rawPlanPath, scratchDir);
  const planStat = await lstat(planPath);
  if (!planStat.isFile() || planStat.isSymbolicLink()) throw new Error('refusing missing or symlinked cleanup plan');
  const plan = JSON.parse(await readFile(planPath, 'utf8'));
  if (plan.schemaVersion !== 1 || plan.scratchDir !== scratchDir || !Array.isArray(plan.files)) throw new Error('cleanup plan does not match the requested scratch directory');
  const current = await inventory(scratchDir);
  if (JSON.stringify(current) !== JSON.stringify(plan.files)) throw new Error('scratch contents changed since the cleanup plan; nothing removed');
  for (const file of plan.files) await unlink(join(scratchDir, file.name));
  await rmdir(scratchDir);
  try {
    await lstat(scratchDir);
    throw new Error('scratch directory still exists after cleanup');
  } catch (error) {
    if (error.code !== 'ENOENT') throw error;
  }
  return { scratchDir, removedFiles: plan.files.length, removedBytes: plan.files.reduce((sum, file) => sum + file.bytes, 0) };
}

function validateManifestPath(rawPath) {
  if (!rawPath || !rawPath.startsWith('/')) throw new Error('scratch file manifest must be an absolute path');
  const manifestPath = resolve(rawPath);
  if (manifestPath !== rawPath || manifestPath === '/tmp' || manifestPath.startsWith('/tmp/')) {
    throw new Error('scratch file manifest must be outside /tmp');
  }
  return manifestPath;
}

function validateTmpFilePath(rawPath) {
  if (typeof rawPath !== 'string' || !rawPath.startsWith('/')) throw new Error('scratch file paths must be absolute');
  const filePath = resolve(rawPath);
  if (filePath !== rawPath || dirname(filePath) !== '/tmp') throw new Error(`refusing path outside direct /tmp files: ${rawPath}`);
  return filePath;
}

function validateArchiveDir(rawPath) {
  if (!rawPath || !rawPath.startsWith('/')) throw new Error('archive directory must be an absolute path');
  const archiveDir = resolve(rawPath);
  if (archiveDir !== rawPath || !archiveDir.startsWith(`${archiveRoot}/`) || archiveDir.startsWith('/tmp/')) {
    throw new Error(`refusing archive directory outside ${archiveRoot}`);
  }
  return archiveDir;
}

async function validateArchiveParent(archiveDir) {
  const parent = dirname(archiveDir);
  const metadata = await lstat(parent);
  if (!metadata.isDirectory() || metadata.isSymbolicLink()) throw new Error('archive parent must be a real directory');
  if (await realpath(parent) !== parent) throw new Error('archive parent resolves through a symlink');
  return parent;
}

async function validateArchivePath(archiveDir) {
  const metadata = await lstat(archiveDir);
  if (!metadata.isDirectory() || metadata.isSymbolicLink()) throw new Error('archive path must be a real directory');
  if (await realpath(archiveDir) !== archiveDir) throw new Error('archive path resolves through a symlink');
}

async function inventoryTmpFiles(paths, limit = maxFiles) {
  if (!Array.isArray(paths) || paths.length === 0 || paths.length > limit) throw new Error(`scratch file manifest must contain 1–${limit} paths`);
  const uniquePaths = [...new Set(paths.map(validateTmpFilePath))].sort();
  if (uniquePaths.length !== paths.length) throw new Error('scratch file manifest contains duplicate paths');
  let totalBytes = 0;
  const files = [];
  for (const path of uniquePaths) {
    const metadata = await lstat(path);
    if (!metadata.isFile() || metadata.isSymbolicLink()) throw new Error(`refusing missing, non-regular, or symlinked scratch file: ${basename(path)}`);
    totalBytes += metadata.size;
    if (totalBytes > maxBytes) throw new Error(`refusing scratch files larger than ${maxBytes} bytes`);
    const contents = await readFile(path);
    files.push({ path, bytes: metadata.size, sha256: createHash('sha256').update(contents).digest('hex') });
  }
  return files;
}

export async function planTmpFileCleanup({ manifestPath: rawManifestPath, planPath: rawPlanPath }) {
  const manifestPath = validateManifestPath(rawManifestPath);
  const planPath = validatePlanPath(rawPlanPath, '/tmp');
  const manifestStat = await lstat(manifestPath);
  if (!manifestStat.isFile() || manifestStat.isSymbolicLink()) throw new Error('refusing missing or symlinked scratch file manifest');
  const paths = JSON.parse(await readFile(manifestPath, 'utf8'));
  const files = await inventoryTmpFiles(paths);
  await mkdir(dirname(planPath), { recursive: true, mode: 0o700 });
  const plan = { schemaVersion: 1, files };
  await writeFile(planPath, `${JSON.stringify(plan, null, 2)}\n`, { flag: 'wx', mode: 0o600 });
  return { planPath, files, totalBytes: files.reduce((sum, file) => sum + file.bytes, 0) };
}

export async function planTmpFileArchive({ manifestPath: rawManifestPath, archiveDir: rawArchiveDir, planPath: rawPlanPath }) {
  const manifestPath = validateManifestPath(rawManifestPath);
  const archiveDir = validateArchiveDir(rawArchiveDir);
  const planPath = validatePlanPath(rawPlanPath, '/tmp');
  if (planPath === archiveDir || planPath.startsWith(`${archiveDir}/`)) throw new Error('archive plan must be outside the archive directory');
  const manifestStat = await lstat(manifestPath);
  if (!manifestStat.isFile() || manifestStat.isSymbolicLink()) throw new Error('refusing missing or symlinked scratch file manifest');
  const paths = JSON.parse(await readFile(manifestPath, 'utf8'));
  const files = await inventoryTmpFiles(paths, maxArchiveFiles);
  await validateArchiveParent(archiveDir);
  try {
    await lstat(archiveDir);
    throw new Error('refusing to overwrite an existing archive directory');
  } catch (error) {
    if (error.code !== 'ENOENT') throw error;
  }
  const plan = { schemaVersion: 1, archiveDir, files };
  await writeFile(planPath, `${JSON.stringify(plan, null, 2)}\n`, { flag: 'wx', mode: 0o600 });
  return { planPath, archiveDir, files, totalBytes: files.reduce((sum, file) => sum + file.bytes, 0) };
}

async function readTmpFileArchivePlan(rawPlanPath) {
  const planPath = validatePlanPath(rawPlanPath, '/tmp');
  const planStat = await lstat(planPath);
  if (!planStat.isFile() || planStat.isSymbolicLink()) throw new Error('refusing missing or symlinked archive plan');
  const plan = JSON.parse(await readFile(planPath, 'utf8'));
  if (plan.schemaVersion !== 1 || !Array.isArray(plan.files)) throw new Error('scratch file archive plan is invalid');
  plan.archiveDir = validateArchiveDir(plan.archiveDir);
  if (plan.files.length === 0 || plan.files.length > maxArchiveFiles) throw new Error(`archive plan must contain 1–${maxArchiveFiles} files`);
  return { planPath, plan };
}

async function verifyArchiveContents(directory, plan) {
  const manifestPath = join(directory, 'archive-manifest.json');
  const archiveManifest = JSON.parse(await readFile(manifestPath, 'utf8'));
  const expectedManifest = { schemaVersion: 1, archiveDir: plan.archiveDir, files: plan.files };
  if (JSON.stringify(archiveManifest) !== JSON.stringify(expectedManifest)) throw new Error('archive manifest does not match the reviewed plan');
  let totalBytes = 0;
  for (const file of plan.files) {
    const archivedPath = join(directory, basename(file.path));
    const metadata = await lstat(archivedPath);
    if (!metadata.isFile() || metadata.isSymbolicLink()) throw new Error(`archive entry is not a regular file: ${basename(file.path)}`);
    const contents = await readFile(archivedPath);
    const sha256 = createHash('sha256').update(contents).digest('hex');
    if (metadata.size !== file.bytes || sha256 !== file.sha256) throw new Error(`archive entry failed integrity verification: ${basename(file.path)}`);
    totalBytes += metadata.size;
  }
  return { archiveDir: plan.archiveDir, verifiedFiles: plan.files.length, verifiedBytes: totalBytes };
}

export async function applyTmpFileArchive({ planPath: rawPlanPath }) {
  const { plan } = await readTmpFileArchivePlan(rawPlanPath);
  const current = await inventoryTmpFiles(plan.files.map((file) => file.path), maxArchiveFiles);
  if (JSON.stringify(current) !== JSON.stringify(plan.files)) throw new Error('scratch files changed since the archive plan; nothing archived');
  const parent = await validateArchiveParent(plan.archiveDir);
  try {
    await lstat(plan.archiveDir);
    throw new Error('refusing to overwrite an existing archive directory');
  } catch (error) {
    if (error.code !== 'ENOENT') throw error;
  }
  const stagingDir = join(parent, `.${basename(plan.archiveDir)}.staging-${randomUUID()}`);
  await mkdir(stagingDir, { mode: 0o700 });
  try {
    for (const file of plan.files) {
      const destination = join(stagingDir, basename(file.path));
      const sourceMetadata = await lstat(file.path);
      await copyFile(file.path, destination, constants.COPYFILE_EXCL);
      await chmod(destination, sourceMetadata.mode & 0o777);
      await utimes(destination, sourceMetadata.atime, sourceMetadata.mtime);
    }
    await writeFile(join(stagingDir, 'archive-manifest.json'), `${JSON.stringify({ schemaVersion: 1, archiveDir: plan.archiveDir, files: plan.files }, null, 2)}\n`, { flag: 'wx', mode: 0o600 });
    await verifyArchiveContents(stagingDir, plan);
    await rename(stagingDir, plan.archiveDir);
    await validateArchivePath(plan.archiveDir);
    return verifyArchiveContents(plan.archiveDir, plan);
  } catch (error) {
    await rm(stagingDir, { recursive: true, force: true });
    throw error;
  }
}

export async function verifyTmpFileArchive({ planPath: rawPlanPath }) {
  const { plan } = await readTmpFileArchivePlan(rawPlanPath);
  await validateArchivePath(plan.archiveDir);
  return verifyArchiveContents(plan.archiveDir, plan);
}

export async function applyTmpFileCleanup({ planPath: rawPlanPath }) {
  const planPath = validatePlanPath(rawPlanPath, '/tmp');
  const planStat = await lstat(planPath);
  if (!planStat.isFile() || planStat.isSymbolicLink()) throw new Error('refusing missing or symlinked cleanup plan');
  const plan = JSON.parse(await readFile(planPath, 'utf8'));
  if (plan.schemaVersion !== 1 || !Array.isArray(plan.files)) throw new Error('scratch file cleanup plan is invalid');
  const current = await inventoryTmpFiles(plan.files.map((file) => file.path));
  if (JSON.stringify(current) !== JSON.stringify(plan.files)) throw new Error('scratch files changed since the cleanup plan; nothing removed');
  for (const file of plan.files) await unlink(file.path);
  return { removedFiles: plan.files.length, removedBytes: plan.files.reduce((sum, file) => sum + file.bytes, 0) };
}

async function main(args) {
  const [mode, scratchDir, planPath, extraPlanPath] = args;
  if (mode === 'plan') {
    process.stdout.write(`${JSON.stringify(await planScratchCleanup({ scratchDir, planPath }), null, 2)}\n`);
    return;
  }
  if (mode === 'apply') {
    process.stdout.write(`${JSON.stringify(await applyScratchCleanup({ scratchDir, planPath }), null, 2)}\n`);
    return;
  }
  if (mode === 'files-plan') {
    process.stdout.write(`${JSON.stringify(await planTmpFileCleanup({ manifestPath: scratchDir, planPath }), null, 2)}\n`);
    return;
  }
  if (mode === 'files-apply') {
    process.stdout.write(`${JSON.stringify(await applyTmpFileCleanup({ planPath: scratchDir }), null, 2)}\n`);
    return;
  }
  if (mode === 'files-archive-plan') {
    process.stdout.write(`${JSON.stringify(await planTmpFileArchive({ manifestPath: scratchDir, archiveDir: planPath, planPath: extraPlanPath }), null, 2)}\n`);
    return;
  }
  if (mode === 'files-archive-apply') {
    process.stdout.write(`${JSON.stringify(await applyTmpFileArchive({ planPath: scratchDir }), null, 2)}\n`);
    return;
  }
  if (mode === 'files-archive-verify') {
    process.stdout.write(`${JSON.stringify(await verifyTmpFileArchive({ planPath: scratchDir }), null, 2)}\n`);
    return;
  }
  throw new Error('usage: clean-task-scratch.mjs plan|apply /tmp/hakuneko-or-codex-* <durable-plan.json> | files-plan <durable-path-manifest.json> <durable-plan.json> | files-apply <durable-plan.json> | files-archive-plan <durable-path-manifest.json> <durable-archive-dir> <durable-plan.json> | files-archive-apply|files-archive-verify <durable-plan.json>');
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2)).catch((error) => {
    process.stderr.write(`${error.message}\n`);
    process.exitCode = 1;
  });
}
