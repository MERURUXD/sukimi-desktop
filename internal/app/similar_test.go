package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/MERURUXD/sukimi-desktop/internal/anilist"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// offlineAniList fails the test if anything asks AniList without a fixture for it.
func offlineAniList(t *testing.T) *anilist.Client {
	t.Helper()
	client, err := anilist.NewClient(startMemServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("AniList was asked without a fixture")
		w.WriteHeader(http.StatusServiceUnavailable)
	})), nil)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

type fakeWork struct {
	id                      int64
	mal                     int64
	native, chinese         string
	author                  string
	status                  string
	chapters, score         int
	adult                   bool
	genres                  []string
	summary                 string
	recommendations, series []int64
}

// fakeAniList serves invented works in AniList's format.
type fakeAniList struct {
	mu     sync.Mutex
	works  []fakeWork
	asked  []string // "id:1", "mal:1", or "search:title"
	status int      // Answers with this HTTP status when set.
	covers string
}

func (f *fakeAniList) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

func (f *fakeAniList) media(w fakeWork) map[string]any {
	return map[string]any{
		"id": w.id, "idMal": w.mal, "type": "MANGA", "format": "MANGA", "status": w.status, "chapters": w.chapters, "averageScore": w.score,
		"isAdult": w.adult, "genres": w.genres, "synonyms": []string{w.chinese}, "siteUrl": fmt.Sprintf("https://anilist.co/manga/%d", w.id),
		"title": map[string]any{"native": w.native, "romaji": fmt.Sprintf("Kakuu %d", w.id)}, "description": w.summary,
		"coverImage": map[string]any{"large": f.covers + "/" + strconv.FormatInt(w.id, 10)},
		"staff":      map[string]any{"edges": []any{map[string]any{"role": "Story & Art", "node": map[string]any{"name": map[string]any{"native": w.author}}}}},
	}
}

func (f *fakeAniList) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var req struct {
		Variables struct {
			ID, MAL int64
			Q       string
		}
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	v := req.Variables
	switch {
	case v.Q != "":
		f.asked = append(f.asked, "search:"+v.Q)
	case v.MAL > 0:
		f.asked = append(f.asked, fmt.Sprintf("mal:%d", v.MAL))
	default:
		f.asked = append(f.asked, fmt.Sprintf("id:%d", v.ID))
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	byID := func(id int64) map[string]any {
		i := slices.IndexFunc(f.works, func(w fakeWork) bool { return w.id == id })
		return f.media(f.works[i])
	}
	if v.Q != "" {
		found := []any{}
		for _, work := range f.works {
			if strings.Contains(work.chinese, v.Q) || strings.Contains(work.native, v.Q) {
				found = append(found, f.media(work))
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"Page": map[string]any{"media": found}}})
		return
	}
	i := slices.IndexFunc(f.works, func(w fakeWork) bool { return v.ID > 0 && w.id == v.ID || v.MAL > 0 && w.mal == v.MAL })
	if i < 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	media := f.media(f.works[i])
	nodes, edges := []any{}, []any{}
	for n, id := range f.works[i].recommendations {
		nodes = append(nodes, map[string]any{"rating": 100 - n, "mediaRecommendation": byID(id)})
	}
	for _, id := range f.works[i].series {
		edges = append(edges, map[string]any{"relationType": "SIDE_STORY", "node": byID(id)})
	}
	media["recommendations"], media["relations"] = map[string]any{"nodes": nodes}, map[string]any{"edges": edges}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"Media": media}})
}

// Everything here is invented. "虚构作品 2" is in the fake library.
var fakeSimilarWorks = []fakeWork{
	{id: 1, mal: 101, native: "架空の作品 一", chinese: "虚构作品 1", author: "山野透", status: "RELEASING", score: 87, genres: []string{"Adventure", "Fantasy", "Travel", "Slice of Life"},
		recommendations: []int64{2, 3, 4, 5, 6, 7, 8, 9, 10}, series: []int64{11}},
	{id: 2, native: "架空の作品 二", chinese: "虚构作品 2", author: "水原澄", status: "FINISHED", chapters: 86, score: 84, genres: []string{"Adventure", "Fantasy", "Drama"}},
	{id: 3, native: "灯台守の手紙", chinese: "灯塔守的信", author: "森下灯", status: "RELEASING", score: 88, genres: []string{"Drama", "Fantasy", "Travel", "Coastal"}, recommendations: []int64{1, 5, 7},
		summary: "A lighthouse keeper answers letters that arrive a hundred years late. One of them is addressed to the keeper by name."},
	{id: 4, native: "雨の駅", chinese: "雨中车站", author: "小川渚", status: "FINISHED", chapters: 42, score: 79, genres: []string{"Slice of Life", "Drama"}, summary: "Strangers share one bench."},
	{id: 5, native: "硝子の森", chinese: "玻璃森林", author: "白井遥", status: "HIATUS", score: 82, genres: []string{"Adventure", "Mystery", "Fantasy"}},
	{id: 6, native: "夜更けの珈琲店", chinese: "深夜咖啡店", author: "谷口湊", status: "RELEASING", score: 76, genres: []string{"Slice of Life", "Food"}},
	{id: 7, native: "星を運ぶ船", chinese: "运送星星的船", author: "北川悠", status: "FINISHED", chapters: 120, score: 90, genres: []string{"Adventure", "Sci-Fi", "Travel"}},
	{id: 8, native: "月下の庭師", chinese: "月下园丁", author: "庭野葵", status: "FINISHED", chapters: 31, score: 74, genres: []string{"Fantasy", "Romance"}},
	{id: 9, native: "潮風の図書館", chinese: "海风图书馆", author: "汐見栞", status: "RELEASING", score: 81, genres: []string{"Slice of Life", "Coastal"}},
	{id: 10, native: "夜の温室", chinese: "夜之温室", author: "温井黎", status: "FINISHED", chapters: 12, score: 70, adult: true, genres: []string{"Romance"}},
	{id: 11, native: "架空の作品 一 外伝", chinese: "虚构作品 1 外传", author: "山野透", status: "FINISHED", chapters: 8, score: 78, genres: []string{"Adventure", "Fantasy"}},
}

// similarConn answers source searches from a function and records them.
type similarConn struct {
	backend.Conn
	mu     sync.Mutex
	asked  []string // "source:query"
	browse func(ctx context.Context, source, query string) ([]backend.Manga, error)
}

func (c *similarConn) Browse(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
	c.mu.Lock()
	c.asked = append(c.asked, q.Source+":"+q.Query)
	browse := c.browse
	c.mu.Unlock()
	items, err := browse(ctx, q.Source, q.Query)
	return backend.Page[backend.Manga]{Items: items}, err
}

func (c *similarConn) searches() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.asked)
}

type similarHarness struct {
	*harness
	ani           *fakeAniList
	conn          *similarConn
	hold          atomic.Pointer[chan struct{}] // Covers wait for it.
	coverRequests atomic.Int32
	failCovers    atomic.Bool
}

func newSimilarHarness(t *testing.T, width, height float32) *similarHarness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	s := &similarHarness{harness: h, ani: &fakeAniList{works: fakeSimilarWorks}}
	covers := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("a cover request carried credentials")
		}
		s.coverRequests.Add(1)
		if s.failCovers.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if hold := s.hold.Load(); hold != nil {
			select {
			case <-*hold:
			case <-r.Context().Done():
				return
			}
		}
		id, _ := strconv.Atoi(strings.Trim(r.URL.Path, "/"))
		_, _ = w.Write(similarCoverPNG(id))
	}))
	t.Cleanup(covers.Close)
	h.a.trackCoverClient, s.ani.covers = covers.Client(), covers.URL
	client, err := anilist.NewClient(startMemServer(t, s.ani), nil)
	if err != nil {
		t.Fatal(err)
	}
	h.a.anilistClient = client
	h.tt.Resize(width, height)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	s.conn = &similarConn{Conn: h.a.conn, browse: func(context.Context, string, string) ([]backend.Manga, error) { return nil, nil }}
	h.a.conn = s.conn
	h.click("虚构作品 1")
	h.until("detail", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	return s
}

