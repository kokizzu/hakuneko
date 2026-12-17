import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { mkdtemp, mkdir, readFile, rm, symlink, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { homedir, tmpdir } from 'node:os';
import test from 'node:test';
import { applyScratchCleanup, applyTmpFileArchive, applyTmpFileCleanup, planScratchCleanup, planTmpFileArchive, planTmpFileCleanup, verifyTmpFileArchive } from './clean-task-scratch.mjs';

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

test('scratch cleanup accepts a bounded Codex task directory with more than 64 reviewed files', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hakuneko-clean-test-'));
  const scratchDir = join(tmpdir(), `codex-${randomUUID()}`);
  const planPath = join(root, 'cleanup-plan.json');
  await mkdir(scratchDir);
  try {
    for (let index = 0; index < 70; index += 1) await writeFile(join(scratchDir, `${index}.json`), '{}');
    const plan = await planScratchCleanup({ scratchDir, planPath });
    assert.equal(plan.files.length, 70);
    const applied = await applyScratchCleanup({ scratchDir, planPath });
    assert.equal(applied.removedFiles, 70);
    await assert.rejects(readFile(scratchDir), { code: 'ENOENT' });
  } finally {
    await rm(scratchDir, { recursive: true, force: true });
    await rm(root, { recursive: true, force: true });
  }
});

test('exact tmp file cleanup removes only the reviewed files and refuses changed files', async () => {
  const root = await mkdtemp(join(homedir(), '.codex-clean-test-'));
  const unique = randomUUID();
  const first = join(tmpdir(), `xoxocomic-${unique}-one.html`);
  const second = join(tmpdir(), `xoxocomic-${unique}-two.bin`);
  const untouched = join(tmpdir(), `xoxocomic-${unique}-untouched.html`);
  const manifestPath = join(root, 'paths.json');
  const planPath = join(root, 'cleanup-plan.json');
  try {
    await writeFile(first, 'first\n');
    await writeFile(second, 'second\n');
    await writeFile(untouched, 'keep\n');
    await writeFile(manifestPath, JSON.stringify([first, second]));
    const plan = await planTmpFileCleanup({ manifestPath, planPath });
    assert.equal(plan.files.length, 2);
    await writeFile(second, 'changed\n');
    await assert.rejects(applyTmpFileCleanup({ planPath }), /changed since the cleanup plan/);
    assert.equal(await readFile(first, 'utf8'), 'first\n');
    await writeFile(second, 'second\n');
    const applied = await applyTmpFileCleanup({ planPath });
    assert.deepEqual(applied, { removedFiles: 2, removedBytes: 13 });
    await assert.rejects(readFile(first), { code: 'ENOENT' });
    await assert.rejects(readFile(second), { code: 'ENOENT' });
    assert.equal(await readFile(untouched, 'utf8'), 'keep\n');
  } finally {
    await rm(first, { force: true });
    await rm(second, { force: true });
    await rm(untouched, { force: true });
    await rm(root, { recursive: true, force: true });
  }
});

test('exact tmp file cleanup rejects paths outside /tmp and symlinks', async () => {
  const root = await mkdtemp(join(homedir(), '.codex-clean-test-'));
  const scratchDir = join(tmpdir(), `codex-${randomUUID()}`);
  const manifestPath = join(root, 'paths.json');
  const planPath = join(root, 'cleanup-plan.json');
  const linkPath = join(tmpdir(), `xoxocomic-${randomUUID()}-link`);
  await mkdir(scratchDir);
  try {
    await writeFile(join(scratchDir, 'inside.txt'), 'inside');
    await symlink(join(scratchDir, 'inside.txt'), linkPath);
    await writeFile(manifestPath, JSON.stringify(['/etc/passwd']));
    await assert.rejects(planTmpFileCleanup({ manifestPath, planPath }), /outside direct \/tmp files/);
    await writeFile(manifestPath, JSON.stringify([linkPath]));
    await assert.rejects(planTmpFileCleanup({ manifestPath, planPath }), /symlinked scratch file/);
  } finally {
    await rm(linkPath, { force: true });
    await rm(scratchDir, { recursive: true, force: true });
    await rm(root, { recursive: true, force: true });
  }
});

test('tmp file archive copies exact reviewed files to durable storage and verifies their hashes', async () => {
  const durableRoot = await mkdtemp(join(homedir(), '.local/state/codex/hakuneko-archive-test-'));
  const unique = randomUUID();
  const first = join(tmpdir(), `xoxocomic-${unique}-one.html`);
  const second = join(tmpdir(), `xoxocomic-${unique}-two.bin`);
  const manifestPath = join(durableRoot, 'paths.json');
  const archiveDir = join(durableRoot, 'archive');
  const planPath = join(durableRoot, 'archive-plan.json');
  try {
    await writeFile(first, 'first\n');
    await writeFile(second, 'second\n');
    await writeFile(manifestPath, JSON.stringify([first, second]));
    const plan = await planTmpFileArchive({ manifestPath, archiveDir, planPath });
    assert.equal(plan.files.length, 2);
    assert.equal(plan.totalBytes, 13);
    const applied = await applyTmpFileArchive({ planPath });
    assert.deepEqual(applied, { archiveDir, verifiedFiles: 2, verifiedBytes: 13 });
    assert.deepEqual(await verifyTmpFileArchive({ planPath }), applied);
    assert.equal(await readFile(join(archiveDir, 'xoxocomic-' + unique + '-one.html'), 'utf8'), 'first\n');
    assert.equal(await readFile(first, 'utf8'), 'first\n');
    await writeFile(join(archiveDir, 'xoxocomic-' + unique + '-two.bin'), 'changed\n');
    await assert.rejects(verifyTmpFileArchive({ planPath }), /failed integrity verification/);
  } finally {
    await rm(first, { force: true });
    await rm(second, { force: true });
    await rm(durableRoot, { recursive: true, force: true });
  }
});

test('tmp file archive refuses changed sources, existing destinations, and /tmp destinations', async () => {
  const durableRoot = await mkdtemp(join(homedir(), '.local/state/codex/hakuneko-archive-test-'));
  const unique = randomUUID();
  const scratchPath = join(tmpdir(), `xoxocomic-${unique}-source.html`);
  const manifestPath = join(durableRoot, 'paths.json');
  const archiveDir = join(durableRoot, 'archive');
  const planPath = join(durableRoot, 'archive-plan.json');
  try {
    await writeFile(scratchPath, 'original\n');
    await writeFile(manifestPath, JSON.stringify([scratchPath]));
    await assert.rejects(planTmpFileArchive({ manifestPath, archiveDir: join(tmpdir(), 'unsafe-archive'), planPath }), /outside/);
    await planTmpFileArchive({ manifestPath, archiveDir, planPath });
    await writeFile(scratchPath, 'changed\n');
    await assert.rejects(applyTmpFileArchive({ planPath }), /changed since the archive plan/);
    await assert.rejects(readFile(archiveDir), { code: 'ENOENT' });
    await mkdir(archiveDir);
    await assert.rejects(planTmpFileArchive({ manifestPath, archiveDir, planPath: join(durableRoot, 'second-plan.json') }), /overwrite/);
  } finally {
    await rm(scratchPath, { force: true });
    await rm(durableRoot, { recursive: true, force: true });
  }
});
