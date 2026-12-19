import test from 'node:test';
import assert from 'node:assert/strict';
import { buildFaultyConnectorPlan, normalizeMangaTitle } from './faulty-connectors.mjs';

test('faulty connector requires more than 100 recorded errors and no successful checks', () => {
  const plan = buildFaultyConnectorPlan({
    outcomes: [
      { connector: 'dead', outcome: 'error', count: 101 },
      { connector: 'dead', outcome: 'ok', count: 0 },
      { connector: 'mixed', outcome: 'error', count: 800 },
      { connector: 'mixed', outcome: 'ok', count: 1 },
      { connector: 'small', outcome: 'error', count: 100 },
    ],
    bookmarks: [],
  });

  assert.deepEqual(plan.faultyConnectors, [{ connector: 'dead', errors: 101, successes: 0 }]);
});

test('only empty titles with a same-title bookmark on another connector are deletion candidates', () => {
  const plan = buildFaultyConnectorPlan({
    outcomes: [{ connector: 'dead', outcome: 'error', count: 150 }],
    bookmarks: [
      { connector: 'dead', mangaId: 'broken-1', title: 'The Great Story!', downloadedChapters: 0 },
      { connector: 'backup', mangaId: 'working-1', title: 'The Great Story', downloadedChapters: 12 },
      { connector: 'dead', mangaId: 'broken-2', title: 'Only Here', downloadedChapters: 0 },
      { connector: 'dead', mangaId: 'broken-3', title: 'Already downloaded', downloadedChapters: 1 },
    ],
  });

  assert.deepEqual(plan.removeDuplicates, [{
    connector: 'dead',
    mangaId: 'broken-1',
    title: 'The Great Story!',
    alternateSources: [{ connector: 'backup', mangaId: 'working-1', title: 'The Great Story', downloadedChapters: 12 }],
  }]);
  assert.deepEqual(plan.findAlternates, [{ connector: 'dead', mangaId: 'broken-2', title: 'Only Here' }]);
  assert.deepEqual(plan.keepDownloaded, [{ connector: 'dead', mangaId: 'broken-3', title: 'Already downloaded', downloadedChapters: 1, alternateSources: [] }]);
});

test('canonical bookmark groups inspect every source instead of only the primary connector', () => {
  const plan = buildFaultyConnectorPlan({
    outcomes: [{ connector: 'dead', outcome: 'error', count: 150 }],
    bookmarks: [{
      connector: 'working',
      mangaId: 'working-id',
      title: 'Shared Story',
      downloadedChapters: 3,
      sources: [
        { connector: 'working', mangaId: 'working-id', sourceTitle: 'Shared Story', downloadedChapters: 3, isPrimary: true },
        { connector: 'dead', mangaId: 'dead-id', sourceTitle: 'Shared Story', downloadedChapters: 0, isPrimary: false },
      ],
    }],
  });

  assert.deepEqual(plan.removeDuplicates, [{
    connector: 'dead',
    mangaId: 'dead-id',
    title: 'Shared Story',
    alternateSources: [{ connector: 'working', mangaId: 'working-id', title: 'Shared Story', downloadedChapters: 3 }],
  }]);
});

test('canonical groups with missing source-level usage fail closed for removals', () => {
  const plan = buildFaultyConnectorPlan({
    outcomes: [{ connector: 'dead', outcome: 'error', count: 150 }],
    bookmarks: [{
      connector: 'working',
      mangaId: 'working-id',
      title: 'Shared Story',
      downloadedChapters: 3,
      sources: [
        { connector: 'working', mangaId: 'working-id', sourceTitle: 'Shared Story', isPrimary: true },
        { connector: 'dead', mangaId: 'dead-id', sourceTitle: 'Shared Story', isPrimary: false },
      ],
    }],
  });

  assert.deepEqual(plan.removeDuplicates, []);
  assert.deepEqual(plan.reviewRequired, [{
    connector: 'dead',
    mangaId: 'dead-id',
    title: 'Shared Story',
    reason: 'source-level downloaded chapter count is unavailable',
    alternateSources: [{ connector: 'working', mangaId: 'working-id', title: 'Shared Story', downloadedChapters: 0 }],
  }]);
});

test('downloaded faulty titles report same-title alternatives without becoming deletion candidates', () => {
  const plan = buildFaultyConnectorPlan({
    outcomes: [{ connector: 'dead', outcome: 'error', count: 150 }],
    bookmarks: [
      { connector: 'dead', mangaId: 'broken', title: 'Shared Story', downloadedChapters: 3 },
      { connector: 'backup', mangaId: 'working', title: 'shared-story', downloadedChapters: 12 },
    ],
  });

  assert.deepEqual(plan.keepDownloaded, [{
    connector: 'dead',
    mangaId: 'broken',
    title: 'Shared Story',
    downloadedChapters: 3,
    alternateSources: [{ connector: 'backup', mangaId: 'working', title: 'shared-story', downloadedChapters: 12 }],
  }]);
  assert.deepEqual(plan.removeDuplicates, []);
});

