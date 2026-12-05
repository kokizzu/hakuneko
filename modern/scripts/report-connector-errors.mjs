const baseURL = process.env.HAKUNEKO_URL || 'http://127.0.0.1:4077';
const response = await fetch(new URL('/api/status', baseURL), { signal: AbortSignal.timeout(10000) });
if (!response.ok) {
  const body = await response.text();
  throw new Error(`GET /api/status returned HTTP ${response.status}: ${body}`);
}

const status = await response.json();
const outcomes = (status.connectorOutcomes || [])
  .filter((item) => item.outcome === 'error')
  .sort((left, right) => left.category.localeCompare(right.category) || left.connector.localeCompare(right.connector));

if (outcomes.length === 0) {
  process.stdout.write('No recorded connector errors.\n');
} else {
  const categoryTotals = new Map();
  for (const item of outcomes) {
    const entry = categoryTotals.get(item.category) || { count: 0, connectors: new Set(), lastAt: '' };
    entry.count += item.count;
    entry.connectors.add(item.connector);
    if (item.lastAt > entry.lastAt) entry.lastAt = item.lastAt;
    categoryTotals.set(item.category, entry);
  }

  process.stdout.write(`Recorded error categories: ${categoryTotals.size}; connector/category records: ${outcomes.length}\n`);
  for (const [category, total] of [...categoryTotals].sort(([left], [right]) => left.localeCompare(right))) {
    process.stdout.write(`${category}\tx${total.count}\t${total.connectors.size} connectors\tlast ${total.lastAt}\n`);
  }
  process.stdout.write('\nPer connector:\n');
  for (const item of outcomes) {
    process.stdout.write(`${item.connector}\t${item.category}\tx${item.count}\tlast ${item.lastAt}\n`);
  }
}
