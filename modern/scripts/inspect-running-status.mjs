const listenAddress = process.env.HAKUNEKO_ADDR ?? '127.0.0.1:4077';
const failureSearch = process.env.HAKUNEKO_FAILURE_SEARCH?.trim() || 'no page images found';
const response = await fetch(`http://${listenAddress}/api/status`, { signal: AbortSignal.timeout(20000) });
if (!response.ok) {
  const body = await response.text();
  throw new Error(`HakuNeko returned HTTP ${response.status} from /api/status: ${body}`);
}
const status = await response.json();
const queueResponse = await fetch(`http://${listenAddress}/api/queue?limit=100`, { signal: AbortSignal.timeout(20000) });
if (!queueResponse.ok) {
  const body = await queueResponse.text();
  throw new Error(`HakuNeko returned HTTP ${queueResponse.status} from /api/queue: ${body}`);
}
const queue = await queueResponse.json();
const noImageFailuresResponse = await fetch(`http://${listenAddress}/api/queue?q=${encodeURIComponent(failureSearch)}&limit=20`, { signal: AbortSignal.timeout(20000) });
if (!noImageFailuresResponse.ok) {
  const body = await noImageFailuresResponse.text();
  throw new Error(`HakuNeko returned HTTP ${noImageFailuresResponse.status} from /api/queue error search: ${body}`);
}
const noImageFailures = await noImageFailuresResponse.json();
const settingsResponse = await fetch(`http://${listenAddress}/api/settings`, { signal: AbortSignal.timeout(20000) });
if (!settingsResponse.ok) {
  const body = await settingsResponse.text();
  throw new Error(`HakuNeko returned HTTP ${settingsResponse.status} from /api/settings: ${body}`);
}
const settings = await settingsResponse.json();
const activeQueueItems = (queue.items || []).filter((item) => item.state === 'downloading');
const queueByConnector = queue.byConnector || [];
const activeSources = queueByConnector.filter((source) => source.downloading > 0).length;
const activeDownloads = queueByConnector.reduce((total, source) => total + source.downloading, 0);
const eligibleSources = queueByConnector.filter((source) => source.queuedChapters > 0 && source.downloading === 0).length;
const maxConcurrentDownloads = queue.maxConcurrentDownloads ?? settings.maxConcurrentDownloads ?? 16;
console.log(JSON.stringify({
  app: status.app,
  database: status.database,
  databaseMode: status.databaseMode,
  bookmarks: status.bookmarks?.bookmarks,
  downloadedChapters: status.bookmarks?.downloadedChapters,
  diskUsage: status.diskUsage,
  scan: status.scan,
  connectorOutcomes: status.connectorOutcomes || [],
  settings,
  queue: {
    total: queue.total,
    pending: queue.pending ?? queue.counts?.pending ?? status.queue?.pending,
    downloading: queue.downloading ?? queue.counts?.downloading ?? status.queue?.downloading,
    failed: queue.failed ?? queue.counts?.failed ?? status.queue?.failed,
    active: status.download?.active ? status.download : activeQueueItems[0] || null,
    byConnector: queueByConnector,
    eligibleSources,
    activeSources,
    availableSlots: Math.min(eligibleSources, Math.max(0, maxConcurrentDownloads - activeDownloads)),
    maxConcurrentDownloads,
  },
  noImageFailures: {
    query: failureSearch,
    total: noImageFailures.total,
    recent: (noImageFailures.items || []).slice(0, 10).map(({ connector, mangaId, mangaTitle, chapterId, chapterTitle, error, updatedAt }) => ({ connector, mangaId, mangaTitle, chapterId, chapterTitle, error, updatedAt })),
  },
  scannerAvailable: status.scannerAvailable,
  scannerCoverage: status.scannerCoverage,
  scannerMessage: status.scannerMessage,
  downloadDirectory: status.downloadDirectory,
}, null, 2));
