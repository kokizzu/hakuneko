import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { access, mkdir, mkdtemp, rm, symlink, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { fileURLToPath } from 'node:url';
import test from 'node:test';

const scriptPath = fileURLToPath(new URL('./clean-go-cache-dir.sh', import.meta.url));

function run(mode, cacheDir) {
  return spawnSync('sh', [scriptPath, mode, cacheDir], { encoding: 'utf8' });
}

async function markers(cacheDir) {
  await mkdir(cacheDir, { recursive: true });
  await writeFile(join(cacheDir, 'README'), 'Go build cache markers\n');
  await writeFile(join(cacheDir, 'trim.txt'), '1797430460\n');
}

test('cache cleanup accepts a marker-only go-cache inside a HakuNeko task directory', async () => {
  const root = await mkdtemp(join(tmpdir(), `hakuneko-${randomUUID()}-`));
  const cacheDir = join(root, 'go-cache');
  try {
    await markers(cacheDir);
    const plan = run('plan', cacheDir);
    assert.equal(plan.status, 0, plan.stderr);
    assert.match(plan.stdout, /README/);
    assert.match(plan.stdout, /trim\.txt/);

    const applied = run('apply', cacheDir);
    assert.equal(applied.status, 0, applied.stderr);
    await assert.rejects(access(cacheDir), { code: 'ENOENT' });
    await access(root);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('cache cleanup accepts a marker-only go-cache inside a Codex HakuNeko task directory', async () => {
  const root = await mkdtemp(join(tmpdir(), `codex-hakuneko-${randomUUID()}-`));
  const cacheDir = join(root, 'go-cache');
  try {
    await markers(cacheDir);
    const plan = run('plan', cacheDir);
    assert.equal(plan.status, 0, plan.stderr);
    assert.match(plan.stdout, /Plan: remove marker-only Go cache directory/);

    const applied = run('apply', cacheDir);
    assert.equal(applied.status, 0, applied.stderr);
    await assert.rejects(access(cacheDir), { code: 'ENOENT' });
    await access(root);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});

test('cache cleanup still accepts a marker-only top-level Go cache', async () => {
  const cacheDir = await mkdtemp(join(tmpdir(), `hakuneko-${randomUUID()}-`));
  try {
    await markers(cacheDir);
    const plan = run('plan', cacheDir);
    assert.equal(plan.status, 0, plan.stderr);
    assert.match(plan.stdout, /Plan: remove marker-only Go cache directory/);

    const applied = run('apply', cacheDir);
    assert.equal(applied.status, 0, applied.stderr);
    await assert.rejects(access(cacheDir), { code: 'ENOENT' });
  } finally {
    await rm(cacheDir, { recursive: true, force: true });
  }
});

test('cache cleanup refuses deeper nested paths and symlinked task directories', async () => {
  const root = await mkdtemp(join(tmpdir(), `hakuneko-${randomUUID()}-`));
  const deepCache = join(root, 'nested', 'go-cache');
  const linkedRoot = join(tmpdir(), `hakuneko-linked-${randomUUID()}`);
  try {
    await markers(deepCache);
    const deepPlan = run('plan', deepCache);
    assert.notEqual(deepPlan.status, 0);
    assert.match(deepPlan.stderr, /nested/);
    await access(join(deepCache, 'README'));

    await symlink(root, linkedRoot);
    const linkedPlan = run('plan', join(linkedRoot, 'go-cache'));
    assert.notEqual(linkedPlan.status, 0);
    assert.match(linkedPlan.stderr, /symlinked/);
    await access(join(deepCache, 'README'));
  } finally {
    await rm(linkedRoot, { force: true });
    await rm(root, { recursive: true, force: true });
  }
});
