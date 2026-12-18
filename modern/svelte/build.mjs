import esbuild from 'esbuild';
import sveltePlugin from 'esbuild-svelte';
import { createHash } from 'node:crypto';
import { cp, mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = dirname(fileURLToPath(import.meta.url));
const source = join(root, 'src');
const output = join(root, 'dist');
const pages = ['index', 'bookmarks', 'settings', 'manga', 'reader'];

await rm(output, { recursive: true, force: true });
await mkdir(join(output, 'assets'), { recursive: true });
await esbuild.build({
  entryPoints: pages.map((page) => join(source, 'pages', `${page}.js`)),
  bundle: true,
  format: 'esm',
  target: 'es2022',
  outdir: join(output, 'assets'),
  entryNames: '[name]',
  plugins: [sveltePlugin()],
  sourcemap: true,
});
await cp(join(source, 'app.css'), join(output, 'assets', 'app.css'));
try {
  for (const entry of await readdir(join(source, 'assets'))) {
    await cp(join(source, 'assets', entry), join(output, 'assets', entry), { recursive: true });
  }
} catch {}
await cp(join(output, 'assets', 'favicon.ico'), join(output, 'favicon.ico'));

const assetHash = createHash('sha256');
for (const asset of [...pages.map((page) => `${page}.js`), 'app.css', 'favicon.svg', 'favicon.png', 'favicon.ico']) {
  assetHash.update(asset).update(await readFile(join(output, 'assets', asset)));
}
const assetVersion = assetHash.digest('hex').slice(0, 12);

for (const page of pages) {
  // Version stable asset paths by their content so browsers cannot keep running
  // an older frontend against a newer API after a rebuild.
  const sourceHTML = await readFile(join(source, 'pages', `${page}.html`), 'utf8');
  const entry = `/assets/${page}.js`;
  const html = sourceHTML
    .replaceAll(`${entry}"`, `${entry}?v=${assetVersion}"`)
    .replaceAll('/assets/app.css"', `/assets/app.css?v=${assetVersion}"`)
    .replaceAll('/assets/favicon.svg"', `/assets/favicon.svg?v=${assetVersion}"`)
    .replaceAll('/assets/favicon.png"', `/assets/favicon.png?v=${assetVersion}"`)
    .replaceAll('/favicon.ico"', `/favicon.ico?v=${assetVersion}"`);
  await writeFile(join(output, `${page}.html`), html);
}
