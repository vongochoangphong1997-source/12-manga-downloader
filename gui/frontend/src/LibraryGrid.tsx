// The Library's grid: the same series as the list, as cards with their cover
// image. It is a way of looking at the library, not another library: the cards
// call the very writes the rows do, and a card's own options open as a
// full-width panel under its line of cards.
//
// What the grid deliberately leaves to the list: the URL box (a card has no
// room for one, and a series' URL is edited rarely) and dragging to reorder,
// which is a vertical gesture throughout (reorder.ts works in clientY, and the
// drop line is drawn on a row's top or bottom edge). The footer says so, and
// the grip's keyboard move stays, so the order can still be changed here.

import { useState, type KeyboardEvent, type ReactNode, type Ref } from 'react';
import { EntryWhat } from './LibraryEntry';
import { useI18n } from './i18n/react';
import { ChevronIcon, ImageIcon, RefreshIcon, SlidersIcon, Spinner, TrashIcon } from './icons';
import { isEditable, lockedAttrs, seriesName, unlessLocked } from './library';
import type { LibraryEntry as Entry, LibraryRow } from './types';

export interface CardProps {
  entry: Entry;
  /** 1-based position and the grid's length, for the move handle's name */
  position: number;
  count: number;
  /** The library can't be changed: its file has an error, or an update runs */
  locked: boolean;
  /** A write is pending somewhere in the grid: nothing can change until it settles */
  busy: boolean;
  /** This card's own write is pending */
  saving: boolean;
  /** Removes the series; resolves with the refusal, '' when removed */
  onRemove: () => Promise<string>;
  /** Moves the series with the keyboard, as the list's grip does */
  onMoveKey: (e: KeyboardEvent<HTMLButtonElement>) => void;
  /** Whether the own options panel is open, and what opens or closes it */
  open: boolean;
  onToggle: () => void;
  /** The series' row in the last update, null when the update didn't plan it */
  row: LibraryRow | null;
  /** Retries the series in an attended update (its failed row's Retry) */
  onRetry: () => void;
  /** Why a Retry can't start now (a Series load or download runs), '' when it can */
  retryWhy?: string;
}

/** A series' cover, or the placeholder for one with none: a series just added, or a site that states none */
export function Cover({ entry }: { entry: Entry }) {
  const { t } = useI18n();
  // a cover that 404s (its file was cleared out of the cache folder) falls back
  // to the placeholder rather than the browser's broken-image mark
  const [broken, setBroken] = useState(false);
  const name = seriesName(entry);

  if (entry.cover === '' || broken) {
    return (
      <div className="cover cover-none" aria-hidden="true">
        {entry.probing ? <Spinner size={18} /> : <ImageIcon size={22} />}
      </div>
    );
  }

  return (
    <img
      className="cover"
      src={entry.cover}
      alt={t('library.grid.coverAlt', { name })}
      loading="lazy"
      draggable={false}
      onError={() => setBroken(true)}
    />
  );
}

