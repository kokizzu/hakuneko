import { createHash } from 'node:crypto';
import { lstat, mkdir, readFile, readdir, rmdir, unlink, writeFile } from 'node:fs/promises';
import { basename, dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const maxFiles = 64;
const maxBytes = 100 * 1024 * 1024;

function validateScratchDir(rawPath) {
  if (!rawPath || !rawPath.startsWith('/')) throw new Error('scratch directory must be an absolute path');
  const scratchDir = resolve(rawPath);
  if (scratchDir !== rawPath || dirname(scratchDir) !== '/tmp' || !/^hakuneko-[A-Za-z0-9._-]+$/.test(basename(scratchDir))) {
    throw new Error('refusing scratch path outside a direct /tmp/hakuneko-* directory');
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

async function main(args) {
  const [mode, scratchDir, planPath] = args;
  if (mode === 'plan') {
    process.stdout.write(`${JSON.stringify(await planScratchCleanup({ scratchDir, planPath }), null, 2)}\n`);
    return;
  }
  if (mode === 'apply') {
    process.stdout.write(`${JSON.stringify(await applyScratchCleanup({ scratchDir, planPath }), null, 2)}\n`);
    return;
  }
  throw new Error('usage: clean-task-scratch.mjs plan|apply /tmp/hakuneko-... <durable-plan.json>');
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2)).catch((error) => {
    process.stderr.write(`${error.message}\n`);
    process.exitCode = 1;
  });
}
