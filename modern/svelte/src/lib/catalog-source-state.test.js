import assert from 'node:assert/strict';
import test from 'node:test';
import { loadCatalogSourceSelection, saveCatalogSourceSelection } from './catalog-source-state.js';

function memoryStorage(entries = {}) {
  const values = new Map(Object.entries(entries));
  return {
    getItem(key) { return values.get(key) ?? null; },
    setItem(key, value) { values.set(key, String(value)); },
  };
}

const sources = [
  { id: 'mangadex', searchable: true },
  { id: 'mangaread', searchable: true },
  { id: 'mangahere', searchable: true },
  { id: 'nhentai', searchable: false },
];

test('legacy MangaDex-only catalog preference migrates to all searchable sources', () => {
  const storage = memoryStorage({ 'hakuneko:catalog-sources:v1': '["mangadex"]' });

  assert.deepEqual(loadCatalogSourceSelection(storage, sources), ['mangadex', 'mangaread', 'mangahere']);
});

test('catalog selection persists on the new key and ignores disabled sources', () => {
  const storage = memoryStorage({ 'hakuneko:catalog-sources:v2': '["mangaread","nhentai","mangaread"]' });

  assert.deepEqual(loadCatalogSourceSelection(storage, sources), ['mangaread']);
  saveCatalogSourceSelection(storage, ['mangahere', 'mangahere']);
  assert.equal(storage.getItem('hakuneko:catalog-sources:v2'), '["mangahere"]');
});

test('an explicit empty catalog selection remains empty', () => {
  const storage = memoryStorage({ 'hakuneko:catalog-sources:v2': '[]' });

  assert.deepEqual(loadCatalogSourceSelection(storage, sources), []);
});
