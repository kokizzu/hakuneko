import assert from 'node:assert/strict';
import { access, readFile, stat } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const scriptDirectory = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(scriptDirectory, '../..');
const rootReadme = await readFile(path.join(root, 'README.asciidoc'), 'utf8');
const appReadme = await readFile(path.join(root, 'modern/README.md'), 'utf8');

for (const name of ['overview.png', 'manga.png']) {
  const file = path.join(root, 'modern/docs/screenshots', name);
  await access(file);
  assert.ok((await stat(file)).size > 1000, `${name} should be a real screenshot`);
  assert.ok(rootReadme.includes(`../modern/docs/screenshots/${name}`), `root README should show ${name}`);
  assert.ok(appReadme.includes(`docs/screenshots/${name}`), `modern README should show ${name}`);
}

assert.ok(!rootReadme.includes('screenshot-pages.png'), 'root README should not use the legacy chapter screenshot');
assert.ok(!rootReadme.includes('screenshot-video.png'), 'root README should not use the legacy anime screenshot');
process.stdout.write('Root and modern READMEs reference the current screenshots.\n');
