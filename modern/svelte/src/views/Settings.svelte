<script>
  import { onMount } from 'svelte';
  import Navigation from './Navigation.svelte';
  import { normalizeStatusPayload } from '../lib/api-compat.js';

  let status = null;
  let loading = true;
  let importing = false;
  let retrySaving = false;
  let rateLimitSaving = false;
  let concurrencySaving = false;
  let connectorRetryHours = 336;
  let rateLimitSkipHours = 24;
  let maxConcurrentDownloads = 4;
  let message = '';
  let error = '';
  let databaseUsage = null;
  let databaseUsageLoading = true;
  let databaseUsageError = '';

  async function refresh() {
    loading = true;
    try {
      const response = await fetch('/api/status');
      if (!response.ok) throw new Error(`Status request failed (${response.status})`);
      status = normalizeStatusPayload(await response.json());
      const settingsResponse = await fetch('/api/settings');
      if (!settingsResponse.ok) throw new Error(`Settings request failed (${settingsResponse.status})`);
      const settings = await settingsResponse.json();
      connectorRetryHours = settings.connectorRetryHours;
      rateLimitSkipHours = settings.rateLimitSkipHours;
      maxConcurrentDownloads = settings.maxConcurrentDownloads;
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      loading = false;
    }
  }

  async function refreshDatabaseUsage() {
    databaseUsageLoading = true;
    databaseUsageError = '';
    try {
      const response = await fetch('/api/database/usage', { signal: AbortSignal.timeout(12000) });
      const result = await response.json();
      if (!response.ok) throw new Error(result.message || result.error || `Database usage request failed (${response.status})`);
      databaseUsage = result;
    } catch (cause) {
      databaseUsageError = cause.name === 'AbortError' ? 'Database usage request timed out after 12 seconds.' : cause.message || String(cause);
    } finally {
      databaseUsageLoading = false;
    }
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

  async function importBookmarks() {
    importing = true;
    error = '';
    message = '';
    try {
      const response = await fetch('/api/import', { method: 'POST' });
      const result = await response.json();
      if (!response.ok) throw new Error(result.message || result.error || `Import failed (${response.status})`);
      message = `${result.imported.toLocaleString()} bookmarks read${result.changed ? ' and imported' : '; no changes found'}.`;
      await refresh();
      await refreshDatabaseUsage();
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      importing = false;
    }
  }

  async function saveRetryDelay() {
    retrySaving = true;
    error = '';
    message = '';
    try {
      const response = await fetch('/api/settings', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ connectorRetryHours: Number(connectorRetryHours) }),
      });
      const result = await response.json();
      if (!response.ok) throw new Error(result.message || `Settings update failed (${response.status})`);
      connectorRetryHours = result.connectorRetryHours;
      message = 'Connector retry delay saved.';
      await refreshDatabaseUsage();
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      retrySaving = false;
    }
  }

  async function saveRateLimitSkipWindow() {
    rateLimitSaving = true;
    error = '';
    message = '';
    try {
      const response = await fetch('/api/settings', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ rateLimitSkipHours: Number(rateLimitSkipHours) }),
      });
      const result = await response.json();
      if (!response.ok) throw new Error(result.message || `Settings update failed (${response.status})`);
      rateLimitSkipHours = result.rateLimitSkipHours;
      message = 'Rate-limit skip window saved.';
      await refreshDatabaseUsage();
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      rateLimitSaving = false;
    }
  }

  async function saveDownloadConcurrency() {
    concurrencySaving = true;
    error = '';
    message = '';
    try {
      const response = await fetch('/api/settings', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ maxConcurrentDownloads: Number(maxConcurrentDownloads) }),
      });
      const result = await response.json();
      if (!response.ok) throw new Error(result.message || `Settings update failed (${response.status})`);
      maxConcurrentDownloads = result.maxConcurrentDownloads;
      message = 'Concurrent download limit saved.';
      await refreshDatabaseUsage();
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      concurrencySaving = false;
    }
  }

  onMount(() => {
    refresh();
    refreshDatabaseUsage();
  });
</script>

<svelte:head>
  <title>HakuNeko Go · Settings</title>
</svelte:head>

