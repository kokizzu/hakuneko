<script>
  import { onMount } from 'svelte';
  import Navigation from './Navigation.svelte';
  import CoverThumbnail from '../lib/CoverThumbnail.svelte';
  import { bookmarkViewHref } from '../lib/bookmark-state.js';
  import { readCoverView, saveCoverView } from '../lib/cover-view-state.js';
  import { sortChapters } from '../lib/reader-state.js';
  import { chapterReadingLabel } from '../lib/reading-progress-label.js';

  const params = new URLSearchParams(window.location.search);
  const connector = params.get('connector') || '';
  const mangaId = params.get('mangaId') || '';
  const libraryHref = bookmarkViewHref(window.localStorage, window.sessionStorage);
  let bookmark = null;
  let chapters = [];
  let queueFailureChapters = [];
  let coverView = readCoverView(window.localStorage, 'chapters');
  let chapterCounts = { total: 0, downloaded: 0, available: 0, pages: 0, pagesReady: false };
  let sourceError = '';
  let cacheUsed = false;
  let sourceRefreshing = false;
  let error = '';
  let loading = true;
  let loadGeneration = 0;
  let downloading = '';
  let chapterSearch = '';
  let regexSearch = false;
  let languageFilter = 'all';
  let sortOrder = 'descending';
  let queueing = false;
  let queueMessage = '';
  let lastReadMarker = null;
  let progressError = '';
  let progressSaving = false;
  let readStateError = '';
  let readStateSaving = '';
  let removalPreview = null;
  let removalReason = '';
  let removalBusy = false;
  let removalError = '';
  let removalNotice = '';

  function applyChapterResult(result) {
    bookmark = result.bookmark;
    chapters = result.chapters || [];
    lastReadMarker = result.lastRead || null;
    chapterCounts = {
      total: result.total ?? chapters.length,
      downloaded: result.downloadedCount ?? chapters.filter((chapter) => chapter.downloaded).length,
      available: result.availableCount ?? chapters.filter((chapter) => !chapter.downloaded).length,
      pages: result.downloadedPageCount ?? 0,
      pagesReady: result.pageCountsReady ?? false,
    };
    sourceError = result.sourceError || '';
    cacheUsed = Boolean(result.cacheUsed);
  }

  async function refreshLiveChapters(query, generation) {
    try {
      const response = await fetch(`/api/manga/chapters?${query}`);
      if (!response.ok) throw new Error(`Chapter request failed (${response.status})`);
      const result = await response.json();
      if (generation !== loadGeneration) return;
      applyChapterResult(result);
    } catch (cause) {
      if (generation !== loadGeneration) return;
      sourceError = cause.message || String(cause);
      cacheUsed = chapters.length > 0;
      if (!chapters.length) error = sourceError;
    } finally {
      if (generation === loadGeneration) {
        sourceRefreshing = false;
        loading = false;
      }
    }
  }

  async function load() {
    const generation = ++loadGeneration;
    loading = true;
    sourceRefreshing = false;
    sourceError = '';
    error = '';
    const query = new URLSearchParams({ connector, mangaId });
    try {
      const cachedQuery = new URLSearchParams({ connector, mangaId, cached: '1' });
      const response = await fetch(`/api/manga/chapters?${cachedQuery}`);
      if (!response.ok) throw new Error(`Chapter request failed (${response.status})`);
      const result = await response.json();
      if (generation !== loadGeneration) return;
      applyChapterResult(result);
      if (result.refreshing) {
        sourceRefreshing = true;
        loading = false;
        void refreshLiveChapters(query, generation);
      } else {
        loading = false;
      }
    } catch (cause) {
      if (generation !== loadGeneration) return;
      error = cause.message || String(cause);
      loading = false;
    }
  }

  async function refreshQueueStates() {
    if (!connector || !mangaId) return;
    try {
      const query = new URLSearchParams({ connector, mangaId });
      const response = await fetch(`/api/manga/queue-status?${query}`);
      if (!response.ok) return;
      const result = await response.json();
      const states = result.items || {};
      queueFailureChapters = Object.entries(states)
        .filter(([, state]) => state?.state === 'error')
        .map(([id, state]) => ({
          id,
          title: state.title || '',
          language: state.language || '',
          downloaded: false,
          downloadable: true,
          queueState: state.state,
          queueError: state.error || '',
        }));
      chapters = chapters.map((chapter) => ({
        ...chapter,
        queueState: states[chapter.id]?.state || '',
        queueError: states[chapter.id]?.error || '',
        downloadable: chapter.downloadable || states[chapter.id]?.state === 'error',
      }));
    } catch {
      // Keep the last local queue status visible if a poll briefly fails.
    }
  }

  async function download(chapter) {
    downloading = chapter.id;
    error = '';
    try {
      const response = await fetch('/api/manga/queue-chapters', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ connector, mangaId, chapterIds: [chapter.id] }),
      });
      if (!response.ok) {
        const result = await response.json().catch(() => ({}));
        throw new Error(result.message || `Queue request failed (${response.status})`);
      }
      const result = await response.json();
      queueMessage = `${result.queued} chapter${result.queued === 1 ? '' : 's'} added to the download queue.`;
      await refreshQueueStates();
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      downloading = '';
    }
  }

  async function queueMatching() {
    const chapterIds = displayChapters
      .filter((chapter) => chapter.downloadable && chapter.id && !['queued', 'downloading'].includes(chapter.queueState))
      .map((chapter) => chapter.id);
    if (!chapterIds.length) return;
    queueing = true;
    queueMessage = '';
    error = '';
    try {
      const response = await fetch('/api/manga/queue-chapters', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ connector, mangaId, chapterIds }),
      });
      const result = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(result.message || `Queue request failed (${response.status})`);
      queueMessage = `${result.queued} chapter${result.queued === 1 ? '' : 's'} added to the download queue.`;
      await refreshQueueStates();
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      queueing = false;
    }
  }

  function chapterMatches(chapter, queryText, useRegex, selectedLanguage) {
    if (selectedLanguage !== 'all' && chapter.language !== selectedLanguage) return false;
    const query = queryText.trim();
    if (!query) return true;
    if (!useRegex) return chapter.title.toLocaleLowerCase().includes(query.toLocaleLowerCase());
    try {
      return new RegExp(query, 'i').test(chapter.title);
    } catch {
      return false;
    }
  }

  function validRegex(query) {
    if (!query || !regexSearch) return true;
    try {
      new RegExp(query, 'i');
      return true;
    } catch {
      return false;
    }
  }

  function readerURL(chapter, page = 1) {
    const query = new URLSearchParams({ connector, mangaId, titleKey: chapter.titleKey });
    query.set('page', String(Math.max(1, page)));
    return `/reader.html?${query}`;
  }

  function previewURL(chapter, page = 1) {
    const query = new URLSearchParams({ connector, mangaId, chapterId: chapter.id });
    query.set('page', String(Math.max(1, page)));
    return `/reader.html?${query}`;
  }

  function chapterCoverURL(chapter) {
    if (chapter.downloaded) return readerURL(chapter);
    if (chapter.downloadable && !['queued', 'downloading'].includes(chapter.queueState)) return previewURL(chapter);
    return '';
  }

  function resumeChapterURL(chapter) {
    const page = isLastRead(chapter) && lastReadMarker.page > 0 ? lastReadMarker.page : 1;
    return chapter.downloaded || !chapter.id ? readerURL(chapter, page) : previewURL(chapter, page);
  }

  function isLastRead(chapter) {
    return Boolean(lastReadMarker && ((chapter.id && chapter.id === lastReadMarker.chapterId) || (chapter.titleKey && chapter.titleKey === lastReadMarker.titleKey)));
  }

  function setCoverView(mode) {
    coverView = mode;
    saveCoverView(window.localStorage, 'chapters', mode);
  }

  async function markChapterStarted(chapter) {
    if (progressSaving) return;
    progressSaving = true;
    progressError = '';
    try {
      const response = await fetch('/api/reader/progress', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          connector,
          mangaId,
          chapterId: chapter.id || '',
          titleKey: chapter.titleKey || '',
          title: chapter.title,
          status: 'started',
          page: 1,
        }),
      });
      const result = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(result.message || `Reading progress request failed (${response.status})`);
      lastReadMarker = result.progress;
    } catch (cause) {
      progressError = cause.message || String(cause);
    } finally {
      progressSaving = false;
    }
  }

  async function setChapterReadState(chapter, read) {
    if (readStateSaving) return;
    readStateSaving = chapter.titleKey;
    readStateError = '';
    try {
      const response = await fetch('/api/manga/chapter-read', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ connector, mangaId, chapterId: chapter.id || '', titleKey: chapter.titleKey, title: chapter.title, read }),
      });
      const result = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(result.message || `Chapter read state request failed (${response.status})`);
      chapters = chapters.map((item) => item.titleKey === chapter.titleKey ? { ...item, read: Boolean(result.read) } : item);
    } catch (cause) {
      readStateError = cause.message || String(cause);
    } finally {
      readStateSaving = '';
    }
  }

  async function clearLastRead() {
    if (progressSaving) return;
    progressSaving = true;
    progressError = '';
    try {
      const response = await fetch('/api/reader/progress', {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ connector, mangaId }),
      });
      const result = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(result.message || `Reading progress request failed (${response.status})`);
      lastReadMarker = null;
    } catch (cause) {
      progressError = cause.message || String(cause);
    } finally {
      progressSaving = false;
    }
  }

  async function previewTitleRemoval() {
    removalBusy = true;
    removalError = '';
    removalNotice = '';
    removalReason = '';
    try {
      const query = new URLSearchParams({ connector, mangaId });
      const response = await fetch(`/api/bookmarks/removal-preview?${query}`);
      const result = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(result.message || `Removal preview failed (${response.status})`);
      removalPreview = result;
    } catch (cause) {
      removalError = cause.message || String(cause);
    } finally {
      removalBusy = false;
    }
  }

  async function removeTitleAndFiles() {
    if (!removalPreview || removalBusy || !removalReason.trim()) return;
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
      bookmark = null;
      chapters = [];
      lastReadMarker = null;
      chapterCounts = { total: 0, downloaded: 0, available: 0, pages: 0, pagesReady: true };
    } catch (cause) {
      removalError = cause.message || String(cause);
    } finally {
      removalBusy = false;
    }
  }

  function chapterReaderURL(chapter) {
    return chapter.downloaded || !chapter.id ? readerURL(chapter) : previewURL(chapter);
  }

  function continueReaderURL() {
    const marked = chapters.find(isLastRead);
    if (marked) return resumeChapterURL(marked);
    if (lastReadMarker?.chapterId || lastReadMarker?.titleKey) {
      const query = new URLSearchParams({ connector, mangaId });
      if (lastReadMarker.chapterId) query.set('chapterId', lastReadMarker.chapterId);
      else query.set('titleKey', lastReadMarker.titleKey);
      if (lastReadMarker.page > 0) query.set('page', String(lastReadMarker.page));
      return `/reader.html?${query}`;
    }
    return firstChapter ? chapterReaderURL(firstChapter) : '';
  }

  $: languages = [...new Set(chapters.map((chapter) => chapter.language).filter(Boolean))].sort();
  $: failedChapters = sortChapters([
    ...chapters.filter((chapter) => chapter.queueState === 'error'),
    ...queueFailureChapters.filter((failed) => failed.title && !chapters.some((chapter) => chapter.id === failed.id)),
  ], sortOrder);
  $: filteredChapters = chapters.filter((chapter) => chapterMatches(chapter, chapterSearch, regexSearch, languageFilter));
  $: displayChapters = sortChapters(filteredChapters, sortOrder);
  $: firstChapter = sortChapters(chapters, 'ascending')[0] || null;
  $: queueableCount = displayChapters.filter((chapter) => chapter.downloadable && chapter.id && !['queued', 'downloading'].includes(chapter.queueState)).length;
  $: invalidRegex = regexSearch && !validRegex(chapterSearch.trim());

  onMount(() => {
    load();
    const timer = setInterval(refreshQueueStates, 1800);
    return () => clearInterval(timer);
  });
