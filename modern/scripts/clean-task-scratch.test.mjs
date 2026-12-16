import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { mkdtemp, mkdir, readFile, rm, symlink, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import test from 'node:test';
import { applyScratchCleanup, planScratchCleanup } from './clean-task-scratch.mjs';

async function fixture() {
  const root = await mkdtemp(join(tmpdir(), 'hakuneko-clean-test-'));
  const scratchDir = join(tmpdir(), `hakuneko-${randomUUID()}`);
  const planPath = join(root, 'cleanup-plan.json');
  await mkdir(scratchDir);
  return { root, scratchDir, planPath };
}

test('scratch cleanup removes exactly the reviewed regular files', async () => {
  const paths = await fixture();
  await writeFile(join(paths.scratchDir, 'one.json'), '{"ok":true}\n');
  await writeFile(join(paths.scratchDir, 'two.json'), 'second\n');
  try {
    const plan = await planScratchCleanup(paths);
    assert.deepEqual(plan.files.map((file) => file.name), ['one.json', 'two.json']);
    assert.equal(plan.totalBytes, 19);
    const applied = await applyScratchCleanup(paths);
    assert.deepEqual(applied, { scratchDir: paths.scratchDir, removedFiles: 2, removedBytes: 19 });
    await assert.rejects(readFile(paths.scratchDir), { code: 'ENOENT' });
  } finally {
    await rm(paths.scratchDir, { recursive: true, force: true });
    await rm(paths.root, { recursive: true, force: true });
  }
});

test('scratch cleanup refuses changed contents without deleting reviewed files', async () => {
  const paths = await fixture();
  await writeFile(join(paths.scratchDir, 'one.json'), 'original\n');
  try {
    await planScratchCleanup(paths);
    await writeFile(join(paths.scratchDir, 'new.json'), 'unreviewed\n');
    await assert.rejects(applyScratchCleanup(paths), /contents changed/);
    assert.equal(await readFile(join(paths.scratchDir, 'one.json'), 'utf8'), 'original\n');
    assert.equal(await readFile(join(paths.scratchDir, 'new.json'), 'utf8'), 'unreviewed\n');
  } finally {
    await rm(paths.scratchDir, { recursive: true, force: true });
    await rm(paths.root, { recursive: true, force: true });
  }
});

test('scratch cleanup refuses nested directories, symlinks, and out-of-scope paths', async () => {
  const paths = await fixture();
  try {
    await mkdir(join(paths.scratchDir, 'nested'));
    await assert.rejects(planScratchCleanup(paths), /non-regular/);
    await rm(join(paths.scratchDir, 'nested'), { recursive: true });
    await symlink('/etc/passwd', join(paths.scratchDir, 'linked'));
    await assert.rejects(planScratchCleanup(paths), /non-regular/);
    await assert.rejects(planScratchCleanup({ ...paths, scratchDir: '/tmp' }), /outside/);
  } finally {
    await rm(paths.scratchDir, { recursive: true, force: true });
    await rm(paths.root, { recursive: true, force: true });
  }
});