test('deletion plans prefer an alternate with downloaded chapters', () => {
  const plan = buildFaultyConnectorPlan({
    outcomes: [{ connector: 'dead', outcome: 'error', count: 150 }],
    bookmarks: [
      { connector: 'dead', mangaId: 'broken', title: 'Shared Title', downloadedChapters: 0 },
      { connector: 'a-empty', mangaId: 'empty', title: 'Shared Title', downloadedChapters: 0 },
      { connector: 'z-downloaded', mangaId: 'downloaded', title: 'Shared Title', downloadedChapters: 12 },
    ],
  });

  assert.equal(plan.removeDuplicates[0].alternateSources[0].connector, 'z-downloaded');
});

test('title matching folds punctuation and case without merging different words', () => {
  assert.equal(normalizeMangaTitle('The Great Story!'), normalizeMangaTitle(' the   GREAT—Story '));
  assert.notEqual(normalizeMangaTitle('Story 2'), normalizeMangaTitle('Story 20'));
});

test('empty Asura titles with numeric legacy IDs match their alternate titles', () => {
  const plan = buildFaultyConnectorPlan({
    outcomes: [{ connector: 'asurascans', outcome: 'error', count: 861 }],
    bookmarks: [
      { connector: 'asurascans', mangaId: 'broken-academy', title: '2122552102 academys undercover professor', downloadedChapters: 0 },
      { connector: 'mangahere', mangaId: 'working-academy', title: "Academy's Undercover Professor", downloadedChapters: 89 },
    ],
  });

  assert.deepEqual(plan.removeDuplicates, [{
    connector: 'asurascans',
    mangaId: 'broken-academy',
    title: '2122552102 academys undercover professor',
    alternateSources: [{ connector: 'mangahere', mangaId: 'working-academy', title: "Academy's Undercover Professor", downloadedChapters: 89 }],
  }]);
});

test('empty legacy MangaDex numeric IDs match their verified cross-site title', () => {
  const plan = buildFaultyConnectorPlan({
    outcomes: [{ connector: 'mangadex', outcome: 'error', count: 2561 }],
    bookmarks: [
      { connector: 'mangadex', mangaId: 'https://www.mangadex.org/manga/26408/', title: '26408', downloadedChapters: 0 },
      { connector: 'mangakatana', mangaId: 'gofun-go-no-sekai.21673', title: 'Gofun Go no Sekai', downloadedChapters: 53 },
    ],
  });

  assert.deepEqual(plan.removeDuplicates.map(({ mangaId }) => mangaId), ['https://www.mangadex.org/manga/26408/']);
  assert.equal(plan.removeDuplicates[0].alternateSources[0].connector, 'mangakatana');
});

test('empty legacy MangaDex ID 46310 matches its verified alternate title', () => {
  const plan = buildFaultyConnectorPlan({
    outcomes: [{ connector: 'mangadex', outcome: 'error', count: 2561 }],
    bookmarks: [
      { connector: 'mangadex', mangaId: 'https://www.mangadex.org/manga/46310/', title: '46310', downloadedChapters: 0 },
      { connector: 'mangakakalot', mangaId: '/manga/ox922803', title: 'Are You Really Getting Married?', downloadedChapters: 47 },
    ],
  });

  assert.deepEqual(plan.removeDuplicates.map(({ mangaId }) => mangaId), ['https://www.mangadex.org/manga/46310/']);
  assert.equal(plan.removeDuplicates[0].alternateSources[0].connector, 'mangakakalot');
});

