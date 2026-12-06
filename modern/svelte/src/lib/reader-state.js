export const readerPreferenceKey = 'hakuneko:reader-preferences:v1';

export function sortChapters(chapters, order = 'descending') {
  const sorted = [...chapters].sort((left, right) => left.title.localeCompare(right.title, undefined, { numeric: true, sensitivity: 'base' }));
  return order === 'descending' ? sorted.reverse() : sorted;
}

export function chapterNeighborsDescending(chapters, chapterId, titleKey) {
  const ordered = sortChapters(chapters, 'descending');
  const current = ordered.findIndex((chapter) => (chapterId && chapter.id === chapterId) || (titleKey && chapter.titleKey === titleKey));
  if (current < 0) return { previousChapter: null, nextChapter: null };
  return {
    previousChapter: ordered[current + 1] || null,
    nextChapter: ordered[current - 1] || null,
  };
}

export function normalizeReaderPreferences(value = {}) {
  const width = Number(value.pageWidth);
  const gap = Number(value.pageGap);
  const legacyLayout = value.continuous ? 'scroll' : 'auto';
  const layoutOptions = new Set(['auto', 'single', 'double-ltr', 'double-rtl', 'scroll']);
  return {
    pageWidth: Number.isFinite(width) ? Math.min(140, Math.max(40, width)) : 92,
    pageGap: Number.isFinite(gap) ? Math.min(48, Math.max(0, gap)) : 8,
    layout: layoutOptions.has(value.layout) ? value.layout : legacyLayout,
  };
}

export function resolveReaderLayout(mode, pageAspectRatio, screenWidth, screenHeight, nextPageAspectRatio = 0) {
  if (mode === 'scroll' || mode === 'single') return mode;
  if (mode === 'auto' && Number.isFinite(pageAspectRatio) && pageAspectRatio >= 1.8) return 'scroll';
  const explicitDouble = mode === 'double-ltr' || mode === 'double-rtl';
  const automaticDouble = mode === 'auto' && screenWidth >= 900 && screenWidth > screenHeight;
  if (!explicitDouble && !automaticDouble) {
    return 'single';
  }
  if (!Number.isFinite(pageAspectRatio) || pageAspectRatio <= 1 || !Number.isFinite(nextPageAspectRatio) || nextPageAspectRatio <= 1) {
    return 'single';
  }
  if (mode === 'double-ltr' || mode === 'double-rtl') return mode;
  return 'double-ltr';
}

export function loadReaderPreferences(storage) {
  if (!storage || typeof storage.getItem !== 'function') return normalizeReaderPreferences();
  try {
    return normalizeReaderPreferences(JSON.parse(storage.getItem(readerPreferenceKey) || '{}'));
  } catch {
    return normalizeReaderPreferences();
  }
}

export function saveReaderPreferences(storage, value) {
  const preferences = normalizeReaderPreferences(value);
  if (storage && typeof storage.setItem === 'function') {
    storage.setItem(readerPreferenceKey, JSON.stringify(preferences));
  }
  return preferences;
}