<Navigation active="settings" />
<main class="pageShell narrowShell">
  <section class="pageHeading">
    <div>
      <p class="eyebrow">LOCAL CONFIGURATION</p>
      <h1>Settings</h1>
      <p class="subheading">Review the new database and the read-only legacy import source.</p>
    </div>
  </section>

  {#if error}<div class="alert error">{error}</div>{/if}
  {#if message}<div class="alert success">{message}</div>{/if}
  {#if loading && !status}
    <section class="card loadingCard">Loading settings…</section>
  {:else if status}
    <section class="card settingsCard">
      <p class="eyebrow">AUTOMATIC DOWNLOAD</p>
      <h2>Connector retry delay</h2>
      <p>When every checked manga on a connector fails, pause retries for this many hours. Changing this also adjusts active connector cooldowns.</p>
      <form class="retrySettingForm" on:submit|preventDefault={saveRetryDelay}>
        <label for="connectorRetryHours">Hours before retrying</label>
        <input id="connectorRetryHours" type="number" min="0" max="8760" step="1" bind:value={connectorRetryHours} required />
        <button class="primaryButton" type="submit" disabled={retrySaving}>{retrySaving ? 'Saving…' : 'Save delay'}</button>
      </form>
      <p class="smallMuted">Default: 336 hours (14 days). Set to 0 to disable connector cooldowns.</p>
    </section>

    <section class="card settingsCard">
      <p class="eyebrow">AUTOMATIC DOWNLOAD</p>
      <h2>Rate-limit skip window</h2>
      <p>Skip checking an individual title when its last check was within this window. This is separate from connector retry deferrals, which pause an entire connector after repeated failures.</p>
      <form class="retrySettingForm rateLimitSettingForm" on:submit|preventDefault={saveRateLimitSkipWindow}>
        <label for="rateLimitSkipHours">Hours between title checks</label>
        <input id="rateLimitSkipHours" type="number" min="0" max="8760" step="1" bind:value={rateLimitSkipHours} required />
        <button class="primaryButton" type="submit" disabled={rateLimitSaving}>{rateLimitSaving ? 'Saving…' : 'Save window'}</button>
      </form>
      <p class="smallMuted">Default: 24 hours. Set to 0 to check every supported title on every scan.</p>
    </section>

    <section class="card settingsCard">
      <p class="eyebrow">AUTOMATIC DOWNLOAD</p>
      <h2>Parallel chapter downloads</h2>
      <p>Set how many chapters the queue can download at once. The queue rotates across sources and runs at most one chapter per source, while capping active downloads to the smaller of this limit and the number of eligible distinct sources.</p>
      <form class="retrySettingForm downloadConcurrencySettingForm" on:submit|preventDefault={saveDownloadConcurrency}>
        <label for="maxConcurrentDownloads">Maximum concurrent chapters</label>
        <input id="maxConcurrentDownloads" type="number" min="1" max="16" step="1" bind:value={maxConcurrentDownloads} required />
        <button class="primaryButton" type="submit" disabled={concurrencySaving}>{concurrencySaving ? 'Saving…' : 'Save limit'}</button>
      </form>
      <p class="smallMuted">Default: 16. Allowed: 1–16. The number of eligible distinct sources may cap active downloads below this limit.</p>
    </section>

    <section class="card settingsCard">
      <div class="settingsHeader"><div><p class="eyebrow">DATABASE</p><h2>Go-owned SQLite</h2></div><span class="statusPill">{status.databaseMode}</span></div>
      <p>The app writes to its own SQLite database. The existing HakuNeko bookmark file is read-only and remains unchanged.</p>
      <div class="pathBlock"><span>DATABASE FILE</span><code>{status.database}</code></div>
      <div class="pathBlock"><span>IMPORT SOURCE</span><code>{status.bookmarkSource}</code></div>
      <div class="pathBlock"><span>EXISTING DOWNLOADS</span><code>{status.downloadDirectory}</code></div>
      <div class="settingsActions"><button class="primaryButton" on:click={importBookmarks} disabled={importing}>{importing ? 'Reading bookmarks…' : 'Re-read legacy bookmarks'}</button></div>
    </section>

    <section class="card settingsCard databaseUsageCard" aria-label="Read-only database size and table row counts">
      <div class="settingsHeader"><div><p class="eyebrow">READ ONLY</p><h2>Database size and table rows</h2></div><button class="quietButton" on:click={refreshDatabaseUsage} disabled={databaseUsageLoading}>{databaseUsageLoading ? 'Refreshing…' : 'Refresh'}</button></div>
      {#if databaseUsageError}
        <div class="alert error" role="alert">{databaseUsageError}</div>
      {:else if databaseUsageLoading && !databaseUsage}
        <p class="smallMuted">Loading SQLite storage details…</p>
      {:else if databaseUsage}
        <div class="databaseUsageSummary">
          <div><span>Database + WAL</span><strong>{formatBytes(databaseUsage.totalBytes)}</strong></div>
          <div><span>Database file</span><strong>{formatBytes(databaseUsage.databaseBytes)}</strong></div>
          <div><span>WAL file</span><strong>{formatBytes(databaseUsage.walBytes)}</strong></div>
          <div><span>SQLite pages</span><strong>{databaseUsage.pageCount.toLocaleString()} × {formatBytes(databaseUsage.pageSize)}</strong></div>
        </div>
        <p class="smallMuted">Per-table size includes allocated table and index pages. Row counts and sizes are read-only.</p>
        <div class="tableWrap databaseTableWrap">
          <table class="databaseTable">
            <thead><tr><th>Table</th><th>Rows</th><th>Size</th></tr></thead>
            <tbody>
              {#each databaseUsage.tables || [] as table}
                <tr><td><code>{table.name}</code></td><td>{table.rows.toLocaleString()}</td><td>{formatBytes(table.sizeBytes)}</td></tr>
              {:else}
                <tr><td class="emptyCell" colspan="3">No application tables found.</td></tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </section>

    <section class="card settingsCard migrationCard">
      <p class="eyebrow">SCANNER STATUS</p>
      <h2>{status.scannerAvailable ? 'Automatic scanner is ready' : 'No supported bookmark sources'}</h2>
      <p>{status.scannerMessage}</p>
      <p class="smallMuted">The first scan records the current English and Indonesian chapters without downloading them. Later scans fetch chapters added after that baseline.</p>
    </section>
  {/if}
</main>
