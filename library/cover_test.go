// Copyright (C) 2023-2026 Òscar Casajuana Alonso

package library

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/elboletaire/manga-downloader/http"
)

// doc parses page as the scrape sees it
func doc(t *testing.T, page string) *goquery.Document {
	t.Helper()
	d, err := goquery.NewDocumentFromReader(strings.NewReader(page))
	if err != nil {
		t.Fatalf("parsing the page: %v", err)
	}

	return d
}

func TestCoverFromDoc(t *testing.T) {
	series, err := url.Parse("https://example.com/truyen-tranh/a-series")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, page, want string
		wantErr          bool
	}{
		{
			name: "og:image",
			page: `<html><head><meta property="og:image" content="https://cdn.example.com/thumb/a.jpg"></head></html>`,
			want: "https://cdn.example.com/thumb/a.jpg",
		},
		{
			name: "og:image wins over twitter:image",
			page: `<html><head><meta property="twitter:image" content="https://cdn.example.com/t.jpg">` +
				`<meta property="og:image" content="https://cdn.example.com/og.jpg"></head></html>`,
			want: "https://cdn.example.com/og.jpg",
		},
		{
			name: "twitter:image as the fallback",
			page: `<html><head><meta name="twitter:image" content="https://cdn.example.com/t.jpg"></head></html>`,
			want: "https://cdn.example.com/t.jpg",
		},
		{
			// a theme that states its cover with a path, not a URL
			name: "relative is resolved against the page",
			page: `<html><head><meta property="og:image" content="/images/cover.png"></head></html>`,
			want: "https://example.com/images/cover.png",
		},
		{
			name: "protocol relative takes the page's scheme",
			page: `<html><head><meta property="og:image" content="//cdn.example.com/c.jpg"></head></html>`,
			want: "https://cdn.example.com/c.jpg",
		},
		{
			name: "surrounding space is trimmed",
			page: "<html><head><meta property=\"og:image\" content=\"  https://cdn.example.com/a.jpg\n\"></head></html>",
			want: "https://cdn.example.com/a.jpg",
		},
		{
			// the app serves covers from files, so an inline one is no cover
			name:    "a data URI is refused",
			page:    `<html><head><meta property="og:image" content="data:image/gif;base64,R0lGOD"></head></html>`,
			wantErr: true,
		},
		{
			name:    "an empty cover falls through",
			page:    `<html><head><meta property="og:image" content=""></head></html>`,
			wantErr: true,
		},
		{
			name:    "no metadata at all",
			page:    `<html><head><title>A Series</title></head></html>`,
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := coverFromDoc(doc(t, tc.page), series)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected no cover, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("expected %q, got %q", tc.want, got)
			}
		})
	}
}

func TestCoverName(t *testing.T) {
	name := CoverName("https://cdn.example.com/a.jpg", "jpg")
	if !strings.HasSuffix(name, ".jpg") {
		t.Errorf("expected a .jpg name, got %q", name)
	}
	if len(name) != 64+len(".jpg") {
		t.Errorf("expected the hash and the extension, got %q", name)
	}
	// the same cover is one file, a different one another
	if again := CoverName("https://cdn.example.com/a.jpg", "jpg"); again != name {
		t.Errorf("expected %q again, got %q", name, again)
	}
	if other := CoverName("https://cdn.example.com/b.jpg", "jpg"); other == name {
		t.Error("expected another cover to get another name")
	}
}

func TestIsCoverName(t *testing.T) {
	good := CoverName("https://cdn.example.com/a.jpg", "png")
	for _, tc := range []struct {
		name string
		want bool
	}{
		{good, true},
		{CoverName("x", "webp"), true},
		{"", false},
		{"cover.jpg", false},
		{"../../gui.json", false},
		// the right shape, but not an image this saves
		{strings.Repeat("a", 64) + ".exe", false},
		// the right extension, but not a hash
		{strings.Repeat("z", 64) + ".jpg", false},
		{strings.Repeat("a", 63) + ".jpg", false},
		{strings.Repeat("a", 64), false},
	} {
		if got := IsCoverName(tc.name); got != tc.want {
			t.Errorf("IsCoverName(%q) = %v, expected %v", tc.name, got, tc.want)
		}
	}
}

func TestCoverSettled(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"found one", nil, true},
		{"the page states none", ErrNoCover, true},
		{"the site needs a browser", ErrCoverNeedsBrowser, true},
		{"what it stated isn't an image", fmt.Errorf("x: %w", ErrNotAnImage), true},
		{"the cover isn't there", &http.StatusError{Code: 404}, true},
		{"the cover is gone", &http.StatusError{Code: 410}, true},
		// these may well work at the next try, so the lookup stays open
		{"the host is down", &http.StatusError{Code: 500}, false},
		{"rate limited", &http.StatusError{Code: 429}, false},
		{"forbidden, which a referer may fix", &http.StatusError{Code: 403}, false},
		{"no network", errors.New("dial tcp: no such host"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := CoverSettled(tc.err); got != tc.want {
				t.Errorf("CoverSettled(%v) = %v, expected %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestCacheRecordCover(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, cacheName)
	now := time.Now()

	cache := LoadCache(path)
	// a series the cache knows nothing of wants a cover
	if !cache.WantsCover("https://example.com/a", "", now) {
		t.Error("expected an unknown series to want a cover")
	}
	cache.RecordCover("https://example.com/a", "", "abc.jpg", now)
	if err := cache.Save(path); err != nil {
		t.Fatalf("saving: %v", err)
	}

	read := LoadCache(path)
	e, ok := read.Get("https://example.com/a", "")
	if !ok || e.Cover != "abc.jpg" {
		t.Fatalf("expected the cover to survive the save, got %+v", e)
	}
	if read.WantsCover("https://example.com/a", "", now) {
		t.Error("expected a series with a cover not to want another lookup")
	}
}

func TestWantsCoverRetriesAfterAWhile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, cacheName)
	now := time.Now()

	cache := LoadCache(path)
	// a lookup that found nothing still writes the time
	cache.RecordCover("https://example.com/a", "", "", now)
	if cache.WantsCover("https://example.com/a", "", now) {
		t.Error("expected a fruitless lookup not to be repeated at once")
	}
	if !cache.WantsCover("https://example.com/a", "", now.Add(coverRetry+time.Minute)) {
		t.Error("expected the lookup to be retried after coverRetry")
	}
}

// A cover is written by the app alone, so the file an older version or the CLI
// wrote must keep loading, and the version must stay 1.
func TestCoverIsAdditiveToTheCacheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, cacheName)

	cache := LoadCache(path)
	cache.Set("https://example.com/a", "", CacheEntry{Title: "A", Chapters: 3})
	if err := cache.Save(path); err != nil {
		t.Fatalf("saving: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "cover") {
		t.Errorf("expected no cover key for a series without one:\n%s", data)
	}
	if !strings.Contains(string(data), `"version": 1`) && !strings.Contains(string(data), `"version":1`) {
		t.Errorf("expected the version to stay 1:\n%s", data)
	}
}
