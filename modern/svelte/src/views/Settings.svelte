<script>
  import { onMount } from 'svelte';
  import Navigation from './Navigation.svelte';

  let status = null;
  let loading = true;
  let importing = false;
  let message = '';
  let error = '';

  async function refresh() {
    loading = true;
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
