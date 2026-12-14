function startedLabel(chapterTitle, page) {
  const title = String(chapterTitle || '').trim();
  const chapter = title ? ` ${title}` : '';
  const pageNumber = Number(page);
  return Number.isFinite(pageNumber) && pageNumber > 0
    ? `Started${chapter} page ${Math.trunc(pageNumber)}`
    : `Started${chapter}`;
}

export function bookmarkReadingLabel(row = {}) {
  if (row.readingState === 'finished' || (!row.readingState && row.lastReadStatus === 'read')) return 'Finished';
  if (row.readingState === 'started' && row.lastReadStatus === 'read') return 'New chapter';
  return startedLabel(row.lastReadChapter, row.lastReadPage);
}

export function chapterReadingLabel(marker = {}) {
  if (marker.status === 'read') return 'Finished';
  return startedLabel(marker.chapterTitle, marker.page);
}
