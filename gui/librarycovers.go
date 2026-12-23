// Copyright (C) 2023-2026 Òscar Casajuana Alonso

package main

import (
	nethttp "net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/elboletaire/manga-downloader/library"
)

// The Library's covers are looked up apart from the probe. A probe identifies
// the site and walks its chapter list, which is why it runs one at a time and
// waits for the controller; a cover is one plain GET of the series page plus
// one of the image, so it needs neither the browser nor the controller's turn.
// Keeping it separate is also what gets covers for the series the cache already
// knows: those are never probed again, as the probe only titles a series the
// cache has nothing for.
//
// Nothing here ever fails a library: a cover that can't be found leaves the
// card with its placeholder, and the lookup is left alone (library.coverRetry)
// so a site that states none isn't scraped at every start.

// coverKey is the series a cover belongs to: its URL, its cache language and
// the library it was queued for. The path is part of it so a result that comes
// back after the library folder changed is dropped rather than written to the
// new library's cache.
type coverKey struct {
	url, lang, path string
}

// coverQueue is the background lookup of the Library's cover images. It is
// guarded by libraryState.mu.
type coverQueue struct {
	// queue holds the lookups waiting, in order
	queue []coverKey
	// tried holds the keys looked up in this session, so a refresh (which runs
	// after every lookup) doesn't queue the same series again and again. The
	// cache's own CoverTried is what stops a lookup across restarts.
	tried map[coverKey]bool
	// worker is set while a coverLoop goroutine runs
	worker bool
	// stopped is set at shutdown: no lookup starts, and a running one's result is dropped
	stopped bool
	// paused keeps the loop from starting on its own. It is set by the tests,
	// which drive nextCover and finishCover themselves rather than letting a
	// goroutine reach the series' sites.
	paused bool
}

// coverDirLocked is where the covers of the library now open are kept: a
// covers folder beside its series.yaml, so the whole library — the file, its
// cache and its images — is one folder the user can put where they like.
// Callers hold mu.
func (l *libraryState) coverDirLocked() string {
	if l.path == "" {
		return ""
	}

	return filepath.Join(filepath.Dir(l.path), "covers")
}

// coverDir is coverDirLocked for a caller holding no lock
func (l *libraryState) coverDir() string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.coverDirLocked()
}

// coverPath is the file of the cover named name inside dir, "" when it isn't a
// cover name this app wrote. The asset middleware serves it.
func coverPath(dir, name string) string {
	if dir == "" || !library.IsCoverName(name) {
		return ""
	}

	return filepath.Join(dir, name)
}

// hasCover reports whether the cover named name is in dir. A name the cache
// kept whose file is gone (the library folder moved, or a sync that brought
// the cache before the images) is no cover: the entry shows its placeholder
// and the lookup is queued again.
func hasCover(dir, name string) bool {
	path := coverPath(dir, name)
	if path == "" {
		return false
	}
	info, err := os.Stat(path)

	return err == nil && !info.IsDir()
}

// coverRoute is the path the window loads a cover from; the asset middleware
// answers it from the covers folder
const coverRoute = "/covers/"

// coverURL is the path the window loads the cover file name from, "" when the
// series has none
func coverURL(name string) string {
	if name == "" {
		return ""
	}

	return coverRoute + name
}

// queueCoversLocked queues a lookup for every row whose cache entry wants one
// (library.Cache.WantsCover) and that this session hasn't looked up yet. It is
// called from buildLocked, which has the cache open. Callers hold mu.
func (l *libraryState) queueCoversLocked(cache *library.Cache) {
	if l.path == "" || cache == nil || l.covers.stopped {
		return
	}
	now := time.Now()
	dir := l.coverDirLocked()
	for _, row := range l.rows {
		// an entry the file can't resolve has no language to cache under
		if row.Res.Err != nil {
			continue
		}
		key := coverKey{url: row.Res.Entry.URL, lang: row.lang, path: l.path}
		if l.covers.tried[key] || slices.Contains(l.covers.queue, key) {
			continue
		}
		// a cover whose file is gone is looked up again, whatever the cache says
		e, _ := cache.Get(key.url, key.lang)
		if !cache.WantsCover(key.url, key.lang, now) && hasCover(dir, e.Cover) {
			continue
		}
		l.covers.queue = append(l.covers.queue, key)
	}
}

