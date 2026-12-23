// Copyright (C) 2023-2026 Òscar Casajuana Alonso

package library

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/elboletaire/manga-downloader/core"
)

// cacheName is the cache's file name, in the folder of the series.yaml it belongs to
const cacheName = "series.cache.json"

// cacheVersion is the cache file's format. A file of an older version is read as
// empty; one of a newer version is left alone (ErrCacheNewer)
const cacheVersion = 1

// ErrCacheNewer is Save's error for a cache file written by a newer version, which it leaves alone
var ErrCacheNewer = errors.New("written by a newer version")

// The Result of a CacheEntry: CacheOK when the series' last run had no error and
// no failed chapter or volume, CacheFailed otherwise
const (
	CacheOK     = "ok"
	CacheFailed = "failed"
)

// CacheKey identifies a cache entry: the series URL and its language, "" for the
// site's default. URLs are compared exactly as the series.yaml gives them, after
// the parser trims spaces, so a different spelling is another series.
type CacheKey struct {
	URL, Language string
}

// Cache is what a library run keeps of each series, one entry per CacheKey. The
// program writes the file, never a person; a missing or unreadable one is empty.
type Cache struct {
	entries map[CacheKey]CacheEntry
	// loaded is the file as this cache last read or wrote it
	loaded map[CacheKey]CacheEntry
	// touched holds the keys this run set; Save writes them
	touched map[CacheKey]bool
	// pruned holds the keys this run dropped; Save removes them from the file
	pruned map[CacheKey]bool
	// newer is set when the file was written by a newer version
	newer bool
}

// CacheEntry is what the cache holds of one series. Title is the title the series
// is named with (pinned at its first open), SiteTitle the site's title at the last
// open, Folder its folder in the output directory (one path element).
type CacheEntry struct {
	Title     string    `json:"title"`
	SiteTitle string    `json:"siteTitle"`
	Folder    string    `json:"folder"`
	Chapters  int       `json:"chapters"`
	Updated   time.Time `json:"updated"`
	Result    string    `json:"result"`
	Saved     int       `json:"saved"`
	Failed    int       `json:"failed"`
	Error     string    `json:"error"`
	// Additive and omitted when empty, so older readers load the file and the
	// version stays 1. Existing counts files like SeriesResult's.
	Existing  int     `json:"existing,omitempty"`
	Locked    int     `json:"locked,omitempty"`
	Latest    float64 `json:"latest,omitempty"`
	LastSaved string  `json:"lastSaved,omitempty"`
	// Files is the files the last checked update found or saved, nil before one
	// (a run that never checked keeps the previous one)
	Files *int `json:"files,omitempty"`
	// Cover is the file name of the series' cover image in the covers folder
	// (library.CoverName), "" before one was looked up. CoverTried is when the
	// last lookup ran, set whether it found one or not, so a series whose site
	// states no cover isn't scraped again at every start.
	Cover      string     `json:"cover,omitempty"`
	CoverTried *time.Time `json:"coverTried,omitempty"`
	// Checked, CheckedLatest and CheckedAt are what the last check for new
	// chapters found: the listing's chapter count, its highest chapter number
	// and when it ran. A check never writes Chapters or Latest, so the baseline
	// it is compared against stays the one the last update left; Record clears
	// all three, as an update makes the check's count the baseline itself.
	// Checked is nil before a check, and after an update that listed.
	Checked       *int       `json:"checked,omitempty"`
	CheckedLatest float64    `json:"checkedLatest,omitempty"`
	CheckedAt     *time.Time `json:"checkedAt,omitempty"`
}

// cacheFile is the file's layout: the entries by URL, then by language
type cacheFile struct {
	Version int                              `json:"version"`
	Series  map[string]map[string]CacheEntry `json:"series"`
}

// CachePath is the cache of the series.yaml at file: series.cache.json in its folder
func CachePath(file string) string {
	return filepath.Join(filepath.Dir(file), cacheName)
}

// LoadCache reads the cache at path. It never fails: a missing, unreadable or
// invalid file is an empty cache, and one of a newer version is empty and left alone.
func LoadCache(path string) *Cache {
	disk, _ := readCache(path)
	return &Cache{
		entries: disk.entries,
		loaded:  copyEntries(disk.entries),
		touched: map[CacheKey]bool{},
		pruned:  map[CacheKey]bool{},
		newer:   disk.newer,
	}
}

