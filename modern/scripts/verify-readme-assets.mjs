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
  const image = await readFile(file);
  assert.ok((await stat(file)).size > 1000, `${name} should be a real screenshot`);
  if (name === 'manga.png') assert.ok(image.readUInt32BE(20) <= 700, 'manga screenshot should be cropped to the visible chapter list');
  assert.ok(rootReadme.includes(`../modern/docs/screenshots/${name}`), `root README should show ${name}`);
  assert.ok(appReadme.includes(`docs/screenshots/${name}`), `modern README should show ${name}`);
}

assert.ok(!rootReadme.includes(':toc:'), 'root README should not generate a table of contents');
assert.ok(!rootReadme.includes('=== Status'), 'root README should omit the stale status section');
assert.ok(!rootReadme.includes('=== Development'), 'root README should omit the old development section');
assert.ok(rootReadme.includes('https://hakuneko.download'), 'root README should link to the website');
assert.ok(rootReadme.includes('https://discord.gg/A5d3NDf'), 'root README should link to Discord');
assert.ok(rootReadme.includes('https://img.shields.io/github/downloads/manga-download/hakuneko/latest/total'), 'root README should keep the stable download badge');
assert.ok(rootReadme.includes('https://img.shields.io/github/downloads-pre/manga-download/hakuneko/latest/total'), 'root README should keep the nightly download badge');
assert.ok(rootReadme.includes('https://img.shields.io/chocolatey/dt/hakunekonightly'), 'root README should keep the Chocolatey badge');
assert.ok(!rootReadme.includes('screenshot-pages.png'), 'root README should not use the legacy chapter screenshot');
assert.ok(!rootReadme.includes('screenshot-video.png'), 'root README should not use the legacy anime screenshot');
process.stdout.write('Root and modern READMEs reference the current screenshots.\n');
