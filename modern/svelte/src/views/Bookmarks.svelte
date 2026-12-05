<script>
  import { onMount } from 'svelte';
  import Navigation from './Navigation.svelte';
  import ConnectorHealth from './ConnectorHealth.svelte';

  let rows = [];
  let sources = [];
  let connectorOutcomes = [];
  let query = '';
  let connector = '';
  let page = 1;
  let limit = 50;
  let total = 0;
  let loading = false;
  let error = '';
  let debounce;

  async function loadSources() {
    const response = await fetch('/api/status');
    if (response.ok) {
      const status = await response.json();
      sources = status.bookmarks.byConnector || [];
      connectorOutcomes = status.connectorOutcomes || [];
    }
  }

  async function load() {
    loading = true;
    error = '';
    try {
      const params = new URLSearchParams({ page: String(page), limit: String(limit), q: query, connector });
      const response = await fetch(`/api/bookmarks?${params}`);
      if (!response.ok) throw new Error(`Bookmark request failed (${response.status})`);
      const result = await response.json();
      rows = result.items;
      total = result.total;
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      loading = false;
    }
  }

  function filterChanged() {
    page = 1;
    clearTimeout(debounce);
    debounce = setTimeout(load, 180);
  }

  function movePage(next) {
    page = next;
    load();
  }

  function mangaURL(row) {
    const params = new URLSearchParams({ connector: row.connector, mangaId: row.mangaId });
    return `/manga.html?${params}`;
  }

  function formatDate(value) {
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? '' : date.toISOString().slice(0, 10);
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
  onMount(async () => {
    await loadSources();
    await load();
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
    <div class="resultCount">{total.toLocaleString()} manga</div>
  </section>

  <section class="card tableCard">
    <div class="filterBar">
      <label class="searchBox"><span>⌕</span><input bind:value={query} on:input={filterChanged} placeholder="Search title or ID" /></label>
      <select bind:value={connector} on:change={filterChanged} aria-label="Filter by source">
        <option value="">All sources</option>
        {#each sources as source}<option value={source.id}>{source.name || source.id} ({source.count})</option>{/each}
      </select>
      <div class="pager topPager" aria-label="Bookmark pagination">
        <button class="quietButton" on:click={() => movePage(page - 1)} disabled={page <= 1 || loading}>Previous</button>
        <span class="filterMeta">Page {page} of {pageCount}</span>
        <button class="quietButton" on:click={() => movePage(page + 1)} disabled={page >= pageCount || loading}>Next</button>
      </div>
    </div>

    {#if error}<div class="alert error inlineAlert">{error}</div>{/if}
    <div class="tableWrap">
      <table>
        <thead><tr><th>Manga</th><th>Source</th><th>Source ID</th><th>Downloaded</th><th>Disk usage</th><th>Imported</th></tr></thead>
        <tbody>
          {#each rows as row}
            <tr>
              <td class="titleCell"><a class="mangaLink" href={mangaURL(row)}>{row.title}</a></td>
              <td><span class="sourcePill">{row.connectorName || row.connector}</span><ConnectorHealth connector={row.connector} outcomes={connectorOutcomes} /></td>
              <td><code>{row.mangaId}</code></td>
              <td class="usageCell">{(row.downloadedChapters || 0).toLocaleString()} chapters</td>
              <td class="usageCell">{formatBytes(row.downloadedBytes)}</td>
              <td class="dateCell">{formatDate(row.importedAt)}</td>
            </tr>
          {:else}
            <tr><td class="emptyCell" colspan="6">{loading ? 'Loading bookmarks…' : 'No matching bookmarks.'}</td></tr>
          {/each}
        </tbody>
      </table>
    </div>
    <footer class="tableFooter">
      <span>Showing {rows.length ? ((page - 1) * limit + 1).toLocaleString() : 0}–{Math.min(page * limit, total).toLocaleString()} of {total.toLocaleString()}</span>
      <div class="pager">
        <button class="quietButton" on:click={() => movePage(page - 1)} disabled={page <= 1 || loading}>Previous</button>
        <button class="quietButton" on:click={() => movePage(page + 1)} disabled={page >= pageCount || loading}>Next</button>
      </div>
    </footer>
  </section>
</main>
