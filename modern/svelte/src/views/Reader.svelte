<script>
  import { onMount } from 'svelte';
import { chapterNeighborsDescending, loadReaderPreferences, resolveReaderLayout, saveReaderPreferences } from '../lib/reader-state.js';

  const params = new URLSearchParams(window.location.search);
  const connector = params.get('connector') || '';
  const mangaId = params.get('mangaId') || '';
  let titleKey = params.get('titleKey') || '';
  const chapterId = params.get('chapterId') || '';
  let title = 'Manga reader';
  let pages = [];
  let index = 0;
  let livePreview = false;
  let pageWidth = 92;
  let pageGap = 8;
  let layout = 'auto';
  let firstPageAspectRatio = 0;
  let viewportWidth = window.innerWidth;
  let viewportHeight = window.innerHeight;
  let previousChapter = null;
  let nextChapter = null;
  let error = '';
  let progressError = '';
  let pageError = '';
  let loading = true;
  let completionSaved = false;
  let completionRequestInFlight = false;

  function savePreferences() {
    saveReaderPreferences(window.localStorage, { pageWidth, pageGap, layout });
  }

  function adjustPageWidth(delta) {
    pageWidth = Math.min(140, Math.max(40, pageWidth + delta));
    savePreferences();
  }

  function adjustPageGap(delta) {
    pageGap = Math.min(48, Math.max(0, pageGap + delta));
    savePreferences();
  }

  function setLayout(event) {
    layout = event.currentTarget.value;
    savePreferences();
    requestAnimationFrame(checkLastPageReached);
  }

  function measurePage(event) {
    const image = event.currentTarget;
    if (image.naturalWidth > 0 && image.naturalHeight > 0) {
      firstPageAspectRatio = image.naturalHeight / image.naturalWidth;
    }
  }

  function updateViewport() {
    viewportWidth = window.innerWidth;
    viewportHeight = window.innerHeight;
  }

  async function saveReadingProgress(chapterTitle, status = 'started') {
    try {
      const response = await fetch('/api/reader/progress', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ connector, mangaId, chapterId, titleKey, title: chapterTitle, status }),
      });
      if (!response.ok) {
        const result = await response.json().catch(() => ({}));
        throw new Error(result.message || `Reading progress request failed (${response.status})`);
      }
      const result = await response.json().catch(() => ({}));
      return result.progress || null;
    } catch (cause) {
      progressError = cause.message || String(cause);
      return null;
    }
  }

  function handlePageLoad(pageIndex, event) {
    if (pageIndex === 0) measurePage(event);
    requestAnimationFrame(checkLastPageReached);
  }

  async function checkLastPageReached() {
    if (loading || completionSaved || completionRequestInFlight || pages.length === 0) return;
    const lastPage = pages[pages.length - 1];
    const image = resolvedLayout === 'scroll'
      ? document.querySelector('.readerStack .readerImage:last-of-type')
      : document.querySelector(`[data-page-index="${lastPage.index}"]`);
    if (!image?.complete || image.naturalWidth <= 0) return;
    if (resolvedLayout === 'scroll') {
      const bounds = image.getBoundingClientRect();
      if (bounds.top >= window.innerHeight || bounds.bottom <= 0) return;
    }

    completionRequestInFlight = true;
    const progress = await saveReadingProgress(title, 'read');
    completionSaved = progress?.status === 'read';
    completionRequestInFlight = false;
  }

  function reportPageError() {
    pageError = 'A chapter page could not be loaded. Reopen the chapter to refresh its source link.';
  }

  async function load() {
    try {
      const query = new URLSearchParams({ connector, mangaId, titleKey, chapterId });
      const response = await fetch(`/api/reader/pages?${query}`);
      if (!response.ok) {
        const result = await response.json().catch(() => ({}));
        throw new Error(result.message || `Reader request failed (${response.status})`);
      }
      const result = await response.json();
      title = result.title || title;
      titleKey = result.titleKey || titleKey;
      pages = result.pages || [];
      livePreview = Boolean(result.live);
      index = Math.min(Math.max(0, Number(params.get('page') || 1) - 1), Math.max(0, pages.length - 1));
      const progress = await saveReadingProgress(title, 'started');
      completionSaved = progress?.status === 'read';
      requestAnimationFrame(checkLastPageReached);
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      loading = false;
    }
  }

  function imageURL(page) {
    if (livePreview && page.url) return page.url;
    const query = new URLSearchParams({ connector, mangaId, titleKey, index: String(page.index) });
    return `/api/reader/page?${query}`;
  }

  async function loadChapterNeighbors() {
    if (!connector || !mangaId) return;
    try {
      const query = new URLSearchParams({ connector, mangaId });
      const response = await fetch(`/api/manga/chapters?${query}`);
      if (!response.ok) return;
      const result = await response.json();
      const neighbors = chapterNeighborsDescending(result.chapters || [], chapterId, titleKey);
      previousChapter = neighbors.previousChapter;
      nextChapter = neighbors.nextChapter;
    } catch {
      // The chapter remains readable even if the source list is temporarily unavailable.
    }
  }

  function chapterURL(chapter) {
    const query = new URLSearchParams({ connector, mangaId });
    if (chapter.downloaded && chapter.titleKey) query.set('titleKey', chapter.titleKey);
    else if (chapter.id) query.set('chapterId', chapter.id);
    return `/reader.html?${query}`;
  }

  function step(delta) {
    const stride = isDouble ? 2 : 1;
    const target = index + (delta * stride);
    if (target < 0 || target >= pages.length) return;
    index = target;
    if (resolvedLayout === 'scroll') requestAnimationFrame(() => document.querySelector(`[data-page-index="${index}"]`)?.scrollIntoView({ block: 'start', behavior: 'smooth' }));
    requestAnimationFrame(checkLastPageReached);
  }

  function onKey(event) {
    if (event.key === 'PageDown' || (isRightToLeft ? event.key === 'ArrowLeft' : event.key === 'ArrowRight')) step(1);
    if (event.key === 'PageUp' || (isRightToLeft ? event.key === 'ArrowRight' : event.key === 'ArrowLeft')) step(-1);
  }

  $: activePage = pages[index];
  $: resolvedLayout = resolveReaderLayout(layout, firstPageAspectRatio, viewportWidth, viewportHeight);
  $: isDouble = resolvedLayout === 'double-ltr' || resolvedLayout === 'double-rtl';
  $: isRightToLeft = resolvedLayout === 'double-rtl';
  $: spreadPages = isDouble
    ? (isRightToLeft ? [pages[index + 1], pages[index]] : [pages[index], pages[index + 1]]).filter(Boolean)
    : [activePage].filter(Boolean);
  $: visiblePageEnd = Math.min(index + (isDouble ? 2 : 1), pages.length);
  onMount(() => {
    const preferences = loadReaderPreferences(window.localStorage);
    pageWidth = preferences.pageWidth;
    pageGap = preferences.pageGap;
    layout = preferences.layout;
    window.addEventListener('keydown', onKey);
    window.addEventListener('resize', updateViewport);
    window.addEventListener('scroll', checkLastPageReached, { passive: true });
    load().then(loadChapterNeighbors);
    return () => {
      window.removeEventListener('keydown', onKey);
      window.removeEventListener('resize', updateViewport);
      window.removeEventListener('scroll', checkLastPageReached);
    };
  });