/** One series as a card: its cover, what the meta line says, and the controls a row has but the URL box */
export function LibraryCard({
  entry,
  position,
  count,
  locked,
  busy,
  saving,
  onRemove,
  onMoveKey,
  open,
  onToggle,
  row,
  onRetry,
  retryWhy = '',
}: CardProps) {
  const { t } = useI18n();
  const [failure, setFailure] = useState('');
  const name = seriesName(entry);
  const invalid = entry.invalid !== null;
  const off = locked || busy;
  const lock = lockedAttrs(off);
  const retryOff = off || retryWhy !== '';
  const own = entry.own.length;
  const editable = isEditable(entry);

  const removeNow = async () => {
    if (off) return;
    setFailure('');
    const error = await onRemove();
    if (error !== '') setFailure(error);
  };

  return (
    <li className={`card${invalid ? ' invalid' : ''}${open ? ' open' : ''}`} data-entry={entry.id}>
      <div className="card-art">
        <Cover entry={entry} />
        <button
          type="button"
          className="btn small ghost icon-only card-del"
          {...lock}
          onClick={unlessLocked(off, () => void removeNow())}
          aria-label={t('library.entry.remove', { name })}
          title={t('library.entry.removeTitle')}
        >
          <TrashIcon size={13} />
        </button>
        {/* the order is changed with the keyboard here; dragging is the list's (see the file's head) */}
        <button
          type="button"
          className="card-move"
          {...lock}
          aria-label={t('library.grid.moveLabel', { name, position, count })}
          title={t('library.grid.moveTitle')}
          onKeyDown={unlessLocked(off, onMoveKey)}
        >
          <span aria-hidden="true">{position}</span>
        </button>
      </div>

      <div className="card-body">
        <div className="card-meta">
          <EntryWhat entry={entry} row={row} />
        </div>
        <p className="card-url" title={entry.url}>
          {entry.url}
        </p>
        {entry.invalid !== null && !entry.invalid.editable && (
          <span className="entry-fix">{t('library.entry.fixInFile')}</span>
        )}
        {entry.fileTag !== '' && (
          <span className="file-tag">
            {entry.fileTag === 'added' ? t('library.entry.tagAdded') : t('library.entry.tagChanged')}
          </span>
        )}
        {saving && (
          <span className="entry-saving">
            <Spinner size={13} /> {t('library.entry.saving')}
          </span>
        )}
        {failure !== '' && <span className="error-text">{failure}</span>}
        <div className="card-actions">
          {row !== null && row.state === 'failed' && !locked && entry.invalid === null && (
            <button
              type="button"
              className="btn small entry-opts"
              {...lockedAttrs(retryOff)}
              data-retry={entry.id}
              title={retryWhy !== '' ? retryWhy : undefined}
              onClick={unlessLocked(retryOff, onRetry)}
              aria-label={t('library.row.retryLabel', { name })}
            >
              <RefreshIcon size={13} />
              {t('library.row.retry')}
            </button>
          )}
          {editable ? (
            <button
              type="button"
              className={`btn small ghost entry-opts compact${own > 0 ? ' own' : ''}`}
              aria-expanded={open}
              aria-controls={`library-own-${entry.id}`}
              title={t('library.entry.optionsTitle', { name })}
              aria-label={t('library.entry.optionsLabel', { name, count: own })}
              onClick={onToggle}
            >
              <SlidersIcon size={13} />
              {own > 0 ? (
                <span className="own-count" aria-hidden="true">
                  {own}
                </span>
              ) : null}
              <ChevronIcon size={13} className="chev" />
            </button>
          ) : (
            <span className={`entry-opts${own > 0 ? ' own' : ''}`}>
              <SlidersIcon size={13} />
              {own > 0 && (
                <span className="own-count" aria-hidden="true">
                  {own}
                </span>
              )}
            </span>
          )}
        </div>
      </div>

      {row !== null && row.state === 'downloading' ? (
        <div
          className="bar card-bar"
          role="progressbar"
          aria-label={t('library.row.progress', { name })}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.round(row.fraction * 100)}
        >
          <span style={{ transform: `scaleX(${row.fraction})` }} />
        </div>
      ) : (
        // every card keeps the bar's room, so the grid doesn't jump when an update starts
        <div className="bar card-bar bar-idle" aria-hidden="true" />
      )}
    </li>
  );
}

export interface GridProps {
  entries: Entry[];
  locked: boolean;
  busy: boolean;
  /** The id whose own write is pending, null when none */
  saving: number | null;
  /** The last update's rows by entry id */
  rows: Map<number, LibraryRow>;
  /** The series whose own options panel is open, by entry id */
  open: number[];
  onToggle: (id: number) => void;
  onRemove: (entry: Entry) => Promise<string>;
  onMoveKey: (entry: Entry, index: number, e: KeyboardEvent<HTMLButtonElement>) => void;
  onRetry: (id: number) => void;
  retryWhy?: string;
  /** The own options panel of the series with id, given only while it's open (the list owns the library) */
  options: (entry: Entry) => ReactNode;
  // The add box, which is the grid's last cell. AddEntry renders a list item
  // itself, so the grid places it as it comes: wrapping it would nest one list
  // item inside another.
  add: ReactNode;
  /** The list's own ref: a write that moved a card gives focus back through it */
  listRef?: Ref<HTMLOListElement>;
}

/** The series as cards. An open own-options panel spans the whole row of cards, right under the one that opened it. */
export function LibraryGrid({
  entries,
  locked,
  busy,
  saving,
  rows,
  open,
  onToggle,
  onRemove,
  onMoveKey,
  onRetry,
  retryWhy,
  options,
  add,
  listRef,
}: GridProps) {
  const { t } = useI18n();

  return (
    <ol className={`lib-grid${locked ? ' locked' : ''}`} aria-label={t('library.list.label')} ref={listRef}>
      {entries.map((entry, index) => {
        const isOpen = open.includes(entry.id);
        return [
          <LibraryCard
            key={entry.id}
            entry={entry}
            position={index + 1}
            count={entries.length}
            locked={locked}
            busy={busy}
            saving={saving === entry.id}
            onRemove={() => onRemove(entry)}
            onMoveKey={(e) => onMoveKey(entry, index, e)}
            open={isOpen}
            onToggle={() => onToggle(entry.id)}
            row={rows.get(entry.id) ?? null}
            onRetry={() => onRetry(entry.id)}
            retryWhy={retryWhy}
          />,
          // the panel is a cell of its own spanning every column, so it opens
          // under the card's line rather than squeezing into the card's width
          isOpen && isEditable(entry) ? (
            <li className="card-options" key={`${entry.id}-options`}>
              {options(entry)}
            </li>
          ) : null,
        ];
      })}
      {add}
    </ol>
  );
}
