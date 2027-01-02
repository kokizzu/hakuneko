import { randomUUID } from 'node:crypto';
import { readFile, rename, rm, writeFile } from 'node:fs/promises';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

function parseArgs(args) {
  const values = new Map();
  for (let index = 0; index < args.length; index += 1) {
    const key = args[index];
    if (!['--mode', '--plan', '--register', '--delta', '--saved-plan', '--page-report-source', '--saved-page-report'].includes(key)) {
      throw new Error(`Unsupported argument: ${key}`);
    }
    const value = args[index + 1];
    if (!value || value.startsWith('--')) throw new Error(`Missing value for ${key}`);
    values.set(key, value);
    index += 1;
  }
  for (const key of ['--mode', '--plan', '--register', '--delta']) {
    if (!values.has(key)) throw new Error(`Missing required argument: ${key}`);
  }
  if (!['preview', 'apply'].includes(values.get('--mode'))) {
    throw new Error('--mode must be preview or apply');
  }
  return Object.fromEntries(values);
}

function assertPlan(plan, register) {
  if (plan.schemaVersion !== 1 || !Number.isInteger(plan.batch) || plan.batch < 1) {
    throw new Error('Plan must have schemaVersion 1 and a positive integer batch');
  }
  if (!Array.isArray(plan.items) || plan.items.length === 0) throw new Error('Plan has no items');
  if (!Array.isArray(register.rows)) throw new Error('Register rows are missing');
  const planPaths = new Set();
  for (const item of plan.items) {
    if (!item.archivePath || planPaths.has(item.archivePath)) {
      throw new Error(`Missing or duplicate archivePath: ${item.archivePath ?? ''}`);
    }
    planPaths.add(item.archivePath);
    if (!item.pageEntryMimeAudit || item.pageEntryMimeAudit.status !== 'verified') {
      throw new Error(`No verified local MIME audit for ${item.archivePath}`);
    }
    if (!item.sourceAvailability?.status || !item.orderedPageEvidence?.status || !item.retrievalPermission?.status) {
      throw new Error(`Source, ordered-page, and permission statuses are required for ${item.archivePath}`);
    }
  }
}

function tabSafe(value) {
  return String(value ?? '').replaceAll('\t', ' ').replaceAll('\r', ' ').replaceAll('\n', ' ');
}

function formatSummary(item) {
  const audit = item.pageEntryMimeAudit;
  const images = Object.entries(audit.imageMimeCounts ?? {}).map(([mime, count]) => `${mime}=${count}`).join(', ') || 'none';
  const other = Object.entries(audit.otherMimeCounts ?? {}).map(([mime, count]) => `${mime}=${count}`).join(', ') || 'none';
  return `${audit.archiveStatus}; ${audit.imageEntries} image entries (${images}); ${audit.otherEntries} other entries (${other})`;
}

export function applyPlan(plan, register) {
  assertPlan(plan, register);
  const previousBatch = register.latestArchiveTriageBatch?.batch ?? 0;
  if (previousBatch > plan.batch) {
    throw new Error(`Refusing stale Batch ${plan.batch}; register already contains Batch ${previousBatch}`);
  }
  const rowMap = new Map();
  for (const row of register.rows) {
    if (!rowMap.has(row.archivePath)) rowMap.set(row.archivePath, []);
    rowMap.get(row.archivePath).push(row);
  }
  const updated = [];
  for (const item of plan.items) {
    const matchingRows = rowMap.get(item.archivePath) ?? [];
    if (matchingRows.length !== 1) {
      throw new Error(`Expected exactly one register row for ${item.archivePath}; found ${matchingRows.length}`);
    }
    const row = matchingRows[0];
    if (row.pageEntryMimeAudit?.batch === plan.batch) {
      if (JSON.stringify(row.pageEntryMimeAudit) !== JSON.stringify({ ...item.pageEntryMimeAudit, batch: plan.batch, checkedAt: plan.checkedAt })) {
        throw new Error(`Batch ${plan.batch} already has different evidence for ${item.archivePath}`);
      }
      continue;
    }
    row.pageEntryMimeAudit = { ...item.pageEntryMimeAudit, batch: plan.batch, checkedAt: plan.checkedAt };
    row.batchEvidence = Array.isArray(row.batchEvidence) ? row.batchEvidence : [];
    row.batchEvidence.push({
      batch: plan.batch,
      sourceAvailability: item.sourceAvailability,
      orderedPageEvidence: item.orderedPageEvidence,
      retrievalPermission: item.retrievalPermission,
      nextEvidence: item.nextEvidence ?? [],
    });
    updated.push(item.archivePath);
  }

  const rowsWithMimeAudit = register.rows.filter((row) => row.pageEntryMimeAudit).length;
  const previousMimeAudits = register.summary.rowsWithPageEntryFormatAudits ?? 0;
  const newlyRecorded = updated.length;
  register.summary.rowsWithPageEntryFormatAudits = previousMimeAudits + newlyRecorded;
  register.generatedAt = plan.checkedAt;
  register.latestArchiveTriageBatch = {
    checkedAt: plan.checkedAt,
    batch: plan.batch,
    paths: plan.items.length,
    result: plan.result,
    pageFormatReport: plan.pageFormatReport,
    evidenceDelta: plan.deltaPath,
    plan: plan.planPath,
    items: plan.items,
  };
  register.latestPageEntryAuditBatch = {
    checkedAt: plan.checkedAt,
    batch: plan.batch,
    paths: plan.items.length,
    result: plan.result,
    pageFormatReport: plan.pageFormatReport,
    delta: plan.deltaPath,
    plan: plan.planPath,
  };
  register.manualEvidenceUpdatedAt = plan.checkedAt;
  register.evidenceSources = Array.isArray(register.evidenceSources) ? register.evidenceSources : [];
  for (const evidencePath of [plan.planPath, plan.pageFormatReport, plan.deltaPath]) {
    if (evidencePath && !register.evidenceSources.includes(evidencePath)) register.evidenceSources.push(evidencePath);
  }
  register.sourceIdentityGap = register.sourceIdentityGap ?? {};
  if (previousBatch < plan.batch) {
    register.sourceIdentityGap.latestNote = `${register.sourceIdentityGap.latestNote ?? ''} Batch ${plan.batch}: ${plan.result}`.trim();
    register.sourceIdentityGap.nextTrigger = 'For unresolved exact paths, obtain current authoritative source availability, ordered page identity, and retrieval permission before any recovery.';
  }
  register.summary.rowsWithPageEntryMimeAudits = rowsWithMimeAudit;
  return { register, updated };
}