</script>

<svelte:head>
  <title>HakuNeko Go · {title}</title>
</svelte:head>

<main class="readerShell">
  <header class="readerToolbar">
    <div class="readerToolbarPrimary">
      <a class="quietButton actionLink" href={`/manga.html?${new URLSearchParams({ connector, mangaId })}`}>← Chapters</a>
      <div class="readerTitle"><strong>{title}</strong><span>{pages.length ? `${isDouble && visiblePageEnd - index > 1 ? `Pages ${index + 1}–${visiblePageEnd}` : `Page ${index + 1}`} of ${pages.length}${livePreview ? ' · live preview' : ''}` : 'Downloaded CBZ'}</span></div>
      <div class="readerControls readerChapterControls">
        <button class="quietButton" on:click={() => window.location.assign(chapterURL(previousChapter))} disabled={!previousChapter}>Previous chapter</button>
        <button class="quietButton" on:click={() => window.location.assign(chapterURL(nextChapter))} disabled={!nextChapter}>Next chapter</button>
      </div>
    </div>
    <div class="readerToolbarSecondary">
      <div class="readerControls readerPageControls">
        <button class="quietButton" on:click={() => step(-1)} disabled={index <= 0}>Previous page</button>
        <button class="quietButton" on:click={() => step(1)} disabled={index + (isDouble ? 2 : 1) >= pages.length}>Next page</button>
        <button class="quietButton" aria-label="Decrease page size" on:click={() => adjustPageWidth(-10)}>−</button>
        <span class="readerControlValue">{pageWidth}%</span>
        <button class="quietButton" aria-label="Increase page size" on:click={() => adjustPageWidth(10)}>+</button>
        <button class="quietButton" aria-label="Decrease page spacing" on:click={() => adjustPageGap(-4)}>Gap −</button>
        <span class="readerControlValue" aria-label="Page spacing">Gap {pageGap}px</span>
        <button class="quietButton" aria-label="Increase page spacing" on:click={() => adjustPageGap(4)}>Gap +</button>
        <label class="readerLayoutControl">Layout
          <select aria-label="Reader page layout" value={layout} on:change={setLayout}>
            <option value="auto">Automatic</option>
            <option value="single">Single page</option>
            <option value="double-ltr">Double page · left to right</option>
            <option value="double-rtl">Double page · right to left</option>
            <option value="scroll">Continuous scroll</option>
          </select>
        </label>
      </div>
    </div>
  </header>

  {#if error}
    <div class="alert error readerAlert">{error}</div>
  {:else if progressError}
    <div class="alert error readerAlert">Reading progress could not be saved: {progressError}</div>
  {/if}
  {#if pageError}<div class="alert error readerAlert">{pageError}</div>{/if}
  {#if !error}
    {#if loading}
      <div class="readerEmpty">Opening chapter…</div>
    {:else if activePage}
      {#if resolvedLayout === 'scroll'}
        <section class="readerStack" aria-label="Manga pages" style={`--reader-width:${pageWidth}%;--reader-gap:${pageGap}px`}>
          {#each pages as page, pageIndex}
            <img class="readerImage" data-page-index={pageIndex} src={imageURL(page)} alt={`${title}, page ${pageIndex + 1}`} loading="lazy" on:load={(event) => handlePageLoad(pageIndex, event)} on:error={reportPageError} />
          {/each}
        </section>
      {:else}
        <section class:readerSpread={isDouble} class="readerStage" aria-label={isDouble ? 'Manga page spread' : 'Manga page'} style={`--reader-width:${pageWidth}%;--reader-gap:${pageGap}px`}>
          {#each spreadPages as page (page.index)}
            <img class="readerImage" data-page-index={page.index} src={imageURL(page)} alt={`${title}, page ${page.index + 1}`} on:load={(event) => handlePageLoad(page.index, event)} on:error={reportPageError} />
          {/each}
        </section>
      {/if}
    {:else}
      <div class="readerEmpty">This chapter has no readable pages.</div>
    {/if}
  {/if}
</main>