</script>

<svelte:head>
  <title>{bookmark ? `HakuNeko Go · ${bookmark.title}` : 'HakuNeko Go · Manga'}</title>
</svelte:head>

<Navigation active="bookmarks" />
<main class="pageShell">
<section class="pageHeading mangaPageHeading">
    <div class="mangaHeadingIntro">
      <p class="eyebrow"><a class="textLink" href={libraryHref}>YOUR LIBRARY</a> / MANGA</p>
      <h1 class="mangaHeadingTitle">{bookmark?.title || 'Manga chapters'}</h1>
    </div>
    {#if bookmark?.tags?.length}
      <div class="mangaTagList" aria-label="Manga tags">{#each bookmark.tags as tag}<span class="mangaTagPill">{tag}</span>{/each}</div>
    {/if}
    <div class="mangaHeadingActions">
      {#if firstChapter}
        <a class="primaryButton actionLink" href={chapterReaderURL(firstChapter)}>Read first chapter · {firstChapter.title}</a>
        <a class="quietButton actionLink" href={continueReaderURL()}>{lastReadMarker?.status === 'read' ? 'Read again' : 'Continue reading'} · {lastReadMarker?.chapterTitle || firstChapter.title}</a>
      {:else}
        <button class="primaryButton" disabled>Read first chapter</button>
        <button class="quietButton" disabled>Continue reading</button>
      {/if}
    </div>
    <p class="subheading">Source: <span class="sourcePill">{bookmark?.connectorName || connector}</span> · Browse chapters, download a chapter, or continue reading a local copy.</p>
    <div class="chapterTotals" aria-label="Chapter totals">
      <div class="mangaChapterSummary">
        <span>Downloaded <strong>{chapterCounts.downloaded.toLocaleString()}/{chapterCounts.total.toLocaleString()}</strong> chapters · {#if chapterCounts.pagesReady}<strong>{chapterCounts.pages.toLocaleString()}</strong> pages{:else}page counts pending{/if}</span>
        <span><strong>{chapterCounts.available.toLocaleString()}</strong> not downloaded</span>
      </div>
    </div>
    {#if bookmark}<div class="mangaTitleRemoval"><button class="dangerButton" on:click={previewTitleRemoval} disabled={removalBusy}>{removalBusy ? 'Loading…' : 'Unbookmark + delete this title'}</button></div>{/if}
  </section>

  {#if error}<div class="alert error">{error}</div>{/if}
  {#if removalError}<div class="alert error" role="alert">{removalError}</div>{/if}
  {#if removalNotice}<div class="alert info" role="status">{removalNotice} <a href={libraryHref}>Your library</a></div>{/if}
  {#if progressError}<div class="alert error">Reading progress could not be saved: {progressError}</div>{/if}
  {#if readStateError}<div class="alert error" role="alert">Chapter read state could not be saved: {readStateError}</div>{/if}
  {#if sourceRefreshing}<p class="smallMuted" role="status">Refreshing the live chapter list; saved chapters are shown meanwhile.</p>{/if}
  {#if sourceError}<div class="alert info">Live chapter list unavailable: {sourceError}. {cacheUsed ? 'Showing the last chapter list saved in SQLite; downloads are disabled until the source responds.' : 'Showing downloaded chapters from SQLite.'}</div>{/if}

  {#if failedChapters.length}
    <section class="card failedChapterCard" aria-labelledby="failedChapterHeading">
      <h2 id="failedChapterHeading">Failed chapters</h2>
      <div class="tableWrap">
        <table class="failedChapterTable">
          <thead><tr><th scope="col">Chapter</th><th scope="col">Read</th></tr></thead>
          <tbody>
            {#each failedChapters as chapter (chapter.id || chapter.titleKey)}
              <tr>
                <td>{chapter.title}</td>
                <td><a class="quietButton actionLink" href={chapterReaderURL(chapter)}>Read</a></td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </section>
  {/if}

  <section class="card mangaChapterCard">
    {#if loading}
      <p class="emptyState">Loading chapters…</p>
    {:else if chapters.length}
      <div class="chapterTools">
        <label class="chapterSearchLabel" for="chapterSearch">Filter chapters</label>
        <input id="chapterSearch" aria-label="Search chapters" type="search" placeholder="Search title…" bind:value={chapterSearch} />
        <label class="chapterCheck"><input type="checkbox" bind:checked={regexSearch} /> Regex</label>
        <label class="chapterSearchLabel" for="languageFilter">Language</label>
        <select id="languageFilter" aria-label="Filter chapter language" bind:value={languageFilter}>
          <option value="all">All languages</option>
          {#each languages as language}<option value={language}>{language === 'en' ? 'English' : language === 'id' ? 'Indonesian' : language}</option>{/each}
        </select>
        <label class="chapterSearchLabel" for="chapterSort">Order</label>
        <select id="chapterSort" aria-label="Sort chapters" bind:value={sortOrder}>
          <option value="ascending">Ascending</option>
          <option value="descending">Descending</option>
        </select>
        <div class="coverViewToggle" role="group" aria-label="Chapter view">
          <button class="quietButton" class:activeView={coverView === 'table'} aria-pressed={coverView === 'table'} on:click={() => setCoverView('table')}>Table</button>
          <button class="quietButton" class:activeView={coverView === 'covers'} aria-pressed={coverView === 'covers'} on:click={() => setCoverView('covers')}>Covers</button>
        </div>
        <button class="primaryButton" on:click={queueMatching} disabled={queueing || loading || !!sourceError || queueableCount === 0}>
          {queueing ? 'Adding…' : `Queue matching (${queueableCount})`}
        </button>
      </div>
      {#if invalidRegex}<p class="smallMuted filterError">Enter a valid regular expression.</p>{/if}
      {#if queueMessage}<p class="smallMuted queueMessage" role="status">{queueMessage}</p>{/if}
      <p class="smallMuted chapterResultCount">Showing {displayChapters.length.toLocaleString()} of {chapters.length.toLocaleString()} chapters.</p>
      {#if displayChapters.length}
      {#if coverView === 'table'}
      <div class="tableWrap">
        <table class="mangaChapterTable">
          <thead><tr><th>Connector</th><th>Chapter</th><th>Language</th><th>Action</th></tr></thead>
          <tbody>
            {#each displayChapters as chapter}
              <tr>
                <td><span class="sourcePill" title={`${chapter.connector || 'unknown'} · ${chapter.mangaId || ''}`}>{chapter.connectorName || chapter.connector || 'unknown'}</span></td>
                <td class="titleCell">
                  <div class="mangaChapterTitle">
                    <CoverThumbnail connector={connector} mangaId={mangaId} chapterId={chapter.id} titleKey={chapter.titleKey} title={`${bookmark?.title || 'Manga'} · ${chapter.title}`} href={chapterCoverURL(chapter)} />
                    {#if chapter.downloaded}
                      <a class="chapterTitleLink" href={readerURL(chapter)}>{chapter.title}</a>
                    {:else}
                      <span class="chapterTitleText">{chapter.title}</span>
                    {/if}
                    <span class="chapterAvailability {chapter.downloaded ? 'downloaded' : chapter.queueState || (chapter.downloadable ? 'available' : 'cached')}" title={chapter.queueError || ''}>
                      {chapter.downloaded ? 'Downloaded' : chapter.queueState === 'queued' ? 'Queued' : chapter.queueState === 'downloading' ? 'Downloading' : chapter.queueState === 'error' ? 'Failed' : chapter.queueState === 'skipped' ? 'Skipped' : chapter.downloadable ? 'Available' : 'Cached'}
                    </span>
                    {#if chapter.read}<span class="chapterAvailability chapterRead">Finished</span>{/if}
                    {#if chapter.downloaded && chapter.pageCount}<span class="chapterAvailability pageCount">{chapter.pageCount.toLocaleString()} pages</span>{/if}
                    {#if isLastRead(chapter)}<a class="chapterAvailability lastRead" class:finished={lastReadMarker.status === 'read'} class:started={lastReadMarker.status !== 'read'} href={resumeChapterURL(chapter)}>{chapterReadingLabel(lastReadMarker)}</a>{/if}
                    {#if chapter.queueError}<small class="queueInlineError" title={chapter.queueError}>{chapter.queueError}</small>{/if}
                  </div>
                </td>
                <td><span class="languagePill">{chapter.language || 'unknown'}</span></td>
                <td class="chapterActionCell">
                  {#if chapter.downloaded}
                    <a class="quietButton actionLink" href={readerURL(chapter)}>Read</a>
                  {:else if chapter.queueState === 'queued' || chapter.queueState === 'downloading'}
                    <span class="mutedLabel">{chapter.queueState === 'queued' ? 'In queue' : 'Downloading'}</span>
                  {:else if chapter.downloadable}
                    <div class="chapterActions">
                      <a class="quietButton actionLink" href={previewURL(chapter)}>Preview</a>
                      <button class="quietButton" on:click={() => download(chapter)} disabled={downloading === chapter.id || loading || !!sourceError}>
                        {downloading === chapter.id ? 'Adding…' : chapter.queueState === 'error' ? 'Retry' : 'Queue download'}
                      </button>
                    </div>
                  {:else}
                    <span class="mutedLabel">Unavailable</span>
                  {/if}
                  {#if isLastRead(chapter)}
                    <button class="quietButton markerButton" on:click={clearLastRead} disabled={progressSaving}>Clear marker</button>
                  {:else}
                    <button class="quietButton markerButton" on:click={() => markChapterStarted(chapter)} disabled={progressSaving}>Mark started</button>
                  {/if}
                  <button class="quietButton markerButton" data-action="chapter-read" on:click={() => setChapterReadState(chapter, !chapter.read)} disabled={readStateSaving === chapter.titleKey}>
                    {readStateSaving === chapter.titleKey ? 'Saving…' : chapter.read ? 'Mark unread' : 'Mark as read'}
                  </button>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      {:else}
        <div class="chapterCoverGrid">
          {#each displayChapters as chapter (chapter.id || chapter.titleKey)}
            <article class="chapterCoverCard">
              <CoverThumbnail size="card" connector={connector} mangaId={mangaId} chapterId={chapter.id} titleKey={chapter.titleKey} title={`${bookmark?.title || 'Manga'} · ${chapter.title}`} href={chapterCoverURL(chapter)} />
              <div class="chapterCoverInfo">
                <div class="chapterCoverTitle">{#if chapter.downloaded}<a class="chapterTitleLink" href={readerURL(chapter)}>{chapter.title}</a>{:else}<span class="chapterTitleText">{chapter.title}</span>{/if}</div>
                <div class="chapterCoverBadges">
                  <span class="chapterAvailability {chapter.downloaded ? 'downloaded' : chapter.queueState || (chapter.downloadable ? 'available' : 'cached')}" title={chapter.queueError || ''}>
                    {chapter.downloaded ? 'Downloaded' : chapter.queueState === 'queued' ? 'Queued' : chapter.queueState === 'downloading' ? 'Downloading' : chapter.queueState === 'error' ? 'Failed' : chapter.queueState === 'skipped' ? 'Skipped' : chapter.downloadable ? 'Available' : 'Cached'}
                  </span>
                  <span class="sourcePill" title={`${chapter.connector || 'unknown'} · ${chapter.mangaId || ''}`}>{chapter.connectorName || chapter.connector || 'unknown'}</span>
                  <span class="languagePill">{chapter.language || 'unknown'}</span>
                  {#if chapter.read}<span class="chapterAvailability chapterRead">Finished</span>{/if}
                  {#if chapter.downloaded && chapter.pageCount}<span class="chapterAvailability pageCount">{chapter.pageCount.toLocaleString()} pages</span>{/if}
                  {#if isLastRead(chapter)}<a class="chapterAvailability lastRead" class:finished={lastReadMarker.status === 'read'} class:started={lastReadMarker.status !== 'read'} href={resumeChapterURL(chapter)}>{chapterReadingLabel(lastReadMarker)}</a>{/if}
                </div>
                {#if chapter.queueError}<small class="queueInlineError" title={chapter.queueError}>{chapter.queueError}</small>{/if}
                <div class="chapterCoverActions">
                  {#if chapter.downloaded}
                    <a class="quietButton actionLink" href={readerURL(chapter)}>Read</a>
                  {:else if chapter.queueState === 'queued' || chapter.queueState === 'downloading'}
                    <span class="mutedLabel">{chapter.queueState === 'queued' ? 'In queue' : 'Downloading'}</span>
                  {:else if chapter.downloadable}
                    <a class="quietButton actionLink" href={previewURL(chapter)}>Preview</a>
                    <button class="quietButton" on:click={() => download(chapter)} disabled={downloading === chapter.id || loading || !!sourceError}>
                      {downloading === chapter.id ? 'Adding…' : chapter.queueState === 'error' ? 'Retry' : 'Queue download'}
                    </button>
                  {:else}
                    <span class="mutedLabel">Unavailable</span>
                  {/if}
                  {#if isLastRead(chapter)}
                    <button class="quietButton markerButton" on:click={clearLastRead} disabled={progressSaving}>Clear marker</button>
                  {:else}
                    <button class="quietButton markerButton" on:click={() => markChapterStarted(chapter)} disabled={progressSaving}>Mark started</button>
                  {/if}
                  <button class="quietButton markerButton" on:click={() => setChapterReadState(chapter, !chapter.read)} disabled={readStateSaving === chapter.titleKey}>
                    {readStateSaving === chapter.titleKey ? 'Saving…' : chapter.read ? 'Mark unread' : 'Mark as read'}
                  </button>
                </div>
              </div>
            </article>
          {/each}
        </div>
      {/if}
      {:else}<p class="emptyState">No chapters match these filters.</p>{/if}
    {:else if sourceRefreshing}
      <p class="emptyState">Checking the source for chapters…</p>
    {:else}
      <p class="emptyState">No chapters were found for this bookmark.</p>
    {/if}
  </section>
  {#if removalPreview}
    <div class="removalBackdrop">
      <div class="card removalDialog" role="dialog" aria-modal="true" aria-labelledby="mangaRemovalTitle">
        <p class="eyebrow">DELETE REVIEW</p>
        <h2 id="mangaRemovalTitle">Unbookmark and delete {removalPreview.title}</h2>
        <p>The exact listed chapter files will be deleted, and this title will be blocked from automatic re-download.</p>
        {#if removalPreview.files?.length}
          <p><strong>{removalPreview.files.length.toLocaleString()} chapter file(s) selected</strong></p>
          <ul class="removalFileList">{#each removalPreview.files as path}<li><code>{path}</code></li>{/each}</ul>
        {:else}
          <p class="smallMuted">No downloaded chapter files are recorded for this title.</p>
        {/if}
        <label class="removalReasonField" for="mangaRemovalReason">Reason for deleting this title (saved with the deletion record)</label>
        <textarea id="mangaRemovalReason" bind:value={removalReason} maxlength="1000" rows="3" placeholder="For example: finished reading; no longer want to keep it"></textarea>
        {#if removalError}<div class="alert error" role="alert">{removalError}</div>{/if}
        <div class="removalActions">
          <button class="quietButton" on:click={() => { removalPreview = null; removalError = ''; removalReason = ''; }} disabled={removalBusy}>Cancel</button>
          <button class="dangerButton" on:click={removeTitleAndFiles} disabled={removalBusy || !removalReason.trim()}>{removalBusy ? 'Removing…' : 'Unbookmark + delete files'}</button>
        </div>
      </div>
    </div>
  {/if}
</main>
