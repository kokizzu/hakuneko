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
  assert.deepEqual(plan.keepDownloaded, [{ connector: 'dead', mangaId: 'broken-3', title: 'Already downloaded', downloadedChapters: 1 }]);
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