async function readJson(path) {
  return JSON.parse(await readFile(path, 'utf8'));
}

async function writeAtomic(path, contents) {
  const temporary = `${resolve(path)}.tmp-${process.pid}-${randomUUID()}`;
  try {
    await writeFile(temporary, contents, { flag: 'wx', mode: 0o600 });
    await rename(temporary, path);
  } finally {
    await rm(temporary, { force: true });
  }
}

export async function recordBatch({ mode, planPath, registerPath, deltaPath, savedPlanPath, pageReportSourcePath, savedPageReportPath }) {
  const plan = await readJson(planPath);
  const register = await readJson(registerPath);
  plan.planPath = resolve(savedPlanPath ?? planPath);
  plan.deltaPath = resolve(deltaPath);
  if (savedPageReportPath) plan.pageFormatReport = resolve(savedPageReportPath);
  assertPlan(plan, register);
  const { register: updatedRegister, updated } = applyPlan(plan, register);
  const deltaRows = [
    'archivePath\tsourceAvailability\tretrievalPermission\torderedPageEvidence\tlocalArchiveEvidence\tnextEvidence',
    ...plan.items.map((item) => [
      item.archivePath,
      item.sourceAvailability.status,
      item.retrievalPermission.status,
      item.orderedPageEvidence.status,
      formatSummary(item),
      (item.nextEvidence ?? []).join('; '),
    ].map(tabSafe).join('\t')),
  ];
  const output = {
    batch: plan.batch,
    items: plan.items.length,
    rowsNewlyRecorded: updated.length,
    rowsWithPageEntryFormatAudits: updatedRegister.summary.rowsWithPageEntryFormatAudits,
    sourceAvailabilityVerified: updatedRegister.summary.rowsWithSourceAvailabilityVerified,
    retrievalPermissionVerified: updatedRegister.summary.rowsWithRetrievalPermissionVerified,
  };
  if (mode === 'apply') {
    if (savedPageReportPath) {
      if (!pageReportSourcePath) throw new Error('--page-report-source is required with --saved-page-report');
      const savedPageReport = resolve(savedPageReportPath);
      const reportContents = await readFile(pageReportSourcePath, 'utf8');
      try {
        const existing = await readFile(savedPageReport, 'utf8');
        if (existing !== reportContents) throw new Error(`Saved page report already exists with different contents: ${savedPageReport}`);
      } catch (error) {
        if (error.code !== 'ENOENT') throw error;
        await writeAtomic(savedPageReport, reportContents);
      }
    }
    if (savedPlanPath) {
      const resolvedSavedPlanPath = resolve(savedPlanPath);
      const savedContents = `${JSON.stringify(plan, null, 2)}\n`;
      try {
        const existing = await readFile(resolvedSavedPlanPath, 'utf8');
        if (existing !== savedContents) throw new Error(`Saved plan already exists with different contents: ${resolvedSavedPlanPath}`);
      } catch (error) {
        if (error.code !== 'ENOENT') throw error;
        await writeAtomic(resolvedSavedPlanPath, savedContents);
      }
    }
    await writeAtomic(deltaPath, `${deltaRows.join('\n')}\n`);
    await writeAtomic(registerPath, `${JSON.stringify(updatedRegister, null, 2)}\n`);
  }
  return output;
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  const result = await recordBatch({
    mode: args['--mode'],
    planPath: args['--plan'],
    registerPath: args['--register'],
    deltaPath: args['--delta'],
    savedPlanPath: args['--saved-plan'],
    pageReportSourcePath: args['--page-report-source'],
    savedPageReportPath: args['--saved-page-report'],
  });
  console.log(JSON.stringify(result));
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch((error) => {
    console.error(error.message);
    process.exitCode = 1;
  });
}
