<script>
  import { onDestroy, onMount } from 'svelte';
  import Navigation from './Navigation.svelte';
  import ConnectorHealth from './ConnectorHealth.svelte';
  import CoverThumbnail from '../lib/CoverThumbnail.svelte';
  import { loadCatalogSourceSelection as loadSavedCatalogSourceSelection, saveCatalogSourceSelection as persistCatalogSourceSelection } from '../lib/catalog-source-state.js';
  import { migrateBookmarkViewState, readBookmarkViewState, saveBookmarkViewState } from '../lib/bookmark-state.js';
  import { readCoverView, saveCoverView } from '../lib/cover-view-state.js';
  import { normalizeBookmarkPage, normalizeStatusPayload } from '../lib/api-compat.js';
  import { bookmarkReadingLabel } from '../lib/reading-progress-label.js';

  let rows = [];
  let sources = [];
  let searchableCatalogSources = [];
  let connectorOutcomes = [];
  migrateBookmarkViewState(window.localStorage, window.sessionStorage);
  const initialViewState = readBookmarkViewState(window.location.search, window.localStorage);
  let query = initialViewState.query;
  let connector = initialViewState.connector;
  let availableSources = [];
  let sourceQuery = '';
  let selectedSourceTags = [];
  let urlText = '';
  let importingURLs = false;
  let importReport = null;
  let importError = '';
  let removalPreview = null;
  let removalReason = '';
  let removalBusy = false;
  let removalError = '';
  let removalNotice = '';
  let catalogQuery = '';
  let catalogItems = [];
  let selectedCatalogSources = [];
  let catalogSourceOutcomes = [];
  let catalogSyncedAt = '';
  let catalogLoading = false;
  let catalogSyncing = false;
  let catalogError = '';
  let catalogMessage = '';
  let page = initialViewState.page;
  let limit = 50;
  let total = 0;
  let sortKey = initialViewState.sortKey;
  let sortDirection = initialViewState.sortDirection;
  let coverView = readCoverView(window.localStorage, 'bookmarks');
  let downloadedFilter = initialViewState.downloaded;
  let readingFilter = initialViewState.reading;
  let downloadedReady = false;
  let loading = false;
  let error = '';
  let sourceError = '';
  let debounce;
  let readinessTimer;
  let ratingPollingTimer;
  let ratingRefreshState = { state: 'idle', total: 0, matched: 0, unmatched: 0, failed: 0 };
  let ratingRefreshRequest = false;
  let ratingError = '';
  let coverBackfillTimer;
  let coverBackfillState = { state: 'idle', total: 0, processed: 0, cached: 0, alreadyCached: 0, skipped: 0, failed: 0 };
  let coverBackfillRequest = false;
  let coverBackfillError = '';
  let coverCacheVersion = 4;

  $: searchableCatalogSources = availableSources.filter((source) => source.searchable);

  async function fetchWithTimeout(url, timeoutMs = 10000, init = {}) {
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), timeoutMs);
    try {
      return await fetch(url, { ...init, signal: controller.signal });
    } finally {
      clearTimeout(timeout);
    }
  }

  function requestError(cause, label) {
    return cause.name === 'AbortError' ? `${label} request timed out after 10 seconds.` : cause.message || String(cause);
  }

  function bookmarkKey(row) {
    return `${row.connector}\u0000${row.mangaId}`;
  }

  function bookmarkSources(row) {
    if (Array.isArray(row.sources) && row.sources.length) return row.sources;
    return [{ connector: row.connector, connectorName: row.connectorName, mangaId: row.mangaId, sourceTitle: row.title, isPrimary: true }];
  }

  function mangaRatingDetails(row) {
    return [
      row.ratingMatchedTitle,
      row.ratingCount === null || row.ratingCount === undefined ? '' : `Rating count: ${Number(row.ratingCount).toLocaleString()}`,
      row.ratingMalId ? `MAL ID: ${row.ratingMalId}` : '',
      row.ratingSourceUrl ? `Source: ${row.ratingSourceUrl}` : '',
      row.ratingMatchStatus ? `Match: ${row.ratingMatchStatus}` : '',
      formatDateTime(row.ratingUpdatedAt) ? `Updated: ${formatDateTime(row.ratingUpdatedAt)}` : '',
    ].filter(Boolean).join('\n');
  }

  function mangaRatingAccessibleLabel(row) {
    const rating = Number(row.rating).toFixed(2);
    const details = mangaRatingDetails(row).replaceAll('\n', '; ');
    return `${row.ratingMalId ? 'MyAnimeList' : 'Community'} rating ${rating}${details ? `; ${details}` : ''}`;
  }

  function mangaRatingHref(row) {
    const malID = String(row.ratingMalId || '');
    if (/^\d+$/.test(malID)) return `https://myanimelist.net/manga/${malID}`;
    return row.ratingSourceUrl || '';
  }

  async function mapConcurrent(items, concurrency, mapper) {
    const results = new Array(items.length);
    let nextIndex = 0;
    const workerCount = Math.min(items.length, Math.max(1, concurrency));
    await Promise.all(Array.from({ length: workerCount }, async () => {
      while (nextIndex < items.length) {
        const index = nextIndex++;
        results[index] = await mapper(items[index]);
      }
    }));
    return results;
  }

  function saveCatalogSourceSelection() {
    persistCatalogSourceSelection(window.localStorage, selectedCatalogSources);
  }

  function setCatalogSource(sourceID, checked) {
    selectedCatalogSources = checked
      ? [...new Set([...selectedCatalogSources, sourceID])]
      : selectedCatalogSources.filter((value) => value !== sourceID);
    saveCatalogSourceSelection();
  }

  function selectSearchableCatalogSources() {
    selectedCatalogSources = searchableCatalogSources.map((source) => source.id);
    saveCatalogSourceSelection();
  }

  function clearCatalogSources() {
    selectedCatalogSources = [];
    saveCatalogSourceSelection();
  }

  function catalogSelectedSourceDescriptors() {
    const available = new Map(searchableCatalogSources.map((source) => [source.id, source]));
    return selectedCatalogSources.map((id) => available.get(id)).filter(Boolean);
  }

  function applyCatalogResults(results) {
    catalogSourceOutcomes = results.map(({ source, ...result }) => ({
      connector: source.id,
      sourceName: source.name,
      ...result,
    }));
    catalogItems = results.flatMap(({ source, items = [] }) => items.map((item) => ({
      ...item,
      connector: source.id,
      sourceName: source.name,
    })));
    catalogSyncedAt = results
      .map((result) => result.syncedAt || '')
      .filter(Boolean)
      .sort()
      .at(-1) || '';
    const failures = results.filter((result) => result.error);
    catalogError = failures.map((result) => `${result.source.name}: ${result.error}`).join('\n');
  }

  async function loadSources() {
    const response = await fetchWithTimeout('/api/status');
    if (!response.ok) throw new Error(`Source status request failed (${response.status})`);
    const status = normalizeStatusPayload(await response.json());
    sources = status.bookmarks.byConnector || [];
    connectorOutcomes = status.connectorOutcomes || [];
  }

  async function loadAvailableSources() {
    const response = await fetchWithTimeout('/api/sources');
    if (!response.ok) throw new Error(`Source list request failed (${response.status})`);
    const result = await response.json();
    availableSources = result.items || [];
    selectedCatalogSources = loadSavedCatalogSourceSelection(window.localStorage, availableSources);
    saveCatalogSourceSelection();
  }

  async function loadCachedCatalog() {
    catalogLoading = true;
    catalogError = '';
    catalogMessage = '';
    catalogSourceOutcomes = [];
    try {
      const sources = catalogSelectedSourceDescriptors();
      if (!sources.length) {
        catalogItems = [];
        catalogError = 'Select at least one source with catalog search support.';
        return;
      }
      const results = await mapConcurrent(sources, 4, async (source) => {
        try {
          const params = new URLSearchParams({ connector: source.id, q: catalogQuery.trim() });
          const response = await fetchWithTimeout(`/api/catalog?${params}`);
          const result = await response.json();
          if (!response.ok) throw new Error(result.message || `Catalog request failed (${response.status})`);
          return { source, items: result.items || [], syncedAt: result.syncedAt || '', status: result.syncedAt ? 'cached' : 'not cached' };
        } catch (cause) {
          return { source, items: [], status: 'error', error: requestError(cause, 'Catalog') };
        }
      });
      applyCatalogResults(results);
      const cachedCount = results.filter((result) => result.syncedAt).length;
      catalogMessage = `Loaded cached results from ${cachedCount} sources.${cachedCount < sources.length ? ` No cache for ${sources.length - cachedCount} selected sources.` : ''}`;
    } catch (cause) {
      catalogError = cause.message || String(cause);
    } finally {
      catalogLoading = false;
    }
  }

  async function syncCatalog() {
    catalogSyncing = true;
    catalogError = '';
    catalogMessage = '';
    catalogSourceOutcomes = [];
    try {
      const sources = catalogSelectedSourceDescriptors();
      if (!sources.length) {
        catalogItems = [];
        catalogError = 'Select at least one source with catalog search support.';
        return;
      }
      const results = await mapConcurrent(sources, 4, async (source) => {
        try {
          const response = await fetchWithTimeout('/api/catalog/sync', 65000, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ connector: source.id, query: catalogQuery.trim() }),
          });
          const result = await response.json();
          if (!response.ok) throw new Error(result.message || `Catalog sync failed (${response.status})`);
          return { source, items: result.items || [], syncedAt: result.syncedAt || '', status: 'synced' };
        } catch (cause) {
          return { source, items: [], status: 'error', error: requestError(cause, 'Catalog sync') };
        }
      });
      applyCatalogResults(results);
      const successes = results.filter((result) => !result.error).length;
      const titleCount = results.reduce((count, result) => count + (result.items || []).length, 0);
      catalogMessage = `Synced ${successes} sources; ${titleCount} titles found.`;
    } catch (cause) {
      catalogError = cause.message || String(cause);
    } finally {
      catalogSyncing = false;
    }
  }

  async function addCatalogManga(item) {
    catalogError = '';
    catalogMessage = '';
    try {
      const response = await fetch('/api/bookmarks/import-urls', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ text: item.url }),
      });
      const result = await response.json();
      if (!response.ok) throw new Error(result.message || `Bookmark request failed (${response.status})`);
      catalogMessage = result.added ? `${item.title} added; scan started.` : `${item.title} is already bookmarked.`;
      if (result.added > 0) await Promise.all([loadSources(), load()]);
    } catch (cause) {
      catalogError = cause.message || String(cause);
    }
  }

  async function pasteClipboard() {
    importError = '';
    try {
      urlText = await navigator.clipboard.readText();
    } catch {
      importError = 'Clipboard access was blocked. Paste the manga URL into the text box.';
    }
  }

  async function importMangaURLs() {
    importingURLs = true;
    importError = '';
    importReport = null;
    try {
      const response = await fetch('/api/bookmarks/import-urls', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ text: urlText }),
      });
      const result = await response.json();
      if (!response.ok) throw new Error(result.message || `Manga URL import failed (${response.status})`);
      importReport = result;
      if (result.added > 0) {
        page = 1;
        await Promise.all([loadSources(), load()]);
      }
    } catch (cause) {
      importError = cause.message || String(cause);
    } finally {
      importingURLs = false;
    }
  }

  async function previewBookmarkRemoval(row) {
    removalBusy = true;
    removalError = '';
    removalNotice = '';
    removalReason = '';
    try {
      const params = new URLSearchParams({ connector: row.connector, mangaId: row.mangaId });
      const response = await fetch(`/api/bookmarks/removal-preview?${params}`);
      const result = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(result.message || `Removal preview failed (${response.status})`);
      removalPreview = result;
    } catch (cause) {
      removalError = cause.message || String(cause);
    } finally {
      removalBusy = false;
    }
  }

  async function removeBookmarkAndFiles() {
    if (!removalPreview || removalBusy) return;
    removalBusy = true;
    removalError = '';
    try {
      const response = await fetch('/api/bookmarks', {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          connector: removalPreview.connector,
          mangaId: removalPreview.mangaId,
          expectedFiles: removalPreview.files || [],
          reason: removalReason.trim(),
        }),
      });
      const result = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(result.message || `Removal failed (${response.status})`);
      removalNotice = result.cleanupErrors?.length
        ? `${result.warning} Some files could not be deleted: ${result.cleanupErrors.join('; ')}`
        : result.warning;
      removalPreview = null;
      removalReason = '';
      await Promise.all([loadSources(), load()]);
    } catch (cause) {
      removalError = cause.message || String(cause);
    } finally {
      removalBusy = false;
    }
  }

  async function deleteDownloadsOnly() {
    if (!removalPreview || removalBusy) return;
    removalBusy = true;
    removalError = '';
    try {
      const response = await fetch('/api/bookmarks/downloads', {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          connector: removalPreview.connector,
          mangaId: removalPreview.mangaId,
          expectedFiles: removalPreview.files || [],
        }),
      });
      const result = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(result.message || `Download deletion failed (${response.status})`);
      removalNotice = result.cleanupErrors?.length
        ? `${result.message} Some files could not be deleted: ${result.cleanupErrors.join('; ')}`
        : result.message;
      removalPreview = null;
      removalReason = '';
      await Promise.all([loadSources(), load()]);
    } catch (cause) {
      removalError = cause.message || String(cause);
    } finally {
      removalBusy = false;
    }
  }

  function toggleSourceTag(tag) {
    selectedSourceTags = selectedSourceTags.includes(tag)
      ? selectedSourceTags.filter((item) => item !== tag)
      : [...selectedSourceTags, tag];
  }

  function filterBySource(source) {
    connector = source.id;
    filterChanged();
  }

  async function load() {
    loading = true;
    error = '';
    try {
      const params = new URLSearchParams({ page: String(page), limit: String(limit), q: query, connector, sort: sortKey, direction: sortDirection, downloaded: downloadedFilter, reading: readingFilter });
      const response = await fetchWithTimeout(`/api/bookmarks?${params}`);
      if (!response.ok) throw new Error(`Bookmark request failed (${response.status})`);
      const result = normalizeBookmarkPage(await response.json());
      rows = result.items;
      total = result.total;
      page = result.page;
      downloadedReady = result.downloadedReady;
      clearTimeout(readinessTimer);
      readinessTimer = undefined;
      if (!downloadedReady) readinessTimer = setTimeout(load, 1800);
    } catch (cause) {
      error = requestError(cause, 'Bookmark');
    } finally {
      loading = false;
    }
  }

  async function loadRatingRefreshStatus() {
    try {
      const response = await fetchWithTimeout('/api/manga-ratings/status');
      if (!response.ok) throw new Error(`Rating status request failed (${response.status})`);
      const payload = await response.json();
      const wasRunning = ratingRefreshState.state === 'running';
      ratingRefreshState = payload.refresh || { state: 'idle', total: 0, matched: 0, unmatched: 0, failed: 0 };
      ratingError = '';
      clearTimeout(ratingPollingTimer);
      if (ratingRefreshState.state === 'running') {
        ratingPollingTimer = setTimeout(loadRatingRefreshStatus, 1200);
      } else if (wasRunning) {
        await load();
      }
    } catch (cause) {
      ratingError = requestError(cause, 'Rating status');
    }
  }

  async function refreshRatings() {
    if (ratingRefreshRequest || ratingRefreshState.state === 'running') return;
    ratingRefreshRequest = true;
    ratingError = '';
    try {
      const response = await fetchWithTimeout('/api/manga-ratings/refresh', 10000, { method: 'POST' });
      const payload = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(payload.message || `Rating refresh failed (${response.status})`);
      ratingRefreshState = payload.refresh || ratingRefreshState;
      if (ratingRefreshState.state === 'running') {
        clearTimeout(ratingPollingTimer);
        ratingPollingTimer = setTimeout(loadRatingRefreshStatus, 900);
      } else {
        await load();
      }
    } catch (cause) {
      ratingError = requestError(cause, 'Rating refresh');
    } finally {
      ratingRefreshRequest = false;
    }
  }

  async function loadCoverBackfillStatus() {
    try {
      const response = await fetchWithTimeout('/api/manga/covers/backfill');
      if (!response.ok) throw new Error(`Cover backfill status request failed (${response.status})`);
      const payload = await response.json();
      const wasRunning = coverBackfillState.state === 'running';
      coverBackfillState = payload.backfill || coverBackfillState;
      coverBackfillError = '';
      clearTimeout(coverBackfillTimer);
      if (coverBackfillState.state === 'running') {
        coverBackfillTimer = setTimeout(loadCoverBackfillStatus, 1400);
      } else if (wasRunning) {
        coverCacheVersion += 1;
      }
    } catch (cause) {
      coverBackfillError = requestError(cause, 'Cover backfill status');
    }
  }

  async function backfillCovers() {
    if (coverBackfillRequest || coverBackfillState.state === 'running') return;
    coverBackfillRequest = true;
    coverBackfillError = '';
    try {
      const response = await fetchWithTimeout('/api/manga/covers/backfill', 10000, { method: 'POST' });
      const payload = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(payload.message || `Cover backfill failed (${response.status})`);
      coverBackfillState = payload.backfill || coverBackfillState;
      if (coverBackfillState.state === 'running') {
        clearTimeout(coverBackfillTimer);
        coverBackfillTimer = setTimeout(loadCoverBackfillStatus, 900);
      }
    } catch (cause) {
      coverBackfillError = requestError(cause, 'Cover backfill');
    } finally {
      coverBackfillRequest = false;
    }
  }

  function filterChanged() {
    page = 1;
    syncBookmarkViewState();
    clearTimeout(debounce);
    debounce = setTimeout(load, 180);
  }

  function syncBookmarkViewState() {
    saveBookmarkViewState({
      query,
      connector,
      downloaded: downloadedFilter,
      reading: readingFilter,
      sortKey,
      sortDirection,
      page,
    }, window.localStorage);
    if (window.location.search) {
      window.history.replaceState(window.history.state, '', `${window.location.pathname}${window.location.hash}`);
    }
  }

  // Persist query/deep-link state immediately so returning from a title works
  // even when the user never touched a filter on this visit.
  syncBookmarkViewState();

  function setSort(key) {
    if (sortKey === key) sortDirection = sortDirection === 'asc' ? 'desc' : 'asc';
    else {
      sortKey = key;
      sortDirection = ['lastDownloaded', 'lastRead'].includes(key) ? 'desc' : 'asc';
    }
    page = 1;
    syncBookmarkViewState();
    load();
  }

  function setCoverView(mode) {
    coverView = mode;
    saveCoverView(window.localStorage, 'bookmarks', mode);
  }

  function sortIndicator(key, currentKey, currentDirection) {
    return currentKey === key ? (currentDirection === 'asc' ? '▲' : '▼') : '';
  }

  function ariaSort(key, currentKey, currentDirection) {
    return currentKey !== key ? 'none' : currentDirection === 'asc' ? 'ascending' : 'descending';
  }

  function movePage(next) {
    page = next;
    syncBookmarkViewState();
    load();
  }

  function mangaURL(row) {
    const params = new URLSearchParams({ connector: row.connector, mangaId: row.mangaId });
    return `/manga.html?${params}`;
  }

  function lastReadURL(row) {
    const params = new URLSearchParams({ connector: row.lastReadConnector || row.connector, mangaId: row.lastReadMangaId || row.mangaId });
    if (row.lastReadChapterId) params.set('chapterId', row.lastReadChapterId);
    else if (row.lastReadTitleKey) params.set('titleKey', row.lastReadTitleKey);
    if (row.lastReadPage > 0) params.set('page', String(row.lastReadPage));
    return `/reader.html?${params}`;
  }

  function lastReadLabel(row) {
    return bookmarkReadingLabel(row);
  }

  function lastReadClass(row) {
    const label = lastReadLabel(row);
    return label === 'Finished' ? 'finished' : label === 'New chapter' ? 'newChapter' : 'started';
  }

  function formatDate(value) {
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? '' : date.toISOString().slice(0, 10);
  }

  function formatDateTime(value) {
    const date = new Date(value);
    if (!value || Number.isNaN(date.getTime())) return '';
    const pad = (part) => String(part).padStart(2, '0');
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
  }

  function formatBytes(value) {
    if (!value) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let amount = value;
    let index = 0;
    while (amount >= 1024 && index < units.length - 1) {
      amount /= 1024;
      index++;
    }
    return `${amount.toFixed(index > 0 ? 1 : 0)} ${units[index]}`;
  }

  $: pageCount = Math.max(1, Math.ceil(total / limit));
  $: sourceTags = [...new Set(availableSources.flatMap((source) => source.tags || []))].sort();
  $: filteredSources = availableSources.filter((source) => {
    const haystack = [source.name, source.id, source.url, source.language, ...(source.tags || [])].join(' ').toLowerCase();
    return haystack.includes(sourceQuery.trim().toLowerCase()) && selectedSourceTags.every((tag) => (source.tags || []).includes(tag));
  });
  onMount(async () => {
    syncBookmarkViewState();
    const results = await Promise.allSettled([loadSources(), loadAvailableSources(), load(), loadRatingRefreshStatus(), loadCoverBackfillStatus()]);
    const failures = results.filter((result) => result.status === 'rejected').map((result) => result.reason?.message || String(result.reason));
    if (failures.length) sourceError = failures.join(' · ');
  });
  onDestroy(() => {
    clearTimeout(readinessTimer);
    clearTimeout(ratingPollingTimer);
    clearTimeout(coverBackfillTimer);
  });
