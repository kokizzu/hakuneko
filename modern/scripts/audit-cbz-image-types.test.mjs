import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdtemp, mkdir, rm, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import test from 'node:test';

test('audits exact ZIP members when a directory name contains brackets', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hakuneko-cbz-mime-test-'));
  const archive = join(root, 'reader.cbz');
  const input = join(root, 'audit.json');
  const memberDirectory = 'Scans [Group]';
  const memberName = `${memberDirectory}/001.png`;
  const png = Buffer.from(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aNioAAAAASUVORK5CYII=',
    'base64',
  );

  try {
    await mkdir(join(root, memberDirectory));
    await writeFile(join(root, memberName), png);
    execFileSync('zip', ['-q', archive, memberName], { cwd: root });
    await writeFile(input, JSON.stringify({ errors: [{ connector: 'local-only', title: 'fixture', path: archive }] }));

    const result = spawnSync('bash', ['./scripts/audit-cbz-image-types.sh', input], {
      cwd: new URL('..', import.meta.url),
      encoding: 'utf8',
    });

    assert.equal(result.status, 0, result.stderr);
    assert.match(result.stdout, /COUNTS\timage=1\tother=0/);
    assert.match(result.stdout, /TYPE\timage\/png\t1\tScans \[Group\]\/001\.png/);
    assert.doesNotMatch(result.stdout, /filename not matched/);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
