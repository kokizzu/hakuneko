<script>
  import { onMount, tick } from 'svelte';
  import { chapterNeighborsDescending, chapterPositionDescending, loadReaderPreferences, nextReaderPageGroup, readerChapterBoundaryTarget, readerHeading, readerPageGroup, readerPageGroups, readerTitleUsesContinuousScroll, resolveReaderLayout, saveReaderPreferences } from '../lib/reader-state.js';

  const params = new URLSearchParams(window.location.search);
  const connector = params.get('connector') || '';
  const mangaId = params.get('mangaId') || '';
  let titleKey = params.get('titleKey') || '';
  const chapterId = params.get('chapterId') || '';
  let mangaTitle = '';
  let mangaTags = [];
  let title = 'Manga reader';
  let pages = [];
  let index = 0;
  let livePreview = false;
  let pageWidth = 92;
  let pageGap = 8;
  let layout = 'auto';
  let waitForAnimation = true;
  let autoNextEnabled = false;
  let autoNextDelayMs = 1000;
  let pageNavigationLoading = false;
  let scrollTrackingSuspended = false;
  let pageTransition = null;
  let pageAspectRatios = [];
  const pageAspectLoads = new Map();
  const pagePreloads = new Map();
  let viewportWidth = window.innerWidth;
  let viewportHeight = window.innerHeight;
  let previousChapter = null;
  let nextChapter = null;
  let chapterPosition = null;
  let error = '';
  let progressError = '';
  let pageError = '';
  let loading = true;
  let completionSaved = false;
  let completionRequestInFlight = false;
  let pageProgressTimer;
  let autoNextTimer;
  let progressSaveChain = Promise.resolve();
  let lastSavedPageNumber = 0;
  let lastQueuedPageNumber = 0;

  function savePreferences() {
    saveReaderPreferences(window.localStorage, { pageWidth, pageGap, layout, waitForAnimation, autoNextEnabled, autoNextDelayMs });
  }

  function adjustPageWidth(delta) {
    pageWidth = Math.min(140, Math.max(40, pageWidth + delta));
    savePreferences();
  }

  function adjustPageGap(delta) {
    pageGap = Math.min(48, Math.max(0, pageGap + delta));
    savePreferences();
  }

  function setLayout(event) {
    layout = event.currentTarget.value;
    savePreferences();
    inspectActiveSpread(index).then(() => requestAnimationFrame(checkLastPageReached));
  }

  function setWaitForAnimation(event) {
    waitForAnimation = event.currentTarget.checked;
    savePreferences();
  }

  function setAutoNextEnabled(event) {
    autoNextEnabled = event.currentTarget.checked;
    savePreferences();
  }

  function toggleAutoNext() {
    autoNextEnabled = !autoNextEnabled;
    savePreferences();
  }

  function setAutoNextDelay(event) {
    const value = Number(event.currentTarget.value);
    autoNextDelayMs = Number.isFinite(value) ? Math.min(5000, Math.max(0, Math.round(value / 100) * 100)) : 1000;
    event.currentTarget.value = String(autoNextDelayMs);
    savePreferences();
  }

  function stopAutoNext() {
    autoNextEnabled = false;
    savePreferences();
  }

  function runAutoNextTick(delayMs) {
    if (!autoNextEnabled || loading || pageNavigationLoading || error) return;
    const continuousScroll = resolvedLayout === 'scroll';
    if (scrollReaderView(1)) {
      autoNextTimer = setTimeout(() => runAutoNextTick(delayMs), delayMs);
      return;
    }
    if (continuousScroll || nextPageIndex === index) {
      stopAutoNext();
      return;
    }
    step(1);
  }

  function scheduleAutoNext(enabled, delayMs, isLoading, isNavigating, hasError, pageCount) {
    clearTimeout(autoNextTimer);
    if (!enabled || isLoading || isNavigating || hasError || pageCount === 0) return;
    autoNextTimer = setTimeout(() => runAutoNextTick(delayMs), delayMs);
  }

  function setPageAspectRatio(pageIndex, image) {
    if (image.naturalWidth > 0 && image.naturalHeight > 0) {
      const ratios = [...pageAspectRatios];
      ratios[pageIndex] = image.naturalHeight / image.naturalWidth;
      pageAspectRatios = ratios;
    }
  }

  function inspectPageAspect(pageIndex) {
    if (pageIndex < 0 || pageIndex >= pages.length || pageAspectRatios[pageIndex] > 0) return Promise.resolve();
    if (pageAspectLoads.has(pageIndex)) return pageAspectLoads.get(pageIndex);
    const loadPromise = new Promise((resolve) => {
      const image = new Image();
      image.onload = () => {
        setPageAspectRatio(pageIndex, image);
        resolve();
      };
      image.onerror = () => resolve();
      image.src = imageURL(pages[pageIndex]);
    }).finally(() => pageAspectLoads.delete(pageIndex));
    pageAspectLoads.set(pageIndex, loadPromise);
    return loadPromise;
  }

  async function inspectActiveSpread(pageIndex = index) {
    await Promise.all([inspectPageAspect(pageIndex), inspectPageAspect(pageIndex + 1)]);
    const needsScrollDimensions = layout === 'scroll' || (layout === 'auto' && (readerTitleUsesContinuousScroll(mangaTags) || pageAspectRatios[pageIndex] >= 1.8));
    if ((livePreview || layout === 'single') && !needsScrollDimensions) return;
    const lastPageIndex = Math.min(pages.length - 1, pageIndex + 1);
    for (let first = 0; first <= lastPageIndex; first += 8) {
      const batch = [];
      for (let current = first; current <= Math.min(lastPageIndex, first + 7); current++) {
        batch.push(inspectPageAspect(current));
      }
      await Promise.all(batch);
    }
  }

  function updateViewport() {
    viewportWidth = window.innerWidth;
    viewportHeight = window.innerHeight;
    inspectActiveSpread(index);
  }

  async function saveReadingProgress(chapterTitle, status = 'started', pageNumber = index + 1) {
    try {
      const response = await fetch('/api/reader/progress', {
        method: 'POST',
        keepalive: true,
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ connector, mangaId, chapterId, titleKey, title: chapterTitle, status, page: pageNumber, pageCount: pages.length }),
      });
      if (!response.ok) {
        const result = await response.json().catch(() => ({}));
        throw new Error(result.message || `Reading progress request failed (${response.status})`);
      }
      const result = await response.json().catch(() => ({}));
      progressError = '';
      return result.progress || null;
    } catch (cause) {
      progressError = cause.message || String(cause);
      return null;
    }
  }

  function persistReadingProgress(pageNumber, status = 'started') {
    progressSaveChain = progressSaveChain.catch(() => null).then(async () => {
      const progress = await saveReadingProgress(title, status, pageNumber);
      if (progress) lastSavedPageNumber = pageNumber;
      if (status === 'read') completionSaved = progress?.status === 'read';
      return progress;
    });
    return progressSaveChain;
  }

  function schedulePageProgress() {
    const pageNumber = index + 1;
    if (pageNumber === lastSavedPageNumber || pageNumber === lastQueuedPageNumber) return;
    lastQueuedPageNumber = pageNumber;
    clearTimeout(pageProgressTimer);
    pageProgressTimer = setTimeout(() => persistReadingProgress(pageNumber), 300);
  }

  function saveCurrentPageImmediately() {
    const pageNumber = index + 1;
    clearTimeout(pageProgressTimer);
    lastQueuedPageNumber = pageNumber;
    if (pageNumber !== lastSavedPageNumber) persistReadingProgress(pageNumber);
  }

  function flushCurrentPageProgress() {
    clearTimeout(pageProgressTimer);
    const pageNumber = index + 1;
    if (pageNumber !== lastSavedPageNumber) persistReadingProgress(pageNumber);
  }

  function trackVisiblePage() {
    const images = [...document.querySelectorAll('.readerStack .readerImage')];
    if (!images.length) return;
    const readingLine = viewportHeight * 0.4;
    const current = images.find((image) => {
      const bounds = image.getBoundingClientRect();
      return bounds.top <= readingLine && bounds.bottom > readingLine;
    }) || images
      .map((image) => ({ image, bounds: image.getBoundingClientRect() }))
      .filter(({ bounds }) => bounds.bottom > 0 && bounds.top < viewportHeight)
      .sort((left, right) => {
        const distance = (bounds) => Math.min(Math.abs(bounds.top - readingLine), Math.abs(bounds.bottom - readingLine));
        return distance(left.bounds) - distance(right.bounds);
      })[0]?.image;
    if (!current) return;
    const visibleIndex = Number(current.dataset.pageIndex);
    if (!Number.isInteger(visibleIndex) || visibleIndex === index) return;
    index = visibleIndex;
    schedulePageProgress();
  }

  function handleReaderScroll() {
    if (pageNavigationLoading || scrollTrackingSuspended) return;
    if (resolvedLayout === 'scroll') trackVisiblePage();
    checkLastPageReached();
  }

  function handlePageLoad(pageIndex, event) {
    setPageAspectRatio(pageIndex, event.currentTarget);
    requestAnimationFrame(checkLastPageReached);
  }

  function preloadReaderPage(pageIndex) {
    const page = pages[pageIndex];
    if (!page) return Promise.reject(new Error(`Page ${pageIndex + 1} is unavailable.`));
    if (pagePreloads.has(pageIndex)) return pagePreloads.get(pageIndex);

    const promise = new Promise((resolve, reject) => {
      const image = new Image();
      let settled = false;
      const finish = () => {
        if (settled) return;
        settled = true;
        setPageAspectRatio(pageIndex, image);
        if (typeof image.decode === 'function') {
          image.decode().then(resolve, reject);
        } else {
          resolve();
        }
      };
      const fail = () => {
        if (settled) return;
        settled = true;
        reject(new Error(`Could not load page ${pageIndex + 1}.`));
      };
      image.onload = finish;
      image.onerror = fail;
      image.src = imageURL(page);
      if (image.complete && image.currentSrc) {
        if (image.naturalWidth > 0) finish();
        else fail();
      }
    });
    pagePreloads.set(pageIndex, promise);
    promise.catch(() => pagePreloads.delete(pageIndex));
    return promise;
  }

  async function waitForRenderedReaderPage(pageIndex) {
    await tick();
    const image = document.querySelector(`.readerImage[data-page-index="${pageIndex}"]`);
    if (!image) throw new Error(`Page ${pageIndex + 1} did not appear in the reader.`);
    const expectedSource = new URL(imageURL(pages[pageIndex]), window.location.href).href;
    const isExpectedImageReady = () => image.complete && image.naturalWidth > 0 && image.currentSrc === expectedSource;
    if (isExpectedImageReady()) return;
    if (image.complete && image.currentSrc === expectedSource) throw new Error(`Page ${pageIndex + 1} could not be rendered.`);
    await new Promise((resolve, reject) => {
      const cleanup = () => {
        image.removeEventListener('load', check);
        image.removeEventListener('error', fail);
      };
      const check = () => {
        if (!isExpectedImageReady()) return;
        cleanup();
        resolve();
      };
      const fail = () => {
        cleanup();
        reject(new Error(`Page ${pageIndex + 1} could not be rendered.`));
      };
      image.addEventListener('load', check);
      image.addEventListener('error', fail);
      check();
    });
  }

  function waitForReaderPaint() {
    return new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  }

  async function checkLastPageReached() {
    if (loading || completionSaved || completionRequestInFlight || pages.length === 0) return;
    const lastPage = pages[pages.length - 1];
    const image = resolvedLayout === 'scroll'
      ? document.querySelector('.readerStack .readerImage:last-of-type')
      : document.querySelector(`[data-page-index="${pageDisplayIndex(lastPage)}"]`);
    if (!image?.complete || image.naturalWidth <= 0) return;
    if (resolvedLayout === 'scroll') {
      const bounds = image.getBoundingClientRect();
      if (bounds.top >= window.innerHeight || bounds.bottom <= 0) return;
    }

    completionRequestInFlight = true;
    clearTimeout(pageProgressTimer);
    const progress = await persistReadingProgress(pages.length, 'read');
    completionSaved = progress?.status === 'read';
    completionRequestInFlight = false;
  }

  function reportPageError() {
    pageError = 'A chapter page could not be loaded. Reopen the chapter to refresh its source link.';
  }

  async function load() {
    try {
      const query = new URLSearchParams({ connector, mangaId, titleKey, chapterId });
      const response = await fetch(`/api/reader/pages?${query}`);
      if (!response.ok) {
        const result = await response.json().catch(() => ({}));
        throw new Error(result.message || `Reader request failed (${response.status})`);
      }
      const result = await response.json();
      mangaTitle = result.mangaTitle || mangaTitle;
      mangaTags = Array.isArray(result.tags) ? result.tags : [];
      title = result.title || title;
      titleKey = result.titleKey || titleKey;
      pages = result.pages || [];
      livePreview = Boolean(result.live);
      pageAspectRatios = Array(pages.length).fill(0);
      const requestedPageValue = params.get('page') || '';
      const requestedPage = Number(requestedPageValue);
      if (requestedPageValue === 'last') {
        index = Math.max(0, pages.length - 1);
      } else if (requestedPage > 0) {
        index = Math.min(requestedPage - 1, Math.max(0, pages.length - 1));
      } else {
        const progressQuery = new URLSearchParams({ connector, mangaId });
        const progressResponse = await fetch(`/api/reader/progress?${progressQuery}`);
        if (!progressResponse.ok) throw new Error(`Reading progress request failed (${progressResponse.status})`);
        const progressResult = await progressResponse.json();
        const saved = progressResult.progress;
        const matchesChapter = saved && ((chapterId && saved.chapterId === chapterId)
          || (titleKey && saved.titleKey === titleKey)
          || (result.titleKey && saved.titleKey === result.titleKey));
        if (matchesChapter && Number(saved.page) > 0) {
          index = Math.min(Number(saved.page) - 1, Math.max(0, pages.length - 1));
        }
      }
      await inspectActiveSpread(index);
      lastQueuedPageNumber = index + 1;
      const progress = await persistReadingProgress(index + 1, 'started');
      completionSaved = progress?.status === 'read';
      requestAnimationFrame(checkLastPageReached);
    } catch (cause) {
      error = cause.message || String(cause);
    } finally {
      loading = false;
      await tick();
      if (resolvedLayout === 'scroll' && index > 0) {
        const targetImage = document.querySelector(`.readerStack .readerImage[data-page-index="${index}"]`);
        targetImage?.scrollIntoView({ block: 'start', behavior: 'auto' });
        await waitForRenderedReaderPage(index);
        await tick();
        targetImage?.scrollIntoView({ block: 'start', behavior: 'auto' });
      }
      requestAnimationFrame(checkLastPageReached);
    }
  }

  function imageURL(page) {
    if (livePreview && page.url) return page.url;
    const query = new URLSearchParams({ connector, mangaId, titleKey, index: String(page.index) });
    return `/api/reader/page?${query}`;
  }

  function pageDisplayIndex(page) {
    return Number.isInteger(page?.pageIndex) ? page.pageIndex : page.index;
  }

  async function loadChapterNeighbors() {
    if (!connector || !mangaId) return;
    try {
      const query = new URLSearchParams({ connector, mangaId });
      const response = await fetch(`/api/manga/chapters?${query}`);
      if (!response.ok) return;
      const result = await response.json();
      const chapters = result.chapters || [];
      const neighbors = chapterNeighborsDescending(chapters, chapterId, titleKey);
      previousChapter = neighbors.previousChapter;
      nextChapter = neighbors.nextChapter;
      chapterPosition = chapterPositionDescending(chapters, chapterId, titleKey);
    } catch {
      // The chapter remains readable even if the source list is temporarily unavailable.
    }
  }

  function chapterURL(chapter, page = 0) {
    const query = new URLSearchParams({ connector, mangaId });
    if (chapter.downloaded && chapter.titleKey) query.set('titleKey', chapter.titleKey);
    else if (chapter.id) query.set('chapterId', chapter.id);
    if (page === 'last') query.set('page', 'last');
    else if (Number.isInteger(page) && page > 0) query.set('page', String(page));
    return `/reader.html?${query}`;
  }

  async function step(delta) {
    if (pageNavigationLoading) return;
    const previousIndex = index;
    const currentGroup = readerPageGroup(pageGroups, index);
    const currentUsesScroll = resolvedLayout === 'scroll';
    let target = nextReaderPageGroup(pageGroups, index, delta);
    if (target < 0 || target >= pages.length) return;
    if (target === index) {
      const boundary = readerChapterBoundaryTarget({ previousChapter, nextChapter }, delta);
      if (!boundary) return;
      pageNavigationLoading = true;
      pageError = '';
      try {
        clearTimeout(pageProgressTimer);
        await progressSaveChain.catch(() => null);
        const finalPage = delta > 0;
        const progressPage = finalPage ? pages.length : index + 1;
        if (finalPage ? !completionSaved : progressPage !== lastSavedPageNumber) {
          const progress = await persistReadingProgress(progressPage, finalPage ? 'read' : 'started');
          if (!progress) throw new Error(progressError || 'Could not save the current reading position.');
          if (finalPage) completionSaved = progress.status === 'read';
        }
        lastQueuedPageNumber = progressPage;
        window.location.assign(chapterURL(boundary.chapter, boundary.page));
      } catch (cause) {
        pageError = cause.message || String(cause);
      } finally {
        pageNavigationLoading = false;
      }
      return;
    }
    let targetUsesScroll = false;
    pageNavigationLoading = true;
    pageError = '';
    try {
      await Promise.all([inspectPageAspect(target), inspectPageAspect(target + 1)]);
      const preparedGroups = readerPageGroups(layout, pageAspectRatios, viewportWidth, viewportHeight, mangaTags);
      target = nextReaderPageGroup(preparedGroups, index, delta);
      const targetGroup = readerPageGroup(preparedGroups, target);
      if (target < 0 || target >= pages.length || target === index || !targetGroup.length) return;
      await Promise.all(targetGroup.map(preloadReaderPage));
      targetUsesScroll = resolveReaderLayout(
        layout,
        pageAspectRatios[target] || 0,
        viewportWidth,
        viewportHeight,
        pageAspectRatios[target + 1] || 0,
        mangaTags,
      ) === 'scroll';
      if (targetUsesScroll) {
        scrollTrackingSuspended = true;
        index = target;
        await Promise.all(targetGroup.map(waitForRenderedReaderPage));
        await waitForReaderPaint();
        await tick();
        await inspectActiveSpread(index);
        await tick();
        const targetImage = document.querySelector(`.readerStack .readerImage[data-page-index="${index}"]`);
        targetImage?.scrollIntoView({ block: 'start', behavior: 'auto' });
        await waitForRenderedReaderPage(index);
        await waitForReaderPaint();
        targetImage?.scrollIntoView({ block: 'start', behavior: 'auto' });
        await waitForReaderPaint();
      } else if (currentUsesScroll || !waitForAnimation) {
        index = target;
        await Promise.all(targetGroup.map(waitForRenderedReaderPage));
        await waitForReaderPaint();
        inspectActiveSpread(index);
      } else {
        const targetSide = (delta > 0) === isRightToLeft ? 'left' : 'right';
        const currentPanel = { role: 'current', pages: orderedPanelPages(currentGroup) };
        const incomingPanel = { role: 'incoming', pages: orderedPanelPages(targetGroup) };
        const panels = targetSide === 'left' ? [incomingPanel, currentPanel] : [currentPanel, incomingPanel];
        pageTransition = { targetSide, panels, playing: false };
        await tick();
        await waitForSwipeImages();
        pageTransition = { ...pageTransition, playing: true };
        await tick();
        await waitForSwipeTrack();
        index = target;
        pageTransition = null;
        await tick();
        inspectActiveSpread(index);
      }
      pagePreloads.clear();
      saveCurrentPageImmediately();
      requestAnimationFrame(checkLastPageReached);
    } catch (cause) {
      index = previousIndex;
      pageTransition = null;
      pageError = cause.message || String(cause);
    } finally {
      pageTransition = null;
      if (targetUsesScroll) {
        scrollTrackingSuspended = false;
      }
      pageNavigationLoading = false;
    }
  }

  function orderedPanelPages(group) {
    const indices = isRightToLeft ? [...group].reverse() : group;
    return indices.map((pageIndex) => pages[pageIndex]).filter(Boolean);
  }

  async function waitForSwipeImages() {
    const images = [...document.querySelectorAll('.readerSwipeImage')];
    await Promise.all(images.map(async (image) => {
      if (!image.hasAttribute('src')) {
        await new Promise((resolve, reject) => {
          const observer = new MutationObserver(() => {
            if (!image.hasAttribute('src')) return;
            clearTimeout(timeout);
            observer.disconnect();
            resolve();
          });
          const timeout = setTimeout(() => {
            observer.disconnect();
            reject(new Error(`Page ${Number(image.dataset.pageIndex) + 1} did not receive an image source.`));
          }, 10000);
          observer.observe(image, { attributes: true, attributeFilter: ['src'] });
        });
      }
      if (!image.complete) {
        await new Promise((resolve, reject) => {
          image.addEventListener('load', resolve, { once: true });
          image.addEventListener('error', () => reject(new Error(`Could not render spread page ${Number(image.dataset.pageIndex) + 1}.`)), { once: true });
        });
      }
      if (image.naturalWidth <= 0) throw new Error(`Could not render spread page ${Number(image.dataset.pageIndex) + 1}.`);
      if (typeof image.decode === 'function') await image.decode();
    }));
  }

  async function waitForSwipeTrack() {
    const track = document.querySelector('.readerSwipeTrack');
    if (!track?.getAnimations) return;
    const animations = track.getAnimations();
    if (!animations.length) return;
    await Promise.all(animations.map((animation) => animation.finished.catch(() => undefined)));
  }

  function scrollReaderView(direction) {
    const targets = [
      document.querySelector('.readerStack'),
      document.querySelector('.readerStage'),
      document.scrollingElement,
    ].filter(Boolean);
    const target = targets.find((element) => {
      const maxScroll = Math.max(0, element.scrollHeight - element.clientHeight);
      return maxScroll > 1 && (direction > 0 ? element.scrollTop < maxScroll - 1 : element.scrollTop > 1);
    });
    if (!target) return false;
    const amount = Math.max(1, Math.floor(target.clientHeight * 0.85)) * direction;
    if (target === document.scrollingElement) window.scrollBy({ top: amount, behavior: 'auto' });
    else target.scrollBy({ top: amount, behavior: 'auto' });
    return true;
  }

  function onKey(event) {
    if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
    const control = event.target instanceof HTMLElement
      ? event.target.closest('input, textarea, select, [contenteditable="true"]')
      : null;
    const autoNextControl = control?.matches('input[type="checkbox"][aria-label="Auto next page"]') === true;
    if (event.key.toLowerCase() === 'a' && (!control || autoNextControl)) {
      event.preventDefault();
      toggleAutoNext();
      return;
    }
    if (control && !autoNextControl) return;
    if (event.key === 'PageDown') {
      if (scrollReaderView(1)) event.preventDefault();
      else {
        event.preventDefault();
        step(1);
      }
      return;
    }
    if (event.key === 'PageUp') {
      if (scrollReaderView(-1)) event.preventDefault();
      else {
        event.preventDefault();
        step(-1);
      }
      return;
    }
    if (isRightToLeft ? event.key === 'ArrowLeft' : event.key === 'ArrowRight') {
      event.preventDefault();
      step(1);
    }
    if (isRightToLeft ? event.key === 'ArrowRight' : event.key === 'ArrowLeft') {
      event.preventDefault();
      step(-1);
    }
  }

  $: activePage = pages[index];
  $: pageGroups = readerPageGroups(layout, pageAspectRatios, viewportWidth, viewportHeight, mangaTags);
  $: activeGroup = readerPageGroup(pageGroups, index);
  $: activePageLayout = resolveReaderLayout(layout, pageAspectRatios[index] || 0, viewportWidth, viewportHeight, pageAspectRatios[index + 1] || 0, mangaTags);
  $: isScroll = activePageLayout === 'scroll';
  $: isDouble = !isScroll && activeGroup.length === 2;
  $: fitSolo = !isScroll && !isDouble && ['auto', 'double-ltr', 'double-rtl'].includes(layout);
  $: isRightToLeft = layout === 'auto' || layout === 'double-rtl';
  $: resolvedLayout = isScroll ? 'scroll' : isDouble ? (isRightToLeft ? 'double-rtl' : 'double-ltr') : 'single';
  $: spreadPages = isDouble
    ? (isRightToLeft ? [...activeGroup].reverse() : activeGroup).map((pageIndex) => pages[pageIndex]).filter(Boolean)
    : [activePage].filter(Boolean);
  $: visiblePageEnd = activeGroup.length ? activeGroup[activeGroup.length - 1] + 1 : Math.min(index + 1, pages.length);
  $: previousPageIndex = nextReaderPageGroup(pageGroups, index, -1);
  $: nextPageIndex = nextReaderPageGroup(pageGroups, index, 1);
  $: displayTitle = readerHeading(mangaTitle, title);
  $: fullDisplayTitle = mangaTitle ? `${mangaTitle} | ${title}` : title;
  $: scheduleAutoNext(autoNextEnabled, autoNextDelayMs, loading, pageNavigationLoading, error, pages.length);
  onMount(() => {
    const preferences = loadReaderPreferences(window.localStorage);
    pageWidth = preferences.pageWidth;
    pageGap = preferences.pageGap;
    layout = preferences.layout;
    waitForAnimation = preferences.waitForAnimation;
    autoNextEnabled = preferences.autoNextEnabled;
    autoNextDelayMs = preferences.autoNextDelayMs;
    window.addEventListener('keydown', onKey);
    window.addEventListener('resize', updateViewport);
    window.addEventListener('scroll', handleReaderScroll, { passive: true });
    window.addEventListener('pagehide', flushCurrentPageProgress);
    load().then(loadChapterNeighbors);
    return () => {
      window.removeEventListener('keydown', onKey);
      window.removeEventListener('resize', updateViewport);
      window.removeEventListener('scroll', handleReaderScroll);
      window.removeEventListener('pagehide', flushCurrentPageProgress);
      clearTimeout(pageProgressTimer);
      clearTimeout(autoNextTimer);
    };
  });
