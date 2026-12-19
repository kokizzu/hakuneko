import { readFile, writeFile } from 'node:fs/promises';
import { pathToFileURL } from 'node:url';

const address = process.env.HAKUNEKO_ADDR ?? '127.0.0.1:4077';
const baseURL = `http://${address}`;
const errorThreshold = 100;
const mynoghraTitleKey = 'apocalypse bringer mynoghra';
const mynoghraIsekaiScanIDs = new Set([
  '/manga/isekai-apocalypse-mynoghra-the-conquest-of-the-world-starts-with-the-civilization-of-ruin-manga/',
  'https://isekaiscan.to/manga/mynoghra-the-apocalypsis-world-conquest-by-civilization-of-ruin/',
]);
const mynoghraEnglishTitles = new Set([
  'isekai apocalypse mynoghra the conquest of the world starts with the civilization of ruin',
]);

export function normalizeMangaTitle(value) {
  return String(value ?? '')
    .normalize('NFKC')
    .toLocaleLowerCase('en')
    .replace(/['’‘]/gu, '')
    .replace(/[^\p{L}\p{N}]+/gu, ' ')
    .trim()
    .replace(/\s+/g, ' ');
}

function expandBookmarkSources(bookmarks) {
  const sources = [];
  for (const bookmark of bookmarks ?? []) {
    const groupedSources = Array.isArray(bookmark.sources) && bookmark.sources.length > 0
      ? bookmark.sources
      : [bookmark];
    for (const source of groupedSources) {
      const rawDownloadedChapters = source.downloadedChapters
        ?? (groupedSources.length === 1 ? bookmark.downloadedChapters : undefined);
      sources.push({
        ...bookmark,
        connector: source.connector ?? bookmark.connector,
        mangaId: source.mangaId ?? bookmark.mangaId,
        title: source.sourceTitle ?? source.title ?? bookmark.title,
        downloadedChapters: rawDownloadedChapters,
        downloadStateKnown: rawDownloadedChapters !== undefined
          && rawDownloadedChapters !== null
          && Number.isFinite(Number(rawDownloadedChapters)),
      });
    }
  }
  return sources;
}

function normalizeBookmarkTitle(bookmark) {
  let title = String(bookmark?.title ?? '');
  const connector = String(bookmark?.connector ?? '').trim().toLowerCase();
  const mangaId = String(bookmark?.mangaId ?? '');
  if (connector === 'isekaiscan' && mynoghraIsekaiScanIDs.has(mangaId)) return mynoghraTitleKey;
  if (connector === 'mangadex' && /\/title\/49384(?:\/|$)/u.test(mangaId)) return mynoghraTitleKey;
  if (['mangahere', 'mangakatana'].includes(connector) && mynoghraEnglishTitles.has(normalizeMangaTitle(title))) {
    return mynoghraTitleKey;
  }
  if (connector === 'asurascans') {
    title = title.replace(/^\d{10}\s+/, '');
  }
  if (connector === 'mangadex' && /\/manga\/26408\/?$/u.test(String(bookmark?.mangaId ?? ''))) {
    title = 'Gofun Go no Sekai';
  }
  if (connector === 'mangadex' && /\/manga\/46310\/?$/u.test(String(bookmark?.mangaId ?? ''))) {
    title = 'Are You Really Getting Married?';
  }
  if (connector === 'komiku') title = title.replace(/^komik\s+/i, '');
  const normalized = normalizeMangaTitle(title);
  const aliases = {
    'it shows on your face ichijou san': 'ichijou san wa kao ni deyasui',
    '30 years since the prologue': '30 years have passed since the prologue',
    'capture the golem to escape clutches of poverty': 'capture the golem and escape poverty',
    'pick me up infinite gacha': 'pick me up',
    'the return of the disaster class hero': 'return of the disaster class hero',
    '6 sai no kenja wa hikage no michi wo ayumitai': '6 sai no kenja wa hikage no michi o ayumitai',
    'i want you to make a disgusted face and show me your underwear i want to see your underwear': 'i want you to show me your panties with a disgusted face',
    'im working at the church as a priest but i want to be cut some slack from the mutilated bodies of the heroes that keep getting sent to me': 'im working at the church as a priest but i want to be cut some slack from the mutilated bodies of the heroes that keep getting sent to him',
    'kill the hero official': 'kill the hero',
    'kimi shi ni tamafu koto nakare': 'kimi shi ni tamou koto nakare',
    'meikyuu metro mezametara saikyoushoku datta node shima risu wo tsurete shinsekai wo aruku': 'meikyuu metro mezametara saikyoushoku datta node shima risu o tsurete shinsekai o aruku',
    'my s rank party fired me for being a curse artificer i can only make cursed items but they re class': 'my s rank party fired me for being a cursificer i can only make cursed items but theyre artifact class',
    'otome game no heroine de saikyou survival': 'otome game no heroine de saikyou survival comic',
    'sekai saikyou no majo hajimemashita watashidake kouryaku saito wo mireru sekai de jiyuu ni ikimasu': 'sekai saikyou no majo hajimemashita',
    'shachiku succubus no hanashi fan colored': 'shachiku succubus no hanashi',
    'shangri la frontier kusoge hunter kamige ni idoman to su': 'shangri la frontier',
    'solo bug player': 'bug player',
    'tsuihou sareru tabi ni skill o te ni ireta ore ga 100 no isekai de 2 shuume musou': 'skill wo te ni ireta ore ga 100 no isekai de 2 shuume musou',
    'the witch and the knight will survive': 'witch and knight survive',
    'villainess level 99': 'villainess level 99 i may be the hidden boss but im not the demon lord',
    'watashi ga toriko ni natte yaru': 'ikumo taisuke watashi ga toriko ni natte yaru i became a sex slave english doujins com',
    'weakest occupation blacksmith': 'the weakest occupation blacksmith but its actually the strongest',
  };
  return aliases[normalized] ?? normalized;
}

export function buildFaultyConnectorPlan({ outcomes, bookmarks, minErrors = errorThreshold }) {
  const totals = new Map();
  for (const outcome of outcomes ?? []) {
    const connector = String(outcome.connector ?? '').trim().toLowerCase();
    if (!connector) continue;
    const total = totals.get(connector) ?? { connector, errors: 0, successes: 0 };
    if (outcome.outcome === 'error') total.errors += Number(outcome.count) || 0;
    if (outcome.outcome === 'ok') total.successes += Number(outcome.count) || 0;
    totals.set(connector, total);
  }

  const faultyConnectors = [...totals.values()]
    .filter((connector) => connector.errors > minErrors && connector.successes === 0)
    .sort((left, right) => right.errors - left.errors || left.connector.localeCompare(right.connector));
  const faultyIDs = new Set(faultyConnectors.map(({ connector }) => connector));
  const sourceBookmarks = expandBookmarkSources(bookmarks);
  const byTitle = new Map();
  for (const bookmark of sourceBookmarks) {
    const key = normalizeBookmarkTitle(bookmark);
    if (!key) continue;
    const matches = byTitle.get(key) ?? [];
    matches.push(bookmark);
    byTitle.set(key, matches);
  }

  const removeCandidates = [];
  const findAlternates = [];
  const keepDownloaded = [];
  const reviewRequired = [];
  for (const bookmark of sourceBookmarks) {
    const connector = String(bookmark.connector ?? '').trim().toLowerCase();
    if (!faultyIDs.has(connector)) continue;
    const base = { connector, mangaId: bookmark.mangaId, title: bookmark.title };
    const titleKey = normalizeBookmarkTitle(bookmark);
    const alternateSources = (byTitle.get(titleKey) ?? [])
      .filter((alternate) => String(alternate.connector ?? '').trim().toLowerCase() !== connector)
      .map((alternate) => ({
        connector: alternate.connector,
        mangaId: alternate.mangaId,
        title: alternate.title,
        downloadedChapters: Number(alternate.downloadedChapters) || 0,
      }))
      .sort((left, right) => right.downloadedChapters - left.downloadedChapters || left.connector.localeCompare(right.connector) || left.mangaId.localeCompare(right.mangaId));
    if (!bookmark.downloadStateKnown) {
      reviewRequired.push({ ...base, reason: 'source-level downloaded chapter count is unavailable', alternateSources });
      continue;
    }
    const downloadedChapters = Number(bookmark.downloadedChapters) || 0;
    if (downloadedChapters > 0) {
      keepDownloaded.push({ ...base, downloadedChapters, alternateSources });
      continue;
    }
    if (alternateSources.length > 0) removeCandidates.push({ ...base, alternateSources });
    else findAlternates.push(base);
  }

  const byTitleAndId = (left, right) => left.title.localeCompare(right.title) || left.connector.localeCompare(right.connector) || left.mangaId.localeCompare(right.mangaId);
  const removeDuplicates = [];
  for (const candidate of removeCandidates) {
    const verifiedAlternate = candidate.alternateSources.some((alternate) =>
      alternate.downloadedChapters > 0 || !faultyIDs.has(String(alternate.connector).trim().toLowerCase()));
    if (verifiedAlternate) removeDuplicates.push(candidate);
    else findAlternates.push({ connector: candidate.connector, mangaId: candidate.mangaId, title: candidate.title });
  }
  removeDuplicates.sort(byTitleAndId);
  findAlternates.sort(byTitleAndId);
  keepDownloaded.sort(byTitleAndId);
  reviewRequired.sort(byTitleAndId);
  return { errorThreshold: minErrors, sourceBookmarks: sourceBookmarks.length, faultyConnectors, removeDuplicates, findAlternates, keepDownloaded, reviewRequired };
}

async function getJSON(path) {
  const response = await fetch(`${baseURL}${path}`, { signal: AbortSignal.timeout(30000) });
  if (!response.ok) throw new Error(`HakuNeko returned HTTP ${response.status} from ${path}`);
  return response.json();
}

async function fetchSnapshot() {
  const status = await getJSON('/api/status');
  const first = await getJSON('/api/bookmarks?page=1&limit=500');
  const bookmarks = [...(first.items ?? [])];
  const total = Number(first.total) || 0;
  for (let page = 2; bookmarks.length < total; page++) {
    const result = await getJSON(`/api/bookmarks?page=${page}&limit=500`);
    if (!Array.isArray(result.items) || result.items.length === 0) {
      throw new Error(`Bookmark listing stopped at ${bookmarks.length} of ${total}`);
    }
    bookmarks.push(...result.items);
  }
  if (bookmarks.length !== total) throw new Error(`Bookmark count changed during audit (${bookmarks.length} of ${total})`);
  return { status, bookmarks };
}

async function createPlan(planPath) {
  const { status, bookmarks } = await fetchSnapshot();
  const plan = {
    schemaVersion: 1,
    baseURL,
    createdAt: new Date().toISOString(),
    ...buildFaultyConnectorPlan({ outcomes: status.connectorOutcomes, bookmarks }),
  };
  await writeFile(planPath, `${JSON.stringify(plan, null, 2)}\n`, { mode: 0o600 });
  console.log(JSON.stringify({ planPath, baseURL, canonicalTitles: bookmarks.length, sourceBookmarks: plan.sourceBookmarks, faultyConnectors: plan.faultyConnectors, removeDuplicates: plan.removeDuplicates, findAlternates: plan.findAlternates, keepDownloaded: plan.keepDownloaded, reviewRequired: plan.reviewRequired }, null, 2));
}

async function applyPlan(planPath) {
  const plan = JSON.parse(await readFile(planPath, 'utf8'));
  if (plan.schemaVersion !== 1 || plan.baseURL !== baseURL || !Array.isArray(plan.removeDuplicates)) {
    throw new Error('Faulty-connector plan is invalid or belongs to a different HakuNeko address');
  }
  const { status, bookmarks } = await fetchSnapshot();
  const fresh = buildFaultyConnectorPlan({ outcomes: status.connectorOutcomes, bookmarks });
  const candidates = new Map(fresh.removeDuplicates.map((item) => [`${item.connector}\0${item.mangaId}`, item]));
  const results = [];
  for (const planned of plan.removeDuplicates) {
    const key = `${String(planned.connector).toLowerCase()}\0${planned.mangaId}`;
    const current = candidates.get(key);
    if (!current || current.title !== planned.title) {
      results.push({ connector: planned.connector, mangaId: planned.mangaId, title: planned.title, removed: false, reason: 'no longer meets the faulty-empty-duplicate rule' });
      continue;
    }
    const faultyIDs = new Set(fresh.faultyConnectors.map(({ connector }) => connector));
    const alternate = current.alternateSources.find((source) =>
      source.downloadedChapters > 0 || !faultyIDs.has(String(source.connector).trim().toLowerCase()));
    if (!alternate) {
      results.push({ connector: current.connector, mangaId: current.mangaId, title: current.title, removed: false, reason: 'no working or previously downloaded alternate remains' });
      continue;
    }
    try {
      const preview = await getJSON(`/api/bookmarks/removal-preview?connector=${encodeURIComponent(current.connector)}&mangaId=${encodeURIComponent(current.mangaId)}`);
      if (preview.title !== current.title || !Array.isArray(preview.files) || preview.files.length !== 0) {
        results.push({ connector: current.connector, mangaId: current.mangaId, title: current.title, removed: false, reason: 'removal preview found a title mismatch or downloaded file' });
        continue;
      }
      const response = await fetch(`${baseURL}/api/bookmarks`, {
        method: 'DELETE',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({
          connector: current.connector,
          mangaId: current.mangaId,
          reason: `Removed empty duplicate from faulty connector (${fresh.faultyConnectors.find((item) => item.connector === current.connector)?.errors ?? 0} recorded errors and no successes); same title is bookmarked on ${alternate.connector}.`,
          expectedFiles: [],
        }),
        signal: AbortSignal.timeout(120000),
      });
      const body = await response.json().catch(() => ({}));
      if (!response.ok || body.deleted !== true) {
        results.push({ connector: current.connector, mangaId: current.mangaId, title: current.title, removed: false, reason: body.error ?? body.message ?? `HTTP ${response.status}` });
        continue;
      }
      results.push({ connector: current.connector, mangaId: current.mangaId, title: current.title, removed: true, alternate: alternate.connector, deletedChapters: body.deletedChapters ?? 0 });
    } catch (error) {
      results.push({ connector: current.connector, mangaId: current.mangaId, title: current.title, removed: false, reason: error instanceof Error ? error.message : String(error) });
    }
  }
  console.log(JSON.stringify({ planPath, baseURL, planned: plan.removeDuplicates.length, results }, null, 2));
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const mode = process.argv[2];
  const planPath = process.argv[3];
  if (!planPath) throw new Error('pass the private JSON plan path as the second argument');
  if (mode === 'plan') await createPlan(planPath);
  else if (mode === 'apply') await applyPlan(planPath);
  else throw new Error('mode must be plan or apply');
}