// kickCovers starts the lookup loop when one waits and none runs. Callers hold no lock.
func (l *libraryState) kickCovers() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.covers.worker || l.covers.stopped || l.covers.paused || len(l.covers.queue) == 0 {
		return
	}
	l.covers.worker = true
	go l.coverLoop()
}

// stopCovers ends the lookups at shutdown: none starts, and a result in flight is dropped
func (l *libraryState) stopCovers() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.covers.stopped = true
	l.covers.queue = nil
}

// coverLoop runs the queued lookups one at a time, until the queue is empty
func (l *libraryState) coverLoop() {
	for {
		key, ok := l.nextCover()
		if !ok {
			return
		}
		name, settled := l.lookupCover(key)
		l.finishCover(key, name, settled)
	}
}

// nextCover takes the next queued lookup and marks it tried. ok is false, which
// ends the loop, when the queue is empty or the lookups are stopped.
func (l *libraryState) nextCover() (coverKey, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.covers.stopped || len(l.covers.queue) == 0 {
		l.covers.worker = false
		return coverKey{}, false
	}
	key := l.covers.queue[0]
	l.covers.queue = l.covers.queue[1:]
	l.covers.tried[key] = true

	return key, true
}

// lookupCover reads the series page's cover and saves the image, returning its
// file name, or "" when there is none. Every failure is one: a cover is never
// worth an error in the window.
//
// settled says whether the outcome is the lookup's final word (library.CoverSettled).
// A passing failure — no network, a 500 — isn't written to the cache, so an app
// launched offline doesn't mark every series coverless for a week.
func (l *libraryState) lookupCover(key coverKey) (name string, settled bool) {
	dir := l.coverDir()
	if dir == "" {
		// no library open: nowhere to put a cover, and nothing to remember
		return "", false
	}
	src, err := library.CoverURL(key.url)
	if err != nil {
		return "", library.CoverSettled(err)
	}
	name, err = library.SaveCover(dir, src, key.url)
	if err != nil {
		return "", library.CoverSettled(err)
	}

	return name, true
}

// finishCover keeps the lookup's result in the cache and shows it. A settled
// lookup is written whether it found a cover or not, the time alone stopping
// the next start from looking again; a passing failure writes nothing, and the
// session's own tried map is what keeps it from running again before then.
func (l *libraryState) finishCover(key coverKey, name string, settled bool) {
	l.mu.Lock()
	stopped, path := l.covers.stopped, l.path
	l.mu.Unlock()
	// the library folder changed under the lookup: its result belongs to a file
	// this window no longer has open
	if stopped || path == "" || path != key.path || !settled {
		return
	}

	cachePath := library.CachePath(path)
	cache := library.LoadCache(cachePath)
	cache.RecordCover(key.url, key.lang, name, time.Now())
	if err := cache.Save(cachePath); err != nil {
		return
	}
	// only a found cover changes the view; a fruitless lookup wrote a time the
	// window doesn't show, so it would rebuild the same DTO
	if name != "" {
		_, _ = l.refresh(false)
	}
}

// coverMiddleware serves the downloaded cover images at /covers/<name>, and
// passes every other request on to the window's assets.
//
// It is middleware rather than the asset server's Handler on purpose: Handler
// only runs for a request the assets answer with a 404, and under `wails dev`
// the assets are Vite, whose SPA fallback answers unknown paths with the index
// page. A cover would never be served in dev then.
// dir is read per request rather than once, since the library's folder is a
// setting and the window keeps running when it changes.
func coverMiddleware(dir func() string) func(nethttp.Handler) nethttp.Handler {
	return func(next nethttp.Handler) nethttp.Handler {
		return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
			name, ok := strings.CutPrefix(r.URL.Path, coverRoute)
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			// only the names library.CoverName builds are served, so a request
			// can never name a file outside the covers folder
			path := coverPath(dir(), name)
			if path == "" {
				nethttp.NotFound(w, r)
				return
			}
			// the header goes out only for a cover that is there: the same name
			// may well be downloaded later, and a cached 404 would outlive it
			if info, err := os.Stat(path); err != nil || info.IsDir() {
				nethttp.NotFound(w, r)
				return
			}
			// the file is named after the hash of its source, so it never changes
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			nethttp.ServeFile(w, r, path)
		})
	}
}
