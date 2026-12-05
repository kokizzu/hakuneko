<script>
  import { onMount } from 'svelte';

  const params = new URLSearchParams(window.location.search);
  const connector = params.get('connector') || '';
  const mangaId = params.get('mangaId') || '';
  const titleKey = params.get('titleKey') || '';
  const chapterId = params.get('chapterId') || '';
  let title = 'Manga reader';
  let pages = [];
  let index = 0;
  let livePreview = false;
  let pageWidth = 92;
  let pageGap = 8;
  let continuous = false;
  let previousChapter = null;
  let nextChapter = null;
  let error = '';
  let loading = true;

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
      pages = result.pages || [];
      livePreview = Boolean(result.live);
      index = Math.min(Math.max(0, Number(params.get('page') || 1) - 1), Math.max(0, pages.length - 1));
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
      const chapters = result.chapters || [];
      const current = chapters.findIndex((chapter) => chapterId ? chapter.id === chapterId : chapter.titleKey === titleKey);
      if (current < 0) return;
      previousChapter = chapters[current - 1] || null;
      nextChapter = chapters[current + 1] || null;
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
    index = Math.min(Math.max(index + delta, 0), pages.length - 1);
    if (continuous) requestAnimationFrame(() => document.querySelector(`[data-page-index="${index}"]`)?.scrollIntoView({ block: 'start', behavior: 'smooth' }));
  }

  function onKey(event) {
    if (event.key === 'ArrowRight' || event.key === 'PageDown') step(1);
    if (event.key === 'ArrowLeft' || event.key === 'PageUp') step(-1);
  }

  $: activePage = pages[index];
  onMount(() => {
    window.addEventListener('keydown', onKey);
    load();
    loadChapterNeighbors();
    return () => window.removeEventListener('keydown', onKey);
  });
</script>

<svelte:head>
  <title>HakuNeko Go · {title}</title>
</svelte:head>

<main class="readerShell">
  <header class="readerToolbar">
    <a class="quietButton actionLink" href={`/manga.html?${new URLSearchParams({ connector, mangaId })}`}>← Chapters</a>
    <div class="readerTitle"><strong>{title}</strong><span>{pages.length ? `Page ${index + 1} of ${pages.length}${livePreview ? ' · live preview' : ''}` : 'Downloaded CBZ'}</span></div>
    <div class="readerControls readerChapterControls">
      <button class="quietButton" on:click={() => window.location.assign(chapterURL(previousChapter))} disabled={!previousChapter}>Previous chapter</button>
      <button class="quietButton" on:click={() => window.location.assign(chapterURL(nextChapter))} disabled={!nextChapter}>Next chapter</button>
    </div>
    <div class="readerControls readerPageControls">
      <button class="quietButton" on:click={() => step(-1)} disabled={index <= 0}>Previous page</button>
      <button class="quietButton" on:click={() => step(1)} disabled={index >= pages.length - 1}>Next page</button>
      <button class="quietButton" aria-label="Decrease page size" on:click={() => pageWidth = Math.max(40, pageWidth - 10)}>−</button>
      <span class="readerControlValue">{pageWidth}%</span>
      <button class="quietButton" aria-label="Increase page size" on:click={() => pageWidth = Math.min(140, pageWidth + 10)}>+</button>
      <button class="quietButton" aria-label="Decrease page spacing" on:click={() => pageGap = Math.max(0, pageGap - 4)}>Gap −</button>
      <span class="readerControlValue" aria-label="Page spacing">Gap {pageGap}px</span>
      <button class="quietButton" aria-label="Increase page spacing" on:click={() => pageGap = Math.min(48, pageGap + 4)}>Gap +</button>
      <button class="quietButton" on:click={() => continuous = !continuous}>{continuous ? 'Single page' : 'Scroll pages'}</button>
    </div>
  </header>

  {#if error}
    <div class="alert error readerAlert">{error}</div>
  {:else if loading}
    <div class="readerEmpty">Opening chapter…</div>
  {:else if activePage}
    {#if continuous}
      <section class="readerStack" aria-label="Manga pages" style={`--reader-width:${pageWidth}%;--reader-gap:${pageGap}px`}>
        {#each pages as page, pageIndex}
          <img class="readerImage" data-page-index={pageIndex} src={imageURL(page)} alt={`${title}, page ${pageIndex + 1}`} loading="lazy" />
        {/each}
      </section>
    {:else}
      <section class="readerStage" aria-label="Manga page" style={`--reader-width:${pageWidth}%;--reader-gap:${pageGap}px`}>
        <img class="readerImage" src={imageURL(activePage)} alt={`${title}, page ${index + 1}`} />
      </section>
    {/if}
  {:else}
    <div class="readerEmpty">This chapter has no readable pages.</div>
  {/if}
</main>
