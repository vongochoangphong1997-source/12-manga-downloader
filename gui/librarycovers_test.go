// Copyright (C) 2023-2026 Òscar Casajuana Alonso

package main

import (
	nethttp "net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elboletaire/manga-downloader/library"
)

// servedCovers is the cover route behind the middleware, serving dir, with
// next standing in for the window's own assets
func servedCovers(dir string) *httptest.Server {
	next := nethttp.HandlerFunc(func(w nethttp.ResponseWriter, _ *nethttp.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>the window</html>"))
	})

	return httptest.NewServer(coverMiddleware(func() string { return dir })(next))
}

func TestCoverMiddlewareServesACoverAndLeavesTheRestAlone(t *testing.T) {
	dir := t.TempDir()
	name := library.CoverName("https://example.test/"+t.Name(), "png")
	want := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if err := os.WriteFile(filepath.Join(dir, name), want, 0o644); err != nil {
		t.Fatal(err)
	}

	srv := servedCovers(dir)
	defer srv.Close()

	res, err := nethttp.Get(srv.URL + "/covers/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != nethttp.StatusOK {
		t.Errorf("the cover answered %d, want 200", res.StatusCode)
	}

	// everything else is the window's, whatever the path
	for _, p := range []string{"/", "/index.html", "/assets/app.js"} {
		res, err := nethttp.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if ct := res.Header.Get("Content-Type"); ct != "text/html" {
			t.Errorf("%s was answered as %q, want the window's assets", p, ct)
		}
	}
}

