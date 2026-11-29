// Copyright (C) 2023-2026 Òscar Casajuana Alonso

package grabber

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// nettruyenSeries is a trimmed NetTruyen series page: two of its rows, the
// gOpts block, and the title
const nettruyenSeries = `<html><body>
<article id="item-detail"><h1 class="title-detail">Ánh Sáng Arad</h1></article>
<div class="list-chapter" id="nt_listchapter"><nav><ul id="chapter_list">
<li class="row"><div class="col-xs-5 chapter"><a href="/truyen-tranh/anh-sang-arad/chapter-98/98" data-id="98">Chapter 98</a></div></li>
<li class="row"><div class="col-xs-5 chapter"><a href="/truyen-tranh/anh-sang-arad/chapter-97/97" data-id="97">Chapter 97</a></div></li>
</ul><a class="view-more hidden" href="#">Xem thêm</a></nav></div>
<script>gOpts.comicSlug = 'anh-sang-arad'; gOpts.comicId = '25941'; gOpts.comicName = 'Ánh Sáng Arad';</script>
</body></html>`

// nettruyenReader is a trimmed reader page, linking back to its series
const nettruyenReader = `<html><body>
<a class="home backward" href="/truyen-tranh/anh-sang-arad-25941#nt_listchapter">back</a>
<div class="reading-detail box_doc">
<div class='page-chapter'><img class='lozad' src='data:image/gif;base64,R0lGOD' data-src='//cdn.example/anh-sang-arad/95/0.jpg' data-sv1='https://sv1.example/0.jpg'></div>
<div class='page-chapter'><img class='lozad' data-sv1='https://sv1.example/1.jpg'></div>
</div>
<script>gOpts.comicId = '25941'; gOpts.comicName = 'Ánh Sáng Arad';</script>
</body></html>`

const nettruyenList = `{"data":[
{"comic_id":25941,"chapter_id":98,"chapter_name":"Chapter 98","chapter_slug":"chapter-98","chapter_num":98},
{"comic_id":25941,"chapter_id":94,"chapter_name":"Chapter 95","chapter_slug":"chapter-95","chapter_num":95},
{"comic_id":25941,"chapter_id":1,"chapter_name":"Chapter 1","chapter_slug":"chuong-1","chapter_num":1}]}`

func nettruyenServer(t *testing.T, list string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/truyen-tranh/anh-sang-arad-25941", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(nettruyenSeries))
	})
	mux.HandleFunc("/truyen-tranh/anh-sang-arad/chapter-95/94", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(nettruyenReader))
	})
	mux.HandleFunc("/Comic/Services/ComicService.asmx/ChapterList", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("slug") != "anh-sang-arad" || r.URL.Query().Get("comicId") != "25941" {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		if list == "" {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(list))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestNettruyenMarkup(t *testing.T) {
	cases := map[string]bool{
		nettruyenSeries: true,
		nettruyenReader: true,
		`<div id="nt_listchapter"></div>`: false, // the theme without the platform's gOpts
		`<script>gOpts.comicId = '1';</script>`: false,
	}
	for body, want := range cases {
		if got := nettruyenMarkup(body); got != want {
			t.Errorf("nettruyenMarkup(%.40q) = %v, want %v", body, got, want)
		}
	}
}

func TestNettruyenTest(t *testing.T) {
	srv := nettruyenServer(t, nettruyenList)
	for _, path := range []string{"/truyen-tranh/anh-sang-arad-25941", "/truyen-tranh/anh-sang-arad/chapter-95/94"} {
		n := NewNettruyen(&Grabber{URL: srv.URL + path, Settings: &Settings{}})
		if ok, err := n.Test(); !ok || err != nil {
			t.Errorf("Test(%s) = %v, %v; want true", path, ok, err)
		}
	}
	n := NewNettruyen(&Grabber{URL: srv.URL + "/", Settings: &Settings{}})
	if ok, _ := n.Test(); ok {
		t.Errorf("Test(/) = true, want false for the home page")
	}
}

func TestNettruyenChaptersFromAPI(t *testing.T) {
	srv := nettruyenServer(t, nettruyenList)
	n := NewNettruyen(&Grabber{URL: srv.URL + "/truyen-tranh/anh-sang-arad-25941", Settings: &Settings{}})

	title, err := n.FetchTitle()
	if err != nil || title != "Ánh Sáng Arad" {
		t.Fatalf("FetchTitle() = %q, %v", title, err)
	}
	chapters, errs := n.FetchChapters()
	if len(errs) > 0 {
		t.Fatalf("FetchChapters() errors: %v", errs)
	}
	if len(chapters) != 3 {
		t.Fatalf("got %d chapters, want the API's 3 (not the page's 2 rows)", len(chapters))
	}
	c := chapters[1].(*NettruyenChapter)
	if c.Number != 95 || c.ID != "94" || ChapterLabel(c) != "Chapter 95" {
		t.Errorf("chapter 95 = {Number %v, ID %q, Label %q}", c.Number, c.ID, ChapterLabel(c))
	}
	if want := srv.URL + "/truyen-tranh/anh-sang-arad/chapter-95/94"; c.URL != want {
		t.Errorf("chapter 95 URL = %q, want %q", c.URL, want)
	}
}

func TestNettruyenChaptersFallBackToRows(t *testing.T) {
	srv := nettruyenServer(t, "")
	n := NewNettruyen(&Grabber{URL: srv.URL + "/truyen-tranh/anh-sang-arad-25941", Settings: &Settings{}})

	chapters, errs := n.FetchChapters()
	if len(errs) > 0 {
		t.Fatalf("FetchChapters() errors: %v", errs)
	}
	if len(chapters) != 2 || chapters[0].GetNumber() != 98 || chapters[1].GetNumber() != 97 {
		t.Fatalf("got %d chapters, want the page's rows 98 and 97", len(chapters))
	}
}

func TestNettruyenChapterURLLoadsSeries(t *testing.T) {
	srv := nettruyenServer(t, nettruyenList)
	n := NewNettruyen(&Grabber{URL: srv.URL + "/truyen-tranh/anh-sang-arad/chapter-95/94", Settings: &Settings{}})

	if _, err := n.FetchTitle(); err != nil {
		t.Fatalf("FetchTitle(): %v", err)
	}
	if want := srv.URL + "/truyen-tranh/anh-sang-arad-25941"; n.URL != want {
		t.Errorf("URL = %q, want the series %q", n.URL, want)
	}
}

func TestNettruyenFetchChapter(t *testing.T) {
	srv := nettruyenServer(t, nettruyenList)
	n := NewNettruyen(&Grabber{URL: srv.URL + "/truyen-tranh/anh-sang-arad-25941", Settings: &Settings{}})
	chapters, errs := n.FetchChapters()
	if len(errs) > 0 {
		t.Fatalf("FetchChapters() errors: %v", errs)
	}

	chapter, err := n.FetchChapter(chapters[1])
	if err != nil {
		t.Fatalf("FetchChapter(): %v", err)
	}
	want := []string{"https://cdn.example/anh-sang-arad/95/0.jpg", "https://sv1.example/1.jpg"}
	if len(chapter.Pages) != len(want) {
		t.Fatalf("got %d pages, want %d", len(chapter.Pages), len(want))
	}
	for i, page := range chapter.Pages {
		if page.URL != want[i] || page.Number != int64(i+1) {
			t.Errorf("page %d = {%d %q}, want {%d %q}", i, page.Number, page.URL, i+1, want[i])
		}
		if strings.HasPrefix(page.URL, "data:") {
			t.Errorf("page %d kept the placeholder", i)
		}
	}
}
