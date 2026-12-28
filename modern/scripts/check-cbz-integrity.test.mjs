import assert from 'node:assert/strict';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import test from 'node:test';
import { detectArchiveFormat, runArchiveIntegrityCheck } from './check-cbz-integrity.mjs';

test('detects ZIP, RAR4, and RAR5 signatures', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hakuneko-integrity-test-'));
  try {
    const makeFile = async (name, bytes) => {
      const archivePath = join(root, name);
      await writeFile(archivePath, Buffer.from(bytes));
      return archivePath;
    };
    assert.equal(detectArchiveFormat(await makeFile('zip.cbz', [0x50, 0x4b, 0x03, 0x04])), 'zip');
    assert.equal(detectArchiveFormat(await makeFile('rar4.cbz', [0x52, 0x61, 0x72, 0x21, 0x1a, 0x07, 0x00])), 'rar4');
    assert.equal(detectArchiveFormat(await makeFile('rar5.cbz', [0x52, 0x61, 0x72, 0x21, 0x1a, 0x07, 0x01, 0x00])), 'rar5');
    assert.equal(detectArchiveFormat(await makeFile('unknown.cbz', Buffer.from('not an archive'))), 'unknown');
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('runs the ZIP checker for ZIP archives and reports a valid ZIP', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hakuneko-integrity-test-'));
  const archivePath = join(root, 'test.cbz');
  await writeFile(archivePath, Buffer.from([0x50, 0x4b, 0x03, 0x04]));
  try {
    let called = false;
    const result = runArchiveIntegrityCheck(archivePath, (tool, args) => {
      called = true;
      assert.equal(tool, 'unzip');
      assert.deepEqual(args, ['-t', archivePath]);
      return { status: 0 };
    });
    assert.equal(called, true);
    assert.equal(result.status, 'valid-zip');
    assert.equal(result.archiveFormat, 'zip');
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('tests a RAR archive with 7z even when its filename ends in cbz', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hakuneko-integrity-test-'));
  const archivePath = join(root, 'mislabeled.cbz');
  await writeFile(archivePath, Buffer.from([0x52, 0x61, 0x72, 0x21, 0x1a, 0x07, 0x00]));
  try {
    let called = false;
    const result = runArchiveIntegrityCheck(archivePath, (tool, args, options) => {
      called = true;
      assert.equal(tool, '7z');
      assert.deepEqual(args, ['t', '-bd', '-y', archivePath]);
      assert.equal(options.timeout, 120000);
      return { status: 0 };
    });
    assert.equal(called, true);
    assert.equal(result.status, 'valid-rar');
    assert.equal(result.archiveFormat, 'rar4');
    assert.equal(result.integrityTool, '7z');
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('keeps tool errors and corrupt RAR results distinct', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hakuneko-integrity-test-'));
  const archivePath = join(root, 'broken.cbz');
  await writeFile(archivePath, Buffer.from([0x52, 0x61, 0x72, 0x21, 0x1a, 0x07, 0x01, 0x00]));
  try {
    assert.equal(runArchiveIntegrityCheck(archivePath, () => ({ error: { message: 'not found' } })).status, 'tool-error');
    const invalid = runArchiveIntegrityCheck(archivePath, () => ({ status: 2, stderr: 'Data Error' }));
    assert.equal(invalid.status, 'invalid-rar');
    assert.equal(invalid.error, 'Data Error');
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