test('empty faulty bookmarks recognize known source title variants', () => {
  const plan = buildFaultyConnectorPlan({
    outcomes: [{ connector: 'asurascans', outcome: 'error', count: 861 }],
    bookmarks: [
      { connector: 'asurascans', mangaId: 'broken-30-years', title: '30 years since the prologue', downloadedChapters: 0 },
      { connector: 'komascans', mangaId: 'working-30-years', title: '30 years have passed since the prologue', downloadedChapters: 0 },
      { connector: 'asurascans', mangaId: 'broken-i-killed', title: '9331846205 i killed an academy player', downloadedChapters: 0 },
      { connector: 'komiku', mangaId: 'working-i-killed', title: 'Komik I Killed An Academy Player', downloadedChapters: 144 },
      { connector: 'asurascans', mangaId: 'broken-pick-me-up', title: '9331846205 pick me up infinite gacha', downloadedChapters: 0 },
      { connector: '1stkissmanhua', mangaId: 'working-pick-me-up', title: 'Pick Me Up', downloadedChapters: 32 },
      { connector: 'asurascans', mangaId: 'broken-return-1', title: 'return of the disaster class hero', downloadedChapters: 0 },
      { connector: 'asurascans', mangaId: 'broken-return-2', title: 'Return of the Disaster-Class Hero', downloadedChapters: 0 },
      { connector: 'xcomic', mangaId: 'working-return', title: 'The Return Of The Disaster-Class Hero', downloadedChapters: 73 },
    ],
  });

  assert.deepEqual(plan.removeDuplicates.map(({ mangaId }) => mangaId).sort(), [
    'broken-30-years',
    'broken-i-killed',
    'broken-pick-me-up',
    'broken-return-1',
    'broken-return-2',
  ]);
  assert.deepEqual(plan.findAlternates, []);
});

test('empty faulty bookmarks match verified cross-site title variants without merging sequels or spin-offs', () => {
  const verifiedPairs = [
    ['It Shows on Your Face, Ichijou-San', 'Ichijou San Wa Kao Ni Deyasui'],
    ['6 sai no kenja wa hikage no michi wo ayumitai', '6-sai no Kenja wa Hikage no Michi o Ayumitai'],
    ['capture the golem to escape clutches of poverty', 'Capture the Golem and Escape Poverty'],
    ['I Want You To Make a Disgusted Face and Show Me Your Underwear: I Want to See Your Underwear', 'I Want You To Show Me Your Panties With a Disgusted Face'],
    ["I'm Working at the Church as a Priest, but I Want to be Cut Some Slack from the Mutilated Bodies of the Heroes that Keep Getting Sent to Me", 'I’m Working at the Church as a Priest, but I Want to be Cut Some Slack from the Mutilated Bodies of the Heroes that Keep Getting Sent to him'],
    ['Kill the Hero [Official]', 'Kill the Hero'],
    ['Kimi Shi ni Tamafu Koto Nakare', 'Kimi Shi ni Tamou Koto Nakare'],
    ['Meikyuu Metro ~Mezametara Saikyoushoku Datta node Shima Risu wo Tsurete Shinsekai wo Aruku~', 'Meikyuu Metro - Mezametara Saikyoushoku Datta node Shima Risu o Tsurete Shinsekai o Aruku'],
    ['my s rank party fired me for being a curse artificer i can only make cursed items but they re class', 'My S-Rank Party Fired Me for Being a Cursificer ~ I Can Only Make “Cursed Items”, but They’re Artifact Class!'],
    ['Otome Game no Heroine de Saikyou Survival', 'Otome Game no Heroine de Saikyou Survival @COMIC'],
    ['Sekai Saikyou no Majo, Hajimemashita - Watashidake "Kouryaku Saito" wo Mireru Sekai de Jiyuu ni Ikimasu', 'Sekai Saikyou no Majo, Hajimemashita'],
    ['Shachiku Succubus no Hanashi (Fan Colored)', 'Shachiku Succubus no Hanashi'],
    ['Shangri-La Frontier ~ Kusoge Hunter, Kamige ni Idoman to su~', 'Shangri-La Frontier'],
    ['Solo Bug Player', 'Bug Player'],
    ['Tsuihou Sareru Tabi ni Skill o Te ni Ireta Ore ga, 100 no Isekai de 2-shuume Musou', 'skill wo te ni ireta ore ga 100 no isekai de 2 shuume musou'],
    ['the witch and the knight will survive', 'Witch and Knight Survive'],
    ['villainess level 99', 'Villainess Level 99 ~I may be the Hidden Boss but I’m not the Demon Lord~'],
    ['Watashi ga Toriko ni Natte Yaru', '[Ikumo Taisuke] Watashi ga Toriko ni Natte Yaru | I Became A Sex Slave [English] [Doujins.com]'],
    ['weakest occupation blacksmith', 'The Weakest Occupation “Blacksmith”, But it’s Actually the Strongest'],
  ];
  const distinctTitles = [
    ['Akame ga Kiru! 1.5', 'Akame ga Kiru!'],
    ['Golden Boy II - Sasurai no Obenkyou Yarou Geinoukai Ooabare-hen', 'Golden Boy'],
    ['Gakkou Gurashi!', 'Gakkou Gurashi! - Tomodachi (Kari) (doujinshi)'],
    ['Isekai Furin', 'Isekai Furin II - Michibikareshi Hitozuma-tachi to Bukiyou Tensei Yuusha'],
    ['Kage no Jitsuryokusha ni Naritakute! Master of Garden ~Shichikage Retsuden~', 'Kage no Jitsuryokusha ni Naritakute'],
  ];
  const bookmarks = [
    ...verifiedPairs.flatMap(([brokenTitle, workingTitle], index) => [
      { connector: 'dead', mangaId: `broken-${index}`, title: brokenTitle, downloadedChapters: 0 },
      { connector: 'working', mangaId: `working-${index}`, title: workingTitle, downloadedChapters: 1 },
    ]),
    ...distinctTitles.flatMap(([brokenTitle, similarTitle], index) => [
      { connector: 'dead', mangaId: `distinct-${index}`, title: brokenTitle, downloadedChapters: 0 },
      { connector: 'working', mangaId: `similar-${index}`, title: similarTitle, downloadedChapters: 1 },
    ]),
  ];
  const plan = buildFaultyConnectorPlan({
    outcomes: [{ connector: 'dead', outcome: 'error', count: 150 }],
    bookmarks,
  });

  assert.deepEqual(plan.removeDuplicates.map(({ mangaId }) => mangaId).sort(), verifiedPairs.map((_, index) => `broken-${index}`).sort());
  assert.deepEqual(plan.findAlternates.map(({ mangaId }) => mangaId).sort(), distinctTitles.map((_, index) => `distinct-${index}`).sort());
});

