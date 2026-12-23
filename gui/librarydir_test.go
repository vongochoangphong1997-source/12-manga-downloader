// Copyright (C) 2023-2026 Òscar Casajuana Alonso

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elboletaire/manga-downloader/library"
)

const twoSeries = "series:\n  - https://a.example/one\n  - https://b.example/two\n"

func TestSetLibraryLocationMovesTheLibrary(t *testing.T) {
	a := newLibraryApp(t, twoSeries)
	was := a.ctrl.lib.filePath()
	to := filepath.Join(t.TempDir(), "My Library")

	if err := a.SetLibraryLocation(to); err != nil {
		t.Fatalf("moving the library: %v", err)
	}

	path := filepath.Join(to, "series.yaml")
	if got := a.ctrl.lib.filePath(); got != path {
		t.Errorf("the library is open on %q, want %q", got, path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the library wasn't copied into the folder: %v", err)
	}
	// the old one is left where it was, so nothing is lost by the move
	if _, err := os.Stat(was); err != nil {
		t.Errorf("the original was removed: %v", err)
	}

	dto := a.Library()
	if len(dto.Entries) != 2 {
		t.Fatalf("the new folder's library has %d series, want the two copied", len(dto.Entries))
	}
	// the file is the baseline, not a change to it: the entries aren't "added"
	if dto.Notice != nil {
		t.Errorf("notice = %+v, want none for a library just opened", dto.Notice)
	}
	if got := a.State().Prefs.LibraryDir; got != to {
		t.Errorf("the pref kept %q, want %q", got, to)
	}
}

// Another machine may already have put a library in a synced folder: it is
// adopted as it is, never written over.
func TestSetLibraryLocationAdoptsAFileAlreadyThere(t *testing.T) {
	a := newLibraryApp(t, twoSeries)
	to := t.TempDir()
	theirs := "series:\n  - https://c.example/theirs\n"
	if err := os.WriteFile(filepath.Join(to, "series.yaml"), []byte(theirs), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := a.SetLibraryLocation(to); err != nil {
		t.Fatalf("moving the library: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(to, "series.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != theirs {
		t.Errorf("the file in the folder was overwritten:\n%s", data)
	}
	dto := a.Library()
	if len(dto.Entries) != 1 || dto.Entries[0].URL != "https://c.example/theirs" {
		t.Errorf("the library shows %+v, want the folder's own series", dto.Entries)
	}
}

func TestResetLibraryLocationGoesBackToTheConfigFolder(t *testing.T) {
	a := newLibraryApp(t, twoSeries)
	was := a.ctrl.lib.filePath()
	if err := a.SetLibraryLocation(filepath.Join(t.TempDir(), "elsewhere")); err != nil {
		t.Fatal(err)
	}

	if err := a.ResetLibraryLocation(); err != nil {
		t.Fatalf("resetting: %v", err)
	}
	// the test's controller stands a temp folder in for the config one, so the
	// reset can never write into the library of whoever runs the tests
	want := a.ctrl.lib.defaultPath
	if got := a.ctrl.lib.filePath(); got != want {
		t.Errorf("the library is open on %q, want the default %q (it started at %q)", got, want, was)
	}
	if real, err := library.DefaultPath(); err == nil && want == real {
		t.Fatalf("the test's default is the real config folder (%q)", real)
	}
	if got := a.State().Prefs.LibraryDir; got != "" {
		t.Errorf("the pref kept %q, want the default", got)
	}
}

func TestSetLibraryLocationIsRefusedWhileBusy(t *testing.T) {
	a := newLibraryApp(t, twoSeries)
	was := a.ctrl.lib.filePath()
	a.ctrl.mu.Lock()
	a.ctrl.running = true
	a.ctrl.mu.Unlock()

	if err := a.SetLibraryLocation(t.TempDir()); err == nil {
		t.Error("expected the move to be refused while a download runs")
	}
	if got := a.ctrl.lib.filePath(); got != was {
		t.Errorf("the library moved to %q anyway, want %q", got, was)
	}
}

// The covers follow the library, so each folder keeps its own.
func TestCoversFollowTheLibraryFolder(t *testing.T) {
	a := newLibraryApp(t, twoSeries)
	l := a.ctrl.lib
	if want := filepath.Join(filepath.Dir(l.filePath()), "covers"); l.coverDir() != want {
		t.Errorf("covers are in %q, want %q", l.coverDir(), want)
	}

	to := t.TempDir()
	if err := a.SetLibraryLocation(to); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(to, "covers"); l.coverDir() != want {
		t.Errorf("after the move covers are in %q, want %q", l.coverDir(), want)
	}
}

// A cover the cache names whose file isn't there shows as none and is looked
// up again: the folder moved, or a sync brought the cache before the images.
func TestAMissingCoverFileIsLookedUpAgain(t *testing.T) {
	a := newLibraryApp(t, "series:\n  - https://a.example/one\n")
	l := a.ctrl.lib
	a.Library()

	key, ok := l.nextCover()
	if !ok {
		t.Fatal("expected the series to be queued")
	}
	// the lookup found one, but its file is not in the covers folder
	name := library.CoverName("https://cdn.example/a.jpg", "jpg")
	l.finishCover(key, name, true)

	dto := a.Library()
	if got := dto.Entries[0].Cover; got != "" {
		t.Errorf("cover = %q, want none while its file is missing", got)
	}

	// within the session the lookup isn't repeated (covers.tried), or a cover
	// that keeps failing to save would be fetched over and over; the next start
	// is what looks again, and this is that start
	l.mu.Lock()
	l.covers.tried = map[coverKey]bool{}
	l.mu.Unlock()
	if _, err := a.ReloadLibrary(); err != nil {
		t.Fatal(err)
	}
	if _, ok := l.nextCover(); !ok {
		t.Error("expected the missing cover to be looked up again at the next start")
	}
}

// A lookup that comes back after the library moved belongs to the file that is
// no longer open, so its result is dropped rather than written to the new one.
func TestACoverOfTheOldLibraryIsDropped(t *testing.T) {
	a := newLibraryApp(t, "series:\n  - https://a.example/one\n")
	l := a.ctrl.lib
	a.Library()

	key, ok := l.nextCover()
	if !ok {
		t.Fatal("expected the series to be queued")
	}
	to := t.TempDir()
	if err := a.SetLibraryLocation(to); err != nil {
		t.Fatal(err)
	}
	l.finishCover(key, library.CoverName("https://cdn.example/a.jpg", "jpg"), true)

	cache := library.LoadCache(library.CachePath(filepath.Join(to, "series.yaml")))
	if e, _ := cache.Get("https://a.example/one", ""); e.Cover != "" {
		t.Errorf("the new library's cache kept %q, want nothing from the old one", e.Cover)
	}
}