</script>

<svelte:head>
  <title>HakuNeko Go · {displayTitle}</title>
</svelte:head>

<main class:readerFitSpread={isDouble} class:readerFitSolo={fitSolo} class="readerShell">
  <header class="readerToolbar">
    <div class="readerToolbarPrimary">
      <a class="quietButton actionLink" href={`/manga.html?${new URLSearchParams({ connector, mangaId })}`}>← Chapters</a>
      <div class="readerTitle"><strong title={fullDisplayTitle}>{displayTitle}</strong></div>
      <div class="readerControls readerChapterControls">
        {#if isRightToLeft}
          <button class="quietButton" on:click={() => window.location.assign(chapterURL(nextChapter, 1))} disabled={!nextChapter}>Next chapter</button>
          {#if chapterPosition}<span class="readerChapterPosition" aria-label={`Chapter ${chapterPosition.position} of ${chapterPosition.total}`} title={`Chapter ${chapterPosition.position} of ${chapterPosition.total}`}>{chapterPosition.position}/{chapterPosition.total}</span>{/if}
          <button class="quietButton" on:click={() => window.location.assign(chapterURL(previousChapter, 'last'))} disabled={!previousChapter}>Previous chapter</button>
        {:else}
          <button class="quietButton" on:click={() => window.location.assign(chapterURL(previousChapter, 'last'))} disabled={!previousChapter}>Previous chapter</button>
          {#if chapterPosition}<span class="readerChapterPosition" aria-label={`Chapter ${chapterPosition.position} of ${chapterPosition.total}`} title={`Chapter ${chapterPosition.position} of ${chapterPosition.total}`}>{chapterPosition.position}/{chapterPosition.total}</span>{/if}
          <button class="quietButton" on:click={() => window.location.assign(chapterURL(nextChapter, 1))} disabled={!nextChapter}>Next chapter</button>
        {/if}
      </div>
    </div>
    <div class="readerToolbarSecondary">
      <div class="readerControls readerPageControls">
        {#if isRightToLeft}
          <button class="quietButton" on:click={() => step(1)} disabled={pageNavigationLoading || (nextPageIndex === index && !nextChapter)}>Next page</button>
          <button class="quietButton" on:click={() => step(-1)} disabled={pageNavigationLoading || (previousPageIndex === index && !previousChapter)}>Previous page</button>
        {:else}
          <button class="quietButton" on:click={() => step(-1)} disabled={pageNavigationLoading || (previousPageIndex === index && !previousChapter)}>Previous page</button>
          <button class="quietButton" on:click={() => step(1)} disabled={pageNavigationLoading || (nextPageIndex === index && !nextChapter)}>Next page</button>
        {/if}
        <span class="readerPagePosition">{pages.length ? `${isDouble && visiblePageEnd - activeGroup[0] > 1 ? `Pages ${activeGroup[0] + 1}–${visiblePageEnd}` : `Page ${activeGroup[0] + 1}`} of ${pages.length}${livePreview ? ' · live preview' : ''}` : 'Downloaded CBZ'}</span>
        <button class="quietButton" aria-label="Decrease page size" on:click={() => adjustPageWidth(-10)}>−</button>
        <span class="readerControlValue">{pageWidth}%</span>
        <button class="quietButton" aria-label="Increase page size" on:click={() => adjustPageWidth(10)}>+</button>
        <button class="quietButton" aria-label="Decrease page spacing" on:click={() => adjustPageGap(-4)}>Gap −</button>
        <span class="readerControlValue" aria-label="Page spacing">Gap {pageGap}px</span>
        <button class="quietButton" aria-label="Increase page spacing" on:click={() => adjustPageGap(4)}>Gap +</button>
        <label class="readerLayoutControl">Layout
          <select aria-label="Reader page layout" value={layout} on:change={setLayout} disabled={pageNavigationLoading}>
            <option value="auto">Automatic</option>
            <option value="single">Single page</option>
            <option value="double-ltr">Double page · left to right</option>
            <option value="double-rtl">Double page · right to left</option>
            <option value="scroll">Continuous scroll</option>
          </select>
        </label>
        <label class="readerAnimationControl"><input type="checkbox" aria-label="Auto next page" checked={autoNextEnabled} on:change={setAutoNextEnabled} /> Auto next page</label>
        <label class="readerAutoNextDelay">Delay
          <input type="number" aria-label="Auto-next delay in milliseconds" min="0" max="5000" step="100" value={autoNextDelayMs} on:change={setAutoNextDelay} />
          <span>ms</span>
        </label>
        <label class="readerAnimationControl"><input type="checkbox" aria-label="Wait for swipe animation" checked={waitForAnimation} on:change={setWaitForAnimation} /> Wait animation</label>
        {#if pageNavigationLoading}<span class="readerPageLoading" role="status" aria-live="polite"><span class="readerPageLoadingSpinner" aria-hidden="true"></span>Loading page…</span>{/if}
      </div>
    </div>
  </header>

  {#if error}
    <div class="alert error readerAlert">{error}</div>
  {:else if progressError}
    <div class="alert error readerAlert">Reading progress could not be saved: {progressError}</div>
  {/if}
  {#if pageError}<div class="alert error readerAlert">{pageError}</div>{/if}
  {#if !error}
    {#if loading}
      <div class="readerEmpty">Opening chapter…</div>
    {:else if activePage}
      {#if resolvedLayout === 'scroll'}
        <section class="readerStack" aria-label="Manga pages" style={`--reader-width:${pageWidth}%;--reader-gap:${pageGap}px`}>
          {#each pages as page, pageIndex}
            <img class="readerImage" data-page-index={pageIndex} style={`aspect-ratio:${pageAspectRatios[pageIndex] > 0 ? 1 / pageAspectRatios[pageIndex] : 'auto'}`} src={imageURL(page)} alt={`${title}, page ${pageIndex + 1}`} loading="lazy" on:load={(event) => handlePageLoad(pageIndex, event)} on:error={reportPageError} />
          {/each}
        </section>
      {:else}
        <section class:readerSpread={isDouble} class="readerStage" aria-label={isDouble ? 'Manga page spread' : 'Manga page'} style={`--reader-width:${pageWidth}%;--reader-gap:${pageGap}px;--reader-aspect:${pageAspectRatios[pageDisplayIndex(activePage)] || 1}`}>
          {#if pageTransition}
            <div class="readerSwipeViewport" data-target-side={pageTransition.targetSide} aria-hidden="true">
              <div class:readerSwipeTrackStartLeft={pageTransition.targetSide === 'left' && !pageTransition.playing} class:readerSwipeTrackRevealLeft={pageTransition.targetSide === 'left' && pageTransition.playing} class:readerSwipeTrackRevealRight={pageTransition.targetSide === 'right' && pageTransition.playing} class="readerSwipeTrack">
                {#each pageTransition.panels as panel (panel.role)}
                  <div class:readerSwipePanelSpread={panel.pages.length === 2} class:readerSwipePanelFitSolo={panel.pages.length === 1 && ['auto', 'double-ltr', 'double-rtl'].includes(layout)} class="readerSwipePanel" data-transition-role={panel.role}>
                    {#each panel.pages as page (page.index)}
                      <img class="readerSwipeImage" data-page-index={pageDisplayIndex(page)} style={`--reader-aspect:${pageAspectRatios[pageDisplayIndex(page)] || 1}`} src={imageURL(page)} alt="" />
                    {/each}
                  </div>
                {/each}
              </div>
            </div>
          {/if}
          {#each spreadPages as page (page.index)}
            <img class="readerImage" data-page-index={pageDisplayIndex(page)} src={imageURL(page)} alt={`${title}, page ${pageDisplayIndex(page) + 1}`} on:load={(event) => handlePageLoad(pageDisplayIndex(page), event)} on:error={reportPageError} />
          {/each}
        </section>
      {/if}
    {:else}
      <div class="readerEmpty">This chapter has no readable pages.</div>
    {/if}
  {/if}
</main>
