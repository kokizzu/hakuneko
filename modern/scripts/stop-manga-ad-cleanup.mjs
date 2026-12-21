import { readdir, readFile } from 'node:fs/promises';
import { basename, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

function argumentValue(args, flag) {
  const index = args.indexOf(flag);
  return index >= 0 ? args[index + 1] : '';
}

export function isMatchingCleanupWorker({ comm, cmdline }, expected) {
  const executableName = 'manga-ad-cleanup';
  if (![executableName, executableName.slice(0, 15)].includes(comm) || !Array.isArray(cmdline) || basename(cmdline[0] || '') !== executableName) return false;
  return argumentValue(cmdline, '--mode') === 'apply' &&
    resolve(argumentValue(cmdline, '--database')) === expected.database &&
    resolve(argumentValue(cmdline, '--root')) === expected.root &&
    resolve(argumentValue(cmdline, '--inventory')) === expected.inventory &&
    resolve(argumentValue(cmdline, '--plan')) === expected.plan;
}

export async function findMatchingCleanupWorkers({ procRoot = '/proc', expected, readdirImpl = readdir, readFileImpl = readFile }) {
  const entries = await readdirImpl(procRoot, { withFileTypes: true });
  const workers = [];
  for (const entry of entries) {
    if (!entry.isDirectory() || !/^\d+$/.test(entry.name)) continue;
    const processPath = `${procRoot}/${entry.name}`;
    try {
      const comm = (await readFileImpl(`${processPath}/comm`, 'utf8')).trim();
      if (!['manga-ad-cleanup', 'manga-ad-cleanu'].includes(comm)) continue;
      const cmdline = (await readFileImpl(`${processPath}/cmdline`)).toString('utf8').split('\0').filter(Boolean);
      if (isMatchingCleanupWorker({ comm, cmdline }, expected)) workers.push(Number(entry.name));
    } catch (error) {
      if (error?.code !== 'ENOENT' && error?.code !== 'ESRCH') throw error;
    }
  }
  return workers;
}

export async function stopMatchingCleanupWorker({ expected, findWorkers = findMatchingCleanupWorkers, signalProcess = process.kill }) {
  const workers = await findWorkers({ expected });
  if (workers.length !== 1) {
    throw new Error(workers.length === 0
      ? 'no cleanup apply worker matches the exact database, root, inventory, and plan'
      : `refusing to stop an ambiguous cleanup run (${workers.length} exact workers matched)`);
  }
  signalProcess(workers[0], 'SIGTERM');
  return workers[0];
}

async function main(args) {
  const [rawPlan, rawDatabase, rawRoot, rawInventory] = args;
  if (!rawPlan || !rawDatabase || !rawRoot || !rawInventory) {
    throw new Error('usage: stop-manga-ad-cleanup.mjs PLAN DATABASE ROOT INVENTORY');
  }
  const expected = {
    plan: resolve(rawPlan),
    database: resolve(rawDatabase),
    root: resolve(rawRoot),
    inventory: resolve(rawInventory),
  };
  const pid = await stopMatchingCleanupWorker({ expected });
  process.stdout.write(`Sent SIGTERM to resumable manga-ad cleanup worker ${pid} for plan ${expected.plan}\n`);
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2)).catch((error) => {
    process.stderr.write(`${error.message}\n`);
    process.exitCode = 1;
  });
}
