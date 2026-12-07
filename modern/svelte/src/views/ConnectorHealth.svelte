<script>
  import { summarizeConnectorOutcomes } from '../lib/connector-health.js';

  export let connector = '';
  export let outcomes = [];

  function formatTime(value) {
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return 'unknown time';
    const pad = (part) => String(part).padStart(2, '0');
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
  }

  $: connectorOutcomes = outcomes.filter((item) => item.connector === connector);
  $: errors = connectorOutcomes.filter((item) => item.outcome === 'error');
  $: successes = connectorOutcomes.filter((item) => item.outcome === 'ok');
  $: errorTooltip = errors.map((item) => `${formatTime(item.lastAt)} x${item.count} ${item.category}`).join('\n');
  $: successTooltip = successes.map((item) => `${formatTime(item.lastAt)} x${item.count} OK`).join('\n');
  $: health = summarizeConnectorOutcomes(connectorOutcomes);
  $: faultyTooltip = `Faulty connector: ${health.errors} recorded errors and no successful checks (more than 100 errors).`;
</script>

<span class="connectorHealth" aria-label="Connector history">
  {#if health.faulty}
    <span class="connectorHealthFaulty" title={faultyTooltip} aria-label={faultyTooltip}>FAULTY</span>
  {/if}
  {#if errors.length}
    <button type="button" class="connectorHealthMarker connectorHealthError" title={errorTooltip} aria-label={`Connector errors: ${errorTooltip}`}>!</button>
  {/if}
  {#if successes.length}
    <button type="button" class="connectorHealthMarker connectorHealthOK" title={successTooltip} aria-label={`Successful scans: ${successTooltip}`}>✓</button>
  {/if}
</span>
