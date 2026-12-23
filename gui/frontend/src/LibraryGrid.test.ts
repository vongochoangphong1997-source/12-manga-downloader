import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { LibraryCard, LibraryGrid, type CardProps, type GridProps } from './LibraryGrid';
import { I18nProvider } from './i18n/react';
import { createMockApi } from './mock';
import type { LibraryEntry as Entry, LibraryRow } from './types';

const noop = () => undefined;
const never = () => Promise.resolve('');

async function entries(
  scenario: 'library' | 'library-invalid' | 'library-finished' | 'library-updating' = 'library',
): Promise<Entry[]> {
  return (await createMockApi({ scenario, freeze: true }).library()).entries;
}

async function runRow(id: number, scenario: 'library-finished' | 'library-updating' = 'library-finished') {
  const row = (await createMockApi({ scenario, freeze: true }).libraryRun()).rows.find((r) => r.id === id);
  if (row === undefined) throw new Error(`no row ${id}`);
  return row;
}

function wrap(element: ReactElement): string {
  return renderToStaticMarkup(
    createElement(I18nProvider, { pref: 'en', persist: async () => {}, systemLanguages: ['en-US'] }, element),
  );
}

function card(overrides: Partial<CardProps> & { entry: Entry }): string {
  const props: CardProps = {
    position: 1,
    count: 6,
    locked: false,
    busy: false,
    saving: false,
    onRemove: never,
    onMoveKey: noop,
    open: false,
    onToggle: noop,
    row: null,
    onRetry: noop,
    ...overrides,
  };

  return wrap(createElement(LibraryCard, props));
}

function grid(overrides: Partial<GridProps> & { entries: Entry[] }): string {
  const props: GridProps = {
    locked: false,
    busy: false,
    saving: null,
    rows: new Map<number, LibraryRow>(),
    open: [],
    onToggle: noop,
    onRemove: never,
    onMoveKey: noop,
    onRetry: noop,
    options: () => null,
    add: null,
    ...overrides,
  };

  return wrap(createElement(LibraryGrid, props));
}

describe('a card s cover', () => {
  it('shows the series cover, named after it and loaded lazily', async () => {
    const [entry] = await entries();
    const html = card({ entry });
    expect(html).toContain(`src="${entry.cover}"`);
    expect(html).toContain(`alt="Cover of ${entry.title}"`);
    expect(html).toContain('loading="lazy"');
  });

  it('shows the placeholder, not a broken image, for a series with no cover', async () => {
    const [entry] = await entries();
    const html = card({ entry: { ...entry, cover: '' } });
    expect(html).toContain('cover-none');
    expect(html).not.toContain('<img');
  });

  it('spins in the placeholder while the series is being looked up', async () => {
    const [entry] = await entries();
    const html = card({ entry: { ...entry, cover: '', probing: true } });
    expect(html).toContain('cover-none');
    expect(html).toContain('spinner');
  });
});

describe('a card beside its row', () => {
  it('says the same as the list does: the title, the host and the counts', async () => {
    const [entry] = await entries();
    const html = card({ entry });
    expect(html).toContain(`<span class="entry-title">${entry.title}</span>`);
    expect(html).toContain(`<span class="host">${entry.host}</span>`);
  });

  it('keeps the URL readable, though it is only edited in the list', async () => {
    const [entry] = await entries();
    const html = card({ entry });
    expect(html).toContain(`<p class="card-url" title="${entry.url}">`);
    // the box that edits it belongs to the row
    expect(html).not.toContain('url-input');
  });

  it('moves the series with the keyboard, and says so', async () => {
    const [entry] = await entries();
    const html = card({ entry, position: 2, count: 6 });
    expect(html).toContain(`aria-label="Move ${entry.title}, 2 of 6. Press Up or Down."`);
    expect(html).toContain('title="Press ↑ ↓ to reorder"');
  });

  it('shows the progress bar of a series being downloaded', async () => {
    const [entry] = await entries('library-updating');
    const row = await runRow(entry.id, 'library-updating');
    const html = card({ entry, row });
    if (row.state === 'downloading') {
      expect(html).toContain('role="progressbar"');
    }
    // whether it runs or not, the bar keeps its room so the grid doesn't jump
    expect(html).toContain('card-bar');
  });

  it('offers a Retry for a series the last update failed', async () => {
    const [entry] = await entries('library-finished');
    const rows = (await createMockApi({ scenario: 'library-finished', freeze: true }).libraryRun()).rows;
    const failed = rows.find((r) => r.state === 'failed');
    if (failed === undefined) return;
    const its = (await entries('library-finished')).find((e) => e.id === failed.id)!;
    expect(card({ entry: its, row: failed })).toContain(`data-retry="${failed.id}"`);
  });
});

describe('the grid', () => {
  it('gives every series a card, in the file s order', async () => {
    const list = await entries();
    const html = grid({ entries: list });
    for (const entry of list) expect(html).toContain(`data-entry="${entry.id}"`);
    const first = html.indexOf(`data-entry="${list[0].id}"`);
    const second = html.indexOf(`data-entry="${list[1].id}"`);
    expect(first).toBeLessThan(second);
  });

  it('opens a series own options as a cell of its own, so it spans the whole line', async () => {
    const list = await entries();
    const html = grid({ entries: list, open: [list[0].id], options: () => 'the options' });
    expect(html).toContain('<li class="card-options">the options</li>');
  });

  it('keeps the add box as the grid s own last cell, never inside a card', async () => {
    const list = await entries();
    const html = grid({ entries: list, add: createElement('li', { className: 'entry new' }, 'add') });
    expect(html).toContain('<li class="entry new">add</li>');
    // a list item inside a list item is invalid markup, and the browsers' repair differs
    expect(html).not.toMatch(/<li[^>]*>\s*<li/);
  });
});