// similarCoverPNG draws an abstract picture that differs for each work.
func similarCoverPNG(id int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 150, 200))
	r, g, b := uint8(60+id*53%150), uint8(60+id*97%150), uint8(80+id*31%150)
	for y := range 200 {
		for x := range 150 {
			k := uint8(y / 4)
			c := color.NRGBA{r + k, g + k/2, b, 255}
			if dx, dy := x-40-id*7%70, y-70; dx*dx+dy*dy < 900 {
				c = color.NRGBA{245, 235, 215, 255}
			}
			if y > 150+(x*(id%5+1)/12)%30 {
				c = color.NRGBA{r / 2, g / 2, b / 2, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func (s *similarHarness) open() {
	s.t.Helper()
	s.click(zh.SimilarEntryAria())
	s.until("recommendations", func() bool {
		return s.a.similar != nil && s.a.similar.step().state.loaded && s.tt.HasText("灯塔守的信")
	})
	s.settle()
}

func (s *similarHarness) selected() string {
	step := s.a.similar.step()
	shown, _ := similarFiltered(s.a.similarItems(step), step)
	it, _ := similarSelected(shown, step)
	return s.a.similarTitle("zh-Hans", it.media)
}

func TestSimilarPageFromDetailAndBack(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	if got := s.ani.requests(); len(got) > 0 {
		t.Fatalf("opening a detail asked AniList: %q", got)
	}
	s.open()
	if got := s.selected(); got != "虚构作品 2" {
		t.Errorf("selected %q, want the first recommendation", got)
	}
	if !s.tt.HasText(zh.SimilarBasisMatched("虚构作品 1")) || !s.hasNamed(zh.SimilarTileInLibrary("虚构作品 2")) {
		t.Errorf("the basis or the library mark is missing: %q", s.tt.Texts())
	}
	s.click("灯塔守的信")
	s.settle()
	if !s.tt.HasText(zh.SimilarHunt()) || !s.tt.HasText("森下灯") {
		t.Fatalf("the preview does not follow the selection: %q", s.tt.Texts())
	}
	if got := s.conn.searches(); len(got) > 0 {
		t.Fatalf("browsing recommendations searched sources: %q", got)
	}

	// Go on from a recommended work, then back step by step.
	s.click(zh.SimilarHop())
	s.until("recommendations for the second work", func() bool { return len(s.a.similar.trail) == 2 && s.a.similar.step().state.loaded })
	s.settle()
	s.tt.Key(0, ui.KeyEscape)
	s.settle()
	if len(s.a.similar.trail) != 1 || s.selected() != "灯塔守的信" {
		t.Fatalf("back left %d steps with %q selected", len(s.a.similar.trail), s.selected())
	}
	s.tt.Key(0, ui.KeyEscape)
	s.settle()
	if s.a.similar != nil || s.a.shownDetail() == nil || s.a.detail.m.title != "虚构作品 1" {
		t.Fatal("back did not return to the detail")
	}
	// The entry now knows the number.
	if !s.tt.HasText(zh.SimilarEntryCount(9)) {
		t.Errorf("the entry does not show the number: %q", s.tt.Texts())
	}
	asked := len(s.ani.requests())
	s.open()
	if got := s.ani.requests(); len(got) != asked {
		t.Errorf("opening the page again asked AniList: %q", got[asked:])
	}
}

func TestSimilarOpensLibraryWorkAndReturns(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	s.click(zh.SimilarDetails())
	s.until("detail of the library work", func() bool { d := s.a.shownDetail(); return d != nil && d.m.title == "虚构作品 2" && !d.loading })
	s.settle()
	if !s.hasNamed(zh.DetailBackTo(zh.SimilarTitle())) {
		t.Errorf("the back button does not name the page")
	}
	act(s.a.closeDetail)()
	s.settle()
	if s.a.section != sectionSimilar || s.selected() != "虚构作品 2" {
		t.Fatalf("returned to %q", s.a.section)
	}
	// The first detail is gone by now, so going back opens it again.
	act(s.a.similarBack)()
	s.until("first detail", func() bool { d := s.a.shownDetail(); return d != nil && d.m.title == "虚构作品 1" })
	if s.a.section != sectionLib {
		t.Errorf("returned to %q", s.a.section)
	}
}

// With motion on, which tests turn off, the title and the back button fade by their distance to the top edge and must be opaque at rest.
func TestSimilarTitleIsOpaqueAtRest(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	if bar := &s.a.similar.bar; bar.run <= 0 || bar.pos().Peek()-edge < bar.run {
		t.Errorf("the title rests at %v and fades over %v", bar.pos().Peek(), bar.run)
	}
}

func similarSource(id string) source { return source{id: id, name: "图源" + id, lang: "zh"} }

func TestSimilarHuntFindsWorkInSources(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	hold := make(chan struct{})
	s.conn.browse = func(ctx context.Context, src, q string) ([]backend.Manga, error) {
		if src != "1" {
			select {
			case <-hold:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return nil, nil
		}
		return []backend.Manga{{ID: 901, Title: "燈塔守的信", SourceID: src}, {ID: 902, Title: "灯塔守的信 画集", SourceID: src}}, nil
	}
	s.open()
	s.click("灯塔守的信")
	s.settle()
	s.click(zh.SimilarHunt())
	s.until("first result while other sources are still searched", func() bool {
		h := s.a.similar.hunts[3]
		same, near := h.found()
		return len(same) == 1 && len(near) == 1 && h.count().waiting > 0
	})
	s.settle()
	if !s.tt.HasText("燈塔守的信") || s.tt.HasText("灯塔守的信 画集") || !s.tt.HasText(zh.SimilarNear(1)) {
		t.Errorf("want the Traditional title first and other titles folded: %q", s.tt.Texts())
	}
	// The search goes on while another work is selected.
	s.click("雨中车站")
	s.settle()
	if s.tt.HasText("燈塔守的信") {
		t.Error("results show under another work")
	}
	close(hold)
	s.until("search finished", func() bool { return s.a.similar.hunts[3].count().waiting == 0 })
	s.click("灯塔守的信")
	s.settle()
	s.click(zh.SimilarNear(1))
	s.settle()
	if !s.tt.HasText("灯塔守的信 画集") {
		t.Error("the other titles did not unfold")
	}
	row := s.a.similar.hunts[3]
	same, _ := row.found()
	s.click(zh.SimilarOpenIn(workSourceName(same[0].m.sourceName, same[0].m.source)))
	if d := s.a.shownDetail(); d == nil || d.m.id != 901 || d.host() != sectionSimilar {
		t.Fatalf("opened %+v", d)
	}
	act(s.a.closeDetail)()
	s.settle()
	if s.selected() != "灯塔守的信" || !s.tt.HasText("燈塔守的信") {
		t.Error("the results are gone after returning")
	}
}

func TestSimilarHuntTellsFailureFromAbsence(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	down := true
	s.conn.browse = func(_ context.Context, src, _ string) ([]backend.Manga, error) {
		if src == "1" && down {
			return nil, errors.New("source is down")
		}
		return nil, nil
	}
	s.open()
	s.click("灯塔守的信")
	s.settle()
	s.click(zh.SimilarHunt())
	finished := func() bool {
		h := s.a.similar.hunts[3]
		return h.srcState.loaded && h.count().waiting == 0
	}
	s.until("search finished", finished)
	s.settle()
	total := s.a.similar.hunts[3].count().total
	if !s.tt.HasText(zh.SimilarSourcesFailed(1)) || s.shownText("都没有这部") != "" || s.tt.HasText(zh.SimilarNoSource()) {
		t.Fatalf("a source without an answer counts as an answer: %q", s.tt.Texts())
	}
	s.conn.mu.Lock()
	down = false
	s.conn.asked = nil
	s.conn.mu.Unlock()
	s.click(zh.CommonRetry())
	s.until("retry finished", finished)
	s.settle()
	for _, q := range s.conn.searches() {
		if !strings.HasPrefix(q, "1:") {
			t.Errorf("retry searched %q again", q)
		}
	}
	if s.shownText("都没有这部") == "" || total == 0 {
		t.Errorf("absence is not reported: %q", s.tt.Texts())
	}
	s.click(zh.SimilarRename())
	s.settle()
	s.conn.mu.Lock()
	s.conn.asked = nil
	s.conn.mu.Unlock()
	s.click(zh.CommonClearSearch())
	s.fillInto(zh.SimilarRenameLabel(), "另一个书名")
	s.tt.Key(0, ui.KeyEnter)
	s.until("search by the entered title", func() bool { return len(s.conn.searches()) > 0 && finished() })
	for _, q := range s.conn.searches() {
		if !strings.HasSuffix(q, ":另一个书名") && !strings.HasSuffix(q, ":另一個書名") {
			t.Errorf("searched %q", q)
		}
	}
}

func TestSimilarHuntStopsAndContinues(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	hold := make(chan struct{})
	s.conn.browse = func(ctx context.Context, _, _ string) ([]backend.Manga, error) {
		select {
		case <-hold:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	s.open()
	s.click("灯塔守的信")
	s.settle()
	s.click(zh.SimilarHunt())
	s.until("search running", func() bool { return len(s.conn.searches()) > 0 })
	s.settle()
	s.click(zh.SimilarStop())
	s.settle()
	h := s.a.similar.hunts[3]
	n := h.count()
	if n.waiting != n.total || n.failed != 0 || !s.tt.HasText(zh.SimilarStopped(n.total)) {
		t.Fatalf("after stopping: %+v, %q", n, s.tt.Texts())
	}
	close(hold)
	s.click(zh.SimilarContinue())
	s.until("search finished", func() bool { return h.count().waiting == 0 })
	if h.count().failed != 0 {
		t.Error("stopping left sources marked as failed")
	}
}

func TestSimilarFiltersAndHides(t *testing.T) {
	s := newSimilarHarness(t, 1280, 900)
	s.open()
	step := s.a.similar.step()
	act(func() { step.shelf = similarInLibrary })()
	s.settle()
	if s.tt.HasText("灯塔守的信") || s.selected() != "虚构作品 2" {
		t.Error("the library filter shows other works")
	}
	act(func() { step.shelf, step.tags = similarNotInLibrary, map[string]bool{"Travel": true, "Fantasy": true} })()
	s.settle()
	if s.selected() != "灯塔守的信" || s.tt.HasText("运送星星的船") {
		t.Errorf("tags do not all apply: selected %q", s.selected())
	}
	act(func() { step.tags["Slice of Life"] = true })()
	s.settle()
	s.click(zh.SimilarClearFilters())
	s.settle()
	s.click("灯塔守的信")
	s.settle()
	s.click(zh.SimilarHide())
	s.settle()
	if s.selected() != "雨中车站" || !slices.Equal(loadConfigFrom(s.a.cfg.path).SimilarHidden, []int64{3}) {
		t.Errorf("after hiding: %q selected, %v hidden", s.selected(), s.a.cfg.SimilarHidden)
	}
	s.click(zh.WorkUndo())
	s.settle()
	if s.selected() != "灯塔守的信" || len(s.a.cfg.SimilarHidden) != 0 {
		t.Errorf("undo left %q selected, %v hidden", s.selected(), s.a.cfg.SimilarHidden)
	}
}

func loadConfigFrom(path string) (c config) {
	data, _ := os.ReadFile(path)
	_ = json.Unmarshal(data, &c)
	return c
}

func TestSimilarFollowsNSFWSettings(t *testing.T) {
	s := newSimilarHarness(t, 1280, 900)
	s.open()
	listed := func() bool {
		return slices.ContainsFunc(s.a.similarItems(s.a.similar.step()), func(it similarItem) bool { return it.media.Adult })
	}
	act(func() { s.a.cfg.NSFWHide = "on" })()
	if listed() {
		t.Error("an adult work is listed while they are hidden")
	}
	act(func() { s.a.cfg.NSFWHide = "off" })()
	if !listed() {
		t.Error("an adult work is missing while they are not hidden")
	}
}

// Choosing another work follows the same settings, whether AniList or the library calls it one to hide.
func TestSimilarFixFollowsNSFWSettings(t *testing.T) {
	s := newSimilarHarness(t, 1280, 900)
	s.open()
	step := s.a.similar.step()
	works := slices.Clone(s.a.similarStore().results[1].Recommendations)
	i := slices.IndexFunc(works, func(m anilist.Media) bool { return m.Adult })
	adult, marked, plain := works[i], works[0], works[1]
	name := func(m anilist.Media) string { return zh.SimilarFixUse(s.a.similarTitle("zh-Hans", &m)) }
	act(func() {
		s.a.cfg.NSFWHide, s.a.cfg.NSFWBlur = "on", "off"
		s.a.marks.adult = map[string]bool{s.a.similarEntry(&marked).source: true}
		s.a.marks.rev++
		step.fix = &similarFix{state: loadState{loaded: true}, hits: []anilist.Media{adult, marked, plain}}
	})()
	s.settle()
	if s.hasNamed(name(adult)) || s.hasNamed(name(marked)) || !s.hasNamed(name(plain)) || !s.tt.HasText(zh.SimilarFixHidden(2)) {
		t.Errorf("while adult works are hidden: %q", s.tt.Texts())
	}
	act(func() { s.a.nsfwRevealed = true })()
	s.settle()
	if !s.hasNamed(name(adult)) || !s.hasNamed(name(marked)) || s.tt.HasText(zh.SimilarFixHidden(2)) {
		t.Errorf("while they are revealed: %q", s.tt.Texts())
	}
}

// Every cover on the page follows the library's marks, also where the work is only a basis or a choice.
func TestSimilarCoversFollowLibraryMarks(t *testing.T) {
	s := newSimilarHarness(t, 1280, 900)
	s.a.cfg.NSFWHide = "off"
	s.open()
	media := s.a.similarStore().results[1].Recommendations[0] // In the library.
	title := s.a.similarTitle("zh-Hans", &media)
	look := func(r ui.Rect) *image.RGBA {
		t.Helper()
		s.settle()
		full := s.tt.Image()
		k := float32(full.Bounds().Dx()) / 1280
		out := image.NewRGBA(image.Rect(0, 0, int(r.W*k), int(r.H*k)))
		draw.Draw(out, out.Bounds(), full, image.Pt(int(r.X*k), int(r.Y*k)), draw.Src)
		return out
	}
	mark := func(on bool) func() {
		return act(func() {
			s.a.marks.adult = map[string]bool{s.a.similarEntry(&media).source: on}
			s.a.marks.rev++
		})
	}
	check := func(name string, at ui.Rect) {
		t.Helper()
		mark(false)()
		clear := look(at)
		mark(true)()
		if bytes.Equal(clear.Pix, look(at).Pix) {
			t.Errorf("%s: the cover is not blurred", name)
		}
		act(func() { s.a.nsfwRevealed = true })()
		if !bytes.Equal(clear.Pix, look(at).Pix) {
			t.Errorf("%s: the cover stays blurred while revealed", name)
		}
		act(func() { s.a.nsfwRevealed = false })()
		mark(false)()
	}
	act(func() {
		s.a.similar.step().fix = &similarFix{state: loadState{loaded: true}, hits: []anilist.Media{media}}
	})()
	s.settle()
	row, ok := s.tt.Find(zh.SimilarFixUse(title))
	if !ok {
		t.Fatal("no choice")
	}
	s.until("cover", func() bool {
		cover := s.a.similarStore().covers.byURL[media.Cover]
		return cover != nil && cover.image != nil
	})
	check("choice", ui.Rect{X: row.X + rowPadX, Y: row.Y + 6, W: 33, H: 44})

	act(func() { s.a.hopSimilar(s.a.similar, media) })()
	s.until("next work", func() bool { return s.a.similar.step().state.loaded })
	act(func() { s.a.similar.step().tags = nil })()
	s.settle()
	chip, ok := s.tt.Find(title)
	if !ok {
		t.Fatal("no basis")
	}
	check("basis", ui.Rect{X: chip.X - 28, Y: chip.Y - 4, W: 20, H: 26})
}

// Library entries wait for their marks, as on Home.
func TestSimilarHidesLibraryWorksUntilMarksAreRead(t *testing.T) {
	s := newSimilarHarness(t, 1280, 900)
	s.a.cfg.NSFWHide = "on"
	s.open()
	media := &s.a.similarStore().results[1].Recommendations[0]
	lib := s.a.similarEntry(media)
	if lib == nil || s.a.nsfwPending() || s.a.similarConcealed(media, lib) {
		t.Fatal("the entry does not show once its marks are read")
	}
	act(func() { s.a.libraryLoaded = false })()
	if !s.a.nsfwPending() || !s.a.similarConcealed(media, lib) {
		t.Error("the entry shows before its marks are read")
	}
	if s.a.similarConcealed(media, nil) {
		t.Error("a work outside the library waits for marks")
	}
	act(func() { s.a.libraryLoaded = true })()
}

// Without an equal title the first hit is a guess, which must not name an adult work while they are hidden.
func TestSimilarGuessLeavesOutAdultWorks(t *testing.T) {
	works := []fakeWork{{id: 1, native: "架空 甲", chinese: "某部作品 甲", adult: true}, {id: 2, native: "架空 乙", chinese: "某部作品 乙"}}
	client, err := anilist.NewClient(startMemServer(t, &fakeAniList{works: works}), nil)
	if err != nil {
		t.Fatal(err)
	}
	for title, want := range map[string][2]int64{"某部作品": {1, 2}, "某部作品 甲": {1, 1}} {
		for i, noAdult := range []bool{false, true} {
			got, _, err := similarSeek{client: client, title: title, noAdult: noAdult}.search(context.Background())
			if err != nil || got.ID != want[i] {
				t.Errorf("%s, adult works hidden %v: work %d, %v; want %d", title, noAdult, got.ID, err, want[i])
			}
		}
	}
}

func TestSimilarIdentifiesWork(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tracks []apitest.Track
		config int64
		drop   bool // AniList does not know the title.
		want   []string
		sure   bool
	}{
		{name: "AniList binding", tracks: []apitest.Track{{ID: 5, TrackerID: 2, MangaID: 1, RemoteID: "3"}}, want: []string{"id:3"}, sure: true},
		{name: "MyAnimeList binding", tracks: []apitest.Track{{ID: 5, TrackerID: 3, MangaID: 1, RemoteID: "101"}}, want: []string{"mal:101"}, sure: true},
		{name: "binding to a removed entry", tracks: []apitest.Track{{ID: 5, TrackerID: 2, MangaID: 1, RemoteID: "999"}}, want: []string{"id:999", "search:虚构作品 1", "id:1"}, sure: true},
		{name: "title", want: []string{"search:虚构作品 1", "id:1"}, sure: true},
		{name: "chosen before", config: 4, want: []string{"id:4"}, sure: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSimilarHarness(t, 1280, 800)
			s.fake.SetTrackers([]apitest.Tracker{{ID: 2, Name: "AniList", IsLoggedIn: true}, {ID: 3, Name: "MyAnimeList", IsLoggedIn: true}})
			s.fake.SetTracks(tc.tracks)
			if tc.config > 0 {
				s.a.cfg.SimilarWorks = map[string]int64{s.a.similarKey(s.a.detail.m): tc.config}
			}
			s.click(zh.SimilarEntryAria())
			s.until("recommendations", func() bool { return s.a.similar.step().state.loaded })
			if got := s.ani.requests(); !slices.Equal(got, tc.want) || s.a.similar.step().sure != tc.sure {
				t.Errorf("asked %q (sure %v), want %q", got, s.a.similar.step().sure, tc.want)
			}
		})
	}
}

func TestSimilarMissingWorkCanBeChosen(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.ani.works = slices.Clone(fakeSimilarWorks)
	s.ani.works[0].chinese, s.ani.works[0].native = "别名", "別名"
	s.ani.works[10].chinese, s.ani.works[10].native = "别名外传", "別名外伝"
	s.click(zh.SimilarEntryAria())
	s.until("no such work", func() bool { return s.a.similar.step().missing })
	s.settle()
	if !s.tt.HasText(zh.SimilarMissing()) {
		t.Fatalf("texts: %q", s.tt.Texts())
	}
	s.click(zh.CommonClearSearch())
	s.fillInto(zh.SimilarFixSearch(), "别名")
	s.tt.Key(0, ui.KeyEnter)
	s.until("choices", func() bool { return s.hasNamed(zh.SimilarFixUse("别名")) })
	s.settle()
	s.click(zh.SimilarFixUse("别名"))
	s.until("recommendations", func() bool { return s.a.similar.step().state.loaded })
	if got := loadConfigFrom(s.a.cfg.path).SimilarWorks; got[s.a.similarKey(s.a.similar.origin.m)] != 1 {
		t.Errorf("the choice was not saved: %v", got)
	}
}

func TestSimilarErrorsOfferRetry(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.ani.status = http.StatusTooManyRequests
	s.click(zh.SimilarEntryAria())
	s.until("rate limit", func() bool { return s.tt.HasText(zh.SimilarErrorBusy()) })
	s.ani.mu.Lock()
	s.ani.status = http.StatusBadGateway
	s.ani.mu.Unlock()
	s.click(zh.CommonRetry())
	s.until("other failure", func() bool { return s.tt.HasText(zh.SimilarErrorConnect()) })
	s.ani.mu.Lock()
	s.ani.status = 0
	s.ani.mu.Unlock()
	s.click(zh.CommonRetry())
	s.until("recommendations", func() bool { return s.a.similar.step().state.loaded })
}

// A reply for the old account must not reach the next one.
func TestSimilarEndsWithSession(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	hold := make(chan struct{})
	defer close(hold)
	s.conn.browse = func(ctx context.Context, _, _ string) ([]backend.Manga, error) {
		select {
		case <-hold:
		case <-ctx.Done():
		}
		return nil, ctx.Err()
	}
	s.open()
	s.click("灯塔守的信")
	s.settle()
	s.click(zh.SimilarHunt())
	s.until("search running", func() bool { return len(s.conn.searches()) > 0 })
	page := s.a.similar
	act(func() { s.a.resetSession(); s.a.screen = screenConnect })()
	if s.a.similar != nil || s.a.similarInfo != nil || page.ctx.Err() == nil || page.hunts[3].ctx.Err() == nil {
		t.Error("the page outlived its session")
	}
}

// Chinese titles come from Bangumi; without it the page still works with other titles.
func TestSimilarChineseTitles(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.ani.works = slices.Clone(fakeSimilarWorks)
	s.ani.works[2].chinese = ""
	fakePublicBangumi(t, s.harness, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Keyword string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Keyword == "灯台守の手紙" {
			_, _ = io.WriteString(w, `{"data":[`+subjectJSON(30, "灯台守の手紙", "灯塔守的信")+`]}`)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	s.a.bangumiStore = nil // The detail made one with the client before.
	s.open()
	if !s.tt.HasText("玻璃森林") {
		t.Errorf("a failed lookup took a title away: %q", s.tt.Texts())
	}
}

func TestSimilarHuntTargets(t *testing.T) {
	en := source{id: "9", name: "Other", lang: "en"}
	sources := []source{{id: "0", name: "本地"}, similarSource("1"), similarSource("2"), en}
	ids := func(hits []*searchHit) (out []string) {
		for _, h := range hits {
			out = append(out, h.src.id)
		}
		return out
	}
	if hits, lang := similarHuntTargets(sources, "2", false); !slices.Equal(ids(hits), []string{"2", "1"}) || lang != "zh" {
		t.Errorf("same language: %v, %q", ids(hits), lang)
	}
	if hits, lang := similarHuntTargets(sources, "2", true); !slices.Equal(ids(hits), []string{"2", "1", "9"}) || lang != "" {
		t.Errorf("all languages: %v, %q", ids(hits), lang)
	}
	if hits, lang := similarHuntTargets(sources, "9", false); !slices.Equal(ids(hits), []string{"9"}) || lang != "en" {
		t.Errorf("the only source of its language: %v, %q", ids(hits), lang)
	}
	if hits, lang := similarHuntTargets(sources[:3], "2", false); !slices.Equal(ids(hits), []string{"2", "1"}) || lang != "" {
		t.Errorf("no other language installed: %v, %q", ids(hits), lang)
	}
	if hits, lang := similarHuntTargets(sources, "0", false); len(hits) != 3 || lang != "" {
		t.Errorf("local manga: %v, %q", ids(hits), lang)
	}
}

func TestSimilarNarrowPreview(t *testing.T) {
	s := newSimilarHarness(t, 860, 640)
	s.open()
	if !s.tt.HasText(zh.SimilarHopShort()) || len(s.a.floorMarks) != 1 {
		t.Fatalf("the narrow window lacks the bottom preview: %q", s.tt.Texts())
	}
	s.tt.Resize(1000, 640)
	s.settle()
	if s.tt.HasText(zh.SimilarHopShort()) || len(s.a.floorMarks) != 0 || !s.tt.HasText(zh.SimilarHop()) {
		t.Error("the pane is missing at 1000")
	}
}

func TestSimilarShots(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	for _, size := range []struct {
		name string
		w, h float32
	}{{"wide", 1280, 800}, {"min-pane", 1000, 700}, {"narrow", 860, 640}} {
		s := newSimilarHarness(t, size.w, size.h)
		s.conn.browse = func(_ context.Context, src, _ string) ([]backend.Manga, error) {
			switch src {
			case "1":
				return []backend.Manga{{ID: 901, Title: "灯塔守的信", SourceID: src}, {ID: 902, Title: "灯塔守的信 画集", SourceID: src}}, nil
			case "2":
				return nil, errors.New("source is down")
			}
			return nil, nil
		}
		shot := func(name string) {
			for _, dark := range []bool{false, true} {
				s.tt.SetDark(dark)
				s.tt.MoveTo(ui.Point{X: 5, Y: size.h - 5})
				s.settle()
				mode := "light"
				if dark {
					mode = "dark"
				}
				saveShot(t, s.harness, fmt.Sprintf("similar-%s-%s-%s.png", size.name, name, mode))
			}
			s.tt.SetDark(false)
		}
		shot("entry")
		s.open()
		s.drain("covers", func() bool {
			for _, c := range s.a.similarInfo.covers.byURL {
				if c.image == nil {
					return false
				}
			}
			return true
		})
		shot("library")
		s.click("灯塔守的信")
		s.settle()
		shot("page")
		s.click(zh.SimilarHunt())
		s.until("search finished", func() bool { h := s.a.similar.hunts[3]; return h.srcState.loaded && h.count().waiting == 0 })
		shot("hunt")
		s.click(zh.SimilarWrongWork())
		s.settle()
		shot("fix")
		act(s.a.similarBack)()
		act(s.a.similarBack)()
		s.settle()
		shot("entry-known")
	}
}

// The entry stays on the row of the charts, without its covers if they would cost the charts their room, and moves to the menu when the strip is off.
func TestSimilarEntryPlaces(t *testing.T) {
	h, d, _ := openStrip(t)
	m := h.a.messages()
	h.a.similarInfo = nil
	h.a.similarStore().matched[d.m.id] = similarMatch{id: 1}
	seed := &anilist.Similar{Media: anilist.Media{ID: 1}}
	for id := range int64(5) {
		seed.Recommendations = append(seed.Recommendations, anilist.Media{ID: 10 + id, Native: fmt.Sprintf("架空 %d", id)})
	}
	h.a.similarInfo.results[1] = seed
	var dropped bool
	charts := false
	for w := float32(1200); w <= 2000; w += 20 {
		f := h.a.buildStripFace(d, w-pageLeft-32, m)
		if charts && f.form != stripWide {
			t.Errorf("at %v the charts are gone again", w)
		}
		charts = charts || f.form == stripWide
		if f.form == stripWide {
			dropped = dropped || f.sim.covers == 0
			h.tt.Resize(w, 900)
			h.settle()
			if r, ok := h.tt.Find(m.SimilarEntryAria()); !ok || r.X+r.W > w-32-6 {
				t.Fatalf("at %v the entry ends at %v", w, r.X+r.W)
			}
		}
	}
	if !dropped {
		t.Error("no width dropped the covers of the entry")
	}
	// With every cell at hand, the narrowest window still takes one row, and the names keep the dates it leaves out.
	d.chapters[0].pageMarks = []int{0, 1, 2, 3, 4}
	bumpEpoch()
	h.tt.Resize(860, 900)
	h.settle()
	f := h.a.buildStripFace(d, 860-pageLeft-32, m)
	timeline, ok := h.tt.Find(stripCellAria(m, m.DetailTimelineLabel(), f.tc.value, f.tc.sub))
	entry, ok2 := h.tt.Find(m.SimilarEntryAria())
	if !ok || !ok2 || f.bmKey.count != 5 || !f.short || timeline.Y != entry.Y {
		t.Errorf("the strip at 860 is not one row: %+v, reading record %v, entry %v", f, timeline, entry)
	}
	labels := func() (out []string) {
		for _, it := range h.a.detailMoreItems(d, func(string) {}, m) {
			out = append(out, it.label)
		}
		return out
	}
	if slices.Contains(labels(), m.SimilarTitle()) {
		t.Error("the menu repeats the entry of the strip")
	}
	act(func() { h.a.cfg.setDetailInfoStrip(false) })()
	if !slices.Contains(labels(), m.SimilarTitle()) {
		t.Error("the menu lacks the entry while the strip is off")
	}
}

func TestSimilarTagLabelsWithHyphens(t *testing.T) {
	for _, locale := range []string{"zh-Hans", "en"} {
		m := locales.In(locale)
		for _, tag := range []string{"Sci-Fi", "Post-Apocalyptic", "Anti-Hero", "Slice of Life", "Boys' Love"} {
			if similarTagLabel(m, tag) == "" {
				t.Errorf("%s: no label for %q", locale, tag)
			}
		}
	}
}

// A title without an answer may be the one that a source knows, so results for another title do not settle the search.
func TestSimilarHuntKeepsPartialFailureRetryable(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	phase := 0
	s.conn.browse = func(_ context.Context, src, q string) ([]backend.Manga, error) {
		s.conn.mu.Lock()
		now := phase
		s.conn.mu.Unlock()
		original := q == "灯台守の手紙"
		switch {
		case src != "1":
			return nil, nil
		case original && now == 2:
			return []backend.Manga{{ID: 901, Title: q, SourceID: src}}, nil
		case original || now == 1:
			return nil, errors.New("timed out")
		}
		return []backend.Manga{{ID: 902, Title: "灯塔日记", SourceID: src}}, nil
	}
	s.open()
	s.click("灯塔守的信")
	s.settle()
	s.click(zh.SimilarHunt())
	finished := func() bool {
		h := s.a.similar.hunts[3]
		return h.srcState.loaded && h.count().waiting == 0
	}
	s.until("search finished", finished)
	check := func(what string, failed, wantSame, wantNear int) {
		t.Helper()
		h := s.a.similar.hunts[3]
		same, near := h.found()
		if h.count().failed != failed || len(same) != wantSame || len(near) != wantNear || h.absent() {
			t.Fatalf("%s: %+v, %d same, %d near, absent %v", what, h.count(), len(same), len(near), h.absent())
		}
	}
	retry := func(to int) {
		s.conn.mu.Lock()
		phase = to
		s.conn.mu.Unlock()
		s.settle()
		s.click(zh.CommonRetry())
		s.until("retry finished", finished)
	}
	check("one title without an answer", 1, 0, 1)
	retry(1)
	check("no answer at all", 1, 0, 1)
	retry(2)
	check("every title answered", 0, 1, 1)
}

func TestSimilarQueriesFollowTheSource(t *testing.T) {
	japanese := &anilist.Media{Native: "灯台守の手紙", Romaji: "Toudaimori no Tegami", English: "Letters to the Keeper",
		Synonyms: []string{"灯塔守的信", "등대지기의 편지", "Письма смотрителю", "Lettres au gardien"}}
	korean := &anilist.Media{Native: "등대지기", Romaji: "Deungdaejigi", English: "The Keeper", Synonyms: []string{"灯塔守", "灯台のひと"}}
	chinese := &anilist.Media{Native: "灯塔来信", Romaji: "Dengta Laixin", English: "Lighthouse Mail"}
	names := []string{"灯塔守的信", "守灯人的信", "第三个译名"}
	for _, tc := range []struct {
		what    string
		media   *anilist.Media
		chinese []string
		lang    string
		want    []string
	}{
		{"Japanese work", japanese, names, "zh-Hans", []string{"灯塔守的信", "燈塔守的信", "守灯人的信", "守燈人的信", japanese.Native, japanese.English}},
		{"Japanese work", japanese, names, "en", []string{japanese.English, japanese.Romaji, japanese.Native}},
		{"Japanese work", japanese, names, "fr", []string{japanese.English, japanese.Romaji, "Lettres au gardien", japanese.Native}},
		{"Japanese work", japanese, names, "ja", []string{japanese.Native, japanese.English, japanese.Romaji}},
		{"Japanese work", japanese, names, "ko", []string{"등대지기의 편지", japanese.Native, japanese.English, japanese.Romaji}},
		{"Japanese work", japanese, names, "ru", []string{"Письма смотрителю", japanese.Native, japanese.English, japanese.Romaji}},
		{"Japanese work", japanese, names, "all", []string{japanese.English, japanese.Romaji, japanese.Native, "灯塔守的信", "燈塔守的信", "守灯人的信", "守燈人的信"}},
		{"Korean work", korean, nil, "ko", []string{korean.Native, korean.English, korean.Romaji}},
		{"Korean work", korean, nil, "ja", []string{"灯台のひと", korean.Native, korean.English, korean.Romaji}},
		{"Chinese work", chinese, nil, "zh", []string{chinese.Native, "燈塔來信", chinese.English}},
	} {
		if got := similarQueries(tc.chinese, tc.media, tc.lang); !slices.Equal(got, tc.want) {
			t.Errorf("%s, %s source: %q, want %q", tc.what, tc.lang, got, tc.want)
		}
	}
}

// Chinese sources know a work by its Chinese title, whatever the interface shows.
func TestSimilarHuntUsesChineseTitlesInEnglish(t *testing.T) {
	for _, tc := range []struct{ name, synonym string }{{"synonym", "灯塔守的信"}, {"Bangumi", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSimilarHarness(t, 1280, 800)
			s.ani.works = slices.Clone(fakeSimilarWorks)
			s.ani.works[2].chinese = tc.synonym
			asked := fakePublicBangumi(t, s.harness, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"data":[`+subjectJSON(30, "灯台守の手紙", "灯塔守的信")+`]}`)
			})
			s.a.bangumiStore = nil
			s.conn.browse = func(_ context.Context, src, q string) ([]backend.Manga, error) {
				if src == "1" && q == "灯塔守的信" {
					return []backend.Manga{{ID: 901, Title: q, SourceID: src}}, nil
				}
				return nil, nil
			}
			// Resolving an unknown seed can itself query Bangumi. Pin it so
			// every request counted here concerns the recommendations.
			s.a.cfg.SimilarWorks = map[string]int64{s.a.similarKey(s.a.detail.m): 1}
			s.a.shell.locale = func() string { return "en" }
			s.tt.SetLocale("en")
			act(func() { s.a.openSimilar(s.a.detail) })()
			s.until("recommendations", func() bool { return s.a.similar.step().state.loaded })
			s.a.bangumiWork.Wait()
			// Only the explicit search below may look up a Chinese title.
			if asked.Load() != 0 {
				t.Error("an English page looked up Chinese titles before the search")
			}
			act(func() {
				step := s.a.similar.step()
				for _, it := range s.a.similarItems(step) {
					if it.media.ID == 3 {
						s.a.startSimilarHunt(s.a.similar, it.media, "", false)
					}
				}
			})()
			s.until("search finished", func() bool {
				h := s.a.similar.hunts[3]
				return h.srcState.loaded && h.count().waiting == 0
			})
			if tc.synonym == "" && asked.Load() == 0 {
				t.Error("the search did not look up the missing Chinese title")
			}
			if same, _ := s.a.similar.hunts[3].found(); len(same) != 1 {
				t.Errorf("the work was not found; searched %q", s.conn.searches())
			}
		})
	}
}

// A refresh can swap one entry for another and leave the number and the first entry as they were.
func TestSimilarLibraryMarksFollowRefresh(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	marked := func(id int64) bool {
		for _, it := range s.a.similarItems(s.a.similar.step()) {
			if it.media.ID == id {
				return it.lib != nil
			}
		}
		t.Fatalf("work %d is not listed", id)
		return false
	}
	if !marked(2) || marked(3) {
		t.Fatal("wrong marks before the refresh")
	}
	fresh := slices.Clone(s.a.mangas)
	i := slices.IndexFunc(fresh, func(m *manga) bool { return m.title == "虚构作品 2" })
	if i == 0 {
		t.Fatal("the fixture must keep the first entry")
	}
	fresh[i] = &manga{id: 903, title: "灯塔守的信"}
	act(func() { s.a.acceptLibrarySnapshot(fresh, s.a.categories, nil, 0, 0) })()
	if marked(2) || !marked(3) {
		t.Errorf("after the refresh: removed work marked %v, added work marked %v", marked(2), marked(3))
	}
}

func TestSimilarCoversStayWithinBudget(t *testing.T) {
	c := &similarCovers{trackCovers: trackCovers{byURL: map[string]*trackCover{}}}
	img := image.NewNRGBA(image.Rect(0, 0, 1024, 1024)) // 4 MiB each.
	const n = 40
	for i := range n {
		address := strconv.Itoa(i)
		c.byURL[address] = &trackCover{image: ui.NewBitmap(img)}
		c.near(address, true)
		if i >= 2 { // The first two stay in view.
			c.near(address, false)
		}
		c.trim()
	}
	if got := len(c.byURL); got != similarCoverBudget/(4<<20) {
		t.Errorf("%d covers kept", got)
	}
	for _, address := range []string{"0", "1", strconv.Itoa(n - 1)} {
		if c.byURL[address] == nil {
			t.Errorf("cover %s was dropped", address)
		}
	}
	if c.byURL["2"] != nil {
		t.Error("the cover out of view the longest was kept")
	}
}

// Covers register while their tiles are near the view and let go when the page closes.
func TestSimilarCoversFollowTiles(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	near := func() (n int) {
		for _, u := range s.a.similarInfo.covers.use {
			n += u.near
		}
		return n
	}
	if near() < 5 {
		t.Fatalf("%d covers in view", near())
	}
	act(func() { s.a.similarInfo.covers.byURL["https://covers.invalid/failed"] = &trackCover{} })()
	act(s.a.similarBack)()
	s.settle()
	if near() != 0 {
		t.Errorf("%d covers still count as in view", near())
	}
	if s.a.similarInfo.covers.byURL["https://covers.invalid/failed"] != nil {
		t.Error("a failed cover is never asked for again")
	}
}

func TestSimilarInlineFormsInterceptBackAndEscape(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.conn.browse = func(context.Context, string, string) ([]backend.Manga, error) { return nil, nil }
	s.open()
	s.click("灯塔守的信")
	s.settle()

	// Scroll down slightly so we can verify scroll position is preserved when dismissing inline forms.
	s.a.similar.list.state().ScrollTo(0, 48)
	s.settle()
	wantY := s.a.similar.list.state().Y()

	// 1. Loaded step.fix: Escape (focused and unfocused), KeyBack, platform back shortcut, and Cancel button
	// all close only step.fix and preserve sectionSimilar, selection, and scroll position.
	fixTriggers := []struct {
		name string
		fire func()
	}{
		{"EscapeFocused", func() {
			s.tt.Focus(zh.SimilarFixSearch())
			s.settle()
			s.tt.Key(0, ui.KeyEscape)
		}},
		{"EscapeUnfocused", func() {
			s.tt.Key(0, ui.KeyEscape)
		}},
		{"KeyBack", func() { s.tt.Key(0, ui.KeyBack) }},
		{"BackShortcut", func() { s.tt.Key(backMods, backKey) }},
		{"CancelButton", func() { s.click(zh.CommonCancel()) }},
	}
	for _, tc := range fixTriggers {
		s.click(zh.SimilarWrongWork())
		s.settle()
		if s.a.similar.step().fix == nil {
			t.Fatalf("%s: step.fix did not open", tc.name)
		}
		tc.fire()
		s.settle()
		if s.a.section != sectionSimilar || s.a.similar == nil {
			t.Fatalf("%s: left sectionSimilar (section=%q, similar=%v)", tc.name, s.a.section, s.a.similar != nil)
		}
		if s.a.similar.step().fix != nil {
			t.Fatalf("%s: step.fix stayed open", tc.name)
		}
		if got := s.selected(); got != "灯塔守的信" {
			t.Errorf("%s: selection changed to %q", tc.name, got)
		}
		if gotY := s.a.similar.list.state().Y(); gotY != wantY {
			t.Errorf("%s: scroll Y changed from %v to %v", tc.name, wantY, gotY)
		}
	}

	// 2. h.renaming: Cancel button is visible and closes renaming; auto-focused single Escape,
	// KeyBack, and platform back shortcut all close h.renaming while preserving page and hunt state.
	s.click(zh.SimilarHunt())
	s.until("hunt finished", func() bool {
		h := s.a.similar.hunts[3]
		return h != nil && h.srcState.loaded && h.count().waiting == 0
	})
	s.settle()
	hunt := s.a.similar.hunts[3]

	renameTriggers := []struct {
		name string
		fire func()
	}{
		{"CancelButton", func() { s.click(zh.CommonCancel()) }},
		{"EscapeAutoFocused", func() { s.tt.Key(0, ui.KeyEscape) }},
		{"KeyBack", func() { s.tt.Key(0, ui.KeyBack) }},
		{"BackShortcut", func() { s.tt.Key(backMods, backKey) }},
	}
	for _, tc := range renameTriggers {
		s.click(zh.SimilarRename())
		s.settle()
		if !hunt.renaming {
			t.Fatalf("%s: h.renaming did not open", tc.name)
		}
		if !s.hasNamed(zh.CommonCancel()) {
			t.Fatalf("%s: rename form lacks visible cancel button", tc.name)
		}
		tc.fire()
		s.settle()
		if s.a.section != sectionSimilar || s.a.similar == nil {
			t.Fatalf("%s: left sectionSimilar (section=%q, similar=%v)", tc.name, s.a.section, s.a.similar != nil)
		}
		if hunt.renaming {
			t.Fatalf("%s: h.renaming stayed open", tc.name)
		}
		if s.a.similar.hunts[3] != hunt {
			t.Errorf("%s: hunt state was lost", tc.name)
		}
		if got := s.selected(); got != "灯塔守的信" {
			t.Errorf("%s: selection changed to %q", tc.name, got)
		}
		if gotY := s.a.similar.list.state().Y(); gotY != wantY {
			t.Errorf("%s: scroll Y changed from %v to %v", tc.name, wantY, gotY)
		}
	}

	// 3. After closing inline forms, back pops the trail and then leaves sectionSimilar normally.
	s.click(zh.SimilarHop())
	s.until("hopped to second work", func() bool { return len(s.a.similar.trail) == 2 && s.a.similar.step().state.loaded })
	s.settle()
	s.tt.Key(0, ui.KeyEscape)
	s.settle()
	if s.a.section != sectionSimilar || len(s.a.similar.trail) != 1 {
		t.Fatalf("back did not pop trail: section=%q trail=%d", s.a.section, len(s.a.similar.trail))
	}
	s.tt.Key(0, ui.KeyEscape)
	s.settle()
	if s.a.section == sectionSimilar || s.a.similar != nil {
		t.Fatalf("second back did not leave sectionSimilar: section=%q similar=%v", s.a.section, s.a.similar != nil)
	}

	// 4. Uncancelable step.fix (!step.state.loaded when AniList has no match) must not trap back navigation.
	s2 := newSimilarHarness(t, 1280, 800)
	s2.ani.works = slices.Clone(fakeSimilarWorks)
	s2.ani.works[0].chinese, s2.ani.works[0].native = "别名", "別名"
	s2.ani.works[10].chinese, s2.ani.works[10].native = "别名外传", "別名外伝"
	s2.click(zh.SimilarEntryAria())
	s2.until("missing work", func() bool { return s2.a.similar != nil && s2.a.similar.step().missing })
	s2.settle()
	if s2.a.similar.step().fix == nil || s2.a.similar.step().state.loaded {
		t.Fatal("expected uncancelable step.fix on missing work")
	}
	s2.tt.Key(0, ui.KeyBack)
	s2.settle()
	if s2.a.section == sectionSimilar || s2.a.similar != nil {
		t.Fatalf("KeyBack was blocked by uncancelable step.fix: section=%q similar=%v", s2.a.section, s2.a.similar != nil)
	}
}

func TestSimilarSeedChipHighContrastBorder(t *testing.T) {
	defer setKitPrefsOverride(kitPrefsOverride{})

	s := newSimilarHarness(t, 1280, 800)
	s.open()
	s.click("灯塔守的信")
	s.settle()
	s.click(zh.SimilarHop())
	s.until("hopped to second work", func() bool { return len(s.a.similar.trail) == 2 && s.a.similar.step().state.loaded })
	s.settle()

	historyRect := func() ui.Rect {
		r, ok := s.tt.Find(zh.SimilarBasisBack("虚构作品 1"))
		if !ok {
			t.Fatal("missing clickable history seed chip")
		}
		return r
	}
	currentRect := func() ui.Rect {
		r, ok := s.tt.Find("灯塔守的信")
		if !ok {
			t.Fatal("missing current seed chip text")
		}
		return ui.Rect{X: r.X, Y: r.Y + r.H/2 - ctrlH/2, W: r.W, H: ctrlH}
	}

	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		s.tt.SetDark(dark)
		s.tt.MoveTo(ui.Point{X: 5, Y: 795})

		// High-contrast mode: both clickable history chip and current chip render a 1px tk.Border.
		setKitPrefsOverride(kitPrefsOverride{Active: true, HighContrast: true, ReduceMotion: true})
		touch()
		s.settle()
		if gap := topEdgeContrast(s.tt, historyRect()); gap < 4 {
			t.Errorf("%s high-contrast history seed chip lacks border: topEdgeContrast=%d, want >= 4", mode, gap)
		}
		if gap := topEdgeContrast(s.tt, currentRect()); gap < 4 {
			t.Errorf("%s high-contrast current seed chip lacks border: topEdgeContrast=%d, want >= 4", mode, gap)
		}

		// Standard (non-high-contrast) mode: seed chips keep borderless rendering.
		setKitPrefsOverride(kitPrefsOverride{Active: true, HighContrast: false, ReduceMotion: true})
		touch()
		s.settle()
		if gap := topEdgeContrast(s.tt, historyRect()); gap >= 4 {
			t.Errorf("%s standard history seed chip unexpectedly gained border: topEdgeContrast=%d", mode, gap)
		}
		if gap := topEdgeContrast(s.tt, currentRect()); gap >= 4 {
			t.Errorf("%s standard current seed chip unexpectedly gained border: topEdgeContrast=%d", mode, gap)
		}
	}
}

func TestSimilarOffscreenInlineFormsDoNotSwallowBack(t *testing.T) {
	makeScrollable := func() *similarHarness {
		s := newSimilarHarness(t, 1280, 600)
		s.conn.browse = func(context.Context, string, string) ([]backend.Manga, error) { return nil, nil }
		works := slices.Clone(fakeSimilarWorks)
		works[2].summary = strings.Repeat("这是一段用于撑开右侧预览窗格滚动区域的长简介内容，确保重命名输入框可以滚出可视区域之外。\n\n", 18)
		extraRecs := slices.Clone(works[0].recommendations)
		for id := int64(200); id < 224; id++ {
			works = append(works, fakeWork{
				id:      id,
				native:  fmt.Sprintf("架空推荐 %d", id),
				chinese: fmt.Sprintf("架空推荐 %d", id),
				author:  "虚构作者",
				status:  "FINISHED",
				genres:  []string{"Mystery"},
			})
			extraRecs = append(extraRecs, id)
		}
		works[0].recommendations = extraRecs
		s.ani.works = works
		s.open()
		return s
	}

	// 1. Off-screen step.fix scrolled out of the list viewport must not swallow Back or Escape.
	for _, tc := range []struct {
		name   string
		focus  bool
		scroll func(s *similarHarness)
		fire   func(s *similarHarness)
	}{
		{"KeyBack", false, func(s *similarHarness) { s.a.similar.list.ScrollToEnd() }, func(s *similarHarness) { s.tt.Key(0, ui.KeyBack) }},
		{"Escape", false, func(s *similarHarness) { s.a.similar.list.ScrollToEnd() }, func(s *similarHarness) { s.tt.Key(0, ui.KeyEscape) }},
		{"EscapeFocused", true, func(s *similarHarness) { s.a.similar.list.state().ScrollTo(0, 320) }, func(s *similarHarness) { s.tt.Key(0, ui.KeyEscape) }},
		{"BackShortcut", false, func(s *similarHarness) { s.a.similar.list.ScrollToEnd() }, func(s *similarHarness) { s.tt.Key(backMods, backKey) }},
	} {
		t.Run("OffscreenFix/"+tc.name, func(t *testing.T) {
			s := makeScrollable()
			s.click(zh.SimilarWrongWork())
			s.settle()
			if s.a.similar.step().fix == nil {
				t.Fatal("step.fix did not open")
			}
			if tc.focus {
				s.tt.Focus(zh.SimilarFixSearch())
				s.settle()
			}
			// Scroll far enough down that similar-fix is completely out of the list viewport.
			tc.scroll(s)
			s.settle()
			if r, ok := s.tt.Find(zh.SimilarFixSearch()); ok && r.Y+r.H > 0 {
				t.Fatalf("expected step.fix to be scrolled off-screen, still at %+v", r)
			}
			tc.fire(s)
			s.settle()
			if s.a.section == sectionSimilar || s.a.similar != nil {
				t.Fatalf("%s was swallowed by off-screen step.fix: section=%q similar=%v fix=%v",
					tc.name, s.a.section, s.a.similar != nil, s.a.similar != nil && s.a.similar.step().fix != nil)
			}
		})
	}

	// 2. Off-screen h.renaming scrolled out of the right pane ScrollView must not swallow Back or auto-focused Escape.
	openAndScrollRenameOffscreen := func(t *testing.T, s *similarHarness) *similarHunt {
		t.Helper()
		s.click("灯塔守的信")
		s.settle()
		s.click(zh.SimilarHunt())
		s.until("hunt finished", func() bool {
			h := s.a.similar.hunts[3]
			return h != nil && h.srcState.loaded && h.count().waiting == 0
		})
		s.settle()
		s.click(zh.SimilarRename())
		s.settle()
		h := s.a.similar.hunts[3]
		if !h.renaming {
			t.Fatal("h.renaming did not open")
		}
		paneAt := ui.Point{X: 1280 - similarPaneRight - similarPaneW/2, Y: 300}
		for range 8 {
			s.tt.Wheel(paneAt, 0, 300, false, 0)
			s.tt.Advance(2 * time.Second)
			s.settle()
		}
		if r, ok := s.tt.Find(zh.SimilarRenameLabel()); ok && r.Y+r.H > similarPaneTop {
			t.Fatalf("expected rename input to be scrolled off-screen above pane top (%v), got %+v", similarPaneTop, r)
		}
		return h
	}

	for _, tc := range []struct {
		name string
		fire func(s *similarHarness)
	}{
		{"EscapeAutoFocused", func(s *similarHarness) { s.tt.Key(0, ui.KeyEscape) }},
		{"KeyBack", func(s *similarHarness) { s.tt.Key(0, ui.KeyBack) }},
		{"BackShortcut", func(s *similarHarness) { s.tt.Key(backMods, backKey) }},
	} {
		t.Run("OffscreenRename/"+tc.name, func(t *testing.T) {
			s := makeScrollable()
			openAndScrollRenameOffscreen(t, s)
			tc.fire(s)
			s.settle()
			if s.a.section == sectionSimilar || s.a.similar != nil {
				t.Fatalf("%s was swallowed by off-screen h.renaming: section=%q similar=%v",
					tc.name, s.a.section, s.a.similar != nil)
			}
		})
	}

	// 3. When h.renaming is off-screen in the pane while step.fix is visible in the list,
	// Back skips the off-screen rename form and dismisses the visible step.fix instead.
	t.Run("OffscreenRenameSkipsToVisibleFix", func(t *testing.T) {
		s := makeScrollable()
		s.click(zh.SimilarWrongWork())
		s.settle()
		h := openAndScrollRenameOffscreen(t, s)
		s.tt.Key(0, ui.KeyBack)
		s.settle()
		if s.a.section != sectionSimilar || s.a.similar == nil {
			t.Fatalf("expected visible step.fix to intercept Back, left sectionSimilar (section=%q)", s.a.section)
		}
		if s.a.similar.step().fix != nil {
			t.Fatalf("visible step.fix stayed open; off-screen h.renaming=%v intercepted instead", h.renaming)
		}
		if !h.renaming {
			t.Error("off-screen h.renaming should not have been closed silently")
		}
	})
}

type gatedTracksConn struct {
	backend.Conn
	mu           sync.Mutex
	gate         chan struct{}
	fail         error
	started      atomic.Int64
	inFlight     atomic.Int64
	peakInFlight atomic.Int64
	canceled     atomic.Int64
	entered      chan struct{}
}

func newGatedTracksConn(base backend.Conn) *gatedTracksConn {
	return &gatedTracksConn{
		Conn:    base,
		gate:    make(chan struct{}),
		entered: make(chan struct{}, 32),
	}
}

func (c *gatedTracksConn) setGate(ch chan struct{}, err error) {
	c.mu.Lock()
	c.gate = ch
	c.fail = err
	c.mu.Unlock()
}

func (c *gatedTracksConn) TracksOf(ctx context.Context, mangaIDs []int) ([]backend.Track, error) {
	c.started.Add(1)
	cur := c.inFlight.Add(1)
	for {
		peak := c.peakInFlight.Load()
		if cur <= peak || c.peakInFlight.CompareAndSwap(peak, cur) {
			break
		}
	}
	defer c.inFlight.Add(-1)

	select {
	case c.entered <- struct{}{}:
	default:
	}

	c.mu.Lock()
	gate, fail := c.gate, c.fail
	c.mu.Unlock()

	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			c.canceled.Add(1)
			return nil, ctx.Err()
		}
	}
	if fail != nil {
		return nil, fail
	}
	return c.Conn.TracksOf(ctx, mangaIDs)
}

func TestSimilarLinksSingleflightAndSnapshotCancel(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	// Pin the seed so openSimilar does not spend time searching titles.
	s.a.cfg.SimilarWorks = map[string]int64{s.a.similarKey(s.a.detail.m): 1}
	gated := newGatedTracksConn(s.a.conn)
	s.a.conn = gated
	gate1 := gated.gate
	released1 := false
	release1 := func() {
		if !released1 {
			released1 = true
			close(gate1)
		}
	}
	t.Cleanup(release1)

	// Let startup background tasks finish so libraryRev is stable during the 6x singleflight check.
	s.until("marks loaded", func() bool { return !s.a.nsfwPending() })
	s.settle()

	// 1. Rapidly re-enter openSimilar 6 times on the same detail while TracksOf is in-flight.
	revBefore := s.a.libraryRev
	goroutinesBefore := runtime.NumGoroutine()
	d := s.a.detail
	act(func() { s.a.openSimilar(d) })()
	s.until("first TracksOf entered", func() bool { return gated.started.Load() >= 1 })

	for range 5 {
		act(func() {
			s.a.section = sectionLib
			s.a.openSimilar(d)
		})()
	}
	s.until("initial recommendations loaded", func() bool {
		return s.a.similar != nil && s.a.similar.step().state.loaded
	})
	// Give any erroneously spawned goroutines a chance to enter TracksOf.
	deadline := time.Now().Add(80 * time.Millisecond)
	for time.Now().Before(deadline) {
		s.tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	goroutinesPeak := runtime.NumGoroutine()
	started6 := gated.started.Load()
	peak6 := gated.peakInFlight.Load()
	canceled6 := gated.canceled.Load()
	t.Logf("6x openSimilar metrics: started=%d peakInFlight=%d canceled=%d goroutines=%d->%d rev=%d->%d",
		started6, peak6, canceled6, goroutinesBefore, goroutinesPeak, revBefore, s.a.libraryRev)

	release1()
	s.until("TracksOf drained", func() bool {
		return gated.inFlight.Load() == 0 && s.a.similarStore().links.version > 0
	})
	if peak6 > 1 || started6 != 1 {
		t.Errorf("6x rapid openSimilar triggered redundant full-library TracksOf: started=%d peakInFlight=%d, want started=1 peakInFlight<=1", started6, peak6)
	}

	// 2. When the library snapshot changes while TracksOf is in-flight, the old query must be canceled.
	gate2 := make(chan struct{})
	released2 := false
	release2 := func() {
		if !released2 {
			released2 = true
			close(gate2)
		}
	}
	t.Cleanup(release2)
	gated.setGate(gate2, nil)
	beforeSnapCancel := gated.canceled.Load()
	beforeSnapStart := gated.started.Load()

	act(func() { s.a.loadSimilarLinks() })()
	s.until("snapshot TracksOf #1 entered", func() bool { return gated.started.Load() == beforeSnapStart+1 })

	gate3 := make(chan struct{})
	released3 := false
	release3 := func() {
		if !released3 {
			released3 = true
			close(gate3)
		}
	}
	t.Cleanup(release3)
	gated.setGate(gate3, nil)
	act(func() {
		s.a.libraryRev++
		s.a.loadSimilarLinks()
	})()
	s.until("snapshot TracksOf #2 entered", func() bool { return gated.started.Load() == beforeSnapStart+2 })
	s.until("superseded snapshot TracksOf canceled", func() bool { return gated.canceled.Load() > beforeSnapCancel })

	release2()
	release3()
	s.until("snapshot TracksOf drained", func() bool {
		return gated.inFlight.Load() == 0 && s.a.similarStore().links.version == s.a.similarStore().links.asked
	})

	// 3. An error must reset inFlight state so subsequent loadSimilarLinks calls are not stuck.
	gated.setGate(nil, errors.New("synthetic tracker failure"))
	askedBeforeErr := s.a.similarStore().links.asked
	versionBeforeErr := s.a.similarStore().links.version
	act(func() { s.a.loadSimilarLinks() })()
	s.until("error TracksOf callback drained", func() bool {
		return gated.inFlight.Load() == 0 && s.a.similarStore().links.asked == askedBeforeErr+1 && !s.a.similarStore().links.inFlight
	})
	if s.a.similarStore().links.version != versionBeforeErr {
		t.Fatalf("failed TracksOf unexpectedly bumped version from %d to %d", versionBeforeErr, s.a.similarStore().links.version)
	}

	gated.setGate(nil, nil)
	act(func() { s.a.loadSimilarLinks() })()
	s.until("recovery TracksOf succeeded", func() bool {
		return gated.inFlight.Load() == 0 && s.a.similarStore().links.version == askedBeforeErr+2
	})
}

type gatedRoundTripper struct {
	base         http.RoundTripper
	mu           sync.Mutex
	gateSearch   bool
	gateSimilar  bool
	gate         chan struct{}
	started      atomic.Int64
	inFlight     atomic.Int64
	peakInFlight atomic.Int64
	canceled     atomic.Int64
}

func (g *gatedRoundTripper) setGate(search, similar bool, ch chan struct{}) {
	g.mu.Lock()
	g.gateSearch = search
	g.gateSimilar = similar
	g.gate = ch
	g.mu.Unlock()
}

func (g *gatedRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	req.Body = io.NopCloser(bytes.NewReader(body))
	var payload struct {
		Variables struct {
			ID, MAL int64
			Q       string
		}
	}
	_ = json.Unmarshal(body, &payload)
	isSearch := payload.Variables.Q != ""

	g.mu.Lock()
	shouldGate := (isSearch && g.gateSearch) || (!isSearch && g.gateSimilar)
	gate := g.gate
	g.mu.Unlock()

	if shouldGate && gate != nil {
		g.started.Add(1)
		cur := g.inFlight.Add(1)
		for {
			peak := g.peakInFlight.Load()
			if cur <= peak || g.peakInFlight.CompareAndSwap(peak, cur) {
				break
			}
		}
		defer g.inFlight.Add(-1)

		select {
		case <-gate:
		case <-req.Context().Done():
			g.canceled.Add(1)
			return nil, req.Context().Err()
		}
	}
	return g.base.RoundTrip(req)
}

func TestSimilarLoadAndFixCancelSuperseded(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	// Pin seed so initial loadSimilar uses id:1 directly.
	s.a.cfg.SimilarWorks = map[string]int64{s.a.similarKey(s.a.detail.m): 1}

	rt := &gatedRoundTripper{base: http.DefaultTransport}
	aniURL := startMemServer(t, s.ani)
	client, err := anilist.NewClient(aniURL, &http.Client{Transport: rt})
	if err != nil {
		t.Fatal(err)
	}
	s.a.anilistClient = client
	s.a.similarInfo = nil

	// Initial loadSimilar.
	s.open()

	// 1. 5 rapid consecutive searchSimilarFix calls: prior 4 must be canceled, peak in-flight <= 1.
	fixGate := make(chan struct{})
	fixReleased := false
	releaseFix := func() {
		if !fixReleased {
			fixReleased = true
			close(fixGate)
		}
	}
	t.Cleanup(releaseFix)
	rt.setGate(true, false, fixGate)

	goroutinesBefore := runtime.NumGoroutine()
	p := s.a.similar
	step := p.step()
	act(func() { step.fix = &similarFix{q: "虚构作品 1"} })()

	queries := []string{"虚构作品 1", "虚构作品 2", "灯塔守", "雨中车站", "玻璃森林"}
	for i, q := range queries {
		act(func() {
			step.fix.q = q
			s.a.searchSimilarFix(p, step.fix)
		})()
		wantStarted := int64(i + 1)
		s.until(fmt.Sprintf("fix search #%d entered", i+1), func() bool { return rt.started.Load() >= wantStarted })
		if i > 0 {
			// Give cancellation a moment to unwind the previous request before asserting.
			deadline := time.Now().Add(40 * time.Millisecond)
			for rt.canceled.Load() < int64(i) && time.Now().Before(deadline) {
				time.Sleep(2 * time.Millisecond)
			}
		}
	}
	goroutinesPeak := runtime.NumGoroutine()
	fixCanceled := rt.canceled.Load()
	fixPeak := rt.peakInFlight.Load()
	fixInFlightNow := rt.inFlight.Load()
	t.Logf("5x searchSimilarFix metrics: started=%d peakInFlight=%d curInFlight=%d canceled=%d goroutines=%d->%d",
		rt.started.Load(), fixPeak, fixInFlightNow, fixCanceled, goroutinesBefore, goroutinesPeak)

	// Empty query must return early without canceling the active 5th search.
	act(func() {
		step.fix.q = "   "
		s.a.searchSimilarFix(p, step.fix)
	})()
	if rt.canceled.Load() != fixCanceled {
		t.Errorf("empty searchSimilarFix canceled an active search: canceled %d -> %d", fixCanceled, rt.canceled.Load())
	}

	releaseFix()
	s.until("5th searchSimilarFix finished", func() bool {
		return rt.inFlight.Load() == 0 && step.fix != nil && step.fix.state.loaded
	})
	goroutinesAfter := runtime.NumGoroutine()
	t.Logf("after 5x searchSimilarFix drain: inFlight=%d goroutines=%d", rt.inFlight.Load(), goroutinesAfter)

	if fixCanceled < 4 {
		t.Errorf("5 consecutive searchSimilarFix canceled only %d prior requests, want >= 4", fixCanceled)
	}
	if fixInFlightNow > 1 {
		t.Errorf("5 consecutive searchSimilarFix left %d concurrent in-flight requests, want <= 1", fixInFlightNow)
	}

	// 2. Closing fix panel via Cancel button cancels in-flight searchSimilarFix.
	closeGate := make(chan struct{})
	closeReleased := false
	releaseClose := func() {
		if !closeReleased {
			closeReleased = true
			close(closeGate)
		}
	}
	t.Cleanup(releaseClose)
	rt.setGate(true, false, closeGate)
	s.settle()
	startedBeforeClose := rt.started.Load()
	canceledBeforeClose := rt.canceled.Load()
	act(func() {
		step.fix.q = "灯塔守的信"
		s.a.searchSimilarFix(p, step.fix)
	})()
	s.until("cancel-button search entered", func() bool { return rt.started.Load() == startedBeforeClose+1 })
	s.click(zh.CommonCancel())
	s.until("cancel-button canceled search", func() bool { return rt.canceled.Load() == canceledBeforeClose+1 && rt.inFlight.Load() == 0 })
	releaseClose()

	// 3. Hopping to another step then backing out cancels in-flight loadSimilar;
	// retrying loadSimilar also cancels the previous in-flight loadSimilar.
	loadGate := make(chan struct{})
	loadReleased := false
	releaseLoad := func() {
		if !loadReleased {
			loadReleased = true
			close(loadGate)
		}
	}
	t.Cleanup(releaseLoad)
	rt.setGate(false, true, loadGate)
	startedBeforeHop := rt.started.Load()
	canceledBeforeHop := rt.canceled.Load()
	hopMedia := s.a.similarStore().results[1].Recommendations[1] // ID 3, not cached yet.
	act(func() { s.a.hopSimilar(p, hopMedia) })()
	s.until("hop loadSimilar entered", func() bool { return rt.started.Load() == startedBeforeHop+1 })
	// Retry loadSimilar while the first load is in-flight: prior load must be canceled.
	act(func() { s.a.loadSimilar(p, p.step()) })()
	s.until("retry loadSimilar canceled prior", func() bool {
		return rt.started.Load() == startedBeforeHop+2 && rt.canceled.Load() == canceledBeforeHop+1
	})
	act(func() { s.a.similarBackTo(p, 0) })()
	s.until("similarBackTo canceled hop loadSimilar", func() bool {
		return rt.canceled.Load() == canceledBeforeHop+2 && rt.inFlight.Load() == 0
	})
	releaseLoad()

	// 4. Dismissing visible fix panel via similarBack cancels in-flight searchSimilarFix.
	backGate := make(chan struct{})
	backReleased := false
	releaseBack := func() {
		if !backReleased {
			backReleased = true
			close(backGate)
		}
	}
	t.Cleanup(releaseBack)
	rt.setGate(true, false, backGate)
	s.click(zh.SimilarWrongWork())
	s.settle()
	startedBeforeBack := rt.started.Load()
	canceledBeforeBack := rt.canceled.Load()
	act(func() {
		p.step().fix.q = "雨中车站"
		s.a.searchSimilarFix(p, p.step().fix)
	})()
	s.until("similarBack fix search entered", func() bool { return rt.started.Load() == startedBeforeBack+1 })
	act(s.a.similarBack)()
	s.until("similarBack canceled fix search", func() bool {
		return p.step().fix == nil && rt.canceled.Load() == canceledBeforeBack+1 && rt.inFlight.Load() == 0
	})
	releaseBack()
}

func writeOfflineSentinel(t *testing.T, a *app) (string, []byte) {
	t.Helper()
	dir := t.TempDir()
	a.cfg.OfflineDir = dir
	path := filepath.Join(dir, "offline-sentinel.bin")
	want := []byte("synthetic-offline-copy-must-remain-untouched")
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, want
}

func assertOfflineSentinelUnchanged(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("offline sentinel missing or unreadable: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("offline sentinel modified: got %q, want %q", got, want)
	}
}

func decodedCoverStats(c *similarCovers) (count, bytes int) {
	for _, entry := range c.byURL {
		if entry != nil && entry.image != nil {
			w, h := entry.image.Size()
			count++
			bytes += 4 * w * h
		}
	}
	return count, bytes
}

func TestSimilarSidebarNavAndCloseDetailClearsActiveState(t *testing.T) {
	for _, tc := range []struct {
		name  string
		leave func(s *similarHarness)
	}{
		{"OpenNav", func(s *similarHarness) { s.click(zh.NavLibrary()) }},
		{"GoTo", func(s *similarHarness) { act(func() { s.a.goTo(sectionLib) })() }},
		{"DropOriginDetail", func(s *similarHarness) {
			act(func() {
				s.a.section = sectionLib
				s.a.dropDetail()
			})()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSimilarHarness(t, 1280, 800)
			sentinelPath, sentinelBytes := writeOfflineSentinel(t, s.a)
			s.settle()
			baseGoroutines := runtime.NumGoroutine()

			var inFlight atomic.Bool
			var activeHunts atomic.Int32
			s.conn.browse = func(ctx context.Context, src, q string) ([]backend.Manga, error) {
				if src == "1" {
					return []backend.Manga{{ID: 901, Title: "灯塔守的信", SourceID: src}}, nil
				}
				activeHunts.Add(1)
				defer activeHunts.Add(-1)
				inFlight.Store(true)
				<-ctx.Done()
				return nil, ctx.Err()
			}

			originWeak := weak.Make(s.a.detail)
			s.open()
			s.until("covers decoded", func() bool {
				n, _ := decodedCoverStats(&s.a.similarInfo.covers)
				return n >= 5
			})
			s.click("灯塔守的信")
			s.settle()
			s.click(zh.SimilarHunt())
			s.until("stray manga and in-flight hunt", func() bool {
				return inFlight.Load() && s.a.strays[901] != nil
			})
			pCtx := s.a.similar.ctx

			tc.leave(s)
			s.settle()
			if s.a.shownDetail() != nil {
				act(s.a.closeDetail)()
				s.settle()
			}
			act(s.a.pruneStrays)()
			if s.a.trackCoverClient != nil {
				s.a.trackCoverClient.CloseIdleConnections()
			}
			http.DefaultClient.CloseIdleConnections()
			s.until("cancelled source searches and released detail", func() bool {
				runtime.GC()
				return activeHunts.Load() == 0 && originWeak.Value() == nil && runtime.NumGoroutine() <= baseGoroutines+4
			})
			s.settle()

			coversDecoded, coversBytes := decodedCoverStats(&s.a.similarInfo.covers)
			coversUse := len(s.a.similarInfo.covers.use)
			strays := len(s.a.strays)
			originAlive := originWeak.Value() != nil
			afterGoroutines := runtime.NumGoroutine()
			t.Logf("METRIC[%s]: similarNil=%v ctxErr=%v activeHunts=%d coversDecoded=%d coversBytes=%d coversUse=%d strays=%d originAlive=%v goroutines=%d (base=%d)",
				tc.name, s.a.similar == nil, pCtx.Err(), activeHunts.Load(), coversDecoded, coversBytes, coversUse, strays, originAlive, afterGoroutines, baseGoroutines)

			assertOfflineSentinelUnchanged(t, sentinelPath, sentinelBytes)
			if s.a.similar != nil {
				t.Errorf("a.similar remained non-nil after leaving via %s", tc.name)
			}
			if pCtx.Err() == nil {
				t.Errorf("similar page context was not cancelled")
			}
			if activeHunts.Load() != 0 {
				t.Errorf("in-flight hunt goroutines still active: %d", activeHunts.Load())
			}
			if coversDecoded != 0 || len(s.a.similarInfo.covers.byURL) != 0 {
				t.Errorf("decoded covers retained: decoded=%d byURL=%d bytes=%d", coversDecoded, len(s.a.similarInfo.covers.byURL), coversBytes)
			}
			if coversUse != 0 {
				t.Errorf("covers.use retained %d entries", coversUse)
			}
			if strays != 0 {
				t.Errorf("strays retained %d entries", strays)
			}
			if originAlive {
				t.Errorf("closed origin detail is still strongly referenced")
			}
			if afterGoroutines > baseGoroutines+4 {
				t.Errorf("goroutines did not return to baseline: got %d, base %d", afterGoroutines, baseGoroutines)
			}
		})
	}
}

func TestSimilarRepeatedOpenBackBoundsCoversAndSessionCaches(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	sentinelPath, sentinelBytes := writeOfflineSentinel(t, s.a)

	const rounds = 25
	const recsPerWork = 6
	works := make([]fakeWork, 0, rounds*(1+recsPerWork))
	nextRecID := int64(1000)
	for i := 1; i <= rounds; i++ {
		recs := make([]int64, 0, recsPerWork)
		for range recsPerWork {
			id := nextRecID
			nextRecID++
			recs = append(recs, id)
			works = append(works, fakeWork{
				id: id, native: fmt.Sprintf("架空推薦 %d", id), chinese: fmt.Sprintf("虚构推荐 %d", id),
				author: "作者", status: "RELEASING", score: 80, genres: []string{"Adventure"},
			})
		}
		works = append(works, fakeWork{
			id: int64(i), native: fmt.Sprintf("架空作品 %d", i), chinese: fmt.Sprintf("虚构作品 %d", i),
			author: "作者", status: "RELEASING", score: 85, genres: []string{"Adventure"},
			recommendations: recs,
		})
	}
	s.ani.works = works
	fakePublicBangumi(t, s.harness, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Keyword string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		_, _ = io.WriteString(w, `{"data":[`+subjectJSON(5000+len(req.Keyword), req.Keyword, "中文-"+req.Keyword)+`]}`)
	})
	s.a.bangumiStore = nil

	for range 3 {
		runtime.GC()
	}
	var beforeMem runtime.MemStats
	runtime.ReadMemStats(&beforeMem)

	for i := 1; i <= rounds; i++ {
		m := &manga{id: 100 + i, title: fmt.Sprintf("虚构作品 %d", i)}
		act(func() {
			s.a.openDetailFrom(m, sectionLib)
			s.a.openSimilar(s.a.detail)
		})()
		s.until(fmt.Sprintf("round %d loaded", i), func() bool {
			return s.a.similar != nil && s.a.similar.step().state.loaded
		})
		s.settle()
		s.a.bangumiWork.Wait()
		s.settle()
		// Re-evaluate similar items after Bangumi subjects land so normalized title keys populate.
		_ = s.a.similarItems(s.a.similar.step())
		act(s.a.similarBack)()
		s.settle()
	}
	if s.a.shownDetail() != nil {
		act(s.a.closeDetail)()
		s.settle()
	}
	runtime.GC()
	var afterMem runtime.MemStats
	runtime.ReadMemStats(&afterMem)
	heapDelta := int64(afterMem.HeapAlloc) - int64(beforeMem.HeapAlloc)

	d := s.a.similarStore()
	coversDecoded, coversBytes := decodedCoverStats(&d.covers)
	t.Logf("METRIC[25-rounds]: coversByURL=%d coversDecoded=%d coversBytes=%d coversUse=%d results=%d matched=%d subjects=%d keys=%d heapDeltaBytes=%d",
		len(d.covers.byURL), coversDecoded, coversBytes, len(d.covers.use),
		len(d.results), len(d.matched), len(d.subjects), len(d.keys), heapDelta)

	assertOfflineSentinelUnchanged(t, sentinelPath, sentinelBytes)
	if len(d.covers.byURL) != 0 {
		t.Errorf("covers.byURL=%d, want 0", len(d.covers.byURL))
	}
	if len(d.covers.use) != 0 {
		t.Errorf("covers.use=%d, want 0", len(d.covers.use))
	}
	if len(d.results) > similarMaxResults {
		t.Errorf("results=%d exceeds cap %d", len(d.results), similarMaxResults)
	}
	if len(d.matched) > similarMaxMatched {
		t.Errorf("matched=%d exceeds cap %d", len(d.matched), similarMaxMatched)
	}
	if len(d.subjects) > similarMaxSubjects {
		t.Errorf("subjects=%d exceeds cap %d", len(d.subjects), similarMaxSubjects)
	}
	if len(d.keys) > similarMaxKeys {
		t.Errorf("keys=%d exceeds cap %d", len(d.keys), similarMaxKeys)
	}
}

func TestSimilarCoversCleanupAndDataLRUBounds(t *testing.T) {
	// 1. clear releases both pending and decoded covers, including visibility records.
	c := &similarCovers{trackCovers: trackCovers{byURL: map[string]*trackCover{}}}
	c.byURL["https://covers.invalid/failed"] = &trackCover{}
	c.near("https://covers.invalid/failed", true)
	pending, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.byURL["https://covers.invalid/failed"].cancel = cancel
	c.clear()
	if pending.Err() == nil || len(c.use) != 0 || c.tick != 0 {
		t.Fatalf("after clearing pending cover: err=%v use=%d tick=%d", pending.Err(), len(c.use), c.tick)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	c.byURL = map[string]*trackCover{"https://covers.invalid/ok": {image: ui.NewBitmap(img)}}
	c.near("https://covers.invalid/ok", true)
	c.clear()
	if len(c.byURL) != 0 || len(c.use) != 0 || c.tick != 0 {
		t.Fatalf("after clear: byURL=%d use=%d tick=%d, want 0/0/0", len(c.byURL), len(c.use), c.tick)
	}
	// Simulate delayed ui.OnCleanup callback after clear().
	c.near("https://covers.invalid/ok", false)
	if len(c.use) != 0 || c.use != nil {
		t.Fatalf("delayed near(false) after clear recreated use entries: %v", c.use)
	}

	// 2. similarData: all four session maps enforce LRU bounds and matched eviction bumps matches.
	d := &similarData{
		results:  map[int64]*anilist.Similar{},
		matched:  map[int]similarMatch{},
		subjects: map[int64]similarSubject{},
		keys:     map[int64][]string{},
	}
	for i := int64(1); i <= similarMaxResults+10; i++ {
		d.setResult(i, &anilist.Similar{Media: anilist.Media{ID: i}})
		if i == 5 {
			d.setResult(1, d.results[1]) // Touch ID 1 so ID 2 becomes oldest.
		}
	}
	if len(d.results) != similarMaxResults {
		t.Fatalf("results len=%d, want %d", len(d.results), similarMaxResults)
	}
	if d.results[2] != nil {
		t.Error("expected oldest result (ID 2) to be evicted")
	}

	a := &app{similarInfo: d}
	matchesBeforeEvict := d.matches
	for i := 1; i <= similarMaxMatched+5; i++ {
		a.setSimilarMatch(i, similarMatch{id: int64(i), sure: true})
	}
	if len(d.matched) != similarMaxMatched {
		t.Fatalf("matched len=%d, want %d", len(d.matched), similarMaxMatched)
	}
	if _, ok := d.matched[1]; ok {
		t.Error("expected oldest matched entry (manga 1) to be evicted")
	}
	// Each insert (+1) and each of the 5 evictions (+1) increments d.matches.
	if got := d.matches - matchesBeforeEvict; got != similarMaxMatched+5+5 {
		t.Errorf("matches delta=%d, want %d", got, similarMaxMatched+10)
	}

	p := &similarPage{hunts: map[int64]*similarHunt{}}
	for i := int64(1); i <= similarMaxSubjects+10; i++ {
		d.setSubject(p, i, similarSubject{name: fmt.Sprintf("作品 %d", i), ids: []int64{i}})
	}
	if len(d.subjects) != similarMaxSubjects {
		t.Fatalf("subjects len=%d, want %d", len(d.subjects), similarMaxSubjects)
	}
	for i := int64(1); i <= similarMaxKeys+10; i++ {
		m := &anilist.Media{ID: i, Native: fmt.Sprintf("原題 %d", i)}
		_ = d.similarKeys(m)
	}
	if len(d.keys) != similarMaxKeys {
		t.Fatalf("keys len=%d, want %d", len(d.keys), similarMaxKeys)
	}
	if _, ok := d.keys[1]; ok {
		t.Error("expected oldest keys entry (ID 1) to be evicted")
	}
}

func TestSimilarNavigationOwnership(t *testing.T) {
	s := newSimilarHarness(t, 1440, 900)
	s.open()
	s.click("灯塔守的信")
	s.settle()
	p := s.a.similar
	act(func() { s.a.goTo(sectionSettings) })()
	s.settle()
	act(s.a.leaveSettings)()
	s.settle()
	if s.a.section != sectionSimilar || s.a.similar != p || s.selected() != "灯塔守的信" {
		t.Fatal("leaving settings lost the selected recommendation")
	}

	s.click("虚构作品 2")
	s.settle()
	s.click(zh.SimilarDetails())
	s.until("recommended detail", func() bool { return s.a.shownDetail() != nil && !s.a.detail.loading })
	act(func() {
		s.a.searchInput = "灯塔"
		s.a.startSearch()
	})()
	s.settle()
	act(s.a.clearSearch)()
	s.settle()
	if s.a.section != sectionSimilar || s.a.similar != p || p.ctx.Err() != nil {
		t.Fatal("clearing search did not return to recommendations")
	}

	s.click(zh.SimilarDetails())
	s.until("another detail", func() bool { return s.a.shownDetail() != nil && !s.a.detail.loading })
	// The detail's source link switches sections directly.
	act(func() {
		s.a.dropDetail()
		s.a.section = sectionBrowse
	})()
	s.settle()
	if s.a.similar != nil || p.ctx.Err() == nil {
		t.Fatal("opening the source left the old recommendation page running")
	}

	// Submitting a search directly from the Similar page opened from a browse detail
	// drops the origin detail (d.from != "") but must keep the Similar page alive.
	act(func() { s.a.openDetailFrom(s.a.mangas[0], sectionBrowse) })()
	s.until("browse detail", func() bool { return s.a.shownDetail() != nil && !s.a.detail.loading })
	s.settle()
	s.open()
	s.click("灯塔守的信")
	s.settle()
	p = s.a.similar
	act(func() {
		s.a.searchInput = "灯塔"
		s.a.startSearch()
	})()
	s.settle()
	if s.a.similar != p || p.ctx.Err() != nil || s.a.search.back != sectionSimilar {
		t.Fatalf("direct search from Similar cleared the page: similar=%v ctxErr=%v back=%q",
			s.a.similar == p, p.ctx.Err(), s.a.search.back)
	}
	act(s.a.clearSearch)()
	s.settle()
	if s.a.section != sectionSimilar || s.a.similar != p || s.selected() != "灯塔守的信" {
		t.Fatalf("clearing direct search did not return to the selected recommendation: section=%q same=%v selected=%q",
			s.a.section, s.a.similar == p, s.selected())
	}
	act(s.a.similarBack)()
	s.settle()
	if s.a.similar != nil || s.a.shownDetail() == nil || s.a.detail.from != sectionBrowse {
		t.Fatalf("back after direct search did not reopen origin detail: similar=%v detail=%v",
			s.a.similar != nil, s.a.shownDetail() != nil)
	}
}

func TestSimilarSearchFromOrigin(t *testing.T) {
	for _, from := range []string{sectionLib, sectionSearch} {
		t.Run(from, func(t *testing.T) {
			s := newSimilarHarness(t, 1440, 900)
			a, m := s.a, s.a.detail.m
			search := func(q string) {
				act(func() {
					a.searchInput = q
					a.startSearch()
				})()
				s.settle()
			}
			want := from
			if from == sectionSearch {
				act(a.closeDetail)()
				act(func() { a.goTo(sectionHistory) })()
				s.settle()
				search(m.title)
				s.click(m.title)
				// A second query will replace these results, leaving History as the return target.
				want = sectionHistory
			} else {
				act(func() { a.openDetailFrom(m, from) })()
			}
			s.until("origin detail", func() bool { return a.shownDetail() != nil && a.detail.from == from && !a.detail.loading })
			s.settle()
			s.open()
			s.click("灯塔守的信")
			s.settle()
			p := a.similar
			search("灯塔")
			if a.section != sectionSearch || a.search.back != sectionSimilar || a.similar != p || p.ctx.Err() != nil {
				t.Fatalf("search lost recommendations: section=%q back=%q cancelled=%v", a.section, a.search.back, p.ctx.Err())
			}
			act(func() { a.goTo(sectionSettings) })()
			s.settle()
			act(a.leaveSettings)()
			s.settle()
			act(a.clearSearch)()
			s.settle()
			if a.section != sectionSimilar || a.similar != p || s.selected() != "灯塔守的信" {
				t.Fatal("returning from search lost the selected recommendation")
			}
			act(a.similarBack)()
			s.until("restored detail", func() bool { return a.shownDetail() != nil && !a.detail.loading })
			if a.detail.m.id != m.id || a.section != want || a.search.back == sectionSearch || a.similar != nil || p.ctx.Err() == nil {
				t.Fatalf("returned to %q (want %q), search back=%q, cancelled=%v", a.section, want, a.search.back, p.ctx.Err())
			}
		})
	}
}

func TestSimilarLeaveThroughSearch(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	p := s.a.similar
	for _, q := range []string{"灯塔", "灯塔守"} {
		act(func() {
			s.a.searchInput = q
			s.a.startSearch()
		})()
		s.settle()
	}
	if s.a.similar != p || s.a.search.back != sectionSimilar {
		t.Fatal("resubmitting a search discarded the return target")
	}
	s.click(zh.NavHistory())
	s.settle()
	if s.a.similar != nil || p.ctx.Err() == nil || s.a.search.back == sectionSimilar {
		t.Fatal("leaving search for History kept recommendations alive")
	}
}

func TestSimilarBackAfterCacheTurnover(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	s.click("灯塔守的信")
	s.settle()
	s.click(zh.SimilarHop())
	p, d := s.a.similar, s.a.similarInfo
	s.until("next step", func() bool { return len(p.trail) == 2 && p.step().state.loaded })
	origin := p.origin.m.id
	act(func() {
		for id := int64(100); id < 100+similarMaxResults; id++ {
			d.setResult(id, &anilist.Similar{Media: anilist.Media{ID: id}})
		}
		s.a.recheckSimilarMatch(origin, []backend.Track{{TrackerID: 2, RemoteID: "101"}},
			[]backend.Tracker{{ID: 2, Name: "MyAnimeList"}})
	})()
	if _, ok := d.matched[origin]; !ok {
		t.Error("a matching MyAnimeList binding was forgotten when its result expired")
	}
	act(func() { s.a.similarBackTo(p, 0) })()
	s.settle()
	if !p.step().state.loading && !s.tt.HasText("灯塔守的信") {
		t.Fatal("the evicted step came back empty without reloading")
	}
	s.until("original selection", func() bool { return s.tt.HasText("灯塔守的信") && p.step().state.loaded })
	if s.selected() != "灯塔守的信" {
		t.Fatal("returning to a reloaded step lost its selection")
	}
}

func TestSimilarEntryCoversAfterBack(t *testing.T) {
	s := newSimilarHarness(t, 1680, 900)
	// With just the Similar action the detail uses a text-only pill. A page
	// bookmark puts the action on the strip with room for its thumbnails.
	act(func() { s.a.detail.chapters[0].pageMarks = []int{0} })()
	s.settle()
	s.open()
	s.until("all page covers", func() bool {
		c := &s.a.similarInfo.covers
		n, _ := decodedCoverStats(c)
		return n >= 5 && n == len(c.byURL)
	})
	s.settle()
	before := s.coverRequests.Load()
	act(s.a.similarBack)()
	s.settle()
	if s.a.shownDetail() == nil || !s.tt.HasText(zh.SimilarEntryCount(9)) {
		t.Fatal("recommendations missing from detail")
	}
	face := s.a.buildStripFace(s.a.detail, 1680-s.a.pageLeft()-32, zh)
	if face.form == stripPill || face.bmKey.count != 1 || face.sim.covers != similarEntryCovers {
		t.Fatalf("unexpected strip layout: form=%v bookmarks=%d covers=%d", face.form, face.bmKey.count, face.sim.covers)
	}
	c := &s.a.detail.strip.entryCovers
	s.until("detail strip decoded all thumbnails", func() bool {
		n, _ := decodedCoverStats(c)
		return n == similarEntryCovers && s.coverRequests.Load()-before >= similarEntryCovers
	})
	s.settle()
	if len(s.a.similarInfo.covers.byURL) != 0 {
		t.Fatal("detail thumbnails recreated the page cache")
	}
	requests := s.coverRequests.Load()
	s.tt.SetDark(true)
	s.settle()
	if n, _ := decodedCoverStats(c); n != similarEntryCovers || s.coverRequests.Load() != requests {
		t.Fatalf("theme change discarded thumbnails: decoded=%d extra requests=%d", n, s.coverRequests.Load()-requests)
	}
	d := s.a.detail
	old := d.strip.entryURLs
	kept := c.byURL[old[1]]
	act(func() {
		items := s.a.similarEntryItems(s.a.similarInfo.results[1])
		s.a.cfg.SimilarHidden = append(s.a.cfg.SimilarHidden, items[0].media.ID)
	})()
	s.settle()
	s.until("one replacement cover", func() bool {
		n, _ := decodedCoverStats(c)
		return d.strip.entryURLs[0] == old[1] && n == similarEntryCovers
	})
	if c.byURL[old[1]] != kept || c.byURL[old[0]] != nil || c.use[old[0]] != nil || s.coverRequests.Load()-requests != 1 {
		t.Errorf("replacing one thumbnail fetched %d covers and retained %d visible records", s.coverRequests.Load()-requests, len(c.use))
	}
	act(s.a.closeDetail)()
	s.settle()
	if len(c.byURL) != 0 || len(c.use) != 0 {
		t.Fatal("closing the detail retained its thumbnails")
	}
}

func TestSimilarEntryRetriesFailedCoversOnReturn(t *testing.T) {
	s := newSimilarHarness(t, 1680, 900)
	d := s.a.detail
	act(func() { d.chapters[0].pageMarks = []int{0} })()
	s.settle()
	s.open()
	s.drain("page covers", func() bool { return s.a.inflight.Load() == 0 })
	s.failCovers.Store(true)
	before := s.coverRequests.Load()
	act(s.a.similarBack)()
	s.settle()
	c := &d.strip.entryCovers
	s.drain("failed thumbnails", func() bool { return len(c.byURL) == similarEntryCovers && s.a.inflight.Load() == 0 })
	s.settle()
	if n, _ := decodedCoverStats(c); n != 0 || s.coverRequests.Load()-before != similarEntryCovers {
		t.Fatal("a failed cover should wait for another visit before retrying")
	}
	s.failCovers.Store(false)
	s.open()
	if len(c.byURL) != 0 || len(c.use) != 0 {
		t.Fatal("leaving the detail kept failed thumbnails")
	}
	act(s.a.similarBack)()
	s.settle()
	s.until("retried thumbnails", func() bool {
		n, _ := decodedCoverStats(c)
		return n == similarEntryCovers
	})
}

func TestSimilarDetailDropsUnusedThumbnails(t *testing.T) {
	s := newSimilarHarness(t, 1680, 900)
	d := s.a.detail
	act(func() { d.chapters[0].pageMarks = []int{0} })()
	s.settle()
	s.open()
	act(s.a.similarBack)()
	visible := func() {
		t.Helper()
		s.settle()
		s.until("visible thumbnails", func() bool {
			n, _ := decodedCoverStats(&d.strip.entryCovers)
			return n == similarEntryCovers
		})
	}
	released := func() {
		t.Helper()
		s.settle()
		c := &d.strip.entryCovers
		if len(c.byURL) != 0 || len(c.use) != 0 || d.strip.entryURLs != [similarEntryCovers]string{} {
			t.Fatalf("text-only entry kept %d covers and %d visibility records", len(c.byURL), len(c.use))
		}
	}
	visible()
	act(func() { d.chapters[0].pageMarks = nil })()
	released()
	act(func() { d.chapters[0].pageMarks = []int{0} })()
	visible()
	act(func() {
		for _, it := range s.a.similarEntryItems(s.a.similarInfo.results[1]) {
			s.a.cfg.SimilarHidden = append(s.a.cfg.SimilarHidden, it.media.ID)
		}
	})()
	released()
}

func TestSimilarReopensAfterResultEviction(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	act(s.a.similarBack)()
	s.settle()
	requests := len(s.ani.requests())
	act(func() {
		for i := range similarMaxResults {
			id := int64(i + 300)
			s.a.similarInfo.setResult(id, &anilist.Similar{Media: anilist.Media{ID: id}})
		}
	})()
	s.settle()
	if s.a.buildSimilarCell(s.a.detail).count != 0 || len(s.ani.requests()) != requests {
		t.Fatal("showing the detail fetched an evicted result")
	}
	s.open()
	if asked := s.ani.requests()[requests:]; !slices.Equal(asked, []string{"id:1"}) {
		t.Fatalf("expected only the known ID to be requested, got %q", asked)
	}
	act(s.a.similarBack)()
	s.settle()
	if cell := s.a.buildSimilarCell(s.a.detail); cell.count != 9 {
		t.Fatal("reopening the page did not restore the detail summary")
	}
}

func TestSimilarLibraryMatchesSurviveBrowsing(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	a, d := s.a, s.a.similarInfo
	origin := a.similar.origin.m.id
	for i := 0; i < similarMaxMatched+len(a.mangas)+2; i++ {
		a.setSimilarMatch(500+i, similarMatch{id: int64(500 + i), sure: true})
	}
	if len(d.matched) != similarMaxMatched+1 {
		t.Errorf("got %d matches, want one library match and %d temporary ones", len(d.matched), similarMaxMatched)
	}
	if got := a.similarEntry(&anilist.Media{ID: 1}); got == nil || got.id != origin {
		t.Fatal("browsing unrelated titles removed an identified library match")
	}
	if len(d.matched) > similarMaxMatched+len(a.mangas) {
		t.Fatalf("kept %d matches for %d library titles", len(d.matched), len(a.mangas))
	}
	a.recheckSimilarMatch(origin, []backend.Track{{TrackerID: 2, RemoteID: "102"}},
		[]backend.Tracker{{ID: 2, Name: "MyAnimeList"}})
	if a.similarEntry(&anilist.Media{ID: 1}) != nil {
		t.Fatal("a different tracker binding did not clear the match")
	}
}

func TestSimilarDetailKeepsLibraryProtectionAfterSubjectEviction(t *testing.T) {
	for _, via := range []string{"alias", "binding"} {
		t.Run(via, func(t *testing.T) {
			s := newSimilarHarness(t, 1280, 800)
			a := s.a
			d := a.similarStore()
			lib := a.mangas[1]
			a.cfg.NSFWHide, a.cfg.NSFWBlur = "on", "on"
			a.marks.adult = map[string]bool{lib.source: true}
			a.marks.rev++
			rec := anilist.Media{ID: 83, Native: "架空の本", Cover: "https://covers.invalid/83"}
			got := &anilist.Similar{Media: anilist.Media{ID: 80}, Recommendations: []anilist.Media{rec}}
			d.setResult(got.Media.ID, got)
			a.setSimilarMatch(a.detail.m.id, similarMatch{id: got.Media.ID, sure: true})
			sub := similarSubject{ids: []int64{79}}
			if via == "binding" {
				d.links.of = map[int][]similarLink{lib.id: {{key: siteKey(siteBangumi, 79)}}}
				d.links.version++
			} else {
				sub.aliases = []string{lib.title}
			}
			d.setSubject(&similarPage{}, rec.ID, sub)
			check := func(when string) {
				t.Helper()
				cell := a.buildSimilarCell(a.detail)
				entry := a.similarEntry(&rec)
				if !cell.show || cell.count != 0 || cell.covers != 0 || entry != lib || !a.nsfwBlurred(entry) {
					t.Fatalf("%s: protected recommendation lost its library match: count=%d covers=%d matched=%v", when, cell.count, cell.covers, entry == lib)
				}
			}
			check("before eviction")
			for i := range similarMaxSubjects {
				d.cacheSubject(int64(500+i), similarSubject{})
			}
			for i := range similarMaxKeys {
				d.similarKeys(&anilist.Media{ID: int64(900 + i), Native: "別名"})
			}
			check("after eviction")
			a.nsfwRevealed = true
			if cell := a.buildSimilarCell(a.detail); cell.count != 1 || cell.covers != 1 {
				t.Fatal("temporary reveal did not show the recommendation")
			}
			a.nsfwRevealed = false
			a.mangas = nil
			a.libraryRev++
			if a.similarEntry(&rec) != nil {
				t.Fatal("a removed library entry remained bound")
			}
		})
	}
}

func TestSimilarSubjectMatchFollowsCachedResults(t *testing.T) {
	lib := &manga{id: 5, title: "书库译名"}
	a := &app{cfg: &config{}, mangas: []*manga{lib}}
	d := a.similarStore()
	target := anilist.Media{ID: 83, Native: "架空の本"}
	d.setResult(1, &anilist.Similar{Media: anilist.Media{ID: 1}, Recommendations: []anilist.Media{target}})
	d.setResult(2, &anilist.Similar{Media: anilist.Media{ID: 2}, Series: []anilist.Media{target}})
	p := &similarPage{}
	translate := func(id int64, title string) {
		d.setSubject(p, target.ID, similarSubject{name: title, ids: []int64{id}})
		for i := range similarMaxSubjects {
			d.cacheSubject(int64(500+i), similarSubject{})
		}
	}
	translate(80, lib.title)
	for id := int64(3); id <= similarMaxResults+1; id++ {
		d.setResult(id, &anilist.Similar{Media: anilist.Media{ID: id}})
	}
	if d.results[1] != nil || d.results[2] == nil || a.similarEntry(&target) != lib {
		t.Fatal("evicting one result lost the match of a related work in another")
	}
	translate(81, "不同译名")
	if a.similarEntry(&target) != nil {
		t.Fatal("updated subject kept the previous match")
	}
	translate(80, lib.title)
	if !slices.Contains(d.similarKeys(&target), titleKey(lib.title)) {
		t.Error("search lost the retained translation")
	}
	d.setResult(2, &anilist.Similar{Media: anilist.Media{ID: 2}})
	if a.similarEntry(&target) != nil {
		t.Fatal("refreshing the last result retained a removed work's match")
	}
}

func TestSimilarHuntKeysAfterSubjectRecovery(t *testing.T) {
	a := &app{}
	d := a.similarStore()
	media := anilist.Media{ID: 5, Native: "架空の本"}
	d.setResult(media.ID, &anilist.Similar{Media: media})
	sub := similarSubject{name: "虚构书", aliases: []string{"别名"}, ids: []int64{51}}
	p := &similarPage{hunts: map[int64]*similarHunt{}}
	d.setSubject(p, media.ID, sub)
	want := d.similarKeys(&media)
	h := &similarHunt{keys: slices.Clone(want)}
	p.hunts[media.ID] = h
	for range 2 {
		for i := range similarMaxSubjects {
			d.cacheSubject(int64(500+i), similarSubject{})
		}
		if got := d.similarKeys(&media); !slices.Equal(got, want) {
			t.Errorf("eviction changed the search keys: got %q, want %q", got, want)
		}
		d.setSubject(p, media.ID, sub)
	}
	if !slices.Equal(h.keys, want) {
		t.Fatalf("repeated lookups changed the search keys: got %q, want %q", h.keys, want)
	}
}

func TestSimilarSubjectsReturnWithCachedResult(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.conn.browse = func(_ context.Context, src, q string) ([]backend.Manga, error) {
		if src == "1" && q == "灯塔来信" {
			return []backend.Manga{{ID: 901, Title: q, SourceID: src}}, nil
		}
		return nil, nil
	}
	asked := fakePublicBangumi(t, s.harness, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Keyword string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Keyword == "灯台守の手紙" {
			_, _ = io.WriteString(w, `{"data":[`+subjectJSON(61, req.Keyword, "灯塔来信")+`]}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[]}`)
	})
	s.a.bangumiStore = nil
	act(func() { s.a.openSimilar(s.a.detail) })()
	s.until("first result", func() bool { return s.a.similar != nil && s.a.similar.step().state.loaded })
	d, p := s.a.similarInfo, s.a.similar
	target := *similarByID(s, 3)
	translated := func() bool { return s.a.similarTitle("zh-Hans", &target) == "灯塔来信" }
	s.until("Bangumi translation", translated)
	act(func() { s.a.hopSimilar(p, target) })()
	s.until("second result", func() bool { return p.step().state.loaded })
	s.a.bangumiWork.Wait()
	s.drain("names", func() bool { return true })
	before := asked.Load()
	act(func() {
		for i := range similarMaxSubjects {
			d.cacheSubject(int64(500+i), similarSubject{})
		}
		if !translated() {
			t.Error("an evicted subject lost its display title while its result was cached")
		}
		s.a.similarBackTo(p, 0)
	})()
	s.until("restored Bangumi translation", translated)
	s.a.bangumiWork.Wait()
	s.drain("resumed names", func() bool { return true })
	if calls := asked.Load() - before; calls != 0 {
		t.Errorf("returning to a cached result repeated %d completed lookups", calls)
	}
	act(func() { s.a.startSimilarHunt(p, &target, "", false) })()
	s.until("source search", func() bool {
		h := p.hunts[target.ID]
		return h.srcState.loaded && h.count().waiting == 0
	})
	if same, _ := p.hunts[target.ID].found(); len(same) != 1 || asked.Load() != before {
		t.Errorf("retained title: %d same work, %d extra lookups, searched %q", len(same), asked.Load()-before, s.conn.searches())
	}
}

func TestSimilarReopenRetriesCanceledSubject(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	fakePublicBangumi(t, s.harness, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Keyword string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Keyword == "港の花" {
			_, _ = io.WriteString(w, `{"data":[`+subjectJSON(62, req.Keyword, "港口之花")+`]}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[]}`)
	})
	a := s.a
	a.bangumiStore = nil
	act(func() { a.openSimilar(a.detail) })()
	s.until("first result", func() bool { return a.similar != nil && a.similar.step().state.loaded })
	got := &anilist.Similar{Media: anilist.Media{ID: 900, Native: "港の花"}}
	act(func() {
		// Hold the first lookup before dispatch. Reopen before its canceled
		// callback can run, as when navigating twice in the same frame.
		a.similar.names = nil
		a.nameSimilar(a.similar, got)
		a.similarBack()
		a.openSimilar(a.detail)
		a.nameSimilar(a.similar, got)
	})()
	a.bangumiWork.Wait()
	s.drain("reopened subject", func() bool { return true })
	if name := a.similarTitle("zh-Hans", &got.Media); name != "港口之花" {
		t.Fatalf("reopen kept the canceled lookup: %q", name)
	}
}
