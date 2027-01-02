import assert from 'node:assert/strict';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import test from 'node:test';
import { recordBatch } from './record-archive-triage-batch.mjs';

test('records only exact paths, keeps source gates unchanged, and is idempotent', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hakuneko-triage-record-test-'));
  const planPath = join(root, 'plan.json');
  const savedPlanPath = join(root, 'durable-plan.json');
  const pageReportSourcePath = join(root, 'page-report-source.tsv');
  const savedPageReportPath = join(root, 'durable-page-report.tsv');
  const registerPath = join(root, 'register.json');
  const deltaPath = join(root, 'delta.tsv');
  const exactPath = 'Title/source/chapter [scan].cbz';
  const register = {
    generatedAt: 'before',
    rows: [
      {
        archivePath: exactPath,
        sourceAvailability: { status: 'unverified-current-source' },
        orderedPageEvidence: { status: 'no exact pair comparison' },
        retrievalPermission: { status: 'unverified' },
      },
      { archivePath: 'Title/source/other.cbz', untouched: true },
    ],
    summary: {
      rowsWithPageEntryFormatAudits: 2,
      rowsWithSourceAvailabilityVerified: 10,
      rowsWithRetrievalPermissionVerified: 0,
    },
    evidenceSources: [],
  };
  const plan = {
    schemaVersion: 1,
    batch: 57,
    checkedAt: '2027-01-03T05:00:00+08:00',
    pageFormatReport: '/evidence/pages.tsv',
    result: 'One exact local audit; source mapping and permission remain unverified.',
    items: [{
      archivePath: exactPath,
      sourceAvailability: { status: 'unverified-current-source' },
      orderedPageEvidence: { status: 'no exact pair comparison' },
      retrievalPermission: { status: 'unverified' },
      nextEvidence: ['verify an exact current source and its ordered page list'],
      pageEntryMimeAudit: {
        status: 'verified',
        archiveStatus: 'valid ZIP',
        archiveBytes: 123,
        imageEntries: 1,
        imageMimeCounts: { 'image/jpeg': 1 },
        otherEntries: 0,
        otherMimeCounts: {},
      },
    }],
  };

  try {
    await writeFile(registerPath, JSON.stringify(register));
    await writeFile(planPath, JSON.stringify(plan));
    await writeFile(pageReportSourcePath, 'ARCHIVE\tlocal-only\tfixture\t/path\nCOUNTS\timage=1\tother=0\n');
    const preview = await recordBatch({ mode: 'preview', planPath, registerPath, deltaPath });
    assert.equal(preview.rowsNewlyRecorded, 1);
    assert.equal(preview.rowsWithPageEntryFormatAudits, 3);
    assert.equal(await readFile(registerPath, 'utf8'), JSON.stringify(register));

    const applied = await recordBatch({
      mode: 'apply',
      planPath,
      registerPath,
      deltaPath,
      savedPlanPath,
      pageReportSourcePath,
      savedPageReportPath,
    });
    assert.equal(applied.rowsNewlyRecorded, 1);
    assert.equal(JSON.parse(await readFile(savedPlanPath, 'utf8')).planPath, savedPlanPath);
    assert.equal(JSON.parse(await readFile(savedPlanPath, 'utf8')).pageFormatReport, savedPageReportPath);
    assert.equal(await readFile(savedPageReportPath, 'utf8'), await readFile(pageReportSourcePath, 'utf8'));
    const updated = JSON.parse(await readFile(registerPath, 'utf8'));
    assert.deepEqual(updated.rows[0].sourceAvailability, register.rows[0].sourceAvailability);
    assert.deepEqual(updated.rows[0].orderedPageEvidence, register.rows[0].orderedPageEvidence);
    assert.deepEqual(updated.rows[0].retrievalPermission, register.rows[0].retrievalPermission);
    assert.deepEqual(updated.rows[1], register.rows[1]);
    assert.equal(updated.summary.rowsWithPageEntryFormatAudits, 3);
    assert.equal(updated.summary.rowsWithSourceAvailabilityVerified, 10);
    assert.equal(updated.summary.rowsWithRetrievalPermissionVerified, 0);
    assert.match(await readFile(deltaPath, 'utf8'), new RegExp(exactPath.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));

    const repeated = await recordBatch({
      mode: 'apply',
      planPath,
      registerPath,
      deltaPath,
      savedPlanPath,
      pageReportSourcePath,
      savedPageReportPath,
    });
    assert.equal(repeated.rowsNewlyRecorded, 0);
    const afterRepeat = JSON.parse(await readFile(registerPath, 'utf8'));
    assert.equal(afterRepeat.summary.rowsWithPageEntryFormatAudits, 3);
    assert.equal(afterRepeat.sourceIdentityGap.latestNote, updated.sourceIdentityGap.latestNote);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
