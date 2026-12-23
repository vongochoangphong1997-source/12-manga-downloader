// Copyright (C) 2023-2026 Òscar Casajuana Alonso

package library

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	nethttp "net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/elboletaire/manga-downloader/browser"
	"github.com/elboletaire/manga-downloader/http"
	"github.com/elboletaire/manga-downloader/packer/imgfmt"
)

// Covers are read off the series page's own metadata rather than from the
// grabbers: every manga platform states its cover in og:image (or
// twitter:image), so one scrape serves every site without a method on
// grabber.Site, which the grabbers' test fakes (they embed the interface, not
// the struct) could not satisfy anyway.
//
// A cover is best-effort throughout: it is never an error that reaches a
// listing or a download, only an empty cover and a placeholder in the app.

// maxCoverBytes caps both the page scraped for a cover and the image saved, so
// a host answering a cover request with something huge can't fill the disk
const maxCoverBytes = 8 << 20 // 8 MiB

// ErrNoCover is CoverURL's error when the page states no cover of its own
var ErrNoCover = errors.New("no cover in the page metadata")

// ErrNotAnImage is SaveCover's error for a cover whose bytes aren't an image
var ErrNotAnImage = errors.New("not an image")

// ErrCoverNeedsBrowser is CoverURL's error for a host that only answers a real
// browser. The scrape makes a plain request on purpose (it must never open a
// window behind the user), so those hosts simply have no cover.
var ErrCoverNeedsBrowser = errors.New("the site needs a browser")

// coverMeta are the metadata properties holding a page's cover, best first.
// og:image is what every manga platform sets; twitter:image is the fallback a
// few themes set instead.
var coverMeta = []string{
	`meta[property="og:image"]`,
	`meta[property="og:image:url"]`,
	`meta[name="og:image"]`,
	`meta[property="twitter:image"]`,
	`meta[name="twitter:image"]`,
}

// CoverURL is the cover image of the series page at pageURL, read off its
// metadata. The returned URL is absolute, resolved against the page.
//
// It makes one plain GET and never opens a browser: a host browser.NeedsVisible
// reports is refused with ErrCoverNeedsBrowser instead.
func CoverURL(pageURL string) (string, error) {
	page, err := url.Parse(pageURL)
	if err != nil {
		return "", err
	}
	if browser.NeedsVisible(pageURL) {
		return "", ErrCoverNeedsBrowser
	}

	body, err := http.Get(http.RequestParams{URL: pageURL, Referer: page.Scheme + "://" + page.Host + "/"})
	if err != nil {
		return "", err
	}
	defer body.Close()

	doc, err := goquery.NewDocumentFromReader(io.LimitReader(body, maxCoverBytes))
	if err != nil {
		return "", err
	}

	return coverFromDoc(doc, page)
}

// coverFromDoc reads the cover out of an already parsed page, resolved against
// it. It is the half of CoverURL the tests drive without a request.
func coverFromDoc(doc *goquery.Document, page *url.URL) (string, error) {
	for _, selector := range coverMeta {
		content, ok := doc.Find(selector).First().Attr("content")
		if !ok {
			continue
		}
		if abs := absoluteCover(strings.TrimSpace(content), page); abs != "" {
			return abs, nil
		}
	}

	return "", ErrNoCover
}

// absoluteCover resolves a cover's src against the page it was read from,
// returning "" for one that isn't a usable http(s) URL. A data: URI is refused:
// the app serves covers from files, and such a cover is a placeholder anyway.
func absoluteCover(src string, page *url.URL) string {
	if src == "" || strings.HasPrefix(src, "data:") {
		return ""
	}
	ref, err := url.Parse(src)
	if err != nil {
		return ""
	}
	abs := page.ResolveReference(ref)
	if abs.Scheme != "http" && abs.Scheme != "https" {
		return ""
	}

	return abs.String()
}

// CoverName is the file name a cover URL is saved under: its hash and the
// format of the bytes, so two series sharing a cover share one file and a
// changed cover is another one. ext is the short name imgfmt.Sniff returns.
func CoverName(coverURL, ext string) string {
	sum := sha256.Sum256([]byte(coverURL))
	return hex.EncodeToString(sum[:]) + "." + ext
}

// coverNamePattern reports whether name is one CoverName built: 64 hex digits,
// a dot and a known image extension. The app's asset middleware checks a
// request's name with it, so a path can never leave the covers folder.
func coverNamePattern(name string) bool {
	base, ext, ok := strings.Cut(name, ".")
	if !ok || len(base) != sha256.Size*2 {
		return false
	}
	for _, c := range base {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}

	return coverExts[ext]
}

// coverExts are the formats a cover is saved as, which is what imgfmt.Sniff
// recognises. A cover in a format the webview can't show (avif) is kept all the
// same: refusing it would cost the lookup again at every start.
var coverExts = map[string]bool{"avif": true, "gif": true, "jpg": true, "png": true, "webp": true}

// IsCoverName reports whether name is a cover file name, for the app's asset
// server, which serves only names this built.
func IsCoverName(name string) bool { return coverNamePattern(name) }

// SaveCover downloads the cover at coverURL into dir and returns its file name.
// referer is the series page it was read from: cover CDNs commonly refuse a
// request that carries none (a 403 hotlink page), so it is always sent.
//
// A cover already in dir under the same name is not downloaded again.
func SaveCover(dir, coverURL, referer string) (string, error) {
	data, err := fetchCover(coverURL, referer)
	if err != nil {
		return "", err
	}
	ext := imgfmt.Sniff(data)
	if ext == "" {
		return "", fmt.Errorf("%s: %w", coverURL, ErrNotAnImage)
	}

	name := CoverName(coverURL, ext)
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); err == nil {
		return name, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := writeFileAtomic(path, data, 0o644); err != nil {
		return "", err
	}

	return name, nil
}

// CoverSettled reports whether err is a lookup's final word on a series: the
// page states no cover, it needs a browser, what it stated isn't an image, or
// the host answered that it isn't there. Those are worth remembering, so the
// series isn't scraped again at every start.
//
// Anything else is passing — no network, a 500, a rate limit — and is left
// unrecorded, or an app launched offline would mark every series coverless for
// a week.
func CoverSettled(err error) bool {
	if err == nil {
		return true
	}
	if errors.Is(err, ErrNoCover) || errors.Is(err, ErrCoverNeedsBrowser) || errors.Is(err, ErrNotAnImage) {
		return true
	}
	var status *http.StatusError
	if errors.As(err, &status) {
		return status.Code == nethttp.StatusNotFound || status.Code == nethttp.StatusGone
	}

	return false
}

// fetchCover reads the cover's bytes, at most maxCoverBytes of them
func fetchCover(coverURL, referer string) ([]byte, error) {
	body, err := http.Get(http.RequestParams{URL: coverURL, Referer: referer, Accept: http.ImageAccept})
	if err != nil {
		return nil, err
	}
	defer body.Close()

	return io.ReadAll(io.LimitReader(body, maxCoverBytes))
}
