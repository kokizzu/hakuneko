import esbuild from 'esbuild';
import sveltePlugin from 'esbuild-svelte';
import { cp, mkdir, readdir, rm } from 'node:fs/promises';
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
for (const page of pages) {
  await cp(join(source, 'pages', `${page}.html`), join(output, `${page}.html`));
}
await cp(join(source, 'app.css'), join(output, 'assets', 'app.css'));
try {
  for (const entry of await readdir(join(source, 'assets'))) {
    await cp(join(source, 'assets', entry), join(output, 'assets', entry), { recursive: true });
  }
} catch {}
