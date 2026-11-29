// Copyright (C) 2023-2026 Òscar Casajuana Alonso

package grabber

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/elboletaire/manga-downloader/browser"
	"github.com/elboletaire/manga-downloader/http"
)

// Nettruyen reads the NetTruyen platform (Vietnamese; nettruyenar.com and its
// many mirrors, which move domain often). The series page renders only the
// newest 20 chapter rows behind a "Xem thêm" button; the full list comes from
// /Comic/Services/ComicService.asmx/ChapterList, keyed by the slug and id the
// page sets in gOpts. Readers ship every page as an <img> in the HTML.
//
// It is matched by markup, not domain: every page of the platform sets
// gOpts.comicId, and series pages carry #nt_listchapter.
type Nettruyen struct {
	*Grabber
	doc     *goquery.Document
	comicID string
	slug    string
}

// NettruyenChapter is a chapter of a NetTruyen series, its ID the chapter_id
type NettruyenChapter struct {
	Chapter
	URL string
}

// nettruyenComicIDRe captures the series id every page of the platform sets
var nettruyenComicIDRe = regexp.MustCompile(`gOpts\.comicId\s*=\s*'(\d+)'`)

// nettruyenSlugRe captures the series slug the series page sets
var nettruyenSlugRe = regexp.MustCompile(`gOpts\.comicSlug\s*=\s*'([^']+)'`)

// nettruyenSeriesSlugRe captures the slug of a /truyen-tranh/{slug}-{id} series path
var nettruyenSeriesSlugRe = regexp.MustCompile(`/truyen-tranh/([^/?#]+)-\d+/?$`)

// nettruyenChapterNumRe reads a chapter number from a row's text or URL
var nettruyenChapterNumRe = regexp.MustCompile(`(?i)(?:chapter|chương|chap)[-\s]*(\d+(?:[.-]\d+)?)`)

func NewNettruyen(g *Grabber) *Nettruyen {
	return &Nettruyen{Grabber: g}
}

// Test fetches the page (shared with the other markup testers) and matches the
// platform's gOpts.comicId plus its chapter list or reader markup
func (n *Nettruyen) Test() (bool, error) {
	u, err := url.Parse(n.URL)
	if err != nil || u.Path == "" || u.Path == "/" || browser.NeedsVisible(n.URL) {
		return false, nil
	}
	body, err := n.identifyPage(n.URL)
	if err != nil {
		return false, nil
	}
	return nettruyenMarkup(body), nil
}

// nettruyenMarkup reports whether a page is a NetTruyen series or reader page
func nettruyenMarkup(body string) bool {
	if !nettruyenComicIDRe.MatchString(body) {
		return false
	}
	return strings.Contains(body, `id="nt_listchapter"`) || strings.Contains(body, "page-chapter")
}

// load fetches the series page once, following a reader's link back to its
// series first, and reads the series id and slug from it
func (n *Nettruyen) load() error {
	if n.doc != nil {
		return nil
	}
	doc, err := n.fetchDoc(n.URL)
	if err != nil {
		return err
	}
	if doc.Find("#nt_listchapter").Length() == 0 {
		// a reader page: its "back" link and breadcrumb name the series
		href := ""
		for _, sel := range []string{"a.home.backward", ".breadcrumb li:last-child a", "a.itemcrumb.active"} {
			if h, ok := doc.Find(sel).Last().Attr("href"); ok && h != "" {
				href = h
				break
			}
		}
		if href == "" {
			return errSeriesNotFound(n.URL)
		}
		seriesURL, err := n.absURL(href)
		if err != nil {
			return err
		}
		if i := strings.IndexByte(seriesURL, '#'); i >= 0 {
			seriesURL = seriesURL[:i]
		}
		n.URL = seriesURL
		if doc, err = n.fetchDoc(n.URL); err != nil {
			return err
		}
		if doc.Find("#nt_listchapter").Length() == 0 {
			return errSeriesNotFound(n.URL)
		}
	}

	html, _ := doc.Html()
	if m := nettruyenComicIDRe.FindStringSubmatch(html); m != nil {
		n.comicID = m[1]
	}
	if m := nettruyenSlugRe.FindStringSubmatch(html); m != nil {
		n.slug = m[1]
	} else if m := nettruyenSeriesSlugRe.FindStringSubmatch(n.URL); m != nil {
		n.slug = m[1]
	}
	n.doc = doc
	return nil
}

// fetchDoc fetches and parses a page of the site
func (n *Nettruyen) fetchDoc(rawURL string) (*goquery.Document, error) {
	body, err := http.Get(http.RequestParams{URL: rawURL, Referer: n.BaseUrl()})
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return goquery.NewDocumentFromReader(body)
}

// absURL resolves a link of the site against its base URL
func (n *Nettruyen) absURL(href string) (string, error) {
	base, err := url.Parse(n.URL)
	if err != nil {
		return "", err
	}
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return "", err
	}
	return base.ResolveReference(ref).String(), nil
}

// FetchTitle returns the series title
func (n *Nettruyen) FetchTitle() (string, error) {
	if err := n.load(); err != nil {
		return "", err
	}
	title := strings.TrimSpace(n.doc.Find("h1.title-detail").First().Text())
	if title == "" {
		title = strings.TrimSpace(n.doc.Find("#item-detail h1, article h1").First().Text())
	}
	if title == "" {
		return "", fmt.Errorf("nettruyen: no title found on %s", n.URL)
	}
	return sanitizeTitle(title), nil
}