// diskCache is the cache file as read from disk
type diskCache struct {
	entries map[CacheKey]CacheEntry
	newer   bool
}

// errInvalidCache is readCache's error for a file that isn't a cache
var errInvalidCache = errors.New("not a cache file")

// readCache reads the entries of the file at path. The error is the read's, or
// errInvalidCache for a file that isn't JSON of this format; the entries are empty then.
func readCache(path string) (diskCache, error) {
	out := diskCache{entries: map[CacheKey]CacheEntry{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return out, err
	}
	// the version alone first, so a newer file with another layout isn't misread
	var head struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(data, &head) != nil {
		return out, errInvalidCache
	}
	if head.Version > cacheVersion {
		out.newer = true
		return out, nil
	}
	if head.Version != cacheVersion {
		return out, nil
	}
	var f cacheFile
	if json.Unmarshal(data, &f) != nil {
		return out, errInvalidCache
	}
	for url, langs := range f.Series {
		for lang, e := range langs {
			out.entries[CacheKey{URL: url, Language: lang}] = e
		}
	}

	return out, nil
}

// copyEntries returns a copy of entries
func copyEntries(entries map[CacheKey]CacheEntry) map[CacheKey]CacheEntry {
	out := make(map[CacheKey]CacheEntry, len(entries))
	for k, e := range entries {
		out[k] = e
	}

	return out
}

// Get returns the entry of url in language, and whether the cache has one
func (c *Cache) Get(url, language string) (CacheEntry, bool) {
	e, ok := c.entries[CacheKey{URL: url, Language: language}]
	return e, ok
}

// Set stores the entry of url in language
func (c *Cache) Set(url, language string, e CacheEntry) {
	k := CacheKey{URL: url, Language: language}
	c.entries[k] = e
	c.touched[k] = true
}

// Record stores what a run did with the series at url in language, at time at.
// Pins follow the series only when it opened (SiteTitle is set).
func (c *Cache) Record(url, language string, res core.SeriesResult, at time.Time) {
	e, _ := c.Get(url, language)
	if res.SiteTitle != "" {
		// the title in use is the pin itself unless the pin was unusable, which repairs it
		e.SiteTitle = res.SiteTitle
		e.Title = res.Title
		if res.Folder != "" {
			e.Folder = res.Folder
		}
		e.Chapters = res.Chapters
		e.Locked, e.Latest = res.Locked, res.Latest
		// the listing it just counted is the new baseline, so a check before it
		// has nothing left to say
		e.Checked, e.CheckedLatest, e.CheckedAt = nil, 0, nil
	}
	// a run that never reached the existing-files check counted nothing, so both keep theirs
	if res.Checked {
		e.Existing = res.Existing
		files := res.Saved + res.Existing
		e.Files = &files
	}
	if res.LastSaved != "" {
		e.LastSaved = res.LastSaved
	}
	e.Updated = at.UTC().Truncate(time.Second)
	e.Result = CacheOK
	if !res.OK() {
		e.Result = CacheFailed
	}
	e.Saved, e.Failed = res.Saved, res.Failed
	e.Error = cacheError(res)
	c.Set(url, language, e)
}

// RecordCheck keeps what a check for new chapters found of a series: the
// listing's chapter count, its highest chapter number and when it ran. It
// leaves Chapters and Latest alone on purpose, so repeated checks keep
// comparing against the last update's listing rather than against each other.
// A series the cache has nothing for is recorded all the same, so a check can
// name a series no update has reached yet.
func (c *Cache) RecordCheck(url, language string, chapters int, latest float64, at time.Time) {
	e, _ := c.Get(url, language)
	count := chapters
	when := at.UTC().Truncate(time.Second)
	e.Checked, e.CheckedLatest, e.CheckedAt = &count, latest, &when
	c.Set(url, language, e)
}

// coverRetry is how long a cover lookup that found nothing is left alone. A
// series whose site states no cover would otherwise be scraped at every start.
const coverRetry = 7 * 24 * time.Hour

// RecordCover keeps the cover file name a lookup saved for the series at url in
// language, "" when it found none. The time is kept either way, so a fruitless
// lookup isn't repeated until coverRetry has passed.
func (c *Cache) RecordCover(url, language, cover string, at time.Time) {
	e, _ := c.Get(url, language)
	when := at.UTC().Truncate(time.Second)
	e.Cover, e.CoverTried = cover, &when
	c.Set(url, language, e)
}

// WantsCover reports whether the series at url in language should have its
// cover looked up now: one it has no cover for, and whose last lookup either
// never ran or is older than coverRetry. A series the cache has no entry for
// wants one too, so a cover is found even before the first update.
func (c *Cache) WantsCover(url, language string, now time.Time) bool {
	e, ok := c.Get(url, language)
	if !ok {
		return true
	}
	if e.Cover != "" {
		return false
	}

	return e.CoverTried == nil || now.Sub(*e.CoverTried) >= coverRetry
}

// cacheError is the one-line failure a cache entry keeps: the series' error, or
// the count of its failed chapters, "" when it had none
func cacheError(res core.SeriesResult) string {
	if res.Err != nil {
		return strings.ReplaceAll(SeriesReason(res.Err), "\n", "; ")
	}
	if res.Failed > 0 {
		return fmt.Sprintf("%d failed", res.Failed)
	}

	return ""
}

// SeriesReason is why a series failed, in the words the summary and the cache
// use: an unrecognised site reads "site not recognised", any other error its text
func SeriesReason(err error) string {
	if errors.Is(err, core.ErrSiteNotRecognised) {
		return "site not recognised"
	}

	return err.Error()
}

// Prune drops the entries of every URL not in keep. A URL in keep keeps all its
// languages, so a run with another language leaves the others' names alone.
func (c *Cache) Prune(keep []string) {
	want := make(map[string]bool, len(keep))
	for _, url := range keep {
		want[url] = true
	}
	for k := range c.entries {
		if !want[k.URL] {
			delete(c.entries, k)
			delete(c.touched, k)
			c.pruned[k] = true
		}
	}
}

// Save merges the file on disk first, so an overlapping run keeps the other's
// entries (see pin for Title and Folder). A newer file is left alone (ErrCacheNewer).
func (c *Cache) Save(path string) error {
	if c.newer {
		return ErrCacheNewer
	}
	disk, err := readCache(path)
	if disk.newer {
		return ErrCacheNewer
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		// unreadable now, e.g. a hand edit or a permission change: keep what this run loaded
		disk.entries = c.loaded
	}

	merged := make(map[CacheKey]CacheEntry, len(disk.entries)+len(c.entries))
	for k, e := range disk.entries {
		if !c.pruned[k] {
			merged[k] = e
		}
	}
	for k, e := range c.entries {
		if !c.touched[k] {
			continue
		}
		if d, ok := disk.entries[k]; ok {
			e.Title = pin(d.Title, e.Title, c.loaded[k].Title)
			e.Folder = pin(d.Folder, e.Folder, c.loaded[k].Folder)
		}
		merged[k] = e
	}

	if err := writeCache(path, merged); err != nil {
		return err
	}
	c.entries = merged
	c.loaded = copyEntries(merged)
	c.touched = map[CacheKey]bool{}
	c.pruned = map[CacheKey]bool{}

	return nil
}

// pin is the Title or Folder a save writes: the file's when it has one and this
// run didn't change the pin it loaded, else the run's
func pin(disk, run, loaded string) string {
	if disk != "" && (loaded == "" || run == loaded) {
		return disk
	}

	return run
}

// writeCache writes the entries to path, indented with the keys sorted so the
// file diffs cleanly. It goes through a temp file and a rename, so an interrupted
// save keeps the old file.
func writeCache(path string, entries map[CacheKey]CacheEntry) error {
	series := map[string]map[string]CacheEntry{}
	for k, e := range entries {
		if series[k.URL] == nil {
			series[k.URL] = map[string]CacheEntry{}
		}
		series[k.URL][k.Language] = e
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cacheFile{Version: cacheVersion, Series: series}); err != nil {
		return err
	}

	// an existing cache keeps its mode, a new one is private like series.yaml
	perm := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}

	return writeFileAtomic(path, buf.Bytes(), perm)
}
