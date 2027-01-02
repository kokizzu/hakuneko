import { createHash } from 'node:crypto';

const base = process.env.HAKUNEKO_BASE_URL || 'http://127.0.0.1:4077';
const connectorProbe = {
  connector: (process.env.HAKUNEKO_READER_CONNECTOR || '').trim(),
  mangaId: (process.env.HAKUNEKO_READER_MANGA_ID || '').trim(),
  chapterId: (process.env.HAKUNEKO_READER_CHAPTER_ID || '').trim(),
};
const readerPageIndexText = (process.env.HAKUNEKO_READER_PAGE_INDEX || '0').trim();
const readerPageIndex = Number(readerPageIndexText);
const compareLocalArchive = process.env.HAKUNEKO_READER_COMPARE_LOCAL === '1';
const galleryIDs = connectorProbe.connector ? [] : ['100602', '100079', '102110', '140791'];
if (connectorProbe.connector && (!connectorProbe.mangaId || !connectorProbe.chapterId)) {
  throw new Error('connector reader probe requires HAKUNEKO_READER_MANGA_ID and HAKUNEKO_READER_CHAPTER_ID');
}
if (!Number.isSafeInteger(readerPageIndex) || readerPageIndex < 0) {
  throw new Error('reader page index must be a nonnegative integer');
}
if (compareLocalArchive && !connectorProbe.connector) {
  throw new Error('local archive comparison requires a connector reader probe');
}

async function get(path) {
  return fetch(new URL(path, base), { signal: AbortSignal.timeout(45000) });
}

const results = [];
for (const galleryID of galleryIDs) {
  const mangaId = `https://nhentai.net/g/${galleryID}/`;
  const query = new URLSearchParams({ connector: 'nhentai', mangaId, titleKey: 'oneshot' });
  const reader = await get(`/reader.html?${query}`);
  if (!reader.ok || !reader.headers.get('content-type')?.includes('text/html')) {
    throw new Error(`gallery ${galleryID}: reader page returned HTTP ${reader.status}`);
  }
  await reader.body?.cancel();

  const progressResponse = await get(`/api/reader/progress?${new URLSearchParams({ connector: 'nhentai', mangaId })}`);
  if (!progressResponse.ok) {
    throw new Error(`gallery ${galleryID}: reading progress returned HTTP ${progressResponse.status}`);
  }
  const progressResult = await progressResponse.json();
  if (progressResult.progress && !Number.isInteger(progressResult.progress.page)) {
    throw new Error(`gallery ${galleryID}: reading progress has no numeric page`);
  }

  const pagesResponse = await get(`/api/reader/pages?${query}`);
  if (!pagesResponse.ok) {
    const body = await pagesResponse.json().catch(() => ({}));
    throw new Error(`gallery ${galleryID}: reader pages returned HTTP ${pagesResponse.status}: ${body.message || 'unknown error'}`);
  }
  const result = await pagesResponse.json();
  if (result.title !== 'Oneshot' || !/^oneshot lang /.test(result.titleKey || '') || !result.pages?.length) {
    throw new Error(`gallery ${galleryID}: unexpected reader data (${result.title || 'no title'}, ${result.pages?.length || 0} pages)`);
  }

  const pageQuery = new URLSearchParams({ ...Object.fromEntries(query), index: String(result.pages[0].index) });
  const image = await get(`/api/reader/page?${pageQuery}`);
  if (!image.ok || !image.headers.get('content-type')?.startsWith('image/')) {
    throw new Error(`gallery ${galleryID}: first page returned HTTP ${image.status} (${image.headers.get('content-type') || 'no content type'})`);
  }
  await image.body?.cancel();
  results.push({ galleryID, title: result.title, pages: result.pages.length, firstPage: image.status });
}

if (connectorProbe.connector) {
  const query = new URLSearchParams(connectorProbe);
  const pagesResponse = await get(`/api/reader/pages?${query}`);
  const result = await pagesResponse.json().catch(() => ({}));
  if (!pagesResponse.ok) {
    throw new Error(`${connectorProbe.connector}: reader pages returned HTTP ${pagesResponse.status}: ${result.message || 'unknown error'}`);
  }
  if (!Array.isArray(result.pages) || !result.pages.length) {
    throw new Error(`${connectorProbe.connector}: ${connectorProbe.chapterId} returned no reader pages`);
  }
  const selectedPage = result.pages.find((item) => Number(item.pageIndex ?? item.index) === readerPageIndex);
  if (!selectedPage) {
    throw new Error(`${connectorProbe.connector}: ${connectorProbe.chapterId} has no page index ${readerPageIndex}`);
  }
  const pageQuery = new URLSearchParams({ ...connectorProbe, index: String(selectedPage.index ?? selectedPage.pageIndex) });
  const pageResponse = await get(`/api/reader/preview-page?${pageQuery}`);
  if (!pageResponse.ok || !pageResponse.headers.get('content-type')?.startsWith('image/')) {
    throw new Error(`${connectorProbe.connector}: live page ${readerPageIndex} returned HTTP ${pageResponse.status} (${pageResponse.headers.get('content-type') || 'no content type'})`);
  }
  const sourceBytes = Buffer.from(await pageResponse.arrayBuffer());
  const sourceHash = createHash('sha256').update(sourceBytes).digest('hex');
  const sample = {
    index: readerPageIndex,
    status: pageResponse.status,
    contentType: pageResponse.headers.get('content-type') || '',
    bytes: sourceBytes.byteLength,
    sha256: sourceHash,
  };
  if (compareLocalArchive) {
    if (!result.titleKey) throw new Error(`${connectorProbe.connector}: live chapter response has no titleKey for archive comparison`);
    const archiveQuery = new URLSearchParams({
      connector: connectorProbe.connector,
      mangaId: connectorProbe.mangaId,
      titleKey: result.titleKey,
      index: String(selectedPage.index ?? selectedPage.pageIndex),
    });
    const archiveResponse = await get(`/api/reader/page?${archiveQuery}`);
    if (!archiveResponse.ok || !archiveResponse.headers.get('content-type')?.startsWith('image/')) {
      throw new Error(`${connectorProbe.connector}: local archive page ${readerPageIndex} returned HTTP ${archiveResponse.status} (${archiveResponse.headers.get('content-type') || 'no content type'})`);
    }
    const archiveBytes = Buffer.from(await archiveResponse.arrayBuffer());
    const archiveHash = createHash('sha256').update(archiveBytes).digest('hex');
    sample.localArchive = {
      status: archiveResponse.status,
      contentType: archiveResponse.headers.get('content-type') || '',
      bytes: archiveBytes.byteLength,
      sha256: archiveHash,
    };
    sample.byteIdentical = sourceHash === archiveHash;
  }
  results.push({ connector: connectorProbe.connector, mangaId: connectorProbe.mangaId, chapterId: connectorProbe.chapterId, title: result.title, pages: result.pages.length, sample });
}

console.log(JSON.stringify({ base, verified: results }, null, 2));