// nettruyenListItem is one chapter of the ChapterList API
type nettruyenListItem struct {
	ChapterID   int64   `json:"chapter_id"`
	ChapterName string  `json:"chapter_name"`
	ChapterSlug string  `json:"chapter_slug"`
	ChapterNum  float64 `json:"chapter_num"`
}

// FetchChapters returns every chapter of the series from the ChapterList API,
// falling back to the rows the series page renders when the API fails
func (n *Nettruyen) FetchChapters() (Filterables, []error) {
	if err := n.load(); err != nil {
		return nil, []error{err}
	}

	chapters, err := n.fetchChapterList()
	if err == nil && len(chapters) > 0 {
		return chapters, nil
	}

	rows := n.chaptersFromRows()
	if len(rows) == 0 {
		if err == nil {
			err = fmt.Errorf("nettruyen: no chapters found on %s", n.URL)
		}
		return nil, []error{err}
	}
	return rows, nil
}

// fetchChapterList reads the whole chapter list from the platform's API
func (n *Nettruyen) fetchChapterList() (Filterables, error) {
	if n.comicID == "" || n.slug == "" {
		return nil, fmt.Errorf("nettruyen: no series id or slug on %s", n.URL)
	}
	query := url.Values{"slug": {n.slug}, "comicId": {n.comicID}}
	body, err := http.GetText(http.RequestParams{
		URL:     n.BaseUrl() + "/Comic/Services/ComicService.asmx/ChapterList?" + query.Encode(),
		Referer: n.URL,
	})
	if err != nil {
		return nil, err
	}

	feed := struct {
		Data []nettruyenListItem `json:"data"`
	}{}
	if err = json.Unmarshal([]byte(body), &feed); err != nil {
		return nil, fmt.Errorf("nettruyen: chapter list: %w", err)
	}

	chapters := Filterables{}
	for _, item := range feed.Data {
		if item.ChapterSlug == "" {
			continue
		}
		id := strconv.FormatInt(item.ChapterID, 10)
		chapters = append(chapters, &NettruyenChapter{
			Chapter: Chapter{
				Title:  item.ChapterName,
				Number: item.ChapterNum,
				ID:     id,
				Label:  Label{Style: LabelNumbered},
			},
			URL: n.BaseUrl() + "/truyen-tranh/" + url.PathEscape(n.slug) + "/" +
				url.PathEscape(item.ChapterSlug) + "/" + id,
		})
	}
	return chapters, nil
}

// chaptersFromRows reads the chapter rows the series page renders (the newest
// ones only), for when the API is unavailable
func (n *Nettruyen) chaptersFromRows() Filterables {
	chapters := Filterables{}
	n.doc.Find("#nt_listchapter .chapter a").Each(func(_ int, a *goquery.Selection) {
		href, _ := a.Attr("href")
		if href == "" {
			return
		}
		link, err := n.absURL(href)
		if err != nil {
			return
		}
		text := strings.TrimSpace(a.Text())
		m := nettruyenChapterNumRe.FindStringSubmatch(text)
		if m == nil {
			m = nettruyenChapterNumRe.FindStringSubmatch(link)
		}
		if m == nil {
			return
		}
		num, err := strconv.ParseFloat(strings.Replace(m[1], "-", ".", 1), 64)
		if err != nil {
			return
		}
		id, _ := a.Attr("data-id")
		chapters = append(chapters, &NettruyenChapter{
			Chapter: Chapter{
				Title:  text,
				Number: num,
				ID:     id,
				Label:  Label{Style: LabelNumbered},
			},
			URL: link,
		})
	})
	return chapters
}

// FetchChapter fetches a reader page and lists its images
func (n *Nettruyen) FetchChapter(f Filterable) (*Chapter, error) {
	nchap := f.(*NettruyenChapter)
	doc, err := n.fetchDoc(nchap.URL)
	if err != nil {
		return nil, err
	}

	chapter := &Chapter{
		Title:  f.GetTitle(),
		Label:  labelOf(f),
		Number: f.GetNumber(),
		ID:     nchap.ID,
	}
	doc.Find(".reading-detail .page-chapter img").Each(func(_ int, img *goquery.Selection) {
		src := nettruyenImageURL(img)
		if src == "" {
			return
		}
		chapter.Pages = append(chapter.Pages, Page{
			Number: int64(len(chapter.Pages) + 1),
			URL:    src,
		})
	})
	if len(chapter.Pages) == 0 {
		return nil, fmt.Errorf("nettruyen: no pages found on %s", nchap.URL)
	}
	chapter.PagesCount = int64(len(chapter.Pages))
	return chapter, nil
}

// nettruyenImageURL is a reader image's real URL: the lazy loader's data-src,
// or one of the mirror servers, before the src placeholder
func nettruyenImageURL(img *goquery.Selection) string {
	for _, attr := range []string{"data-src", "data-sv1", "data-sv2", "data-original", "src"} {
		v := strings.TrimSpace(img.AttrOr(attr, ""))
		if v == "" || strings.HasPrefix(v, "data:") {
			continue
		}
		if strings.HasPrefix(v, "//") {
			v = "https:" + v
		}
		return v
	}
	return ""
}
