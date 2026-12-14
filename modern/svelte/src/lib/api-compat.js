function record(value) {
  return value && typeof value === 'object' && !Array.isArray(value) ? value : {};
}

function list(value) {
  return Array.isArray(value) ? value : [];
}

function number(value, fallback = 0) {
  if (value === null || value === undefined || value === '') return fallback;
  const result = Number(value);
  return Number.isFinite(result) ? result : fallback;
}

function optionalNumber(value) {
  if (value === null || value === undefined || value === '') return null;
  const result = Number(value);
  return Number.isFinite(result) ? result : null;
}

function text(value, fallback = '') {
  return typeof value === 'string' ? value : fallback;
}

function normalizeConnector(source) {
  const item = record(source);
  return {
    ...item,
    id: text(item.id),
    name: text(item.name),
    count: number(item.count),
  };
}

function normalizeOutcome(outcome) {
  const item = record(outcome);
  return {
    ...item,
    connector: text(item.connector),
    outcome: text(item.outcome),
    category: text(item.category),
    count: number(item.count),
    lastAt: text(item.lastAt),
  };
}

export function normalizeStatusPayload(payload) {
  const value = record(payload);
  const bookmarks = record(value.bookmarks);
  const scan = record(value.scan);
  const scannerCoverage = record(value.scannerCoverage);
  const diskUsage = record(value.diskUsage);
  const byConnector = list(bookmarks.byConnector).map(normalizeConnector);

  return {
    ...value,
    databaseMode: text(value.databaseMode, 'unknown'),
    database: text(value.database),
    bookmarkSource: text(value.bookmarkSource),
    downloadDirectory: text(value.downloadDirectory),
    scannerAvailable: value.scannerAvailable === true,
    scannerMessage: text(value.scannerMessage),
    bookmarks: {
      ...bookmarks,
      bookmarks: number(bookmarks.bookmarks),
      connectors: number(bookmarks.connectors, byConnector.length),
      downloadedChapters: number(bookmarks.downloadedChapters),
      byConnector,
    },
    scan: {
      ...scan,
      state: text(scan.state, 'unknown'),
      checked: number(scan.checked),
      total: number(scan.total),
      queued: number(scan.queued),
      errors: number(scan.errors),
      unsupported: number(scan.unsupported),
      deferred: number(scan.deferred),
      rateLimitSkipped: number(scan.rateLimitSkipped),
      oneshotSkipped: number(scan.oneshotSkipped),
      lastError: text(scan.lastError),
    },
    scannerCoverage: {
      ...scannerCoverage,
      supported: number(scannerCoverage.supported),
      unsupported: number(scannerCoverage.unsupported),
      unsupportedSources: list(scannerCoverage.unsupportedSources),
    },
    connectorOutcomes: list(value.connectorOutcomes).map(normalizeOutcome),
    downloads: list(value.downloads),
    diskUsage: {
      ...diskUsage,
      downloadedBytes: number(diskUsage.downloadedBytes),
      downloadedReady: diskUsage.downloadedReady === true,
      filesystemFreeBytes: number(diskUsage.filesystemFreeBytes),
      filesystemUsedBytes: number(diskUsage.filesystemUsedBytes),
      filesystemTotalBytes: number(diskUsage.filesystemTotalBytes),
      filesystemReady: diskUsage.filesystemReady === true,
      refreshing: diskUsage.refreshing === true,
      byConnector: list(diskUsage.byConnector),
    },
  };
}

function normalizeBookmarkRow(row) {
  const item = record(row);
  const connector = text(item.connector);
  return {
    ...item,
    connector,
    connectorName: text(item.connectorName),
    mangaId: text(item.mangaId),
    title: text(item.title),
    tags: list(item.tags),
    downloadedChapters: number(item.downloadedChapters),
    knownChapters: connector === 'nhentai' ? 1 : optionalNumber(item.knownChapters),
    downloadedPages: optionalNumber(item.downloadedPages),
    pendingPageCounts: optionalNumber(item.pendingPageCounts),
    downloadedBytes: number(item.downloadedBytes),
    lastReadPage: number(item.lastReadPage),
    rating: optionalNumber(item.rating),
    ratingCount: optionalNumber(item.ratingCount),
    ratingMatchedTitle: text(item.ratingMatchedTitle),
    ratingMalId: text(item.ratingMalId),
    ratingSourceUrl: text(item.ratingSourceUrl),
    ratingMatchStatus: text(item.ratingMatchStatus),
    ratingUpdatedAt: text(item.ratingUpdatedAt),
  };
}

export function normalizeBookmarkPage(payload) {
  const value = record(payload);
  const items = list(value.items).map(normalizeBookmarkRow);
  return {
    ...value,
    items,
    total: number(value.total, items.length),
    page: Math.max(1, number(value.page, 1)),
    downloadedReady: value.downloadedReady !== false,
  };
}

function normalizeQueueItem(item) {
  const value = record(item);
  return {
    ...value,
    connector: text(value.connector),
    mangaId: text(value.mangaId),
    mangaTitle: text(value.mangaTitle),
    chapterId: text(value.chapterId),
    title: text(value.title),
    language: text(value.language),
    state: text(value.state),
    error: text(value.error),
  };
}

export function normalizeQueuePayload(payload) {
  const value = record(payload);
  const counts = record(value.counts);
  return {
    ...value,
    items: list(value.items).map(normalizeQueueItem),
    total: number(value.total),
    page: Math.max(1, number(value.page, 1)),
    counts: {
      pending: number(counts.pending),
      downloading: number(counts.downloading),
      failed: number(counts.failed),
    },
    byConnector: list(value.byConnector).map((source) => {
      const item = record(source);
      return {
        ...item,
        connector: text(item.connector),
        queuedTitles: number(item.queuedTitles),
        queuedChapters: number(item.queuedChapters),
        downloading: number(item.downloading),
      };
    }),
    maxConcurrentDownloads: Math.max(1, number(value.maxConcurrentDownloads, 16)),
  };
}
