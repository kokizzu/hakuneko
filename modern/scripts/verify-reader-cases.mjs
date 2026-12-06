const base = process.env.HAKUNEKO_BASE_URL || 'http://127.0.0.1:4077';
const galleryIDs = ['100602', '100079', '102110', '140791'];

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

console.log(JSON.stringify({ base, verified: results }, null, 2));