test('does not delete a title when every matching alternate is also faulty and empty', () => {
  const plan = buildFaultyConnectorPlan({
    outcomes: [
      { connector: 'dead-a', outcome: 'error', count: 101 },
      { connector: 'dead-b', outcome: 'error', count: 101 },
    ],
    bookmarks: [
      { connector: 'dead-a', mangaId: 'a', title: 'Shared Title', downloadedChapters: 0 },
      { connector: 'dead-b', mangaId: 'b', title: 'Shared Title', downloadedChapters: 0 },
    ],
  });

  assert.deepEqual(plan.removeDuplicates, []);
  assert.equal(plan.findAlternates.length, 2);
});

test('empty IsekaiScan Mynoghra aliases match the existing downloaded MangaDex and MangaHere editions', () => {
  const plan = buildFaultyConnectorPlan({
    outcomes: [{ connector: 'isekaiscan', outcome: 'error', count: 149 }],
    bookmarks: [
      {
        connector: 'isekaiscan',
        mangaId: '/manga/isekai-apocalypse-mynoghra-the-conquest-of-the-world-starts-with-the-civilization-of-ruin-manga/',
        title: 'Isekai Apocalypse MYNOGHRA ~The conquest of the world starts with the civilization of ruin~ Manga',
        downloadedChapters: 0,
      },
      {
        connector: 'isekaiscan',
        mangaId: 'https://isekaiscan.to/manga/mynoghra-the-apocalypsis-world-conquest-by-civilization-of-ruin/',
        title: 'mynoghra the apocalypsis world conquest by civilization of ruin',
        downloadedChapters: 0,
      },
      {
        connector: 'mangahere',
        mangaId: '/manga/isekai_apocalypse_mynoghra_the_conquest_of_the_world_starts_with_the_civilization_of_ruin/',
        title: 'Isekai Apocalypse Mynoghra ~The Conquest of the World Starts With the Civilization of Ruin~',
        downloadedChapters: 60,
      },
      {
        connector: 'mangakatana',
        mangaId: 'https://mangakatana.com/manga/isekai-apocalypse-mynoghra-the-conquest-of-the-world-starts-with-the-civilization-of-ruin.24867',
        title: 'Isekai Apocalypse MYNOGHRA ~The Conquest of the World Starts With the Civilization of Ruin~',
        downloadedChapters: 51,
      },
      {
        connector: 'mangadex',
        mangaId: 'https://mangadex.org/title/49384/isekai-apocalypse-mynoghra-the-conquest-of-the-world-starts-with-the-civilisation-of-ruin',
        title: 'Isekai Mokushiroku Mynoghra: Hametsu no Bunmei de Hajimeru Sekai Seifuku',
        downloadedChapters: 80,
      },
    ],
  });

  assert.deepEqual(plan.removeDuplicates.map(({ mangaId }) => mangaId).sort(), [
    '/manga/isekai-apocalypse-mynoghra-the-conquest-of-the-world-starts-with-the-civilization-of-ruin-manga/',
    'https://isekaiscan.to/manga/mynoghra-the-apocalypsis-world-conquest-by-civilization-of-ruin/',
  ].sort());
  assert.deepEqual(plan.removeDuplicates[0].alternateSources.map(({ connector }) => connector), ['mangadex', 'mangahere', 'mangakatana']);
  assert.deepEqual(plan.findAlternates, []);
});