</script>

<svelte:head>
  <title>HakuNeko Go · Bookmarks</title>
</svelte:head>

<Navigation active="bookmarks" />
<main class="pageShell">
  <section class="pageHeading">
    <div>
      <p class="eyebrow">YOUR LIBRARY</p>
      <h1>Bookmarks</h1>
      <p class="subheading">Search and inspect the imported manga list.</p>
    </div>
    <div class="ratingHeadingActions">
      <div class="resultCount">{total.toLocaleString()} manga</div>
      <button class="quietButton" on:click={backfillCovers} disabled={coverBackfillRequest || coverBackfillState.state === 'running'}>
        {coverBackfillState.state === 'running' || coverBackfillRequest ? 'Caching covers…' : 'Backfill covers'}
      </button>
      <button class="quietButton" on:click={refreshRatings} disabled={ratingRefreshRequest || ratingRefreshState.state === 'running'}>
        {ratingRefreshState.state === 'running' || ratingRefreshRequest ? 'Refreshing ratings…' : 'Refresh Ratings'}
      </button>
    </div>
  </section>

  {#if sourceError}<div class="alert error" role="alert">{sourceError}</div>{/if}
  {#if ratingError}<div class="alert error inlineAlert" role="alert">{ratingError}</div>{/if}
  {#if coverBackfillError}<div class="alert error inlineAlert" role="alert">{coverBackfillError}</div>{/if}

  <details class="card sourceDirectory">
    <summary>Browse {availableSources.length.toLocaleString()} supported manga sources</summary>
    <p class="smallMuted">Filter the registered Go connectors, open a source, or narrow your bookmarked library to one source.</p>
    <div class="sourceDirectoryFilters">
      <label class="searchBox"><span>⌕</span><input bind:value={sourceQuery} placeholder="Filter source name, URL, or language" /></label>
      <button class="quietButton" on:click={() => { sourceQuery = ''; selectedSourceTags = []; }}>Clear filters</button>
    </div>
    <div class="sourceTagList" aria-label="Filter sources by all selected tags">
      {#each sourceTags as tag}
        <button class:selected={selectedSourceTags.includes(tag)} class="sourceTag" aria-pressed={selectedSourceTags.includes(tag)} on:click={() => toggleSourceTag(tag)}>{tag}</button>
      {/each}
    </div>
    <div class="sourceDirectoryList">
      {#each filteredSources as source}
        <article class="sourceDirectoryItem">
          <div><strong>{source.name}</strong><span>{source.language || 'multi-language'}</span></div>
          <a href={source.url} target="_blank" rel="noreferrer">{source.url || source.id}</a>
          <div class="sourceTagList">{#each source.tags || [] as tag}<span class="sourceTag">{tag}</span>{/each}</div>
          <button class="quietButton" on:click={() => filterBySource(source)}>Filter bookmarks</button>
        </article>
      {:else}
        <p class="emptyState">No registered sources match these filters.</p>
      {/each}
    </div>
  </details>

  <details class="card mangaCatalog">
    <summary>Search and sync multiple manga site catalogs</summary>
    <p class="smallMuted">Choose one or more of the {availableSources.length} indexed sites. Select all searchable to search every site with a verified adapter; sites without an adapter stay visible but disabled. Results are cached in SQLite per site and query. Search is available for {searchableCatalogSources.length} indexed sites.</p>
    <div class="catalogSourceHeading">
      <strong>Catalog sources</strong>
      <div>
        <button class="quietButton" type="button" on:click={selectSearchableCatalogSources} disabled={!searchableCatalogSources.length}>Select all searchable ({searchableCatalogSources.length})</button>
        <button class="quietButton" type="button" on:click={clearCatalogSources} disabled={!selectedCatalogSources.length}>Clear</button>
      </div>
    </div>
    <div class="catalogSourceChoices" aria-label="Choose catalog sources">
      {#each availableSources as source}
        <label class:unsearchableCatalogSource={!source.searchable} title={source.searchable ? source.name : 'Catalog search adapter is not implemented'}>
          <input type="checkbox" checked={selectedCatalogSources.includes(source.id)} disabled={!source.searchable} on:change={(event) => setCatalogSource(source.id, event.currentTarget.checked)} />
          <span>{source.name}</span>
          {#if !source.searchable}<small>not searchable</small>{/if}
        </label>
      {/each}
    </div>
    <form class="catalogSearchForm" on:submit|preventDefault={loadCachedCatalog}>
      <label class="searchBox"><span>⌕</span><input bind:value={catalogQuery} placeholder="Search selected sources" required /></label>
      <button class="quietButton" type="submit" disabled={catalogLoading || !catalogQuery.trim() || !selectedCatalogSources.length}>{catalogLoading ? 'Loading…' : 'Search cached'}</button>
      <button class="primaryButton" type="button" on:click={syncCatalog} disabled={catalogSyncing || !catalogQuery.trim() || !selectedCatalogSources.length}>{catalogSyncing ? 'Syncing…' : 'Sync selected sources'}</button>
    </form>
    {#if catalogSyncedAt}<p class="smallMuted">Last synced {new Date(catalogSyncedAt).toISOString().slice(0, 10)}</p>{/if}
    {#if catalogError}<div class="alert error inlineAlert">{catalogError}</div>{/if}
    {#if catalogMessage}<p class="smallMuted" role="status">{catalogMessage}</p>{/if}
    {#if catalogSourceOutcomes.length}
      <ul class="catalogSourceOutcomes">
        {#each catalogSourceOutcomes as outcome (outcome.connector)}
          <li><strong>{outcome.sourceName}</strong><span>{outcome.error ? 'Error' : outcome.status}{outcome.items ? ` · ${outcome.items.length} titles` : ''}</span>{#if outcome.error}<small>{outcome.error}</small>{/if}</li>
        {/each}
      </ul>
    {/if}
    {#if catalogItems.length}
      <div class="catalogResults">
        {#each catalogItems as item (`${item.connector}:${item.id}`)}
          <article><div><strong>{item.title}</strong><a href={item.url} target="_blank" rel="noreferrer">Open {item.sourceName}</a></div><button class="quietButton" on:click={() => addCatalogManga(item)}>Add bookmark</button></article>
        {/each}
      </div>
    {:else if catalogSyncedAt && !catalogLoading}
      <p class="emptyState">No cached titles match this query.</p>
    {/if}
  </details>

  <details class="card mangaURLImport">
    <summary>Add manga links from clipboard or text</summary>
    <p class="smallMuted">Paste one or more URLs from a registered Go source. Valid links are added to bookmarks and start an automatic scan.</p>
    <label for="mangaURLText">Manga URLs</label>
    <textarea id="mangaURLText" bind:value={urlText} rows="3" placeholder="https://mangadex.org/title/…&#10;https://asuracomic.net/series/…"></textarea>
    <div class="mangaURLActions">
      <button class="quietButton" on:click={pasteClipboard}>Paste clipboard</button>
      <button class="primaryButton" on:click={importMangaURLs} disabled={importingURLs || !urlText.trim()}>{importingURLs ? 'Adding…' : 'Add bookmarks'}</button>
    </div>
    {#if importError}<div class="alert error inlineAlert">{importError}</div>{/if}
    {#if importReport}
      <p class="smallMuted" role="status">Added {importReport.added}; already bookmarked {importReport.skipped}; invalid {importReport.invalid?.length || 0}.{importReport.scanStarted ? ' Scan started.' : ''}</p>
      {#if importReport.invalid?.length}
        <ul class="urlImportErrors">{#each importReport.invalid as item}<li><code>{item.url || 'Scan'}</code> — {item.error}</li>{/each}</ul>
      {/if}
    {/if}
  </details>

  <section class="card tableCard">
    <div class="filterBar">
      <label class="searchBox"><span>⌕</span><input bind:value={query} on:input={filterChanged} placeholder="Search title or ID" /></label>
      <select bind:value={connector} on:change={filterChanged} aria-label="Filter by source">
        <option value="">All sources</option>
        {#each sources as source}<option value={source.id}>{source.name || source.id} ({source.count})</option>{/each}
      </select>
      <select bind:value={downloadedFilter} on:change={filterChanged} aria-label="Filter by download status">
        <option value="all">All bookmarks</option>
        <option value="some">Only downloaded</option>
        <option value="full">Fully downloaded</option>
        <option value="none">Not downloaded</option>
      </select>
      <select bind:value={readingFilter} on:change={filterChanged} aria-label="Filter by reading status">
        <option value="all">All reading states</option>
        <option value="finished">Finished</option>
        <option value="started">Started</option>
        <option value="not-finished">Not Finished</option>
        <option value="never-started">Never started</option>
      </select>
      <div class="coverViewToggle" role="group" aria-label="Bookmark view">
        <button class="quietButton" class:activeView={coverView === 'table'} aria-pressed={coverView === 'table'} on:click={() => setCoverView('table')}>Table</button>
        <button class="quietButton" class:activeView={coverView === 'covers'} aria-pressed={coverView === 'covers'} on:click={() => setCoverView('covers')}>Covers</button>
      </div>
      <div class="pager topPager" aria-label="Bookmark pagination">
        <button class="quietButton" on:click={() => movePage(page - 1)} disabled={page <= 1 || loading}>Previous</button>
        <span class="filterMeta">Page {page} of {pageCount}</span>
        <button class="quietButton" on:click={() => movePage(page + 1)} disabled={page >= pageCount || loading}>Next</button>
      </div>
    </div>
    {#if !downloadedReady}<p class="smallMuted bookmarkUsageStatus" role="status">Checking downloaded files for accurate filters and sizes…</p>{/if}
    {#if ratingRefreshState.state === 'running'}
      <p class="smallMuted ratingRefreshStatus" role="status">Resolving ratings: {(ratingRefreshState.matched + ratingRefreshState.unmatched).toLocaleString()} / {ratingRefreshState.total.toLocaleString()} titles · {ratingRefreshState.matched.toLocaleString()} matched · {ratingRefreshState.unmatched.toLocaleString()} unmatched · {ratingRefreshState.failed.toLocaleString()} failed</p>
    {:else if ratingRefreshState.state === 'complete' || ratingRefreshState.state === 'complete_with_errors' || ratingRefreshState.state === 'failed'}
      <p class="smallMuted ratingRefreshStatus" role="status">Ratings {ratingRefreshState.state === 'failed' ? 'refresh failed' : ratingRefreshState.total === 0 ? 'up to date' : 'checked'} · {ratingRefreshState.matched.toLocaleString()} matched · {ratingRefreshState.unmatched.toLocaleString()} unmatched · {ratingRefreshState.failed.toLocaleString()} failed{#if ratingRefreshState.lastError} · {ratingRefreshState.lastError}{/if}</p>
    {/if}
    {#if coverBackfillState.state === 'running'}
      <p class="smallMuted ratingRefreshStatus" role="status">Caching local covers: {coverBackfillState.processed.toLocaleString()} / {coverBackfillState.total.toLocaleString()} titles · {coverBackfillState.cached.toLocaleString()} saved · {coverBackfillState.alreadyCached.toLocaleString()} already cached · {coverBackfillState.skipped.toLocaleString()} without local chapters · {coverBackfillState.failed.toLocaleString()} failed</p>
    {:else if coverBackfillState.state === 'complete' || coverBackfillState.state === 'complete_with_errors' || coverBackfillState.state === 'failed'}
      <p class="smallMuted ratingRefreshStatus" role="status">Cover cache {coverBackfillState.state === 'failed' ? 'backfill failed' : 'checked'} · {coverBackfillState.cached.toLocaleString()} saved · {coverBackfillState.alreadyCached.toLocaleString()} already cached · {coverBackfillState.skipped.toLocaleString()} without local chapters · {coverBackfillState.failed.toLocaleString()} failed{#if coverBackfillState.lastError} · {coverBackfillState.lastError}{/if}</p>
    {/if}

    {#if error}<div class="alert error inlineAlert">{error}</div>{/if}
    {#if removalError}<div class="alert error inlineAlert" role="alert">{removalError}</div>{/if}
    {#if removalNotice}<div class="alert removalNotice" role="status">{removalNotice}</div>{/if}
    {#if coverView === 'table'}
    <div class="tableWrap">
      <table class="bookmarkTable">
        <thead><tr>
          <th aria-sort={ariaSort('title', sortKey, sortDirection)}><button class="sortHeader" on:click={() => setSort('title')}>Manga <span>{sortIndicator('title', sortKey, sortDirection)}</span></button></th>
          <th aria-sort={ariaSort('rating', sortKey, sortDirection)}><button class="sortHeader" on:click={() => setSort('rating')}>Rating <span>{sortIndicator('rating', sortKey, sortDirection)}</span></button></th>
          <th aria-sort={ariaSort('source', sortKey, sortDirection)}><button class="sortHeader" on:click={() => setSort('source')}>Source <span>{sortIndicator('source', sortKey, sortDirection)}</span></button></th>
          <th aria-sort={ariaSort('id', sortKey, sortDirection)}><button class="sortHeader" on:click={() => setSort('id')}>Source ID <span>{sortIndicator('id', sortKey, sortDirection)}</span></button></th>
          <th aria-sort={ariaSort('downloaded', sortKey, sortDirection)}><button class="sortHeader" on:click={() => setSort('downloaded')}>Downloaded <span>{sortIndicator('downloaded', sortKey, sortDirection)}</span></button></th>
          <th aria-sort={ariaSort('size', sortKey, sortDirection)}><button class="sortHeader" on:click={() => setSort('size')}>Disk usage <span>{sortIndicator('size', sortKey, sortDirection)}</span></button></th>
          <th aria-sort={ariaSort('lastDownloaded', sortKey, sortDirection)}><button class="sortHeader" on:click={() => setSort('lastDownloaded')}>Last downloaded <span>{sortIndicator('lastDownloaded', sortKey, sortDirection)}</span></button></th>
          <th aria-sort={ariaSort('lastRead', sortKey, sortDirection)}><button class="sortHeader" on:click={() => setSort('lastRead')}>Last read <span>{sortIndicator('lastRead', sortKey, sortDirection)}</span></button></th>
          <th>Actions</th>
        </tr></thead>
        <tbody>
          {#each rows as row (bookmarkKey(row))}
            <tr>
              <td class="titleCell">
                <div class="bookmarkTitleWithCover">
                  <CoverThumbnail connector={row.connector} mangaId={row.mangaId} title={row.title} href={mangaURL(row)} cacheVersion={coverCacheVersion} />
                  <div class="bookmarkTitleText">
                    <a class="mangaLink" href={mangaURL(row)}>{row.title}</a>
                    {#if row.tags?.length}<small class="mangaBookmarkTags">Tags: {row.tags.join(', ')}</small>{/if}
                  </div>
                </div>
              </td>
              <td class="ratingCell">
                {#if row.rating !== null && row.rating !== undefined}
                  {#if mangaRatingHref(row)}<a class="mangaRating" href={mangaRatingHref(row)} target="_blank" rel="noreferrer" title={mangaRatingDetails(row)} aria-label={mangaRatingAccessibleLabel(row)}>★ {Number(row.rating).toFixed(2)}</a>
                  {:else}<span class="mangaRating" title={mangaRatingDetails(row)} aria-label={mangaRatingAccessibleLabel(row)}>★ {Number(row.rating).toFixed(2)}</span>{/if}
                {:else}<span class="smallMuted" title={mangaRatingDetails(row) || 'No verified community rating'}>—</span>{/if}
              </td>
              <td>
                <div class="bookmarkSourceList" aria-label="Manga connectors">
                  {#each bookmarkSources(row) as source (`${source.connector}:${source.mangaId}`)}
                    <span class="sourcePill" class:alternateSourcePill={!source.isPrimary} title={source.sourceTitle || source.connectorName || source.connector}>
                      {source.connectorName || source.connector}{#if row.sources?.length > 1}<small>{source.isPrimary ? 'main' : 'alt'}</small>{/if}
                    </span>
                  {/each}
                  <ConnectorHealth connector={row.connector} outcomes={connectorOutcomes} />
                </div>
                {#if row.sources?.length > 1}
                  <details class="alternateSourceDetails">
                    <summary>Source titles and links</summary>
                    <ul>{#each row.sources as source (`${source.connector}:${source.mangaId}`)}<li><a href={mangaURL(source)}>{source.connectorName || source.connector}{source.isPrimary ? ' · main' : ' · alternate'}</a><small>{source.sourceTitle}</small></li>{/each}</ul>
                  </details>
                {/if}
              </td>
              <td class="sourceIdCell"><code>{row.mangaId}</code></td>
              <td class="usageCell">
                <span>{(row.downloadedChapters || 0).toLocaleString()}{#if row.knownChapters !== null && row.knownChapters > 0} / {row.knownChapters.toLocaleString()}{:else} / —{/if} chapters</span>
                {#if row.downloadedChapters}<small class="downloadedPageCount">{#if row.downloadedPages === null}Page count unavailable{:else}{row.downloadedPages.toLocaleString()} pages{/if}{#if row.pageCountsReady === false} · {#if row.pendingPageCounts === null}page counts pending{:else}{row.pendingPageCounts.toLocaleString()} page counts pending{/if}{/if}</small>{/if}
              </td>
              <td class="usageCell">{formatBytes(row.downloadedBytes)}</td>
              <td class="dateCell">{formatDateTime(row.lastDownloadedAt) || '—'}</td>
              <td class="lastReadCell">
                {#if row.lastReadChapter}
                  <a class="readingProgressLink" href={lastReadURL(row)}>
                    <span class="readingStatusBadge" class:finished={lastReadClass(row) === 'finished'} class:started={lastReadClass(row) === 'started'} class:newChapter={lastReadClass(row) === 'newChapter'}>{lastReadLabel(row)}</span>
                    <span class="lastReadChapter">{row.lastReadChapter}</span>
                  </a>
                  <small class="lastReadAt">{formatDateTime(row.lastReadAt) || '—'}</small>
                {:else}<span class="smallMuted">—</span>{/if}
              </td>
              <td class="bookmarkActions"><button class="quietButton" title="Manage the primary source files and bookmark" on:click={() => previewBookmarkRemoval(row)} disabled={removalBusy}>{removalBusy ? 'Working…' : 'Manage files'}</button></td>
            </tr>
          {:else}
            <tr><td class="emptyCell" colspan="9">{loading ? 'Loading bookmarks…' : error ? 'Bookmarks could not be loaded; see the error above.' : 'No matching bookmarks.'}</td></tr>
          {/each}
        </tbody>
      </table>
    </div>
    {:else}
      <div class="bookmarkCoverGrid">
        {#each rows as row (bookmarkKey(row))}
          <article class="bookmarkCoverCard">
            <CoverThumbnail size="card" connector={row.connector} mangaId={row.mangaId} title={row.title} href={mangaURL(row)} cacheVersion={coverCacheVersion} />
            <div class="bookmarkCoverInfo">
              <a class="mangaLink" href={mangaURL(row)}>{row.title}</a>
              {#if row.tags?.length}<small class="mangaBookmarkTags">Tags: {row.tags.join(', ')}</small>{/if}
              <div class="bookmarkCoverMeta">
                <div class="bookmarkSourceList" aria-label="Manga connectors">
                  {#each bookmarkSources(row) as source (`${source.connector}:${source.mangaId}`)}
                    <span class="sourcePill" class:alternateSourcePill={!source.isPrimary} title={source.sourceTitle || source.connectorName || source.connector}>
                      {source.connectorName || source.connector}{#if row.sources?.length > 1}<small>{source.isPrimary ? 'main' : 'alt'}</small>{/if}
                    </span>
                  {/each}
                </div>
                <ConnectorHealth connector={row.connector} outcomes={connectorOutcomes} />
                {#if row.rating !== null && row.rating !== undefined}
                  {#if mangaRatingHref(row)}<a class="mangaRating" href={mangaRatingHref(row)} target="_blank" rel="noreferrer" title={mangaRatingDetails(row)} aria-label={mangaRatingAccessibleLabel(row)}>★ {Number(row.rating).toFixed(2)}</a>
                  {:else}<span class="mangaRating" title={mangaRatingDetails(row)} aria-label={mangaRatingAccessibleLabel(row)}>★ {Number(row.rating).toFixed(2)}</span>{/if}
                {:else}<span class="smallMuted" title={mangaRatingDetails(row) || 'No verified community rating'}>—</span>{/if}
              </div>
              {#if row.sources?.length > 1}
                <details class="alternateSourceDetails">
                  <summary>Source titles and links</summary>
                  <ul>{#each row.sources as source (`${source.connector}:${source.mangaId}`)}<li><a href={mangaURL(source)}>{source.connectorName || source.connector}{source.isPrimary ? ' · main' : ' · alternate'}</a><small>{source.sourceTitle}</small></li>{/each}</ul>
                </details>
              {/if}
              <small class="bookmarkCoverStats">{(row.downloadedChapters || 0).toLocaleString()}{#if row.knownChapters !== null && row.knownChapters > 0} / {row.knownChapters.toLocaleString()}{:else} / —{/if} chapters · {formatBytes(row.downloadedBytes)}</small>
              <small class="bookmarkCoverStats">{formatDateTime(row.lastDownloadedAt) ? `Downloaded ${formatDateTime(row.lastDownloadedAt)}` : 'Not downloaded'}</small>
              {#if row.lastReadChapter}
                <a class="bookmarkCoverReadState" href={lastReadURL(row)}>
                  <span class="readingStatusBadge" class:finished={lastReadClass(row) === 'finished'} class:started={lastReadClass(row) === 'started'} class:newChapter={lastReadClass(row) === 'newChapter'}>{lastReadLabel(row)}</span>
                  <span>{row.lastReadChapter}</span>
                </a>
              {:else}<small class="bookmarkCoverStats">Never started</small>{/if}
              <button class="quietButton" title="Manage the primary source files and bookmark" on:click={() => previewBookmarkRemoval(row)} disabled={removalBusy}>{removalBusy ? 'Working…' : 'Manage files'}</button>
            </div>
          </article>
        {:else}
          <p class="emptyState">{loading ? 'Loading bookmarks…' : error ? 'Bookmarks could not be loaded; see the error above.' : 'No matching bookmarks.'}</p>
        {/each}
      </div>
    {/if}
    <footer class="tableFooter">
      <span>Showing {rows.length ? ((page - 1) * limit + 1).toLocaleString() : 0}–{Math.min(page * limit, total).toLocaleString()} of {total.toLocaleString()}</span>
      <div class="pager">
        <button class="quietButton" on:click={() => movePage(page - 1)} disabled={page <= 1 || loading}>Previous</button>
        <button class="quietButton" on:click={() => movePage(page + 1)} disabled={page >= pageCount || loading}>Next</button>
      </div>
    </footer>
  </section>
  {#if removalPreview}
    <div class="removalBackdrop">
      <div class="card removalDialog" role="dialog" aria-modal="true" aria-labelledby="removalDialogTitle">
        <p class="eyebrow">DELETE REVIEW</p>
        <h2 id="removalDialogTitle">Manage downloads for {removalPreview.title}</h2>
        <p>Choose whether to keep this title in your library. The delete action removes only the exact files listed here.</p>
        {#if removalPreview.files?.length}
          <p><strong>{removalPreview.files.length.toLocaleString()} chapter file(s) selected</strong></p>
          <ul class="removalFileList">{#each removalPreview.files as path}<li><code>{path}</code></li>{/each}</ul>
        {:else}
          <p class="smallMuted">No downloaded chapter files are recorded for this title.</p>
        {/if}
        <label class="removalReasonField" for="bookmarkRemovalReason">Reason for deleting this title (saved with the deletion record)</label>
        <textarea id="bookmarkRemovalReason" bind:value={removalReason} maxlength="1000" rows="3" placeholder="For example: finished reading; no longer want to keep it"></textarea>
        {#if removalError}<div class="alert error" role="alert">{removalError}</div>{/if}
        <div class="removalActions">
          <button class="quietButton" on:click={() => { removalPreview = null; removalError = ''; removalReason = ''; }} disabled={removalBusy}>Cancel</button>
          <button class="quietButton" on:click={deleteDownloadsOnly} disabled={removalBusy}>{removalBusy ? 'Deleting…' : 'Delete files only · keep bookmarked'}</button>
          <button class="dangerButton" on:click={removeBookmarkAndFiles} disabled={removalBusy || !removalReason.trim()}>{removalBusy ? 'Removing…' : 'Unbookmark + delete files'}</button>
        </div>
      </div>
    </div>
  {/if}
</main>
