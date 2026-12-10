const catalogSourceStorageKey = 'hakuneko:catalog-sources:v2';

export function loadCatalogSourceSelection(storage, availableSources) {
  const searchableIDs = availableSources.filter((source) => source.searchable).map((source) => source.id);
  try {
    const saved = storage.getItem(catalogSourceStorageKey);
    if (saved !== null) {
      const parsed = JSON.parse(saved);
      if (Array.isArray(parsed)) {
        return [...new Set(parsed.filter((id) => searchableIDs.includes(id)))];
      }
    }
  } catch {}
  // v1 could contain the original MangaDex-only default. Seed the expanded
  // catalog once, then preserve the user's choices under the v2 key.
  return searchableIDs;
}

export function saveCatalogSourceSelection(storage, selectedSourceIDs) {
  const selected = [...new Set(selectedSourceIDs)];
  try {
    storage.setItem(catalogSourceStorageKey, JSON.stringify(selected));
  } catch {}
}
