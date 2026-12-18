export const readerPreferenceKey = 'hakuneko:reader-preferences:v1';
const maxReaderHeadingLength = 96;

export function readerHeading(mangaTitle, chapterTitle) {
  const manga = String(mangaTitle || '').trim();
  const chapter = String(chapterTitle || '').trim();
  if (!manga) return chapter;
  if (!chapter) return manga;

  const fullHeading = `${manga} | ${chapter}`;
  if ([...fullHeading].length <= maxReaderHeadingLength) return fullHeading;

  const conciseManga = manga.replace(/\s*\[[^\]]*\]/g, ' ').replace(/\s+/g, ' ').trim();
  return conciseManga ? `${conciseManga} | ${chapter}` : fullHeading;
}

export function sortChapters(chapters, order = 'descending') {
  const sorted = [...chapters].sort((left, right) => left.title.localeCompare(right.title, undefined, { numeric: true, sensitivity: 'base' }));
  return order === 'descending' ? sorted.reverse() : sorted;
}

function orderedChapterPosition(chapters, chapterId, titleKey) {
  const ordered = sortChapters(chapters, 'descending');
  const current = ordered.findIndex((chapter) => (chapterId && chapter.id === chapterId) || (titleKey && chapter.titleKey === titleKey));
  return { ordered, current };
}

export function chapterPositionDescending(chapters, chapterId, titleKey) {
  const { ordered, current } = orderedChapterPosition(chapters, chapterId, titleKey);
  if (current < 0) return null;
  return { position: current + 1, total: ordered.length };
}

export function chapterNeighborsDescending(chapters, chapterId, titleKey) {
  const { ordered, current } = orderedChapterPosition(chapters, chapterId, titleKey);
  if (current < 0) return { previousChapter: null, nextChapter: null };
  return {
    previousChapter: ordered[current + 1] || null,
    nextChapter: ordered[current - 1] || null,
  };
}

export function readerChapterBoundaryTarget(neighbors, direction) {
  const chapter = direction > 0 ? neighbors?.nextChapter : neighbors?.previousChapter;
  if (!chapter) return null;
  return { chapter, page: direction > 0 ? 1 : 'last' };
}

export function normalizeReaderPreferences(value = {}) {
  const width = Number(value.pageWidth);
  const gap = Number(value.pageGap);
  const autoNextDelay = value.autoNextDelayMs === null ? Number.NaN : Number(value.autoNextDelayMs);
  const legacyLayout = value.continuous ? 'scroll' : 'auto';
  const layoutOptions = new Set(['auto', 'single', 'double-ltr', 'double-rtl', 'scroll']);
  return {
    pageWidth: Number.isFinite(width) ? Math.min(140, Math.max(40, width)) : 92,
    pageGap: Number.isFinite(gap) ? Math.min(48, Math.max(0, gap)) : 8,
    layout: layoutOptions.has(value.layout) ? value.layout : legacyLayout,
    waitForAnimation: value.waitForAnimation !== false,
    autoNextEnabled: value.autoNextEnabled === true,
    autoNextDelayMs: Number.isFinite(autoNextDelay) ? Math.min(5000, Math.max(0, Math.round(autoNextDelay / 100) * 100)) : 1000,
  };
}

export function readerTitleUsesContinuousScroll(tags) {
  if (!Array.isArray(tags)) return false;
  return tags.some((tag) => ['manhwa', 'webtoon'].includes(String(tag || '').trim().toLowerCase()));
}

export function resolveReaderLayout(mode, pageAspectRatio, screenWidth, screenHeight, nextPageAspectRatio = 0, mangaTags = []) {
  if (mode === 'scroll' || mode === 'single') return mode;
  if (mode === 'auto' && readerTitleUsesContinuousScroll(mangaTags)) return 'scroll';
  if (mode === 'auto' && Number.isFinite(pageAspectRatio) && pageAspectRatio >= 1.8) return 'scroll';
  if (mode === 'auto' && Number.isFinite(nextPageAspectRatio) && nextPageAspectRatio >= 1.8) return 'single';
  const explicitDouble = mode === 'double-ltr' || mode === 'double-rtl';
  const automaticDouble = mode === 'auto' && screenWidth >= 900 && screenWidth > screenHeight;
  if (!explicitDouble && !automaticDouble) {
    return 'single';
  }
  if (!Number.isFinite(pageAspectRatio) || pageAspectRatio <= 1 || !Number.isFinite(nextPageAspectRatio) || nextPageAspectRatio <= 1) {
    return 'single';
  }
  if (mode === 'double-ltr' || mode === 'double-rtl') return mode;
  return 'double-rtl';
}

export function readerPageGroups(mode, pageAspectRatios, screenWidth, screenHeight, mangaTags = []) {
  const groups = [];
  for (let index = 0; index < pageAspectRatios.length;) {
    const current = Number(pageAspectRatios[index]) || 0;
    const next = Number(pageAspectRatios[index + 1]) || 0;
    const layout = resolveReaderLayout(mode, current, screenWidth, screenHeight, next, mangaTags);
    if ((layout === 'double-ltr' || layout === 'double-rtl') && index + 1 < pageAspectRatios.length) {
      groups.push([index, index + 1]);
      index += 2;
      continue;
    }
    groups.push([index]);
    index++;
  }
  return groups;
}

export function readerPageGroup(groups, pageIndex) {
  return groups.find((group) => pageIndex >= group[0] && pageIndex <= group[group.length - 1]) || [];
}

export function nextReaderPageGroup(groups, pageIndex, direction) {
  const currentGroupIndex = groups.findIndex((group) => pageIndex >= group[0] && pageIndex <= group[group.length - 1]);
  if (currentGroupIndex < 0) return pageIndex;
  return groups[currentGroupIndex + direction]?.[0] ?? pageIndex;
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
