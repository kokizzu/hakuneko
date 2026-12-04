<script>
  import { onMount } from 'svelte';
  import Navigation from './Navigation.svelte';

  let status = null;
  let error = '';
  let loading = true;
  let scanStarting = false;

  async function refresh() {
    error = '';
    try {
      const response = await fetch('/api/status');
      if (!response.ok) throw new Error(`Status request failed (${response.status})`);
      status = await response.json();
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      loading = false;
    }
  }

  async function startScan() {
    scanStarting = true;
    error = '';
    try {
      const response = await fetch('/api/scan', { method: 'POST' });
      if (!response.ok) throw new Error(`Scan request failed (${response.status})`);
      await refresh();
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      scanStarting = false;
    }
  }

  onMount(() => {
    refresh();
    const timer = setInterval(() => {
      if (status?.scan.state === 'running') refresh();
    }, 2500);
    return () => clearInterval(timer);
  });
</script>

<svelte:head>
  <title>HakuNeko Go · Overview</title>
</svelte:head>

<Navigation active="overview" />
<main class="pageShell">
  <section class="pageHeading">
    <div>
      <p class="eyebrow">LOCAL MANGA LIBRARY</p>
      <h1>Overview</h1>
      <p class="subheading">A clear view of bookmarks, source coverage, and scan activity.</p>
    </div>
    <div class="headingActions">
      <button class="quietButton" on:click={refresh} disabled={loading}>Refresh</button>
      <button class="primaryButton" on:click={startScan} disabled={!status?.scannerAvailable || scanStarting || status?.scan.state === 'running'}>
        {status?.scan.state === 'running' ? 'Scan running' : scanStarting ? 'Starting…' : 'Scan bookmarks now'}
      </button>
    </div>
  </section>

  {#if error}
    <div class="alert error">{error}</div>
  {:else if loading && !status}
    <section class="card loadingCard">Loading the local library…</section>
  {:else if status}
    <section class="metricGrid">
      <article class="metricCard">
        <span class="metricLabel">Bookmarked manga</span>
        <strong>{status.bookmarks.bookmarks.toLocaleString()}</strong>
        <small>Imported from the existing HakuNeko bookmark file</small>
      </article>
      <article class="metricCard">
        <span class="metricLabel">Sources</span>
        <strong>{status.bookmarks.connectors.toLocaleString()}</strong>
        <small>Connector IDs present in the bookmark library</small>
      </article>
      <article class="metricCard">
        <span class="metricLabel">Downloaded chapters indexed</span>
        <strong>{status.bookmarks.downloadedChapters.toLocaleString()}</strong>
        <small>Existing files protected from duplicate downloads</small>
      </article>
      <article class="metricCard">
        <span class="metricLabel">Chapter scan</span>
        <strong class:good={status.scan.state === 'complete'}>{status.scan.state}</strong>
        <small>{status.scan.checked.toLocaleString()} of {status.scan.total.toLocaleString()} checked · {status.scan.queued.toLocaleString()} new chapters queued</small>
      </article>
    </section>

    <section class="card scanCard">
      <div class="sectionTitle">
        <div><p class="eyebrow">AUTOMATIC DOWNLOAD</p><h2>English and Indonesian chapters</h2></div>
        <span class="statusPill">{status.scan.state.replaceAll('_', ' ')}</span>
      </div>
      <div class="scanProgressText">
        <span>{status.scan.checked.toLocaleString()} / {status.scan.total.toLocaleString()} bookmarks checked</span>
        <span>{status.scan.errors.toLocaleString()} errors · {status.scannerCoverage.unsupported.toLocaleString()} unsupported</span>
      </div>
      <div class="progressTrack" role="progressbar" aria-valuenow={status.scan.checked} aria-valuemin="0" aria-valuemax={Math.max(status.scan.total, 1)}>
        <span style={`width: ${status.scan.total ? Math.min(100, (status.scan.checked / status.scan.total) * 100) : 0}%`}></span>
      </div>
      {#if status.scan.lastError}<p class="scanLastError">Latest error: {status.scan.lastError}</p>{/if}
    </section>

    <section class="noticePanel">
      <div class="noticeIcon">i</div>
      <div>
        <h2>Connector coverage</h2>
        <p>{status.scannerMessage}</p>
        {#if status.scannerCoverage.unsupportedSources.length}
          <p class="unsupportedSources"><strong>Not scanned yet:</strong>
            {#each status.scannerCoverage.unsupportedSources as source, index}
              {source.name || source.id} ({source.count}){index < status.scannerCoverage.unsupportedSources.length - 1 ? ', ' : ''}
            {/each}
          </p>
        {/if}
      </div>
    </section>

    <section class="contentGrid">
      <article class="card sourceCard">
        <div class="sectionTitle">
          <div><p class="eyebrow">LIBRARY</p><h2>Largest sources</h2></div>
          <a href="/bookmarks.html">View bookmarks <span>→</span></a>
        </div>
        {#if (status.bookmarks.byConnector || []).length}
          <div class="sourceList">
            {#each (status.bookmarks.byConnector || []).slice(0, 10) as source}
              <div class="sourceRow">
                <div class="sourceDetails">
                  <strong>{source.name || source.id}</strong>
                  <span>{source.id}</span>
                </div>
                <div class="sourceCount">{source.count.toLocaleString()}</div>
              </div>
            {/each}
          </div>
        {:else}
          <p class="emptyState">No bookmarks are imported yet.</p>
        {/if}
      </article>

      <aside class="card detailsCard">
        <p class="eyebrow">DATA OWNERSHIP</p>
        <h2>Go-managed library</h2>
        <p>The Go application writes its own SQLite library. The existing HakuNeko bookmark JSON is imported as a read-only source.</p>
        <div class="pathBlock"><span>ACTIVE DATABASE</span><code>{status.database}</code></div>
        <div class="pathBlock"><span>LEGACY SOURCE</span><code>{status.bookmarkSource}</code></div>
        <div class="pathBlock"><span>DOWNLOADS</span><code>{status.downloadDirectory}</code></div>
        <a class="textLink" href="/settings.html">Review import settings <span>→</span></a>
      </aside>
    </section>
  {/if}
</main>
