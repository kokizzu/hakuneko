<script>
  import { onMount } from 'svelte';

  const params = new URLSearchParams(window.location.search);
  const connector = params.get('connector') || '';
  const mangaId = params.get('mangaId') || '';
  const titleKey = params.get('titleKey') || '';
  let title = 'Manga reader';
  let pages = [];
  let index = 0;
  let error = '';
  let loading = true;

  async function load() {
    try {
      const query = new URLSearchParams({ connector, mangaId, titleKey });
      const response = await fetch(`/api/reader/pages?${query}`);
      if (!response.ok) {
        const result = await response.json().catch(() => ({}));
        throw new Error(result.message || `Reader request failed (${response.status})`);
      }
      const result = await response.json();
      title = result.title || title;
      pages = result.pages || [];
      index = Math.min(Math.max(0, Number(params.get('page') || 1) - 1), Math.max(0, pages.length - 1));
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      loading = false;
    }
  }

  function imageURL(page) {
    const query = new URLSearchParams({ connector, mangaId, titleKey, index: String(page.index) });
    return `/api/reader/page?${query}`;
  }

  function step(delta) {
    index = Math.min(Math.max(index + delta, 0), pages.length - 1);
  }

  function onKey(event) {
    if (event.key === 'ArrowRight' || event.key === 'PageDown') step(1);
    if (event.key === 'ArrowLeft' || event.key === 'PageUp') step(-1);
  }

  $: activePage = pages[index];
  onMount(() => {
    window.addEventListener('keydown', onKey);
    load();
    return () => window.removeEventListener('keydown', onKey);
  });
</script>

<svelte:head>
  <title>HakuNeko Go · {title}</title>
</svelte:head>

<main class="readerShell">
  <header class="readerToolbar">
    <a class="quietButton actionLink" href={`/manga.html?${new URLSearchParams({ connector, mangaId })}`}>← Chapters</a>
    <div class="readerTitle"><strong>{title}</strong><span>{pages.length ? `Page ${index + 1} of ${pages.length}` : 'Downloaded CBZ'}</span></div>
    <div class="readerControls">
      <button class="quietButton" on:click={() => step(-1)} disabled={index <= 0}>Previous</button>
      <button class="quietButton" on:click={() => step(1)} disabled={index >= pages.length - 1}>Next</button>
    </div>
  </header>

  {#if error}
    <div class="alert error readerAlert">{error}</div>
  {:else if loading}
    <div class="readerEmpty">Opening chapter…</div>
  {:else if activePage}
    <section class="readerStage" aria-label="Manga page">
      <img class="readerImage" src={imageURL(activePage)} alt={`${title}, page ${index + 1}`} />
    </section>
  {:else}
    <div class="readerEmpty">This chapter has no readable pages.</div>
  {/if}
</main>