// A request can only name a file the app itself wrote, so no path can leave the
// covers folder and no other file of the config or cache folder is readable.
func TestCoverMiddlewareServesOnlyCoverNames(t *testing.T) {
	srv := servedCovers(t.TempDir())
	defer srv.Close()

	for _, name := range []string{
		"../gui.json",
		"..%2Fgui.json",
		"sub/dir.jpg",
		"cover.jpg",
		"",
	} {
		res, err := nethttp.Get(srv.URL + "/covers/" + name)
		if err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		res.Body.Close()
		if res.StatusCode != nethttp.StatusNotFound {
			t.Errorf("/covers/%s answered %d, want 404", name, res.StatusCode)
		}
	}

	// a cover name whose file isn't there yet must not be cached as missing:
	// the same name is downloaded later, and a cached 404 would outlive it
	res, err := nethttp.Get(srv.URL + "/covers/" + library.CoverName("not downloaded", "jpg"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != nethttp.StatusNotFound {
		t.Errorf("a cover not there answered %d, want 404", res.StatusCode)
	}
	if cc := res.Header.Get("Cache-Control"); cc != "" {
		t.Errorf("the 404 carried Cache-Control %q, want none", cc)
	}
}

func TestCoverURLPath(t *testing.T) {
	if got := coverURL(""); got != "" {
		t.Errorf("a series with no cover got %q, want no path", got)
	}
	if got := coverURL("abc.jpg"); got != "/covers/abc.jpg" {
		t.Errorf("coverURL = %q, want /covers/abc.jpg", got)
	}
}

// The queue is what gets covers for the series the cache already knows, which
// the probe never looks at again.
func TestCoversAreQueuedForTheSeriesThatWantOne(t *testing.T) {
	a := newLibraryApp(t, "series:\n  - https://a.example/one\n  - https://b.example/two\n")
	l := a.ctrl.lib

	dto := a.Library()
	if len(dto.Entries) != 2 {
		t.Fatalf("expected the two series, got %d", len(dto.Entries))
	}

	l.mu.Lock()
	queued := len(l.covers.queue)
	l.mu.Unlock()
	if queued != 2 {
		t.Errorf("queued %d lookups, want one per series", queued)
	}
}

// A cover already looked up is not queued again, which is what keeps a refresh
// (one runs after every lookup) from scraping the sites over and over.
func TestACoverIsLookedUpOnce(t *testing.T) {
	a := newLibraryApp(t, "series:\n  - https://a.example/one\n")
	l := a.ctrl.lib

	a.Library()
	key, ok := l.nextCover()
	if !ok {
		t.Fatal("expected the series to be queued")
	}
	// the lookup ran and found nothing: the cache keeps the time, the session the key
	l.finishCover(key, "", true)

	if _, err := a.ReloadLibrary(); err != nil {
		t.Fatal(err)
	}
	l.mu.Lock()
	queued := len(l.covers.queue)
	l.mu.Unlock()
	if queued != 0 {
		t.Errorf("queued %d lookups after one ran, want none", queued)
	}

	// and the cache says so too, so the next start leaves it alone as well
	cache := library.LoadCache(library.CachePath(l.path))
	if cache.WantsCover("https://a.example/one", "", time.Now()) {
		t.Error("expected the cache to hold the lookup's time")
	}
}

// A found cover reaches the window's view of the series.
func TestAFoundCoverShowsInTheEntry(t *testing.T) {
	a := newLibraryApp(t, "series:\n  - https://a.example/one\n")
	l := a.ctrl.lib
	a.Library()

	key, ok := l.nextCover()
	if !ok {
		t.Fatal("expected the series to be queued")
	}
	name := library.CoverName("https://cdn.example/a.jpg", "jpg")
	// the entry shows a cover whose file is there, so the window never asks the
	// asset server for one it hasn't got
	if err := os.MkdirAll(l.coverDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.coverDir(), name), []byte("jpg"), 0o644); err != nil {
		t.Fatal(err)
	}
	l.finishCover(key, name, true)

	dto := a.Library()
	if len(dto.Entries) != 1 {
		t.Fatalf("expected the one series, got %d", len(dto.Entries))
	}
	if want := "/covers/" + name; dto.Entries[0].Cover != want {
		t.Errorf("cover = %q, want %q", dto.Entries[0].Cover, want)
	}
}

// Nothing is looked up once the window is closing.
func TestStoppedCoversQueueNothing(t *testing.T) {
	a := newLibraryApp(t, "series:\n  - https://a.example/one\n")
	l := a.ctrl.lib
	l.stopCovers()

	a.Library()
	l.mu.Lock()
	queued := len(l.covers.queue)
	l.mu.Unlock()
	if queued != 0 {
		t.Errorf("queued %d lookups after the stop, want none", queued)
	}
	if _, ok := l.nextCover(); ok {
		t.Error("expected no lookup to start after the stop")
	}
}

// A failure that may pass — no network, a 500 — leaves the cache alone, so an
// app launched offline doesn't mark every series coverless until coverRetry.
func TestAPassingFailureIsNotRemembered(t *testing.T) {
	a := newLibraryApp(t, "series:\n  - https://a.example/one\n")
	l := a.ctrl.lib
	a.Library()

	key, ok := l.nextCover()
	if !ok {
		t.Fatal("expected the series to be queued")
	}
	l.finishCover(key, "", false)

	cache := library.LoadCache(library.CachePath(l.path))
	if !cache.WantsCover("https://a.example/one", "", time.Now()) {
		t.Error("expected a passing failure to leave the lookup open")
	}
}

func TestLibraryLayoutPref(t *testing.T) {
	a, _, _ := newTestApp(t, 0)

	if got := a.State().Prefs.LibraryLayout; got != "" {
		t.Errorf("the layout starts as %q, want the rows", got)
	}
	if err := a.SetLibraryLayout(LibraryLayoutGrid); err != nil {
		t.Fatalf("setting the grid: %v", err)
	}
	if got := a.State().Prefs.LibraryLayout; got != LibraryLayoutGrid {
		t.Errorf("the layout is %q, want %q", got, LibraryLayoutGrid)
	}
	// a value the window never sends (a hand-edited gui.json) falls back to the rows
	if err := a.SetLibraryLayout("mosaic"); err != nil {
		t.Fatalf("setting an unknown layout: %v", err)
	}
	if got := a.State().Prefs.LibraryLayout; got != "" {
		t.Errorf("an unknown layout became %q, want the rows", got)
	}
}
