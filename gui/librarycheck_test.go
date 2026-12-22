// Copyright (C) 2023-2026 Òscar Casajuana Alonso

package main

import (
	"testing"
	"time"

	"github.com/elboletaire/manga-downloader/core"
	"github.com/elboletaire/manga-downloader/library"
)

// A check opens each listing and keeps what it counted apart from the baseline the
// last update left, so the new chapters it names survive a second check
func TestCheckLibraryChaptersNamesNewChaptersWithoutMovingTheBaseline(t *testing.T) {
	a, _, _ := newTestApp(t, 0)
	c := a.ctrl
	const url = "https://probe.test/series"
	calls := serveProbes(c, map[string]probeSite{url: fakeProbe("S", 12)}, nil, nil)

	if _, err := a.AddLibraryEntry(url); err != nil {
		t.Fatal(err)
	}
	waitProbes(t, c)

	// the baseline is what an update listed: ten chapters, of which the site now has twelve
	if err := c.lib.remember(url, "", core.SeriesResult{
		Title: "S", SiteTitle: "S", Folder: "S", Chapters: 10, Latest: 10, Saved: 10, Checked: true,
	}, time.Now()); err != nil {
		t.Fatal(err)
	}

	before := calls.count()
	if err := a.CheckLibraryChapters(nil); err != nil {
		t.Fatalf("CheckLibraryChapters() = %v", err)
	}
	waitProbes(t, c)
	if calls.count() != before+1 {
		t.Errorf("%d identifications for the check, want 1", calls.count()-before)
	}

	e := entryOf(t, c, url)
	if e.NewChapters != 2 || e.Checked == nil || *e.Checked != 12 || e.Chapters != 10 {
		t.Errorf("entry after a check = %+v, want 2 new over the baseline 10", e)
	}
	if e.CheckedAt == "" {
		t.Error("a check left no time behind")
	}

	// the cache keeps the update's count, so checking again says the same
	cached, _ := cacheOf(t, c, url, "")
	if cached.Chapters != 10 || cached.Latest != 10 || cached.CheckedLatest != 12 {
		t.Errorf("cache after a check = %+v, want the baseline 10 and 12 checked", cached)
	}
	if err := a.CheckLibraryChapters(nil); err != nil {
		t.Fatal(err)
	}
	waitProbes(t, c)
	if e = entryOf(t, c, url); e.NewChapters != 2 {
		t.Errorf("new chapters after a second check = %d, want 2 still", e.NewChapters)
	}
}

// A site that needs a browser window can't be checked unattended, so its entry says
// so rather than being left looking checked
func TestCheckLibraryChaptersMarksSitesThatNeedAWindow(t *testing.T) {
	a, _, _ := newTestApp(t, 0)
	c := a.ctrl
	const url = "https://probe.test/window"
	calls := serveProbes(c, map[string]probeSite{url: fakeProbe("W", 5)}, nil, nil)
	c.needsVisible = func(u string) bool { return u == url }

	if _, err := a.AddLibraryEntry(url); err != nil {
		t.Fatal(err)
	}
	waitProbes(t, c)
	// nothing could be queued, so the call says so as well as marking the entry
	if err := a.CheckLibraryChapters(nil); err == nil {
		t.Error("CheckLibraryChapters() = nil, want a refusal when no series can be checked")
	}
	waitProbes(t, c)

	if calls.count() != 0 {
		t.Error("a site that needs a window was checked")
	}
	e := entryOf(t, c, url)
	if e.ProbeError == "" || e.Checked != nil {
		t.Errorf("entry = %+v, want a reason and no check behind it", e)
	}
}

// The update that follows a check lists those chapters itself, so nothing is left new
func TestUpdateAfterACheckClearsIt(t *testing.T) {
	a, _, _ := newTestApp(t, 0)
	c := a.ctrl
	const url = "https://probe.test/series"
	serveProbes(c, map[string]probeSite{url: fakeProbe("S", 12)}, nil, nil)

	if _, err := a.AddLibraryEntry(url); err != nil {
		t.Fatal(err)
	}
	waitProbes(t, c)
	if err := c.lib.remember(url, "", core.SeriesResult{
		Title: "S", SiteTitle: "S", Folder: "S", Chapters: 10, Latest: 10, Saved: 10, Checked: true,
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := a.CheckLibraryChapters(nil); err != nil {
		t.Fatal(err)
	}
	waitProbes(t, c)
	if e := entryOf(t, c, url); e.NewChapters != 2 {
		t.Fatalf("new chapters before the update = %d, want 2", e.NewChapters)
	}

	if err := c.lib.remember(url, "", core.SeriesResult{
		Title: "S", SiteTitle: "S", Folder: "S", Chapters: 12, Latest: 12, Saved: 2, Checked: true,
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	e := entryOf(t, c, url)
	if e.NewChapters != 0 || e.Checked != nil || e.Chapters != 12 {
		t.Errorf("entry after the update = %+v, want the baseline 12 and no check left", e)
	}
	var zero library.CacheEntry
	if cached, _ := cacheOf(t, c, url, ""); cached.CheckedAt != zero.CheckedAt {
		t.Errorf("cache still holds a check time: %+v", cached)
	}
}

// A check that reaches a series the cache has no title for titles it all the same:
// an entry recorded with no title would never be looked up again (see wantsProbe)
func TestCheckLibraryChaptersTitlesASeriesItReachesFirst(t *testing.T) {
	a, _, _ := newTestApp(t, 0)
	c := a.ctrl
	const url = "https://probe.test/untitled"
	// the series is added while its site can't be identified, so its lookup leaves
	// the cache empty and the row untitled
	serveProbes(c, nil, nil, nil)
	if _, err := a.AddLibraryEntry(url); err != nil {
		t.Fatal(err)
	}
	waitProbes(t, c)
	if _, ok := cacheOf(t, c, url, ""); ok {
		t.Fatal("a failed lookup wrote a cache entry")
	}

	serveProbes(c, map[string]probeSite{url: fakeProbe("S", 9)}, nil, nil)
	if err := a.CheckLibraryChapters(nil); err != nil {
		t.Fatalf("CheckLibraryChapters() = %v", err)
	}
	waitProbes(t, c)

	if e := entryOf(t, c, url); e.Title != "S" || e.NewChapters != 0 {
		t.Errorf("entry after a check with no title behind it = %+v, want it titled S and nothing named new", e)
	}
	cached, _ := cacheOf(t, c, url, "")
	if cached.Title != "S" || cached.SiteTitle != "S" || cached.Chapters != 0 || cached.Checked == nil || *cached.Checked != 9 {
		t.Errorf("cache = %+v, want it titled, with no baseline and 9 checked", cached)
	}
}
