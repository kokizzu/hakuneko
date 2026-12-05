<script>
  import { onMount } from 'svelte';
  import Navigation from './Navigation.svelte';

  let status = null;
  let loading = true;
  let importing = false;
  let retrySaving = false;
  let connectorRetryHours = 336;
  let message = '';
  let error = '';

  async function refresh() {
    loading = true;
    try {
      const response = await fetch('/api/status');
      if (!response.ok) throw new Error(`Status request failed (${response.status})`);
      status = await response.json();
      const settingsResponse = await fetch('/api/settings');
      if (!settingsResponse.ok) throw new Error(`Settings request failed (${settingsResponse.status})`);
      const settings = await settingsResponse.json();
      connectorRetryHours = settings.connectorRetryHours;
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      loading = false;
    }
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
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      retrySaving = false;
    }
  }

  onMount(refresh);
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
      <div class="settingsHeader"><div><p class="eyebrow">DATABASE</p><h2>Go-owned SQLite</h2></div><span class="statusPill">{status.databaseMode}</span></div>
      <p>The app writes to its own SQLite database. The existing HakuNeko bookmark file is read-only and remains unchanged.</p>
      <div class="pathBlock"><span>DATABASE FILE</span><code>{status.database}</code></div>
      <div class="pathBlock"><span>IMPORT SOURCE</span><code>{status.bookmarkSource}</code></div>
      <div class="pathBlock"><span>EXISTING DOWNLOADS</span><code>{status.downloadDirectory}</code></div>
      <div class="settingsActions"><button class="primaryButton" on:click={importBookmarks} disabled={importing}>{importing ? 'Reading bookmarks…' : 'Re-read legacy bookmarks'}</button></div>
    </section>

    <section class="card settingsCard migrationCard">
      <p class="eyebrow">SCANNER STATUS</p>
      <h2>{status.scannerAvailable ? 'Automatic scanner is ready' : 'No supported bookmark sources'}</h2>
      <p>{status.scannerMessage}</p>
      <p class="smallMuted">The first scan records the current English and Indonesian chapters without downloading them. Later scans fetch chapters added after that baseline.</p>
    </section>
  {/if}
</main>
