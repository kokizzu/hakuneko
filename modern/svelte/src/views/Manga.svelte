<script>
  import { onMount } from 'svelte';
  import Navigation from './Navigation.svelte';

  const params = new URLSearchParams(window.location.search);
  const connector = params.get('connector') || '';
  const mangaId = params.get('mangaId') || '';
  let bookmark = null;
  let chapters = [];
  let sourceError = '';
  let error = '';
  let loading = true;
  let downloading = '';

  async function load() {
    loading = true;
    error = '';
    try {
      const query = new URLSearchParams({ connector, mangaId });
      const response = await fetch(`/api/manga/chapters?${query}`);
      if (!response.ok) throw new Error(`Chapter request failed (${response.status})`);
      const result = await response.json();
      bookmark = result.bookmark;
      chapters = result.chapters || [];
      sourceError = result.sourceError || '';
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      loading = false;
    }
  }

  async function download(chapter) {
    downloading = chapter.id;
    error = '';
    try {
      const response = await fetch('/api/manga/download', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ connector, mangaId, chapterId: chapter.id }),
      });
      if (!response.ok) {
        const result = await response.json().catch(() => ({}));
        throw new Error(result.message || `Download failed (${response.status})`);
      }
      await load();
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      downloading = '';
    }
  }

  function readerURL(chapter) {
    const query = new URLSearchParams({ connector, mangaId, titleKey: chapter.titleKey });
    return `/reader.html?${query}`;
  }

  onMount(load);
</script>

<svelte:head>
  <title>{bookmark ? `HakuNeko Go · ${bookmark.title}` : 'HakuNeko Go · Manga'}</title>
</svelte:head>

<Navigation active="bookmarks" />
<main class="pageShell">
  <section class="pageHeading">
    <div>
      <p class="eyebrow"><a class="textLink" href="/bookmarks.html">YOUR LIBRARY</a> / MANGA</p>
      <h1>{bookmark?.title || 'Manga chapters'}</h1>
      <p class="subheading">Browse source chapters, download a chapter, or continue reading a local copy.</p>
    </div>
    <div class="resultCount">{chapters.length.toLocaleString()} chapters</div>
  </section>

  {#if error}<div class="alert error">{error}</div>{/if}
  {#if sourceError}<div class="alert info">Live chapter list unavailable: {sourceError}. Downloaded chapters remain available below.</div>{/if}

  <section class="card mangaChapterCard">
    {#if loading}
      <p class="emptyState">Loading chapters…</p>
    {:else if chapters.length}
      <div class="tableWrap">
        <table>
          <thead><tr><th>Chapter</th><th>Language</th><th>Availability</th><th>Action</th></tr></thead>
          <tbody>
            {#each chapters as chapter}
              <tr>
                <td class="titleCell">{chapter.title}</td>
                <td><span class="languagePill">{chapter.language || 'unknown'}</span></td>
                <td>{chapter.downloaded ? 'Downloaded' : chapter.id ? 'Available from source' : 'Local archive'}</td>
                <td class="chapterActionCell">
                  {#if chapter.downloaded}
                    <a class="quietButton actionLink" href={readerURL(chapter)}>Read</a>
                  {:else if chapter.downloadable}
                    <button class="quietButton" on:click={() => download(chapter)} disabled={downloading === chapter.id || loading}>
                      {downloading === chapter.id ? 'Downloading…' : 'Download'}
                    </button>
                  {:else}
                    <span class="mutedLabel">Not downloadable</span>
                  {/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else}
      <p class="emptyState">No chapters were found for this bookmark.</p>
    {/if}
  </section>
</main>
