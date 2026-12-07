<script>
  import { onMount } from 'svelte';
  import Navigation from './Navigation.svelte';
  import ConnectorHealth from './ConnectorHealth.svelte';
  import { bookmarkViewHref } from '../lib/bookmark-state.js';
  import { elapsedDuration } from '../lib/download-time.js';
  import { normalizeQueuePayload, normalizeStatusPayload } from '../lib/api-compat.js';

  let clockNow = Date.now();
  let status = null;
  let error = '';
  let statusError = '';
  let loading = true;
  let statusRequestInFlight = false;
  let statusSuccessesAfterError = 0;
  let scanStarting = false;
  let queueItems = [];
  let queueCounts = { pending: 0, downloading: 0, failed: 0 };
  let queueByConnector = [];
  let maxConcurrentDownloads = 16;
  let queueQuery = '';
  let queuePage = 1;
  let queueTotal = 0;
  let queueLoading = false;
  let queueError = '';
  let queueDebounce;
  let queueRequestID = 0;
  let queueController;
  let queueSuccessesAfterError = 0;
  const queueLimit = 25;
  const bookmarksHref = bookmarkViewHref(window.localStorage, window.sessionStorage);

  function sourceBookmarksURL(source) {
    const params = new URLSearchParams({ connector: source.id });
    return `/bookmarks.html?${params}`;
  }

  function downloadProgress(download) {
    return download?.pagesTotal
      ? Math.min(100, (download.pagesDone / download.pagesTotal) * 100)
      : 0;
  }

  function summarizeConnectorHealth(sources, outcomes) {
    const stateByConnector = new Map();
    for (const outcome of outcomes) {
      const state = stateByConnector.get(outcome.connector) || { error: false, ok: false };
      if (outcome.outcome === 'error') state.error = true;
      if (outcome.outcome === 'ok') state.ok = true;
      stateByConnector.set(outcome.connector, state);
    }
    const counts = { brokenOnly: 0, brokenAndSuccessful: 0, successfulOnly: 0, neverChecked: 0 };
    for (const source of sources) {
      const state = stateByConnector.get(source.id);
      if (!state) counts.neverChecked++;
      else if (state.error && state.ok) counts.brokenAndSuccessful++;
      else if (state.error) counts.brokenOnly++;
      else if (state.ok) counts.successfulOnly++;
      else counts.neverChecked++;
    }
    return counts;
  }

  $: sourceHealth = summarizeConnectorHealth(status?.bookmarks?.byConnector || [], status?.connectorOutcomes || []);
  $: storageByConnector = (status?.bookmarks?.byConnector || []).map((source) => {
    const usage = (status?.diskUsage?.byConnector || []).find((item) => item.connector === source.id);
    return {
      ...source,
      storedTitles: usage?.titles || 0,
      storedChapters: usage?.chapters || 0,
      storedBytes: usage?.bytes || 0,
    };
  }).sort((left, right) => right.storedBytes - left.storedBytes || left.id.localeCompare(right.id));
  $: storageTotals = storageByConnector.reduce((total, source) => ({
    bookmarkedTitles: total.bookmarkedTitles + (source.count || 0),
    storedTitles: total.storedTitles + source.storedTitles,
    storedChapters: total.storedChapters + source.storedChapters,
    storedBytes: total.storedBytes + source.storedBytes,
  }), { bookmarkedTitles: 0, storedTitles: 0, storedChapters: 0, storedBytes: 0 });

  $: coverageTooltip = status
    ? [
        status.scannerMessage,
        status.scannerCoverage.unsupportedSources.length
          ? `Not scanned yet:\n${status.scannerCoverage.unsupportedSources.map((source) => `${source.name || source.id} (${source.count})`).join('\n')}`
          : '',
      ].filter(Boolean).join('\n\n')
    : '';

  async function refresh() {
    if (statusRequestInFlight) return;
    statusRequestInFlight = true;
    try {
      const response = await fetch('/api/status', { signal: AbortSignal.timeout(15000) });
      if (!response.ok) {
        const body = await response.text();
        let message = body.trim();
        try {
          const result = JSON.parse(body);
          message = result.message || result.error || message;
        } catch {}
        throw new Error(message || `Status request failed (${response.status})`);
      }
      status = normalizeStatusPayload(await response.json());
      if (statusError) {
        statusSuccessesAfterError++;
        if (statusSuccessesAfterError >= 2) statusError = '';
      }
    } catch (cause) {
      statusSuccessesAfterError = 0;
      statusError = cause.message || String(cause);
    } finally {
      loading = false;
      statusRequestInFlight = false;
    }
  }

  async function refreshQueue(force = false) {
    if (queueLoading && !force) return;
    if (force) queueController?.abort();
    const requestID = ++queueRequestID;
    const controller = new AbortController();
    queueController = controller;
    queueLoading = true;
    try {
      const params = new URLSearchParams({ q: queueQuery.trim(), page: String(queuePage), limit: String(queueLimit) });
      const timeout = setTimeout(() => controller.abort(), 15000);
      let response;
      try {
        response = await fetch(`/api/queue?${params}`, { signal: controller.signal });
      } finally {
        clearTimeout(timeout);
      }
      if (!response.ok) throw new Error(`Queue request failed (${response.status})`);
      const result = normalizeQueuePayload(await response.json());
      if (requestID !== queueRequestID) return;
      queueItems = result.items || [];
      queueTotal = result.total || 0;
      queueCounts = result.counts || queueCounts;
      queueByConnector = result.byConnector || [];
      maxConcurrentDownloads = result.maxConcurrentDownloads || 16;
      if (queueError) {
        queueSuccessesAfterError++;
        if (queueSuccessesAfterError >= 2) queueError = '';
      }
    } catch (cause) {
      if (requestID !== queueRequestID) return;
      queueSuccessesAfterError = 0;
      queueError = cause.name === 'AbortError' ? 'Queue request timed out or was cancelled before the latest search finished.' : cause.message || String(cause);
    } finally {
      if (requestID === queueRequestID) queueLoading = false;
    }
  }

  function queueFilterChanged(event) {
    queueQuery = event.currentTarget.value;
    queuePage = 1;
    clearTimeout(queueDebounce);
    queueDebounce = setTimeout(() => refreshQueue(true), 180);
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

  function formatMegabytes(value) {
    return ((value || 0) / (1024 * 1024)).toFixed(1);
  }

  function storageShare(value) {
    const totalBytes = status?.diskUsage?.downloadedBytes || 0;
    return totalBytes > 0 ? `${((value / totalBytes) * 100).toFixed(1)}%` : '—';
  }

  function queueMangaURL(item) {
    const params = new URLSearchParams({ connector: item.connector, mangaId: item.mangaId });
    return `/manga.html?${params}`;
  }

  async function retryQueueItem(item) {
    queueError = '';
    try {
      const response = await fetch('/api/queue/retry', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ connector: item.connector, mangaId: item.mangaId, chapterId: item.chapterId }),
      });
      if (!response.ok) throw new Error(`Retry request failed (${response.status})`);
      await Promise.all([refresh(), refreshQueue()]);
    } catch (cause) {
      queueError = cause.message || String(cause);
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
    refreshQueue();
    const elapsedTimer = setInterval(() => {
      clockNow = Date.now();
    }, 1000);
    const timer = setInterval(() => {
      refresh();
      if (!queueLoading) refreshQueue();
    }, 5000);
    return () => {
      clearInterval(timer);
      clearInterval(elapsedTimer);
      clearTimeout(queueDebounce);
    };
  });

  $: queuePageCount = Math.max(1, Math.ceil(queueTotal / queueLimit));
  $: queueActiveConnectors = queueByConnector.filter((source) => source.downloading > 0).length;
  $: queueActiveDownloads = queueByConnector.reduce((total, source) => total + source.downloading, 0);
  $: queueEligibleConnectors = queueByConnector.filter((source) => source.queuedChapters > 0 && source.downloading === 0).length;
  $: queueFreeSlots = Math.max(0, maxConcurrentDownloads - queueActiveDownloads);
  $: activeDownload = status?.download?.active ? status.download : null;
  $: activeDownloads = status?.downloads?.length ? status.downloads : activeDownload ? [activeDownload] : [];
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
      <button class="quietButton" on:click={refresh} disabled={statusRequestInFlight}>{statusRequestInFlight ? 'Refreshing…' : 'Refresh'}</button>
      <button class="primaryButton" on:click={startScan} disabled={!status?.scannerAvailable || scanStarting || status?.scan.state === 'running'}>
        {status?.scan.state === 'running' ? 'Scan running' : scanStarting ? 'Starting…' : 'Scan bookmarks now'}
      </button>
    </div>
  </section>

  {#if statusError}
    <div class="alert error" role="alert">Status update failed: {statusError}</div>
  {/if}
  {#if error}
    <div class="alert error" role="alert">{error}</div>
  {/if}
  {#if loading && !status}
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
        <small>Broken only {sourceHealth.brokenOnly} · Both {sourceHealth.brokenAndSuccessful} · Successful only {sourceHealth.successfulOnly} · Never checked {sourceHealth.neverChecked}</small>
      </article>
      <article class="metricCard">
        <span class="metricLabel">Downloaded chapters indexed</span>
        <strong>{status.bookmarks.downloadedChapters.toLocaleString()}</strong>
        <small>Existing files protected from duplicate downloads</small>
      </article>
      <article class="metricCard">
        <span class="metricLabel">Storage used and available</span>
        <div class="storageMetrics">
          <div><span>Library files</span><strong>{status.diskUsage?.downloadedReady ? formatBytes(status.diskUsage.downloadedBytes) : status.diskUsage?.refreshing ? 'Calculating…' : 'Unavailable'}</strong></div>
          <div><span>Filesystem used</span><strong>{status.diskUsage?.filesystemReady ? formatBytes(status.diskUsage.filesystemUsedBytes) : status.diskUsage?.refreshing ? 'Calculating…' : 'Unavailable'}</strong></div>
          <div><span>Filesystem free</span><strong>{status.diskUsage?.filesystemReady ? formatBytes(status.diskUsage.filesystemFreeBytes) : status.diskUsage?.refreshing ? 'Calculating…' : 'Unavailable'}</strong></div>
        </div>
        <small title={status.diskUsage?.refreshError || status.diskUsage?.error || status.diskUsage?.warning || ''}>{status.diskUsage?.refreshError || status.diskUsage?.error || (status.diskUsage?.refreshing ? 'Refreshing downloaded file sizes in the background.' : status.diskUsage?.warning) || `${formatBytes(status.diskUsage?.filesystemTotalBytes || 0)} total filesystem capacity · library files cover ${status.bookmarks.downloadedChapters.toLocaleString()} chapters`}</small>
      </article>
      <article class="metricCard">
        <span class="metricLabel">Chapter scan</span>
        <strong class:good={status.scan.state === 'complete'}>{status.scan.state}</strong>
        <small>{status.scan.checked.toLocaleString()} of {status.scan.total.toLocaleString()} checked · {status.scan.queued.toLocaleString()} new chapters queued</small>
      </article>
    </section>

    <section class="card scanCard">
      <div class="sectionTitle">
        <div><p class="eyebrow">AUTOMATIC DOWNLOAD</p><h2>English and Indonesian chapters <button type="button" class="coverageInfo" title={coverageTooltip} aria-label="Connector coverage details">i</button></h2></div>
        <span class="statusPill">{status.scan.state.replaceAll('_', ' ')}</span>
      </div>
      <div class="scanProgressText">
        <span>{status.scan.checked.toLocaleString()} / {status.scan.total.toLocaleString()} bookmarks checked</span>
        <span>{status.scan.errors.toLocaleString()} errors · {status.scan.queued.toLocaleString()} queued · {status.scannerCoverage.unsupported.toLocaleString()} unsupported · {status.scan.oneshotSkipped.toLocaleString()} oneshot skip · {status.scan.rateLimitSkipped.toLocaleString()} rate-limit skips · {status.scan.deferred.toLocaleString()} retry deferred</span>
      </div>
      <div class="progressTrack" role="progressbar" aria-valuenow={status.scan.checked} aria-valuemin="0" aria-valuemax={Math.max(status.scan.total, 1)}>
        <span style={`width: ${status.scan.total ? Math.min(100, (status.scan.checked / status.scan.total) * 100) : 0}%`}></span>
      </div>
      {#if status.scan.lastError}<p class="scanLastError">Latest error: {status.scan.lastError}</p>{/if}
    </section>

    <section class="card queueCard" aria-label="Automatic download queue">
      <div class="sectionTitle">
        <div><p class="eyebrow">PERSISTED IN SQLITE</p><h2>Download queue</h2></div>
        <span class="queueCounts">{queueCounts.pending.toLocaleString()} queued · {queueCounts.downloading.toLocaleString()} downloading · {queueCounts.failed.toLocaleString()} failed</span>
      </div>
      {#if queueByConnector.length}
        <div class="queueConnectorSummary" data-testid="queue-connector-summary">
          <div class="queueCapacity">
            <strong>{queueFreeSlots.toLocaleString()} of {maxConcurrentDownloads.toLocaleString()} download slots free</strong>
            <span>{queueEligibleConnectors.toLocaleString()} idle connectors can start now · {queueActiveDownloads.toLocaleString()} downloads active across {queueActiveConnectors.toLocaleString()} sources</span>
          </div>
          <div class="queueConnectorList" aria-label="Queued chapters by connector">
            {#each queueByConnector.filter((source) => source.queuedChapters > 0) as source (source.connector)}
              <span><strong>{source.connector}</strong> · {source.queuedTitles.toLocaleString()} {source.queuedTitles === 1 ? 'title' : 'titles'} · {source.queuedChapters.toLocaleString()} {source.queuedChapters === 1 ? 'chapter' : 'chapters'}{source.downloading ? ` · ${source.downloading} active` : ' · idle'}</span>
            {/each}
          </div>
        </div>
      {/if}
      {#if activeDownloads.length}
        <div class="currentDownloads" data-testid="current-downloads" aria-label={`${activeDownloads.length} chapters currently downloading`}>
          {#each activeDownloads as download (`${download.connector}\u0000${download.mangaId}\u0000${download.chapterId}`)}
            <div class="currentDownload" data-testid="current-download">
              <div class="currentDownloadHeading">
                <div><strong>{download.mangaTitle}</strong><span>{download.chapterTitle} · {download.language.toUpperCase()} · {download.connector} · {download.phase}</span><small data-testid="download-elapsed">Elapsed {elapsedDuration(download.startedAt, clockNow)}</small></div>
                <strong>{download.pagesTotal ? `${download.pagesDone}/${download.pagesTotal} pages` : download.phase === 'progress unavailable' ? 'Progress unavailable' : 'Preparing'}</strong>
              </div>
              <div class="progressTrack downloadPageProgress" role="progressbar" aria-label={`Chapter page download progress for ${download.mangaTitle}`} aria-valuenow={download.pagesDone} aria-valuemin="0" aria-valuemax={Math.max(download.pagesTotal, 1)}>
                <span style={`width: ${downloadProgress(download)}%`}></span>
              </div>
            </div>
          {/each}
        </div>
      {:else}
        <p class="queueIdle">No chapter is downloading now. Queued work stays in SQLite and resumes when the app starts.</p>
      {/if}
      <div class="queueToolbar">
        <label class="searchBox"><span>⌕</span><input bind:value={queueQuery} on:input={queueFilterChanged} placeholder="Search title, chapter, source, language, or error" aria-label="Search download queue" /></label>
        <span class="filterMeta">{queueTotal.toLocaleString()} matching items</span>
      </div>
      {#if queueError}<div class="alert error inlineAlert">{queueError}</div>{/if}
      <div class="tableWrap queueTableWrap">
        <table class="queueTable">
          <thead><tr><th>Manga</th><th>Chapter</th><th>Source</th><th>State</th><th>Details</th></tr></thead>
          <tbody>
            {#each queueItems as item}
              <tr>
                <td class="titleCell"><a class="mangaLink" href={queueMangaURL(item)}>{item.mangaTitle}</a></td>
                <td>{item.title} <span class="languagePill">{item.language.toUpperCase()}</span></td>
                <td><span class="sourcePill">{item.connector}</span></td>
                <td><span class="queueState {item.state}">{item.state === 'error' ? 'Failed' : item.state}</span></td>
                <td class="queueDetails">{#if item.error}<span title={item.error}>{item.error}</span><button class="quietButton retryButton" on:click={() => retryQueueItem(item)}>Retry</button>{:else}<span class="mutedLabel">—</span>{/if}</td>
              </tr>
            {:else}
              <tr><td class="emptyCell" colspan="5">{queueLoading ? 'Loading queue…' : queueQuery ? 'No matching queue items.' : 'The persistent queue is empty.'}</td></tr>
            {/each}
          </tbody>
        </table>
      </div>
      <footer class="tableFooter queueFooter">
        <span>Showing {queueItems.length ? ((queuePage - 1) * queueLimit + 1).toLocaleString() : 0}–{Math.min(queuePage * queueLimit, queueTotal).toLocaleString()} of {queueTotal.toLocaleString()}</span>
        <div class="pager">
          <button class="quietButton" on:click={() => { queuePage--; refreshQueue(); }} disabled={queuePage <= 1 || queueLoading}>Previous</button>
          <span class="filterMeta">Page {queuePage} of {queuePageCount}</span>
          <button class="quietButton" on:click={() => { queuePage++; refreshQueue(); }} disabled={queuePage >= queuePageCount || queueLoading}>Next</button>
        </div>
      </footer>
    </section>

    <section class="contentGrid">
      <article class="card sourceCard">
        <div class="sectionTitle">
          <div><p class="eyebrow">LIBRARY</p><h2>Largest sources</h2></div>
          <a href={bookmarksHref}>View bookmarks <span>→</span></a>
        </div>
        {#if (status.bookmarks.byConnector || []).length}
          <div class="sourceList">
            {#each (status.bookmarks.byConnector || []).slice(0, 10) as source}
              <div class="sourceRow">
                <div class="sourceDetails">
                  <div class="sourceName"><a class="sourceNameLink" href={sourceBookmarksURL(source)}><strong>{source.name || source.id}</strong></a><ConnectorHealth connector={source.id} outcomes={status.connectorOutcomes || []} /></div>
                  <a class="sourceDetailsLink" href={sourceBookmarksURL(source)}>{source.id} · {formatBytes(storageByConnector.find((item) => item.id === source.id)?.storedBytes || 0)} stored</a>
                </div>
                <a class="sourceCount sourceCountLink" href={sourceBookmarksURL(source)}><strong>{source.count.toLocaleString()}</strong><small>bookmarks</small></a>
              </div>
            {/each}
          </div>
        {:else}
          <p class="emptyState">No bookmarks are imported yet.</p>
        {/if}
        <details class="storageByConnector">
          <summary>Storage by connector ({storageByConnector.length})</summary>
          <div class="tableWrap connectorStorageWrap">
            <table class="connectorStorageTable" aria-label="Downloaded manga storage by connector">
              <thead><tr><th>Connector</th><th>Bookmarked manga</th><th>On disk</th><th>Chapters</th><th>Size (MB)</th><th>Library share</th></tr></thead>
              <tbody>
                {#if !status.diskUsage?.downloadedReady && status.diskUsage?.refreshing}
                  <tr><td class="emptyCell" colspan="6">Calculating downloaded file sizes…</td></tr>
                {:else}
                  {#each storageByConnector as source}
                    <tr><td><a class="sourceTableLink" href={sourceBookmarksURL(source)}>{source.name || source.id}</a></td><td>{source.count.toLocaleString()}</td><td>{source.storedTitles.toLocaleString()}</td><td>{source.storedChapters.toLocaleString()}</td><td>{formatMegabytes(source.storedBytes)}</td><td>{storageShare(source.storedBytes)}</td></tr>
                  {:else}
                    <tr><td class="emptyCell" colspan="6">{status.diskUsage?.refreshError || 'No connector totals available.'}</td></tr>
                  {/each}
                  {#if storageByConnector.length}
                    <tr class="connectorStorageTotal"><th>All connectors</th><td>{storageTotals.bookmarkedTitles.toLocaleString()}</td><td>{storageTotals.storedTitles.toLocaleString()}</td><td>{storageTotals.storedChapters.toLocaleString()}</td><td>{formatMegabytes(status.diskUsage?.downloadedBytes || storageTotals.storedBytes)}</td><td>{status.diskUsage?.downloadedBytes ? '100.0%' : '—'}</td></tr>
                  {/if}
                {/if}
              </tbody>
            </table>
          </div>
        </details>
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
