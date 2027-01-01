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

func TestSimilarHiddenSwapUpdatesFixAndEntry(t *testing.T) {
	s := newSimilarHarness(t, 1680, 1000)
	// A bookmark makes room for thumbnails in the detail strip.
	act(func() { s.a.detail.chapters[0].pageMarks = []int{0} })()
	s.settle()
	s.open()
	a, step := s.a, s.a.similar.step()
	first, second := *similarByID(s, 2), *similarByID(s, 3)
	lib := a.similarEntry(&first)
	if lib == nil || a.similarEntry(&second) != nil {
		t.Fatal("expected only the first work in the library")
	}
	// Change which work matches the same hidden library entry.
	match := func(id int64) { a.setSimilarMatch(lib.id, similarMatch{id: id, chosen: true, sure: true}) }
	act(func() {
		a.cfg.NSFWHide, a.cfg.NSFWBlur = "on", "off"
		a.marks.adult = map[string]bool{lib.source: true}
		a.marks.rev++
		match(first.ID)
		step.fix = &similarFix{state: loadState{loaded: true}, hits: []anilist.Media{first, second}}
	})()
	checkFix := func(shown, hidden *anilist.Media) {
		t.Helper()
		s.settle()
		if !s.hasNamed(zh.SimilarFixUse(a.similarTitle("zh-Hans", shown))) ||
			s.hasNamed(zh.SimilarFixUse(a.similarTitle("zh-Hans", hidden))) || !s.tt.HasText(zh.SimilarFixHidden(1)) {
			t.Errorf("expected choice %d and no choice %d: %q", shown.ID, hidden.ID, s.tt.Texts())
		}
	}
	checkFix(&second, &first)
	act(func() { match(second.ID) })()
	checkFix(&first, &second)

	act(func() {
		step.fix = nil
		a.similarBack()
	})()
	s.settle()
	d := a.shownDetail()
	if d == nil {
		t.Fatal("expected to return to the original detail")
	}
	count := a.buildSimilarCell(d).count
	checkStrip := func(shown, hidden string) {
		t.Helper()
		s.settle()
		c := &d.strip.entryCovers
		if !s.tt.HasText(zh.SimilarEntryCount(count)) || d.strip.entryURLs[0] != shown || c.byURL[hidden] != nil {
			t.Fatalf("unexpected visible thumbnails: %v, expected %q first and %q hidden", d.strip.entryURLs, shown, hidden)
		}
		s.until("current detail thumbnail", func() bool {
			return c.byURL[shown] != nil && c.byURL[shown].image != nil
		})
	}
	checkStrip(first.Cover, second.Cover)
	act(func() { match(first.ID) })()
	checkStrip(second.Cover, first.Cover)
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
	s.tt.Frame()
	touchCovers()
	s.tt.Frame()
	if s.a.similar != nil || s.a.similarInfo != nil {
		t.Error("refreshing after sign-out restored the previous session's recommendations")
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
	// Until protection marks arrive, the page intentionally hides library entries.
	s.until("library marks", func() bool { return !s.a.nsfwPending() })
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

func TestSimilarSeedCoverTracksChangingURL(t *testing.T) {
	s := newSimilarHarness(t, 1280, 900)
	s.open()
	a, p := s.a, s.a.similar
	seed := *similarByID(s, 4)
	initial := seed.Cover
	seed.Cover = ""
	act(func() { a.hopSimilar(p, seed) })()
	step := p.step()
	s.settle() // Mount the chip before the full response arrives.
	c := &a.similarInfo.covers
	near := func(url string) int {
		if u := c.use[url]; u != nil {
			return u.near
		}
		return 0
	}
	if near(initial) != 0 {
		t.Fatal("the previous recommendation is still near the viewport")
	}
	s.until("full seed response", func() bool { return step.state.loaded })
	s.settle()
	if step.seed.Cover != initial || near(initial) != 1 {
		t.Fatalf("the empty chip did not start tracking %q", initial)
	}

	replace := func(url string) {
		media := step.seed
		media.Cover = url
		act(func() { a.acceptSimilar(p, step, &anilist.Similar{Media: media}, similarMatch{sure: true}) })()
		s.settle()
	}
	current := s.ani.covers + "/404"
	replace(current)
	if near(initial) != 0 || near(current) != 1 {
		t.Fatalf("after the URL changed: previous=%d current=%d", near(initial), near(current))
	}
	s.until("both seed bitmaps", func() bool {
		return c.byURL[initial] != nil && c.byURL[initial].image != nil && c.byURL[current] != nil && c.byURL[current].image != nil
	})
	// Share one bitmap across pinned entries to put the cache under pressure.
	padding := ui.NewBitmap(image.NewNRGBA(image.Rect(0, 0, 1024, 1024)))
	for i := range similarCoverBudget / (4 << 20) {
		url := "fixture-" + strconv.Itoa(i)
		c.byURL[url] = &trackCover{image: padding}
		c.near(url, true)
	}
	c.trim()
	if c.byURL[initial] != nil || c.byURL[current] == nil {
		t.Fatal("trimming failed to keep only the visible seed cover")
	}
	replace("")
	c.trim()
	if near(current) != 0 || c.byURL[current] != nil {
		t.Fatal("the empty chip kept the previous URL pinned")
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
	if card, ok := s.tt.AccessByRole(ui.RoleListItem, "灯塔守的信"); !ok || !card.Selected {
		t.Error("the reloaded card did not show its selection")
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
		if _, ok := d.zhTitles[target.ID]; ok {
			t.Error("evicted subject kept a cached translation")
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

// Hold completed requests at the UI boundary so cancellation cannot mask a stale result.
func newQueuedSimilarApp(t *testing.T, conn backend.Conn) (*app, func() func()) {
	t.Helper()
	posted := make(chan func(), 8)
	a := newApp(&config{}, nil, func(fn func()) { posted <- fn })
	t.Cleanup(a.stop)
	a.conn = conn
	a.shell.locale = func() string { return "en" }
	ctx, cancel := context.WithCancel(a.sessionCtx)
	a.similar = &similarPage{ctx: ctx, cancel: cancel}
	t.Cleanup(a.similar.stop)
	next := func() func() {
		t.Helper()
		select {
		case fn := <-posted:
			return fn
		case <-time.After(5 * time.Second):
			t.Fatal("missing similar page callback")
			return nil
		}
	}
	return a, next
}

func newQueuedSimilarLoads(t *testing.T, conn backend.Conn) (*app, func() func()) {
	t.Helper()
	a, next := newQueuedSimilarApp(t, conn)
	ani := &fakeAniList{works: fakeSimilarWorks}
	client, err := anilist.NewClient(startMemServer(t, ani), nil)
	if err != nil {
		t.Fatal(err)
	}
	a.anilistClient = client
	a.bangumiClient = offlineBangumi(t)
	return a, next
}

func TestSimilarRevisitCanceledStepAndFix(t *testing.T) {
	a, next := newQueuedSimilarLoads(t, &similarBindingConn{})
	p := a.similar
	root := &similarStep{m: &manga{id: 11, title: "虚构作品 1"}, seed: anilist.Media{ID: 1}, sure: true}
	p.trail = []*similarStep{root}
	a.loadSimilar(p, root)
	next()()
	if !root.state.loaded {
		t.Fatal("initial recommendations did not load")
	}
	fix := &similarFix{q: "灯塔守"}
	root.fix = fix
	a.searchSimilarFix(p, fix)
	oldFix := next()
	a.hopSimilar(p, anilist.Media{ID: 3})
	first := p.step()
	oldLoad := next()
	if fix.state.loading || fix.q != "灯塔守" {
		t.Fatalf("leaving the fix form left it busy or lost its query: %+v", fix)
	}
	a.hopSimilar(p, anilist.Media{ID: 4})
	second := p.step()
	otherLoad := next()
	if first.state.loading || !second.state.loading {
		t.Fatal("hopping did not transfer loading to the new step")
	}
	a.similarBackTo(p, 1)
	if p.step() != first || !first.state.loading || second.state.loading {
		t.Fatal("back did not restart the interrupted step")
	}
	retry := next()
	otherLoad()
	oldLoad()
	if !first.state.loading || second.state.loaded || a.similarInfo.results[3] != nil || a.similarInfo.results[4] != nil {
		t.Fatal("a canceled callback completed a step or filled the cache")
	}
	retry()
	if !first.state.loaded || first.seed.ID != 3 {
		t.Fatal("the revisited step failed to load")
	}
	a.similarBackTo(p, 0)
	if p.step().fix != fix || fix.state.loading {
		t.Fatal("the original fix form is not ready to retry")
	}
	fix.q = "雨中车站"
	a.searchSimilarFix(p, fix)
	next()()
	oldFix()
	if !fix.state.loaded || len(fix.hits) != 1 || fix.hits[0].ID != 4 {
		t.Fatalf("late fix search replaced the retry: %+v", fix.hits)
	}
}

func TestSimilarMissingThenBound(t *testing.T) {
	for _, edit := range []string{"untouched", "typed", "cleared", "searched"} {
		t.Run(edit, func(t *testing.T) {
			s := newSimilarHarness(t, 1280, 800)
			s.ani.works = slices.Clone(fakeSimilarWorks)
			s.ani.works[0].chinese, s.ani.works[0].native = "别名", "別名"
			s.ani.works[10].chinese, s.ani.works[10].native = "别名外传", "別名外伝"
			s.click(zh.SimilarEntryAria())
			s.until("automatic correction", func() bool { return s.a.similar.step().missing })
			s.settle()
			step := s.a.similar.step()
			fix := step.fix
			if fix == nil {
				t.Fatal("missing automatic form")
			}
			switch edit {
			case "typed":
				s.fillInto(zh.SimilarFixSearch(), "灯塔守")
				s.settle()
			case "cleared":
				s.click(zh.CommonClearSearch())
				s.settle()
			case "searched":
				s.tt.Focus(zh.SimilarFixSearch())
				s.tt.Key(0, ui.KeyEnter)
				s.until("submitted correction", func() bool { return fix.state.loaded })
			}
			query := fix.q
			if edit == "typed" && !strings.Contains(query, "灯塔守") || edit == "cleared" && query != "" {
				t.Fatalf("unexpected draft before binding: %q", query)
			}
			// A pending bind can finish after the initial title lookup failed.
			act(func() {
				r := backend.Track{TrackerID: 1, MangaID: step.m.id, RemoteID: "1"}
				s.a.similarTracksChanged(step.m.id, trackCommand{kind: trackBind, trackTarget: targetOfTrack(r)},
					trackCommandResult{changed: 1, loaded: true, records: []backend.Track{r}}, []backend.Tracker{{ID: 1, Name: "AniList"}})
			})()
			s.until("matched by binding", func() bool { return step.state.loaded && step.seed.ID == 1 })
			s.settle()
			if edit != "untouched" {
				if step.fix != fix || fix.q != query || edit == "searched" && !fix.state.loaded {
					t.Fatal("the binding discarded a user correction")
				}
				return
			}
			if step.fix != nil {
				t.Error("the automatic prompt stayed open after a successful match")
			}
			s.tt.Key(0, ui.KeyBack)
			s.settle()
			if s.a.similar != nil || s.a.shownDetail() == nil {
				t.Fatal("the automatic prompt consumed Back instead of returning to the detail")
			}
		})
	}
}

func TestSimilarReloadKeepsNewFixSearch(t *testing.T) {
	for _, searchFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("searchFirst=%t", searchFirst), func(t *testing.T) {
			a, next := newQueuedSimilarLoads(t, &similarBindingConn{})
			p := a.similar
			root := &similarStep{m: &manga{id: 11}, seed: anilist.Media{ID: 1}, sure: true}
			p.trail = []*similarStep{root}
			a.loadSimilar(p, root)
			next()()
			fix := &similarFix{q: "灯塔守"}
			root.fix = fix
			a.hopSimilar(p, anilist.Media{ID: 3})
			next()()
			for i := range similarMaxResults {
				id := int64(100 + i)
				a.similarInfo.setResult(id, &anilist.Similar{Media: anilist.Media{ID: id}})
			}
			a.similarBackTo(p, 0)
			reload := next()
			if !root.state.loading || root.fix != fix {
				t.Fatal("the evicted step should reload with its form still open")
			}
			fix.q = "雨中车站"
			a.searchSimilarFix(p, fix)
			search := next()
			if searchFirst {
				search()
				reload()
			} else {
				reload()
				search()
			}
			if !root.state.loaded || root.fix != fix || !fix.state.loaded || len(fix.hits) != 1 || fix.hits[0].ID != 4 {
				t.Fatal("reloading recommendations discarded the new correction search")
			}
		})
	}
}

type similarBindingConn struct {
	backend.Conn
	track backend.Track
	other []backend.Track
	fail  error
}

func (c *similarBindingConn) Kind() backend.Kind { return "" }

func (c *similarBindingConn) Trackers(context.Context) ([]backend.Tracker, error) {
	return []backend.Tracker{{ID: 1, Name: "AniList", LoggedIn: true}, {ID: 2, Name: "Bangumi", LoggedIn: true}}, nil
}

func (c *similarBindingConn) Tracks(ctx context.Context, id int) ([]backend.Track, error) {
	return c.TracksOf(ctx, []int{id})
}

func (c *similarBindingConn) TracksOf(_ context.Context, ids []int) ([]backend.Track, error) {
	if c.fail != nil {
		return nil, c.fail
	}
	var out []backend.Track
	if slices.Contains(ids, c.track.MangaID) {
		out = append(out, c.track)
	}
	for _, r := range c.other {
		if slices.Contains(ids, r.MangaID) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (c *similarBindingConn) SearchTracker(context.Context, int, string) ([]backend.TrackSearchResult, error) {
	return []backend.TrackSearchResult{{RemoteID: "3"}}, nil
}

func (c *similarBindingConn) BindTrack(_ context.Context, manga, tracker int, remote string, _ *bool) (backend.Track, error) {
	c.track = backend.Track{ID: 7, MangaID: manga, TrackerID: tracker, RemoteID: remote}
	return c.track, nil
}

func (c *similarBindingConn) UnbindTrack(context.Context, int, bool) error {
	c.track = backend.Track{}
	return nil
}

func TestSimilarLinksRefreshKeepsConfirmedBindings(t *testing.T) {
	conn := &similarBindingConn{track: backend.Track{ID: 7, TrackerID: 1, MangaID: 11, RemoteID: "3"}}
	a, next := newQueuedSimilarApp(t, conn)
	book := &manga{id: 11, title: "Local edition", source: "source"}
	work := &anilist.Media{ID: 3, Native: "Original"}
	a.cfg.NSFWHide = "on"
	a.marks.noUser = true
	refresh := func() {
		a.acceptLibrarySnapshot([]*manga{{id: book.id, title: book.title, source: book.source}}, nil, map[string]bool{"source": true}, 0, 0)
	}
	check := func() {
		t.Helper()
		if lib := a.similarEntry(work); lib != book || !a.isNSFW(lib) || !a.similarConcealed(work, lib) {
			t.Fatal("refresh exposed a work hidden solely through a confirmed binding")
		}
	}
	a.mangas = []*manga{book}
	refresh()
	next()()
	check()
	conn.fail = errors.New("temporary read failure")
	refresh()
	pending := next()
	check()
	pending()
	check()
	a.similar.stop()
	a.similar = nil
	refresh()
	check()
	if a.inflight.Load() != 0 {
		t.Fatal("closed page started a binding query")
	}
}

func TestSimilarRebindChoiceFollowsOnlySelectedID(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		selected, returned, saved, want int64
	}{
		{"session choice", 1, 1, 0, 1},
		{"different result", 1, 3, 1, 0},
		{"saved choice", 1, 3, 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &similarBindingConn{}
			a, next := newQueuedSimilarLoads(t, c)
			step := &similarStep{m: &manga{id: 11}}
			a.similar.trail = []*similarStep{step}
			a.cfg.SimilarWorks = map[string]int64{a.similarKey(step.m): tc.saved}
			a.acceptSimilar(a.similar, step, &anilist.Similar{Media: anilist.Media{ID: tc.returned}}, similarMatch{id: tc.selected, sure: true, chosen: true})
			if got := a.similarChoice(step.m); got != tc.want {
				t.Fatalf("manual choice = %d, want %d", got, tc.want)
			}
			trackers, _ := c.Trackers(t.Context())
			a.recheckSimilarMatch(11, []backend.Track{{TrackerID: 1, MangaID: 11, RemoteID: "4"}}, trackers)
			if tc.want == 0 {
				next()()
				if step.seed.ID != 4 || a.similarChoice(step.m) != 0 {
					t.Fatal("a superseded choice was retried instead of following the new binding")
				}
			} else if step.seed.ID != tc.want || a.inflight.Load() != 0 {
				t.Fatal("a binding replaced the user's choice")
			}
		})
	}
}

func TestSimilarRebindAfterMissingChoice(t *testing.T) {
	c := &similarBindingConn{}
	a, next := newQueuedSimilarLoads(t, c)
	step := &similarStep{m: &manga{id: 11, title: "虚构作品 1"}}
	a.similar.trail = []*similarStep{step}
	a.cfg.SimilarWorks = map[string]int64{a.similarKey(step.m): 9999}
	a.loadSimilar(a.similar, step)
	next()()
	if step.seed.ID != 1 || a.similarChoice(step.m) != 0 {
		t.Fatal("the missing manual choice carried over to the title fallback")
	}
	trackers, _ := c.Trackers(t.Context())
	a.recheckSimilarMatch(11, []backend.Track{{TrackerID: 1, MangaID: 11, RemoteID: "3"}}, trackers)
	next()()
	if step.seed.ID != 3 || a.similarChoice(step.m) != 0 {
		t.Fatal("the title fallback blocked a later binding")
	}
}

func TestSimilarRebindRetiresOldFilters(t *testing.T) {
	c := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 11, RemoteID: "1"}}
	a, next := newQueuedSimilarLoads(t, c)
	p := a.similar
	step := &similarStep{m: &manga{id: 11, title: "Local edition"}}
	p.trail = []*similarStep{step}
	a.loadSimilar(p, step)
	next()()
	trackers, _ := c.Trackers(t.Context())
	fix := &similarFix{q: "雨中车站"}
	step.fix, step.tags, step.sel, step.shelf = fix, map[string]bool{"Slice of Life": true}, 4, similarInLibrary
	a.recheckSimilarMatch(11, []backend.Track{c.track}, trackers)
	if step.seed.ID != 1 || !step.tags["Slice of Life"] || step.sel != 4 || step.shelf != similarInLibrary || a.inflight.Load() != 0 {
		t.Fatal("reconfirming the same binding disturbed its filters")
	}
	c.track.RemoteID = "3"
	a.recheckSimilarMatch(11, []backend.Track{c.track}, trackers)
	next()()
	if step.seed.ID != 3 || step.filtered() || step.sel != 0 || step.fix != fix || step.fix.q != "雨中车站" {
		t.Fatal("the new work inherited old filters or discarded an in-progress correction")
	}
}

func TestSimilarRebindBangumiUpdatesIndex(t *testing.T) {
	c := &similarBindingConn{}
	a, _ := newQueuedSimilarApp(t, c)
	a.mangas = []*manga{{id: 11}, {id: 12}}
	d := a.similarStore()
	trackers, _ := c.Trackers(t.Context())
	d.subjects[1] = similarSubject{ids: []int64{79}}
	media := &anilist.Media{ID: 1}
	if a.similarEntry(media) != nil {
		t.Fatal("unexpected initial match")
	}
	for _, tc := range []struct {
		id   int
		bind bool
		want *manga
	}{{11, true, a.mangas[0]}, {12, true, a.mangas[0]}, {11, false, a.mangas[1]}, {12, false, nil}} {
		cmd := trackCommand{kind: trackUnbind, trackTarget: trackTarget{trackerID: 2}}
		r := trackCommandResult{loaded: true, changed: 1}
		if tc.bind {
			cmd.kind = trackBind
			r.records = []backend.Track{{TrackerID: 2, MangaID: tc.id, RemoteID: "79"}}
		}
		a.similarTracksChanged(tc.id, cmd, r, trackers)
		if d.links.bangumi != (tc.want != nil) || a.similarEntry(media) != tc.want || a.inflight.Load() != 0 {
			t.Fatalf("Bangumi change for %d was not applied locally (bind %v)", tc.id, tc.bind)
		}
	}
}

func TestSimilarRebindRejectsQueuedMatch(t *testing.T) {
	conn := &similarBindingConn{track: backend.Track{ID: 7, TrackerID: 1, MangaID: 11, RemoteID: "1"}}
	a, next := newQueuedSimilarLoads(t, conn)
	step := &similarStep{m: &manga{id: 11, title: "Local edition"}}
	a.mangas = []*manga{step.m}
	a.similar.trail = []*similarStep{step}
	a.loadSimilar(a.similar, step)
	old := next()
	a.enqueueTrack(11, trackCommand{kind: trackBind, trackTarget: trackTarget{trackerID: 1, remoteID: "3"}, keywords: []string{"Lighthouse"}})
	next()()
	old()
	if step.state.loaded || a.similarInfo.matched[11].id == 1 || a.similarInfo.results[1] != nil {
		t.Fatal("the old identification committed after a successful rebind")
	}
	next()()
	if a.inflight.Load() != 0 {
		t.Fatal("the single-manga binding also started a library read")
	}
	if !step.state.loaded || step.seed.ID != 3 || a.similarInfo.matched[11].id != 3 || a.similarEntry(&anilist.Media{ID: 1}) != nil {
		t.Fatal("the active step did not follow the new binding")
	}
}

func TestSimilarUnbindInvalidatesOnlyTrackerMatch(t *testing.T) {
	record := backend.Track{ID: 7, TrackerID: 1, MangaID: 11, RemoteID: "1"}
	conn := &similarBindingConn{track: record, other: []backend.Track{{ID: 8, TrackerID: 1, MangaID: 12, RemoteID: "4"}}}
	a, next := newQueuedSimilarLoads(t, conn)
	root := &similarStep{m: &manga{id: 11, title: "Local edition"}}
	p := a.similar
	p.trail = []*similarStep{root}
	a.mangas = []*manga{root.m, {id: 12, title: "Other edition"}}
	a.loadSimilarLinks()
	next()()
	a.loadSimilar(p, root)
	next()()
	if !root.state.loaded || a.similarInfo.matched[11].id != 1 {
		t.Fatal("failed to identify the original work by its binding")
	}
	root.tags, root.sel, root.shelf = map[string]bool{"Adventure": true}, 2, similarInLibrary
	a.hopSimilar(p, anilist.Media{ID: 3})
	next()()
	a.enqueueTrack(11, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(record)})
	next()()
	if a.similarEntry(&anilist.Media{ID: 1}) != nil || a.similarEntry(&anilist.Media{ID: 4}) != a.mangas[1] {
		t.Fatal("unbind left the old match or dropped an unrelated binding before refresh")
	}
	if a.inflight.Load() != 0 {
		t.Fatal("the single-manga unbind restarted the whole library")
	}
	a.similarBackTo(p, 0)
	if !root.state.loading || root.filtered() || root.sel != 0 {
		t.Fatal("the trail reused the unbound seed or its filters")
	}
	next()()
	if !root.missing || a.similarEntry(&anilist.Media{ID: 1}) != nil {
		t.Fatal("revisiting restored the old binding instead of looking up the title")
	}
}

// WorkTracks describes a whole work. TracksOf returns the server's per-member view after the write.
type similarWorkConn struct {
	*workTrackFake
	members        []int
	detach         int
	current, after []backend.Track
	reads          [][]int
	fail           error
}

func (c *similarWorkConn) Kind() backend.Kind { return "" }

func (c *similarWorkConn) Trackers(context.Context) ([]backend.Tracker, error) {
	return []backend.Tracker{{ID: 5, Name: "AniList", LoggedIn: true}, {ID: 2, Name: "Bangumi", LoggedIn: true}}, nil
}

func (c *similarWorkConn) WorkForManga(context.Context, int) (backend.Work, error) {
	return backend.Work{ID: 7, PrimaryMangaID: 11, MangaIDs: slices.Clone(c.members)}, nil
}

func (c *similarWorkConn) UnbindWorkTrack(ctx context.Context, work int64, tracker int, remote string, erase bool) error {
	if err := c.workTrackFake.UnbindWorkTrack(ctx, work, tracker, remote, erase); err != nil {
		return err
	}
	c.members = slices.DeleteFunc(c.members, func(id int) bool { return id == c.detach })
	c.current = c.after
	return nil
}

func (c *similarWorkConn) TracksOf(_ context.Context, ids []int) ([]backend.Track, error) {
	c.reads = append(c.reads, slices.Clone(ids))
	if c.fail != nil {
		return nil, c.fail
	}
	return slices.DeleteFunc(slices.Clone(c.current), func(r backend.Track) bool { return !slices.Contains(ids, r.MangaID) }), nil
}

func TestSimilarWorkUnbindAfterMemberLeaves(t *testing.T) {
	c := &similarWorkConn{workTrackFake: newWorkTrackFake(nil, nil), members: []int{11, 12}, detach: 12}
	c.bind("101", 0, 11, 12)
	c.current = []backend.Track{
		{MangaID: 11, TrackerID: 5, RemoteID: "101"},
		{MangaID: 12, TrackerID: 5, RemoteID: "101"},
		{MangaID: 12, TrackerID: 2, RemoteID: "90"},
	}
	c.after = c.current[1:]
	a, next := newQueuedSimilarApp(t, c)
	a.mangas = []*manga{{id: 11}, {id: 12, source: "protected"}, {id: 13}, {id: 14}}
	a.cfg.NSFWHide, a.marks.noUser = "on", true
	a.marks.adult = map[string]bool{"protected": true}
	a.loadSimilarLinks()
	next()()
	d := a.similarInfo
	a.setSimilarMatch(11, similarMatch{id: 101, sure: true, bound: true})
	a.setSimilarMatch(12, similarMatch{id: 101, sure: true, bound: true})
	a.setSimilarMatch(13, similarMatch{id: 4, sure: true})
	a.setSimilarMatch(14, similarMatch{id: 5, sure: true, chosen: true})
	a.loadSimilarLinks()
	old := next()
	a.enqueueTrack(11, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(c.tracks[0].Track)})
	next()()
	if a.mangaTracking(11).result.changed != 1 || len(d.links.of[11]) != 1 || len(d.links.of[12]) != 2 || d.matched[12].id != 101 {
		t.Fatal("the write response prematurely removed confirmed bindings")
	}
	confirm := next()
	a.loadSimilarLinks()
	if a.inflight.Load() != 2 || len(c.reads) != 3 {
		t.Fatal("a repeat open duplicated the work confirmation")
	}
	a.similar.stop()
	a.similar = nil
	confirm()
	old()
	work := &anilist.Media{ID: 101}
	if lib := a.similarEntry(work); lib != a.mangas[1] || !a.similarConcealed(work, lib) {
		t.Fatal("the detached member lost its binding or protection")
	}
	if len(d.links.of[11]) != 0 || len(d.links.of[12]) != 2 || !d.links.bangumi || d.matched[11].id != 0 ||
		d.matched[12].id != 101 || d.matched[13].id != 4 || !d.matched[14].chosen {
		t.Fatalf("wrong matches after the late pre-write response: %+v, %+v", d.links, d.matched)
	}
}

func TestSimilarWorkConflictRefreshesDetailByMember(t *testing.T) {
	c := &similarWorkConn{workTrackFake: newWorkTrackFake(nil, nil), members: []int{11, 12, 13}}
	for i, id := range c.members {
		remote := strconv.Itoa(101 + i)
		c.bind(remote, 0, id)
		c.current = append(c.current, backend.Track{MangaID: id, TrackerID: 5, RemoteID: remote})
	}
	c.after = slices.Clone(c.current)
	c.after[2].RemoteID = "101"
	a, next := newQueuedSimilarApp(t, c)
	a.mangas = []*manga{{id: 11}, {id: 12}, {id: 13}}
	a.detail = &detail{m: a.mangas[2]}
	a.loadSimilarLinks()
	next()()
	a.similar.stop()
	a.similar = nil
	d := a.similarInfo
	for i, id := range c.members {
		a.setSimilarMatch(id, similarMatch{id: int64(101 + i), sure: true, bound: true})
	}
	d.setResult(103, &anilist.Similar{Media: anilist.Media{ID: 103}, Recommendations: []anilist.Media{{ID: 104}}})
	a.enqueueTrack(13, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(c.tracks[2].Track)})
	next()()
	if a.mangaTracking(13).result.changed != 1 || len(a.mangaTracking(13).records) != 2 || a.buildSimilarCell(a.detail).count != 1 {
		t.Fatal("expected two projected records and the previous detail until confirmation")
	}
	next()()
	if len(c.reads) != 2 || !slices.Equal(c.reads[1], c.members) {
		t.Fatalf("expected one confirmation for the whole library, got %v", c.reads)
	}
	for i, id := range c.members {
		if links := d.links.of[id]; len(links) != 1 || links[0].key != "anilist:"+c.after[i].RemoteID {
			t.Fatalf("member %d received another member's projected records: %+v", id, links)
		}
	}
	if d.matched[11].id != 101 || d.matched[12].id != 102 || a.buildSimilarCell(a.detail).count != 0 {
		t.Fatalf("detail retained a stale match or lost an unaffected one: %+v", d.matched)
	}
}

func TestSimilarWorkConfirmationRejectsQueuedMatch(t *testing.T) {
	c := &similarWorkConn{workTrackFake: newWorkTrackFake(nil, nil), members: []int{11, 12}}
	c.bind("1", 0, 11)
	c.bind("3", 0, 12)
	c.current = []backend.Track{{MangaID: 11, TrackerID: 5, RemoteID: "1"}, {MangaID: 12, TrackerID: 5, RemoteID: "3"}}
	c.after = slices.Clone(c.current)
	c.after[0].RemoteID = "3"
	a, next := newQueuedSimilarLoads(t, c)
	a.mangas = []*manga{{id: 11, title: "Local edition"}, {id: 12}}
	step := &similarStep{m: a.mangas[0]}
	a.similar.trail = []*similarStep{step}
	a.loadSimilar(a.similar, step)
	old := next()
	a.enqueueTrack(11, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(c.tracks[0].Track)})
	next()()
	next()()
	old()
	if step.state.loaded || a.similarInfo.results[1] != nil || a.similarInfo.matched[11].id == 1 {
		t.Fatal("the queued identification published the removed binding")
	}
	next()()
	if !step.state.loaded || step.seed.ID != 3 || a.similarInfo.matched[11].id != 3 ||
		len(c.reads) != 2 || !slices.Equal(c.reads[1], c.members) {
		t.Fatalf("the active step did not reuse the confirmed binding: seed %d, reads %v", step.seed.ID, c.reads)
	}
}

func TestSimilarWorkConfirmationRetry(t *testing.T) {
	c := &similarWorkConn{workTrackFake: newWorkTrackFake(nil, nil), members: []int{11, 12}}
	c.bind("101", 0, 11, 12)
	c.current = []backend.Track{{MangaID: 11, TrackerID: 5, RemoteID: "101"}, {MangaID: 12, TrackerID: 5, RemoteID: "101"}}
	a, next := newQueuedSimilarApp(t, c)
	a.mangas = []*manga{{id: 11}, {id: 12}}
	a.loadSimilarLinks()
	next()()
	a.setSimilarMatch(11, similarMatch{id: 101, sure: true, bound: true})
	c.fail = errors.New("temporary read failure")
	a.enqueueTrack(11, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(c.tracks[0].Track)})
	next()()
	next()()
	d := a.similarInfo
	if len(d.links.of[11]) != 1 || d.matched[11].id != 101 {
		t.Fatal("a failed confirmation discarded a known binding")
	}
	c.fail = nil
	a.loadSimilarLinks()
	current := next()
	a.libraryRev++ // A progress update does not change the library's IDs.
	current()
	if len(d.links.of) != 0 || d.matched[11].id != 0 || len(c.reads) != 3 {
		t.Fatalf("retry left the removed binding in the detail or library: %+v, %+v", d.links, d.matched)
	}
}

func TestSimilarWorkRefreshChecksCachedMatch(t *testing.T) {
	c := &similarWorkConn{workTrackFake: newWorkTrackFake(nil, nil), members: []int{11, 12}}
	c.bind("102", 0, 11, 12)
	c.current = []backend.Track{{MangaID: 11, TrackerID: 5, RemoteID: "102"}}
	a, next := newQueuedSimilarApp(t, c)
	a.similar.stop()
	a.similar = nil
	a.mangas = []*manga{{id: 11}, {id: 12}}
	a.setSimilarMatch(11, similarMatch{id: 101, sure: true})
	refresh := trackCommand{kind: trackFetch, trackTarget: targetOfTrack(c.tracks[0].Track)}
	a.enqueueTrack(11, refresh)
	next()()
	if a.inflight.Load() == 0 {
		t.Fatal("the refreshed work disagreed with the cached match without checking the member")
	}
	next()()
	if a.similarInfo.matched[11].id != 0 || len(c.reads) != 1 {
		t.Fatal("a confirmed binding did not retire the old title match")
	}
	a.setSimilarMatch(11, similarMatch{id: 102, bound: true, sure: true})
	a.enqueueTrack(11, refresh)
	next()()
	if a.inflight.Load() != 0 || a.similarInfo.matched[11].id != 102 {
		t.Fatal("a refresh that agreed with the match started an unnecessary read")
	}
}

func TestSimilarWorkConfirmationOnDetailRefresh(t *testing.T) {
	c := &similarWorkConn{workTrackFake: newWorkTrackFake(nil, nil), members: []int{11, 12}}
	c.bind("101", 0, 11)
	c.bind("102", 0, 12)
	c.after = []backend.Track{{MangaID: 11, TrackerID: 5, RemoteID: "102"}, {MangaID: 12, TrackerID: 5, RemoteID: "102"}}
	a, next := newQueuedSimilarApp(t, c)
	a.mangas = []*manga{{id: 11}, {id: 12}}
	a.similar.stop()
	a.similar = nil
	a.detail = &detail{m: a.mangas[1]}
	a.setSimilarMatch(11, similarMatch{id: 101, sure: true, bound: true})
	c.fail = errors.New("temporary read failure")
	a.enqueueTrack(11, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(c.tracks[0].Track)})
	next()()
	next()()
	d := a.similarInfo
	if d.matched[11].id != 101 || len(c.reads) != 1 {
		t.Fatal("expected to retain the last confirmed match after a failed read")
	}
	c.fail = nil
	a.enqueueTrack(12, trackCommand{kind: trackFetch, trackTarget: targetOfTrack(c.tracks[0].Track)})
	next()()
	if a.mangaTracking(12).result.changed != 1 || a.inflight.Load() == 0 {
		t.Fatal("refreshing the remaining track did not retry the failed confirmation")
	}
	next()()
	if d.matched[11].id != 0 || len(c.reads) != 2 || len(d.links.of[11]) != 1 || d.links.of[11][0].key != "anilist:102" {
		t.Fatalf("the detail kept an old binding after refresh: %+v, %+v", d.matched, d.links)
	}
}

func TestSimilarWorkConfirmationAfterEmptyLibrary(t *testing.T) {
	c := &similarWorkConn{workTrackFake: newWorkTrackFake(nil, nil), members: []int{11, 12}, detach: 12}
	c.bind("101", 0, 11, 12)
	c.after = []backend.Track{{MangaID: 12, TrackerID: 5, RemoteID: "101"}}
	a, next := newQueuedSimilarLoads(t, c)
	a.mangas = []*manga{{id: 11}, {id: 12}}
	a.setSimilarMatch(11, similarMatch{id: 101, sure: true, bound: true})
	a.similarIndex()
	a.enqueueTrack(11, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(c.tracks[0].Track)})
	next()()
	late := next()
	a.acceptLibrarySnapshot(nil, nil, nil, 0, 0)
	late()
	d := a.similarInfo
	if d.links.of != nil || d.library.first != nil || d.matched[11].id != 101 || a.inflight.Load() != 0 {
		t.Fatal("an obsolete confirmation changed the empty library or its temporary match")
	}
	a.similar.stop()
	a.similar = nil
	d.setResult(101, &anilist.Similar{Media: anilist.Media{ID: 101}})
	a.openSimilar(&detail{m: &manga{id: 11, title: "虚构作品 1"}})
	if a.inflight.Load() == 0 {
		t.Fatal("reopening the non-library detail reused an unconfirmed match")
	}
	next()()
	next()()
	if d.matched[11].id != 1 || d.matched[11].bound || a.similar.step().seed.ID != 1 || len(d.links.of) != 0 {
		t.Fatalf("expected a fresh title match and no library bindings: %+v, %+v", d.matched, d.links)
	}
}

func TestSimilarWorkConfirmationSurvivesAnotherEmptySnapshot(t *testing.T) {
	conn := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 11, RemoteID: "3"}}
	a, next := newQueuedSimilarApp(t, conn)
	a.setSimilarMatch(11, similarMatch{id: 3, bound: true, sure: true})
	a.setSimilarMatch(12, similarMatch{id: 3, bound: true, sure: true})
	a.clearSimilar()
	// These details are both outside the library. After the work dissolves,
	// the second one no longer inherits the first one's binding.
	a.reloadPersonalMembership()
	a.acceptLibrarySnapshot(a.mangas, nil, nil, 0, 0)
	confirmed := next()
	a.acceptLibrarySnapshot(nil, nil, nil, 0, 0)
	confirmed()
	d := a.similarInfo
	if d.matched[11].id != 3 || d.matched[12].id != 0 || d.recheckWork || len(d.links.of) != 0 || a.inflight.Load() != 0 {
		t.Fatalf("empty snapshot interrupted the outside-library confirmation: %+v", d.matched)
	}
}

func TestSimilarLinksMigrationOutsideLibrary(t *testing.T) {
	conn := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 12, RemoteID: "3"}}
	a, next := newQueuedSimilarApp(t, conn)
	a.setSimilarMatch(12, similarMatch{id: 1})
	a.clearSimilar()
	a.applyMigrationResult(&migrationState{pair: migrationPair{from: 11, to: 12}}, migrationResult{tracksAttempted: true}, 0, 0)
	next()()
	if d := a.similarInfo; d.matched[12].id != 0 || d.recheckWork || len(d.links.of) != 0 {
		t.Fatal("outside-library migration either kept the old match or filled the empty library")
	}
}

func TestSimilarWorkUnbindSkipsUncachedDetail(t *testing.T) {
	c := &similarWorkConn{workTrackFake: newWorkTrackFake(nil, nil), members: []int{11, 12}}
	c.bind("101", 0, 11, 12)
	a, next := newQueuedSimilarApp(t, c)
	a.similar.stop()
	a.similar = nil
	a.mangas = []*manga{{id: 11}, {id: 12}}
	a.detail = &detail{m: a.mangas[0]}
	a.similarStore() // The store can exist without any cached recommendations.
	a.enqueueTrack(11, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(c.tracks[0].Track)})
	next()()
	if a.mangaTracking(11).result.changed != 1 || a.inflight.Load() != 0 || len(c.reads) != 0 {
		t.Fatal("uncached detail started an unnecessary similar request")
	}
}

func TestSimilarRebindDuringTrackerRefresh(t *testing.T) {
	conn := &similarBindingConn{track: backend.Track{ID: 7, TrackerID: 1, MangaID: 11, RemoteID: "1"}}
	a, next := newQueuedSimilarLoads(t, conn)
	a.mangas = []*manga{{id: 11}}
	a.setSimilarMatch(11, similarMatch{id: 1, sure: true, bound: true})
	a.enqueueTrack(11, trackCommand{kind: trackBind, trackTarget: trackTarget{trackerID: 1, remoteID: "3"}, keywords: []string{"Lighthouse"}})
	bound := next()
	trackers := a.trackingData()
	trackers.version++ // Another tracker refresh started while the command read its own list.
	bound()
	if trackers.loaded || len(trackers.trackers) != 0 {
		t.Fatal("the command overwrote a newer tracker refresh")
	}
	if a.similarInfo.matched[11].id != 0 || a.similarEntry(&anilist.Media{ID: 3}) != a.mangas[0] {
		t.Fatal("the new binding did not retire the old match before the library refresh")
	}
	if a.inflight.Load() != 0 {
		t.Fatal("the successful rebind started an unrelated library read")
	}
}

func TestSimilarMissingBindingFallback(t *testing.T) {
	trackers := []backend.Tracker{{ID: 1, Name: "AniList"}, {ID: 2, Name: "MyAnimeList"}}
	for _, tc := range []struct {
		name, title string
		binding     similarBinding
		want        int64
	}{
		{"title", "虚构作品 1", similarBinding{id: 99}, 1},
		{"second site", "虚构作品 2", similarBinding{id: 99, mal: 101}, 1},
		{"missing on both sites", "虚构作品 1", similarBinding{id: 99, mal: 999}, 1},
		{"missing on second site", "虚构作品 1", similarBinding{mal: 999}, 1},
		{"no title match", "未知书名", similarBinding{id: 99}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, next := newQueuedSimilarLoads(t, &similarBindingConn{})
			step := &similarStep{m: &manga{id: 11, title: tc.title}}
			a.similar.trail = []*similarStep{step}
			a.loadSimilarWithBinding(a.similar, step, &tc.binding)
			next()()
			if step.seed.ID != tc.want || step.missing != (tc.want == 0) {
				t.Fatalf("wrong fallback: seed=%d, missing=%t", step.seed.ID, step.missing)
			}
			step.tags = map[string]bool{"Travel": true}
			var records []backend.Track
			for i, id := range []int64{tc.binding.id, tc.binding.mal} {
				if id > 0 {
					records = append(records, backend.Track{MangaID: 11, TrackerID: i + 1, RemoteID: strconv.FormatInt(id, 10)})
				}
			}
			a.confirmSimilarBindings([]int{11}, records, trackers, nil)
			if a.inflight.Load() != 0 || !step.tags["Travel"] || step.seed.ID != tc.want {
				t.Fatal("confirming the same unavailable binding restarted identification or dropped filters")
			}
			a.confirmSimilarBindings([]int{11}, []backend.Track{{MangaID: 11, TrackerID: 1, RemoteID: "3"}}, trackers, nil)
			next()()
			if !step.state.loaded || step.seed.ID != 3 || len(step.tags) != 0 {
				t.Fatal("a replacement binding did not load the new work")
			}
		})
	}
}

func TestSimilarWorkMissAndRepeatedConfirmation(t *testing.T) {
	c := &similarBindingConn{}
	a, next := newQueuedSimilarLoads(t, c)
	p := a.similar
	step := &similarStep{m: &manga{id: 11, title: "Local edition"}}
	p.trail = []*similarStep{step}
	a.loadSimilar(p, step)
	next()()
	if !step.missing || step.fix == nil {
		t.Fatal("expected an automatic prompt for an unknown title")
	}
	fix := step.fix
	fix.automatic, fix.q = false, "typed"
	c.track = backend.Track{TrackerID: 1, MangaID: 11, RemoteID: "3"}
	confirm := func() {
		t.Helper()
		a.similarTracksChanged(11, trackCommand{kind: trackBind}, trackCommandResult{byWork: true, changed: 1}, nil)
		next()()
	}
	confirm()
	if !step.state.loading {
		t.Fatal("a confirmed work binding did not replace the title miss")
	}
	first := next()
	confirm()
	first()
	if !step.state.loaded || step.seed.ID != 3 || step.fix != fix || a.inflight.Load() != 0 {
		t.Fatal("an identical confirmation restarted the lookup or lost the edited form")
	}
}

func TestSimilarWorkNewerConfirmationWins(t *testing.T) {
	c := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 11, RemoteID: "3"}}
	a, next := newQueuedSimilarLoads(t, c)
	a.mangas = []*manga{{id: 11}}
	p := a.similar
	step := &similarStep{m: a.mangas[0]}
	p.trail = []*similarStep{step}
	a.loadSimilarWithBinding(p, step, &similarBinding{id: 3})
	old := next()
	trackers, _ := c.Trackers(t.Context())
	confirm := func() {
		a.similarStore().links.asked++
		a.confirmSimilarBindings([]int{11}, []backend.Track{c.track}, trackers, nil)
	}
	confirm()
	if step.version != 1 {
		t.Fatal("the same confirmed binding restarted the in-flight lookup")
	}
	c.track.RemoteID = "4"
	confirm()
	old()
	if !step.state.loading || step.state.loaded || a.similarInfo.results[3] != nil {
		t.Fatal("a late load for the previous binding was accepted")
	}
	next()()
	if step.seed.ID != 4 || !step.state.loaded {
		t.Fatal("the new binding did not replace the in-flight lookup")
	}
}

func TestSimilarWorkLateUnbindAfterRegroup(t *testing.T) {
	for _, first := range []bool{false, true} {
		t.Run(fmt.Sprintf("confirmed=%v", first), func(t *testing.T) {
			old := backend.Track{ID: 7, MangaID: 11, TrackerID: 1, RemoteID: "1"}
			c := &similarBindingConn{track: old}
			a, next := newQueuedSimilarApp(t, c)
			a.mangas = []*manga{{id: 11}}
			a.loadSimilarLinks()
			next()()
			a.enqueueTrack(11, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(old)})
			late := next()
			// The manga joined a work and now inherits its other member's binding.
			c.other = []backend.Track{{ID: 8, MangaID: 11, TrackerID: 1, RemoteID: "3"}}
			a.reloadPersonalMembership()
			a.acceptLibrarySnapshot(a.mangas, nil, nil, 0, 0)
			regroup := next()
			work := &anilist.Media{ID: 3}
			if first {
				regroup()
				if a.similarEntry(work) != a.mangas[0] {
					t.Fatal("missing inherited binding after regroup")
				}
			}
			late()
			if first && a.similarEntry(work) != a.mangas[0] {
				t.Fatal("a late single-manga unbind erased the confirmed inherited binding")
			}
			if !first {
				regroup()
			}
			if a.inflight.Load() > 0 {
				next()()
			}
			if a.similarEntry(work) != a.mangas[0] || a.inflight.Load() != 0 {
				t.Fatal("the final association does not match current work membership")
			}
		})
	}
}

// The server can regroup works without a link action on this device.
func TestSimilarWorkRegroupFromLibrary(t *testing.T) {
	for _, marks := range []string{"ready", "kept", "unavailable"} {
		t.Run(marks, func(t *testing.T) {
			c := &similarBindingConn{track: backend.Track{ID: 7, MangaID: 11, TrackerID: 1, RemoteID: "1"}}
			a, next := newQueuedSimilarApp(t, c)
			a.clearSimilar()
			project := func(member int) {
				work := backend.Work{ID: 7, Revision: 1, PrimaryMangaID: 11, MangaIDs: []int{11, member}}
				a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{Work: work, Manga: backend.Manga{ID: 11}}}})
			}
			install := func() {
				a.acceptLibrarySnapshot([]*manga{{id: 11}}, nil, nil, 0, 0)
			}
			project(12)
			install()
			a.setSimilarMatch(11, similarMatch{id: 1, bound: true, sure: true})
			p := &a.marks.personal
			p.ready, p.kept = marks == "ready", marks == "kept"
			if p.ready || p.kept {
				p.groups = map[int]*backend.WorkMarkGroup{11: {Work: backend.Work{ID: 7, Revision: 1, PrimaryMangaID: 11, MangaIDs: []int{11, 12}}}}
			}
			project(12)
			install()
			if a.inflight.Load() != 0 {
				t.Fatal("an unchanged group started a confirmation on a closed page")
			}
			c.track.RemoteID = "3"
			project(13)
			if a.inflight.Load() != 0 {
				t.Fatal("confirmation ran before installing the new library")
			}
			install()
			if a.inflight.Load() != 1 {
				t.Fatal("the new library did not recheck a regrouped work")
			}
			confirm := next()
			project(13)
			install()
			confirm()
			if a.inflight.Load() != 0 || a.similarInfo.matched[11].id != 0 || a.similarEntry(&anilist.Media{ID: 3}) != a.mangas[0] {
				t.Fatal("group confirmation was restarted or left the previous inherited match")
			}
		})
	}
}

func TestSimilarWorkRemoteSplitAndShelfEdit(t *testing.T) {
	c := &similarBindingConn{}
	a, next := newQueuedSimilarApp(t, c)
	a.clearSimilar()
	w := backend.Work{ID: 7, Revision: 1, PrimaryMangaID: 11, MangaIDs: []int{11, 12}}
	refresh := func(work backend.Work) {
		a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{Work: work, Manga: backend.Manga{ID: 11}}}})
		a.acceptLibrarySnapshot([]*manga{{id: 11}}, nil, nil, 0, 0)
	}
	refresh(w)
	a.setSimilarMatch(11, similarMatch{id: 1, bound: true, sure: true})
	a.marks.personal = personalMarkState{ready: true, groups: map[int]*backend.WorkMarkGroup{11: {Work: w}}}
	w.Revision++
	refresh(w)
	if a.inflight.Load() != 0 || a.similarInfo.matched[11].id != 1 {
		t.Fatal("shelf edit invalidated an unchanged binding")
	}
	refresh(backend.Work{PrimaryMangaID: 11})
	if a.inflight.Load() != 1 {
		t.Fatal("a split did not recheck the old match")
	}
	next()()
	if a.similarInfo.matched[11].id != 0 {
		t.Fatal("a split kept the inherited identity")
	}
}

func TestSimilarLinksPushResolvesPendingTitle(t *testing.T) {
	for _, phase := range []string{"missing", "loading", "editing", "missing choice"} {
		t.Run(phase, func(t *testing.T) {
			c := &similarSyncConn{&similarBindingConn{}}
			a, next := newQueuedSimilarLoads(t, c)
			step := &similarStep{m: &manga{id: 11, title: "Local edition"}}
			a.mangas = []*manga{step.m}
			a.similar.trail = []*similarStep{step}
			if phase == "missing choice" {
				a.cfg.SimilarWorks = map[string]int64{a.similarKey(step.m): 9999}
			}
			a.loadSimilar(a.similar, step)
			title := next()
			if phase != "loading" {
				title()
				if !step.missing || step.fix == nil {
					t.Fatal("expected a title miss")
				}
				if phase == "editing" {
					step.fix.automatic, step.fix.q = false, "typed"
				}
			}
			c.track = backend.Track{ID: 7, MangaID: 11, TrackerID: 1, RemoteID: "3", LastChapterRead: 6}
			a.enqueueTrack(11, trackCommand{kind: trackPush})
			next()()
			if phase == "loading" {
				title()
			}
			if !step.state.loading || step.missing {
				t.Fatal("fresh binding left the title unresolved")
			}
			next()()
			if step.seed.ID != 3 || !step.state.loaded || a.inflight.Load() != 0 || a.similarInfo.links.asked != 0 {
				t.Fatal("new binding did not resolve locally")
			}
			if phase == "editing" {
				if step.fix == nil || step.fix.q != "typed" {
					t.Fatal("binding lost the user's correction")
				}
			} else if step.fix != nil {
				t.Fatal("untouched missing prompt remained after matching")
			}
		})
	}
}

func TestSimilarLinksPageReadResolvesRemoteBinding(t *testing.T) {
	c := &similarBindingConn{}
	a, next := newQueuedSimilarLoads(t, c)
	step := &similarStep{m: &manga{id: 11, title: "Local edition"}}
	a.mangas = []*manga{step.m}
	a.similar.trail = []*similarStep{step}
	a.loadSimilar(a.similar, step)
	next()()
	if !step.missing {
		t.Fatal("expected a title miss")
	}
	for _, id := range []int64{3, 4} {
		c.track = backend.Track{ID: 7, MangaID: 11, TrackerID: 1, RemoteID: strconv.FormatInt(id, 10)}
		a.loadSimilarLinks()
		next()()
		if !step.state.loading {
			t.Fatal("the server binding changed but the page did not follow it")
		}
		next()()
		if step.seed.ID != id || step.fix != nil || a.inflight.Load() != 0 {
			t.Fatal("the page kept a stale result")
		}
	}
}

func TestSimilarWorkRegroupWhileCacheEmpty(t *testing.T) {
	old := backend.Track{ID: 7, MangaID: 11, TrackerID: 1, RemoteID: "1"}
	c := &similarBindingConn{track: old}
	a, next := newQueuedSimilarApp(t, c)
	a.mangas = []*manga{{id: 11}}
	a.similarStore()
	a.clearSimilar()
	a.enqueueTrack(11, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(old)})
	late := next()
	c.other = []backend.Track{{ID: 8, MangaID: 11, TrackerID: 1, RemoteID: "3"}}
	a.reloadPersonalMembership()
	if a.inflight.Load() != 1 {
		t.Fatal("regrouping loaded a closed empty cache")
	}
	ctx, cancel := context.WithCancel(a.sessionCtx)
	defer cancel()
	a.similar = &similarPage{ctx: ctx, cancel: cancel}
	a.loadSimilarLinks()
	next()()
	late()
	if a.similarEntry(&anilist.Media{ID: 3}) != a.mangas[0] {
		t.Fatal("a pre-regroup command erased the reopened page's binding")
	}
	if a.inflight.Load() > 0 {
		next()()
	}
	if a.similarEntry(&anilist.Media{ID: 3}) != a.mangas[0] || a.inflight.Load() != 0 {
		t.Fatal("reopened page failed to settle")
	}
}

type similarSyncConn struct{ *similarBindingConn }

func (c *similarSyncConn) ChaptersOf(context.Context, []int) ([]backend.ChapterOf, error) {
	return nil, nil // No local progress to push.
}

func (c *similarSyncConn) RefreshTrack(_ context.Context, id int) (backend.Track, error) {
	for i := range c.other {
		if c.other[i].ID == id {
			c.other[i].Title = "New title"
			return c.other[i], nil
		}
	}
	return backend.Track{}, backend.ErrNotFound
}

func TestSimilarLinksPushWithoutProgress(t *testing.T) {
	c := &similarSyncConn{&similarBindingConn{track: backend.Track{ID: 7, MangaID: 11, TrackerID: 1, RemoteID: "1", LastChapterRead: 6}}}
	a, next := newQueuedSimilarApp(t, c)
	a.mangas = []*manga{{id: 11}}
	a.loadSimilarLinks()
	next()()
	a.setSimilarMatch(11, similarMatch{id: 1, bound: true, sure: true})
	c.track.RemoteID = "3"
	a.enqueueTrack(11, trackCommand{kind: trackPush})
	next()()
	if m := a.mangaTracking(11); m.result.changed != 0 || m.result.message != nil || len(m.records) != 1 || m.records[0].RemoteID != "3" {
		t.Fatal("expected a fresh binding without a progress write")
	}
	if a.similarEntry(&anilist.Media{ID: 1}) != nil || a.similarEntry(&anilist.Media{ID: 3}) != a.mangas[0] || a.inflight.Load() != 0 {
		t.Fatal("a no-op progress push kept an obsolete binding")
	}
}

func TestSimilarLinksRefreshBeforePageRead(t *testing.T) {
	for _, first := range []bool{false, true} {
		t.Run(fmt.Sprintf("pageFirst=%v", first), func(t *testing.T) {
			bgm := backend.Track{ID: 8, MangaID: 11, TrackerID: 2, RemoteID: "79", Title: "Old title"}
			c := &similarSyncConn{&similarBindingConn{track: backend.Track{ID: 7, MangaID: 11, TrackerID: 1, RemoteID: "1"}, other: []backend.Track{bgm}}}
			a, next := newQueuedSimilarApp(t, c)
			a.mangas = []*manga{{id: 11}}
			a.loadSimilarLinks()
			next()()
			a.enqueueTrack(11, trackCommand{kind: trackFetch, trackTarget: targetOfTrack(bgm)})
			refresh := next()
			c.track.RemoteID = "3" // Another client changed another site before the next page read.
			a.loadSimilarLinks()
			read := next()
			if first {
				read()
			}
			refresh()
			if !first {
				read()
			}
			if a.inflight.Load() > 0 {
				next()()
			}
			if a.inflight.Load() != 0 || a.similarEntry(&anilist.Media{ID: 1}) != nil || a.similarEntry(&anilist.Media{ID: 3}) != a.mangas[0] ||
				a.similarEntry(&anilist.Media{ID: 92, Native: "New title"}) != a.mangas[0] {
				t.Fatal("the refresh of one site lost the newer binding on another")
			}
		})
	}
}

func TestSimilarLinksNewerSingleRecord(t *testing.T) {
	for _, kind := range []trackCommandKind{trackPush, trackPull, trackFetch} {
		for _, source := range []string{"settled", "page", "work"} {
			t.Run(fmt.Sprintf("%d/%s", kind, source), func(t *testing.T) {
				c := &similarBindingConn{track: backend.Track{ID: 7, MangaID: 11, TrackerID: 1, RemoteID: "1", Title: "Former title"}}
				a, next := newQueuedSimilarApp(t, c)
				a.mangas = []*manga{{id: 11}, {id: 12}}
				a.loadSimilarLinks()
				next()()
				before := &anilist.Media{ID: 91, Native: "Former title"}
				after := &anilist.Media{ID: 92, Native: "Current title"}
				if a.similarEntry(before) != a.mangas[0] {
					t.Fatal("initial title not linked")
				}
				var pending func()
				if source != "settled" {
					c.other = []backend.Track{{ID: 8, MangaID: 12, TrackerID: 1, RemoteID: "4"}}
					if source == "work" {
						a.reloadPersonalMembership()
						a.acceptLibrarySnapshot(a.mangas, nil, nil, 0, 0)
					} else {
						a.loadSimilarLinks()
					}
					pending = next()
				}
				asked := a.similarInfo.links.asked
				current := c.track
				current.Title = "Current title"
				if kind != trackFetch {
					current.RemoteID = "3"
				} // A progress command reads the server's latest bindings.
				trackers, _ := c.Trackers(t.Context())
				a.similarTracksChanged(11, trackCommand{kind: kind, trackTarget: targetOfTrack(current)},
					trackCommandResult{loaded: true, changed: 1, records: []backend.Track{current}}, trackers)
				if pending != nil {
					pending()
					if a.similarEntry(&anilist.Media{ID: 4}) != a.mangas[1] {
						t.Fatal("lost an unrelated member from the pending read")
					}
				}
				if a.similarEntry(before) != nil || a.similarEntry(after) != a.mangas[0] || a.inflight.Load() != 0 || a.similarInfo.links.asked != asked {
					t.Fatal("a single-manga update was lost or restarted the library read")
				}
				if kind != trackFetch && (a.similarEntry(&anilist.Media{ID: 1}) != nil || a.similarEntry(&anilist.Media{ID: 3}) != a.mangas[0]) {
					t.Fatal("progress kept the old binding identity")
				}
			})
		}
	}
}

func TestSimilarLinksProgressSharesPageRead(t *testing.T) {
	c := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 11, RemoteID: "3"}}
	a, next := newQueuedSimilarApp(t, c)
	a.mangas = []*manga{{id: 11}}
	a.loadSimilarLinks()
	first := next()
	trackers, _ := c.Trackers(t.Context())
	result := trackCommandResult{loaded: true, changed: 1, records: []backend.Track{c.track}}
	for range 12 {
		a.similarTracksChanged(11, trackCommand{kind: trackPush}, result, trackers)
		a.similarTracksChanged(11, trackCommand{kind: trackPull}, result, trackers)
	}
	first()
	if a.similarInfo.links.asked != 1 || a.inflight.Load() != 0 || a.similarEntry(&anilist.Media{ID: 3}) != a.mangas[0] {
		t.Fatal("progress updates superseded the page's binding read")
	}
}

func TestSimilarWorkProgressSharesConfirmation(t *testing.T) {
	c := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 11, RemoteID: "3"}}
	a, next := newQueuedSimilarApp(t, c)
	a.mangas = []*manga{{id: 11}}
	a.setSimilarMatch(11, similarMatch{id: 1, bound: true})
	trackers, _ := c.Trackers(t.Context())
	result := trackCommandResult{byWork: true, changed: 1, records: []backend.Track{c.track}}
	a.similarTracksChanged(11, trackCommand{kind: trackBind}, result, trackers)
	confirm := next()
	a.similarTracksChanged(11, trackCommand{kind: trackPush}, result, trackers)
	a.similarTracksChanged(11, trackCommand{kind: trackPull}, result, trackers)
	single := trackCommandResult{loaded: true, changed: 1}
	a.similarTracksChanged(12, trackCommand{kind: trackPush}, single, trackers)
	a.similarTracksChanged(12, trackCommand{kind: trackPull}, single, trackers)
	confirm()
	if a.similarInfo.matched[11].id != 0 || a.inflight.Load() != 0 {
		t.Fatal("progress restarted the pending member confirmation")
	}
	a.setSimilarMatch(11, similarMatch{id: 3, bound: true})
	a.similarTracksChanged(11, trackCommand{kind: trackPush}, result, trackers)
	a.similarTracksChanged(12, trackCommand{kind: trackPush}, single, trackers)
	if a.inflight.Load() != 0 {
		t.Fatal("a progress-only update started another library read")
	}
}

func TestSimilarWorkWriteAfterPageClosed(t *testing.T) {
	c := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 11, RemoteID: "1"}}
	a, next := newQueuedSimilarApp(t, c)
	a.mangas = []*manga{{id: 11}}
	d := a.similarStore()
	write := func() {
		a.similarTracksChanged(11, trackCommand{kind: trackBind}, trackCommandResult{byWork: true, changed: 1}, nil)
	}
	write()
	old := next()
	a.clearSimilar()
	c.track.RemoteID = "3"
	write()
	old()
	if len(d.links.of) != 0 || a.inflight.Load() == 0 {
		t.Fatal("the second write let an obsolete confirmation fill the empty cache")
	}
	next()()
	if a.similarEntry(&anilist.Media{ID: 3}) != a.mangas[0] {
		t.Fatal("the last write was lost after page close")
	}
}

func TestSimilarWorkMembershipOrMigrationRefreshesMatches(t *testing.T) {
	for _, change := range []string{"migration", "recovered", "regroup"} {
		t.Run(change, func(t *testing.T) {
			c := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 12, RemoteID: "3"}}
			a, next := newQueuedSimilarApp(t, c)
			a.mangas = []*manga{{id: 12}, {id: 13}}
			a.setSimilarMatch(11, similarMatch{id: 3, bound: true, sure: true})
			a.setSimilarMatch(12, similarMatch{id: 1})
			a.setSimilarMatch(13, similarMatch{id: 4, chosen: true, sure: true})
			a.clearSimilar()
			if change == "regroup" {
				a.reloadPersonalMembership()
				a.acceptLibrarySnapshot(a.mangas, nil, nil, 0, 0)
			} else {
				r := migrationResult{tracksAttempted: change == "migration", removeAttempted: change == "recovered", removed: change == "recovered"}
				a.applyMigrationResult(&migrationState{pair: migrationPair{from: 11, to: 12}}, r, 0, 0)
			}
			if a.inflight.Load() == 0 {
				t.Fatal("cached details were left unconfirmed after a binding change")
			}
			next()()
			d := a.similarInfo
			if d.matched[11].id != 0 || d.matched[12].id != 0 || !d.matched[13].chosen ||
				a.similarEntry(&anilist.Media{ID: 3}) != a.mangas[0] {
				t.Fatalf("member assignments after the change: %+v / %+v", d.matched, d.links.of)
			}
		})
	}
}

// The server committed the bind, but the first read of the resulting work failed.
type similarReadbackConn struct {
	*similarWorkConn
	calls int
}

func (c *similarReadbackConn) SearchTracker(context.Context, int, string) ([]backend.TrackSearchResult, error) {
	return []backend.TrackSearchResult{{RemoteID: "3"}}, nil
}

func (c *similarReadbackConn) WorkTracks(ctx context.Context, work int64) ([]backend.WorkTrack, error) {
	c.calls++
	if c.calls == 2 {
		return nil, errors.New("temporary failure")
	}
	return c.workTrackFake.WorkTracks(ctx, work)
}

func TestSimilarWorkRecheckAfterFailedReadback(t *testing.T) {
	c := &similarReadbackConn{similarWorkConn: &similarWorkConn{workTrackFake: newWorkTrackFake(nil, nil), members: []int{1, 2},
		current: []backend.Track{{TrackerID: 5, MangaID: 2, RemoteID: "3"}}}}
	a, next := newQueuedSimilarApp(t, c)
	a.mangas = []*manga{{id: 1}, {id: 2}}
	a.setSimilarMatch(2, similarMatch{id: 1})
	a.enqueueTrack(1, trackCommand{kind: trackBind, trackTarget: trackTarget{trackerID: 5, remoteID: "3"}, keywords: []string{"Lighthouse"}})
	next()()
	m := a.mangaTracking(1)
	if m.result.message == nil || !m.loaded || len(m.records) != 1 || c.calls != 3 {
		t.Fatal("expected a failed confirmation and successful tracking recovery")
	}
	if a.inflight.Load() == 0 {
		t.Fatal("the recovered work was not checked by member")
	}
	next()()
	if a.similarInfo.matched[2].id != 0 || a.similarEntry(&anilist.Media{ID: 3}) != a.mangas[1] {
		t.Fatal("the recovered binding was not applied to the second member")
	}
}

// The queued-callback tests cover late results. Exercise the remounted input and retry button here.
func TestSimilarFixRetryAfterHopAndBack(t *testing.T) {
	s := newSimilarHarness(t, 1280, 900)
	s.open()
	rt := &gatedRoundTripper{base: http.DefaultTransport}
	client, err := anilist.NewClient(startMemServer(t, s.ani), &http.Client{Transport: rt})
	if err != nil {
		t.Fatal(err)
	}
	s.a.similarInfo.client = client
	gate := make(chan struct{})
	defer close(gate)
	rt.setGate(true, false, gate)

	const query = "雨中车站"
	s.click("灯塔守的信")
	s.settle()
	s.click(zh.SimilarWrongWork())
	s.settle()
	s.click(zh.CommonClearSearch())
	s.fillInto(zh.SimilarFixSearch(), query)
	s.tt.Key(0, ui.KeyEnter)
	s.until("correction search blocked", func() bool { return rt.inFlight.Load() == 1 })

	s.click(zh.SimilarHop())
	s.until("second step loaded and first search canceled", func() bool {
		p := s.a.similar
		return p != nil && len(p.trail) == 2 && p.step().seed.ID == 3 && p.step().state.loaded &&
			rt.canceled.Load() == 1 && rt.inFlight.Load() == 0
	})
	s.settle()
	s.tt.Key(0, ui.KeyEscape)
	s.settle()
	if !s.tt.HasText(zh.SimilarBasisMatched("虚构作品 1")) || !s.hasNamed(zh.SimilarFixFind()) {
		t.Fatalf("the original step or its search action disappeared: %q", s.tt.Texts())
	}
	if field, ok := s.tt.AccessByRole(ui.RoleTextField, zh.SimilarFixSearch()); !ok || field.Value != query {
		t.Fatalf("restored query = %q, found = %v", field.Value, ok)
	}
	p := s.a.similar
	if p == nil || len(p.trail) != 1 || p.step().fix == nil {
		t.Fatal("the original correction form did not survive Back")
	}
	if rt.started.Load() != 1 || p.step().fix.state.loading || s.tt.HasText(zh.SimilarFixEmpty()) {
		t.Fatal("returning retried the search, left it busy or showed a false empty result")
	}

	// Retry without typing again. Only the explicit retry should reach the fixture.
	rt.setGate(false, false, nil)
	s.click(zh.SimilarFixFind())
	s.until("retry offered the requested correction", func() bool {
		return s.hasNamed(zh.SimilarFixUse(query))
	})
	got := s.ani.requests()
	count := 0
	for _, request := range got {
		if request == "search:"+query {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected one completed search for %q, requests: %q", query, got)
	}
}

func TestSimilarLinksUnbindSupersedesPendingRead(t *testing.T) {
	record := backend.Track{ID: 7, TrackerID: 1, MangaID: 11, RemoteID: "31"}
	c := &similarBindingConn{track: record}
	a, next := newQueuedSimilarApp(t, c)
	a.mangas = []*manga{{id: 11, title: "虚构藏书"}, {id: 12}}
	work := &anilist.Media{ID: 31}
	a.loadSimilarLinks()
	next()()
	if a.similarEntry(work) != a.mangas[0] {
		t.Fatal("initial binding was not indexed")
	}
	c.other = []backend.Track{{MangaID: 12, TrackerID: 1, RemoteID: "4"}}
	a.loadSimilarLinks()
	before := next()
	rev, matches := a.libraryRev, a.similarInfo.matches
	asked := a.similarInfo.links.asked
	a.enqueueTrack(11, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(record)})
	next()()
	if a.mangaTracking(11).result.changed != 1 || a.libraryRev != rev || a.similarInfo.matches != matches {
		t.Fatal("expected a successful unbind without a library or match revision")
	}
	if a.similarInfo.links.asked != asked || a.similarEntry(work) != nil {
		t.Fatal("unbind restarted the whole read or kept showing the removed binding")
	}
	before()
	if a.similarEntry(work) != nil || a.similarEntry(&anilist.Media{ID: 4}) != a.mangas[1] || a.inflight.Load() != 0 {
		t.Fatal("a late read restored the removed binding or dropped an unrelated one")
	}
}

func TestSimilarLinksPartialRemoval(t *testing.T) {
	for _, migrate := range []bool{false, true} {
		t.Run(fmt.Sprintf("migration=%v", migrate), func(t *testing.T) {
			conn := &similarBindingConn{
				track: backend.Track{TrackerID: 2, MangaID: 11, RemoteID: "31"},
				other: []backend.Track{{TrackerID: 1, MangaID: 12, RemoteID: "32"}},
			}
			a, next := newQueuedSimilarApp(t, conn)
			a.mangas = []*manga{{id: 11}, {id: 12}}
			a.loadSimilarLinks()
			next()()
			if !a.similarInfo.links.bangumi || a.similarIndex().first == nil {
				t.Fatal("missing initial bindings")
			}
			a.similar.stop()
			a.similar = nil
			if migrate {
				m := &migrationState{pair: migrationPair{from: 11, to: 13}}
				a.applyMigrationResult(m, migrationResult{added: &manga{id: 13}, removed: true}, 0, 0)
			} else {
				a.droppedFromLibrary([]int{11})
			}
			d := a.similarInfo
			if d.links.bangumi || len(d.links.of[11]) != 0 || len(d.links.of[12]) != 1 || d.library.at != nil {
				t.Fatalf("partial removal left stale library data: %+v, %+v", d.links, d.library)
			}
			if a.inflight.Load() != 0 {
				t.Fatal("closed page started a binding query")
			}
		})
	}
}

func TestSimilarLinksMigrationReplacesPendingRead(t *testing.T) {
	conn := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 11, RemoteID: "31"}}
	a, next := newQueuedSimilarApp(t, conn)
	a.mangas = []*manga{{id: 11}, {id: 12}}
	m := &migrationState{pair: migrationPair{from: 11, to: 12}}
	a.loadSimilarLinks()
	old := next()
	conn.track.MangaID = 12
	a.applyMigrationResult(m, migrationResult{tracksAttempted: true}, 0, 0)
	if a.similarInfo.links.asked != 2 {
		t.Fatal("migration copied tracks but kept the old binding query")
	}
	next()()
	old()
	if a.similarEntry(&anilist.Media{ID: 31}) != a.mangas[1] {
		t.Fatal("migration did not take precedence over the earlier read")
	}
}

func TestSimilarLinksReplaceAndEmptyLibrary(t *testing.T) {
	conn := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 12, RemoteID: "31"}}
	a, next := newQueuedSimilarApp(t, conn)
	first := &manga{id: 11, title: "虚构系列"}
	a.acceptLibrarySnapshot([]*manga{first, {id: 12, title: "旧书"}}, nil, nil, 0, 0)
	next()()
	if a.similarEntry(&anilist.Media{ID: 31}) != a.mangas[1] {
		t.Fatal("initial library entry was not indexed")
	}
	a.loadSimilarLinks()
	previous := next()
	conn.track = backend.Track{TrackerID: 1, MangaID: 13, RemoteID: "32"}
	replacement := &manga{id: 13, title: "新书"}
	a.acceptLibrarySnapshot([]*manga{{id: 11, title: first.title}, replacement}, nil, nil, 0, 0)
	current := next()
	previous()
	asked := a.similarInfo.links.asked
	a.loadSimilarLinks()
	if a.similarInfo.links.asked != asked || a.mangas[0] != first || a.similarEntry(&anilist.Media{ID: 31}) != nil {
		t.Fatal("a stale callback displaced the pending replacement")
	}
	current()
	if a.similarEntry(&anilist.Media{ID: 32}) != replacement {
		t.Fatal("same-size replacement did not update bindings")
	}

	conn.track = backend.Track{TrackerID: 2, MangaID: 13, RemoteID: "33"}
	a.loadSimilarLinks()
	next()()
	if !a.similarInfo.links.bangumi || a.similarIndex().first != first {
		t.Fatal("expected a cached Bangumi binding and library index")
	}
	a.loadSimilarLinks()
	late := next()
	a.acceptLibrarySnapshot(nil, nil, nil, 0, 0)
	late()
	d := a.similarInfo
	if d.links.of != nil || d.links.bangumi || d.library.first != nil || d.library.at != nil || d.library.bound != nil {
		t.Fatal("empty library retained old bindings or index")
	}
}

func TestSimilarLinksSnapshotReusesMatchingRead(t *testing.T) {
	t.Run("page read", func(t *testing.T) {
		conn := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 12, RemoteID: "31"}}
		a, next := newQueuedSimilarApp(t, conn)
		a.mangas = []*manga{{id: 11, title: "虚构系列"}, {id: 12, title: "旧书"}}
		a.loadSimilarLinks()
		req := a.similar.linkRequest
		asked := a.similarInfo.links.asked
		first := next()

		// A library reload with the same IDs must reuse the in-flight read while refreshing the title index.
		a.acceptLibrarySnapshot([]*manga{{id: 11, title: "虚构系列"}, {id: 12, title: "改名书"}}, nil, nil, 0, 0)
		if a.similarInfo.links.asked != asked || a.similar.linkRequest != req {
			t.Fatalf("same-ID snapshot canceled and restarted TracksOf: asked=%d want %d", a.similarInfo.links.asked, asked)
		}
		if a.similarEntry(&anilist.Media{ID: 99, Native: "改名书"}) != a.mangas[1] {
			t.Fatal("same-ID snapshot did not refresh the in-memory title index")
		}

		// Reordering the same membership does not alter a binding keyed by ID.
		a.acceptLibrarySnapshot([]*manga{{id: 12, title: "改名书"}, {id: 11, title: "虚构系列"}}, nil, nil, 0, 0)
		// Callers such as showLibrarySnap and migration bump libraryRev after acceptLibrarySnapshot.
		a.libraryRev++
		a.loadSimilarLinks()
		if a.similarInfo.links.asked != asked || a.similar.linkRequest != req {
			t.Fatalf("post-snapshot libraryRev increment canceled and restarted TracksOf: asked=%d want %d", a.similarInfo.links.asked, asked)
		}

		first()
		if a.similar.linkRequest != nil || a.similarEntry(&anilist.Media{ID: 31}) != a.mangas[0] {
			t.Fatal("reused read did not apply bindings on completion")
		}
	})

	t.Run("work confirmation", func(t *testing.T) {
		c := &similarWorkConn{workTrackFake: newWorkTrackFake(nil, nil), members: []int{11, 12}}
		c.bind("101", 0, 11, 12)
		c.after = []backend.Track{{MangaID: 12, TrackerID: 5, RemoteID: "101"}}
		a, next := newQueuedSimilarApp(t, c)
		a.similar.stop()
		a.similar = nil
		a.mangas = []*manga{{id: 11, title: "甲"}, {id: 12, title: "乙"}}
		a.setSimilarMatch(11, similarMatch{id: 101, sure: true, bound: true})
		a.enqueueTrack(11, trackCommand{kind: trackUnbind, trackTarget: targetOfTrack(c.tracks[0].Track)})
		next()()
		req := a.similarInfo.workRequest
		asked := a.similarInfo.links.asked
		confirm := next()

		a.acceptLibrarySnapshot([]*manga{{id: 11, title: "甲"}, {id: 12, title: "乙"}}, nil, nil, 0, 0)
		a.libraryRev++
		a.loadSimilarLinks()
		if a.similarInfo.links.asked != asked || a.similarInfo.workRequest != req {
			t.Fatalf("same-ID snapshot canceled and restarted work confirmation: asked=%d want %d", a.similarInfo.links.asked, asked)
		}
		confirm()
		if a.similarInfo.workRequest != nil || a.similarInfo.recheckWork || a.similarInfo.matched[11].id != 0 {
			t.Fatalf("reused work confirmation did not finish cleanly: %+v", a.similarInfo.matched)
		}
	})
}

func TestSimilarLinksCheckIDsAtDispatchAndApply(t *testing.T) {
	conn := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 12, RemoteID: "31"}}
	a, next := newQueuedSimilarApp(t, conn)
	a.mangas = []*manga{{id: 11}, {id: 12}}
	a.loadSimilarLinks()
	old := next()
	// Keep the revision, length and first entry unchanged to isolate the ID check.
	a.mangas[1] = &manga{id: 13}
	conn.track.MangaID = 13
	a.loadSimilarLinks()
	if a.similarInfo.links.asked != 2 {
		t.Fatal("different manga IDs shared a read")
	}
	current := next()
	a.mangas[1] = &manga{id: 14}
	current()
	old()
	if len(a.similarInfo.links.of) != 0 || a.similarInfo.links.version != 0 {
		t.Fatal("a read for different manga IDs updated the current library")
	}
}

func TestSimilarLinksStopBeforeApply(t *testing.T) {
	conn := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 11, RemoteID: "31"}}
	a, next := newQueuedSimilarApp(t, conn)
	a.mangas = []*manga{{id: 11, title: "虚构藏书"}}
	a.loadSimilarLinks()
	previous := next()
	old := a.similar
	old.stop()
	if old.linkRequest != nil {
		t.Fatal("closed page retained its request")
	}
	ctx, cancel := context.WithCancel(a.sessionCtx)
	a.similar = &similarPage{ctx: ctx, cancel: cancel}
	t.Cleanup(a.similar.stop)
	conn.track.RemoteID = "32"
	a.loadSimilarLinks()
	current := next()
	previous()
	if a.similar.linkRequest == nil || a.similarEntry(&anilist.Media{ID: 31}) != nil {
		t.Fatal("closed page updated the new page")
	}
	current()
	if a.similar.linkRequest != nil || a.similarEntry(&anilist.Media{ID: 32}) != a.mangas[0] {
		t.Fatal("new page did not complete its own request")
	}
	a.similar.stop()
	a.similar = nil
	a.droppedFromLibrary([]int{11})
	if a.similarInfo.links.of != nil || a.similarInfo.library.first != nil {
		t.Fatal("removing the last book with the page closed retained the library")
	}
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
}

func newGatedTracksConn(base backend.Conn) *gatedTracksConn {
	return &gatedTracksConn{
		Conn: base,
		gate: make(chan struct{}),
	}
}

func (c *gatedTracksConn) setGate(ch chan struct{}, err error) {
	c.mu.Lock()
	c.gate = ch
	c.fail = err
	c.mu.Unlock()
}

func (c *gatedTracksConn) TracksOf(ctx context.Context, mangaIDs []int) ([]backend.Track, error) {
	c.mu.Lock()
	gate, fail := c.gate, c.fail
	c.mu.Unlock()
	c.started.Add(1)
	cur := c.inFlight.Add(1)
	for {
		peak := c.peakInFlight.Load()
		if cur <= peak || c.peakInFlight.CompareAndSwap(peak, cur) {
			break
		}
	}
	defer c.inFlight.Add(-1)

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
	// Let startup finish before counting requests from the six opens.
	s.until("marks loaded", func() bool { return !s.a.nsfwPending() })
	s.settle()
	s.drain("initial library updates", func() bool { return s.a.inflight.Load() == 0 })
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

	// 1. Rapidly re-enter openSimilar 6 times on the same detail while TracksOf is in-flight.
	revBefore := s.a.libraryRev
	askedBefore := s.a.similarStore().links.asked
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
	if got := s.a.similarStore().links.asked - askedBefore; got != 1 {
		t.Fatalf("six opens dispatched %d binding reads, want 1 (library revision %d to %d)", got, revBefore, s.a.libraryRev)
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
		fresh := append(slices.Clone(s.a.mangas), &manga{id: 9999, title: "新入库作品"})
		s.a.acceptLibrarySnapshot(fresh, s.a.categories, nil, 0, 0)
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
		return gated.inFlight.Load() == 0 && s.a.similarStore().links.asked == askedBeforeErr+1 && s.a.similar.linkRequest == nil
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

	// 1. Only the latest search stays active after cancellation settles.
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
			s.until("prior fix search canceled", func() bool {
				return rt.canceled.Load() == int64(i) && rt.inFlight.Load() == 1
			})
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

func TestSimilarInvalidatedPageDropsRowsAndFix(t *testing.T) {
	s := newSimilarHarness(t, 1280, 1100)
	s.a.cfg.SimilarHidden = []int64{2, 4, 5, 6, 7, 8, 9, 10, 11}
	s.open()
	p := s.a.similar
	act(func() {
		p.step().fix = &similarFix{state: loadState{loaded: true}, hits: []anilist.Media{{ID: 88, Native: "候选作品"}}}
	})()
	s.settle()
	if !s.hasNamed(zh.SimilarFixUse("候选作品")) || !s.tt.HasText(zh.SimilarShowHidden()) {
		t.Fatal("expected the correction and footer to be mounted")
	}

	// Invalidate the owners while the old view is still mounted.
	act(func() {
		p.stop()
		s.a.similarInfo.covers.stop()
		s.a.similar, s.a.similarInfo = nil, nil
	})()
	s.settle()
	if s.a.similarInfo != nil {
		t.Error("the retired view recreated the session store")
	}
	if s.hasNamed(zh.SimilarFixUse("候选作品")) || s.tt.HasText(zh.SimilarFixFind()) || s.tt.HasText(zh.SimilarShowHidden()) {
		t.Error("the invalidated list still offered correction or restore actions")
	}
}

func TestSimilarCoverArrivalUsesPostCover(t *testing.T) {
	setForTest(t, &downloadsPoll, time.Hour)
	setForTest(t, &downloadsIdlePoll, time.Hour)
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	s.until("initial inflight settled", func() bool { return s.a.inflight.Load() == 0 })

	// Evict one visible bitmap without retiring the mounted cover views.
	d := s.a.similarStore()
	tc := &d.covers.trackCovers
	visible := d.results[1].Recommendations[1].Cover
	if c := tc.byURL[visible]; c == nil || c.image == nil {
		t.Fatal("expected the visible recommendation to have a cover")
	}
	hold := make(chan struct{})
	s.hold.Store(&hold)
	tc.deleteEntry(visible)
	touchCovers()
	s.tt.Frame()
	s.tt.Frame()
	contentBefore := contentEpoch.Peek()
	epochBefore := epoch.Peek()
	pending := tc.byURL[visible]
	close(hold)
	if pending == nil || pending.image != nil || s.a.inflight.Load() == 0 {
		t.Fatal("the mounted thumbnail did not request its missing bitmap")
	}
	s.until("visible cover landed", func() bool {
		return s.a.inflight.Load() == 0 && tc.byURL[visible] == pending && pending.image != nil
	})
	s.tt.Frame()

	if epoch.Peek() <= epochBefore {
		t.Fatalf("expected cover arrival to advance epoch (before=%d after=%d)", epochBefore, epoch.Peek())
	}
	if contentEpoch.Peek() != contentBefore {
		t.Fatalf("expected cover arrival to use postCover without advancing contentEpoch (before=%d after=%d)", contentBefore, contentEpoch.Peek())
	}

	// Session switch (gen change) while a public cover is in flight must drop the stale bitmap and still decrement inflight.
	hold2 := make(chan struct{})
	s.hold.Store(&hold2)
	url := s.ani.covers + "/9999"
	s.a.wantPublicCover(tc, url, similarCoverPx)
	s.a.gen++
	close(hold2)
	s.until("stale cover settled", func() bool { return s.a.inflight.Load() == 0 })
	if c := tc.byURL[url]; c != nil && c.image != nil {
		t.Fatal("stale cover from previous generation should not be applied")
	}
}

func TestSimilarChineseTitlesCacheInvalidatesOnSubject(t *testing.T) {
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	d := s.a.similarStore()
	media := &anilist.Media{
		ID:       7777,
		Native:   "架空の標題",
		Synonyms: []string{"繁體虛構標題", "简体虚构标题"},
	}
	got := d.chineseTitles(media)
	if len(got) != 2 || got[0] != "简体虚构标题" || got[1] != "繁體虛構標題" {
		t.Fatalf("unexpected chineseTitles: %v", got)
	}
	if allocs := testing.AllocsPerRun(20, func() { _ = d.chineseTitles(media) }); allocs != 0 {
		t.Fatalf("expected 0 allocs on cached chineseTitles hit, got %v", allocs)
	}

	// Updating Bangumi subject must invalidate the cache so the new Chinese title takes precedence.
	d.setSubject(s.a.similar, media.ID, similarSubject{name: "虚构译名", ids: []int64{8888}})
	got = d.chineseTitles(media)
	if len(got) == 0 || got[0] != "虚构译名" {
		t.Fatalf("expected chineseTitles cache to invalidate after setSubject, got %v", got)
	}

	// Also verify a live tile updates its displayed title after setSubject + touch().
	act(func() {
		d.setSubject(s.a.similar, 3, similarSubject{name: "灯塔守的新译名", ids: []int64{300}})
	})()
	s.settle()
	if !s.tt.HasText("灯塔守的新译名") {
		t.Fatal("expected Similar page to display updated Bangumi Chinese title after setSubject")
	}
}

func TestSimilarChineseTitlesAcrossFixAndHunt(t *testing.T) {
	s := newSimilarHarness(t, 1280, 900)
	s.open()
	p := s.a.similar
	d := s.a.similarStore()
	work := &d.results[1].Recommendations[1]
	choice := *work
	choice.Synonyms = []string{"守灯人的信"}
	act(func() {
		p.step().fix = &similarFix{state: loadState{loaded: true}, hits: []anilist.Media{choice}}
	})()
	s.settle()
	if !s.hasNamed(zh.SimilarFixUse("守灯人的信")) || !s.tt.HasText("灯塔守的信") {
		t.Errorf("the correction and the recommendation shared a stale translation: %q", s.tt.Texts())
	}
	act(func() {
		// Let the correction be the last lookup before searching for the recommendation.
		d.similarKeys(&choice)
		s.a.startSimilarHunt(p, work, "", false)
	})()
	s.until("source queries", func() bool {
		h := p.hunts[work.ID]
		return h.srcState.loaded && h.count().waiting == 0
	})
	if keys := p.hunts[work.ID].keys; !slices.Contains(keys, titleKey("灯塔守的信")) || slices.Contains(keys, titleKey("守灯人的信")) {
		t.Errorf("the source matcher used the correction's aliases: %q", keys)
	}
	if queries := s.conn.searches(); !slices.Contains(queries, "1:灯塔守的信") || slices.Contains(queries, "1:守灯人的信") {
		t.Errorf("the source search used the correction's title: %q", queries)
	}
	if got := s.a.similarTitle("zh-Hans", &choice); got != "守灯人的信" {
		t.Fatalf("the recommendation overrode the correction: %q", got)
	}
	choice.Native = choice.Synonyms[0]
	if got := d.chineseTitles(&choice); len(got) != 0 {
		t.Errorf("the native title is not a translation: %q", got)
	}

	// A late Bangumi match updates the mounted correction as well as the recommendation.
	act(func() {
		d.setSubject(p, work.ID, similarSubject{name: "灯塔来信", ids: []int64{300}})
	})()
	s.settle()
	if !s.hasNamed(zh.SimilarFixUse("灯塔来信")) || s.hasNamed(zh.SimilarFixUse("守灯人的信")) {
		t.Error("the correction kept its old title after the Bangumi match")
	}
}

func TestSimilarKeysFollowResponseTitles(t *testing.T) {
	lib := &manga{id: 1, title: "守灯人的信"}
	a := &app{cfg: &config{}, mangas: []*manga{lib}, anilistClient: offlineAniList(t)}
	d := a.similarStore()
	work := anilist.Media{ID: 42, Native: "灯台守の手紙", Synonyms: []string{"灯塔守的信"}}
	choice := work
	choice.Synonyms = []string{lib.title}
	if a.similarEntry(&work) != nil || a.similarEntry(&choice) != lib || a.similarEntry(&work) != nil {
		t.Fatal("the correction and recommendation shared one set of library matches")
	}
	d.similarKeys(&choice)
	choice.Synonyms[0] = "灯塔来信"
	if a.similarEntry(&choice) != nil || !slices.Contains(d.similarKeys(&choice), titleKey("灯塔来信")) {
		t.Fatal("the normalized titles did not follow an in-place synonym change")
	}
	for _, change := range []func(*anilist.Media){
		func(m *anilist.Media) { m.Native = lib.title },
		func(m *anilist.Media) { m.English = lib.title },
		func(m *anilist.Media) { m.Romaji = lib.title },
	} {
		updated := work
		change(&updated)
		if a.similarEntry(&work) != nil || a.similarEntry(&updated) != lib {
			t.Fatalf("missed a changed title in %q", updated.Titles())
		}
	}
	if len(d.keys) != 1 || len(d.keysLRU.order) != 1 {
		t.Fatal("responses for the same work consumed extra cache slots")
	}
}

func TestSimilarChineseTitlesBounded(t *testing.T) {
	d := &similarData{}
	work := &anilist.Media{ID: 1, Synonyms: []string{"灯塔守的信"}}
	d.chineseTitles(work)
	work.Synonyms[0] = "守灯人的信"
	if got := d.chineseTitles(work); !slices.Equal(got, work.Synonyms) {
		t.Fatalf("a changed synonym reused the earlier translation: %q", got)
	}
	for id := int64(2); id <= similarMaxKeys+1; id++ {
		d.chineseTitles(work)
		d.chineseTitles(&anilist.Media{ID: id, Synonyms: []string{"候选译名"}})
	}
	if len(d.zhTitlesLRU.order) != similarMaxKeys || len(d.zhTitles) != similarMaxKeys || d.zhTitles[work.ID] == nil || d.zhTitles[2] != nil {
		t.Fatal("the translation cache failed to bound entries while keeping the active work")
	}
}

func TestSimilarSelectionSwitchKeepsListRows(t *testing.T) {
	setForTest(t, &downloadsPoll, time.Hour)
	setForTest(t, &downloadsIdlePoll, time.Hour)
	s := newSimilarHarness(t, 1280, 800)
	s.open()
	step := s.a.similar.step()
	before := len(s.tt.Remakes())
	act(func() { step.sel = 4 })()
	s.tt.Frame()
	if !s.tt.HasText("Strangers share one bench.") {
		t.Fatal("expected preview to switch to selected work 4")
	}
	// Only the preview pane (similarBar) should remake; the list rows, filters, foot, and tiles must stay mounted.
	remadePreview := 0
	for _, r := range s.tt.Remakes()[before:] {
		if !r.Remade() {
			continue
		}
		if strings.Contains(r.At, "similarview.go") {
			remadePreview++
		}
	}
	if remadePreview > 1 {
		t.Fatalf("expected at most 1 remake in similarview.go (preview switch), got %d", remadePreview)
	}
}

func TestSimilarBlurStaysBlurredDuringResetSession(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reveal bool
	}{{"blurred", false}, {"revealed", true}} {
		t.Run(tc.name, func(t *testing.T) {
			resetEpoch()
			t.Cleanup(resetEpoch)
			a := newApp(&config{NSFWHide: "off", NSFWBlur: "on"}, nil, nil)
			t.Cleanup(a.stopSession)
			a.anilistClient = offlineAniList(t)
			adult := &anilist.Media{ID: 9001, Cover: "fixture", Adult: true}
			data := a.similarStore()
			var blur *ui.Animated
			// A detail thumbnail can remain mounted without a Similar page.
			tt := ui.NewTester(func() {
				a.similarCover(adult, 90, 120, 0)
				blur = a.similarBlur(adult)
			}, 90, 120)
			t.Cleanup(tt.Close)
			tt.Frame()
			empty := bytes.Clone(tt.Image().Pix)
			data.covers.byURL = map[string]*trackCover{adult.Cover: {image: splitColorBitmap(90, 120)}}
			touchCovers()
			tt.Frame()
			tt.Advance(time.Second)
			if bytes.Equal(tt.Image().Pix, empty) || blur.Peek() != 1 {
				t.Fatal("the adult thumbnail did not arrive blurred")
			}
			if tc.reveal {
				act(func() { a.nsfwRevealed = true })()
				tt.Advance(time.Second)
				if blur.Peek() != 0 {
					t.Fatal("the active session could not reveal the cover")
				}
			}

			act(a.resetSession)()
			tt.Frame()
			if !bytes.Equal(tt.Image().Pix, empty) || blur.Peek() != 1 {
				t.Error("the old thumbnail was exposed on the first frame after reset")
			}
			tt.Advance(time.Second)
			if blur.Peek() != 1 || a.similarInfo != nil {
				t.Fatal("the retired view lost its blur or recreated the store")
			}
			act(func() {
				a.similarStore()
				a.nsfwRevealed = true
			})()
			tt.Advance(time.Second)
			if !bytes.Equal(tt.Image().Pix, empty) || blur.Peek() != 1 {
				t.Fatal("a reveal in the next session reached the previous thumbnail")
			}
			checkReactiveInvariants(t, tt)
		})
	}
}

type similarMigrationConn struct {
	*benchMigrationConn
	reads atomic.Int32
}

func (c *similarMigrationConn) Migrate(ctx context.Context, from, to int, opts backend.MigrateOptions, step func(backend.MigrateStep)) (backend.MigrateResult, error) {
	r, err := c.benchMigrationConn.Migrate(ctx, from, to, opts, step)
	r.TracksAttempted = err == nil && !opts.KeepOld // Also exercise a plain copy with no tracking writes.
	return r, err
}

func (c *similarMigrationConn) Trackers(context.Context) ([]backend.Tracker, error) {
	c.reads.Add(1)
	return []backend.Tracker{{ID: 1, Name: "AniList"}}, nil
}

func (c *similarMigrationConn) TracksOf(_ context.Context, ids []int) ([]backend.Track, error) {
	if !slices.Contains(ids, 100001) {
		return nil, errors.New("expected the migrated library")
	}
	return []backend.Track{{TrackerID: 1, MangaID: 100001, RemoteID: "3"}}, nil
}

func TestSimilarLinksBatchMigration(t *testing.T) {
	t.Run("open while migrating in background", func(t *testing.T) {
		c := &similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 11, RemoteID: "31"}}
		a, next := newQueuedSimilarApp(t, c)
		a.mangas = []*manga{{id: 11, source: "protected", title: "虚构馆藏"}}
		a.cfg.NSFWHide, a.marks.noUser = "on", true
		a.marks.adult = map[string]bool{"protected": true}
		a.batchMig = &batchMigration{phase: batchRunning, open: true, cancel: func() {}}
		a.closeBatchMigration()
		a.section = sectionSimilar
		a.loadSimilarLinks()
		if a.inflight.Load() != 1 {
			t.Fatal("opening recommendations waited for the whole batch")
		}
		next()()
		media := &anilist.Media{ID: 31, Native: "另一个标题"}
		if lib := a.similarEntry(media); lib != a.mangas[0] || !a.similarConcealed(media, lib) {
			t.Fatal("recommendation identified only by its binding was not concealed")
		}
	})
	for _, mode := range []string{"success", "reload failed", "stopped", "partial", "plain copy"} {
		t.Run(mode, func(t *testing.T) {
			e := newBatchPerfEnv(20, 200, 0)
			defer e.close()
			c := &similarMigrationConn{benchMigrationConn: e.conn}
			e.a.conn = c
			e.a.setSimilarMatch(100001, similarMatch{id: 1})
			switch mode {
			case "reload failed":
				c.failLibrary = errors.New("offline")
			case "stopped":
				c.onMigrate = func(from, to int) { e.b.stop.Store(true) }
			case "plain copy":
				e.b.removeOld = false
				ctx, cancel := context.WithCancel(e.a.sessionCtx)
				defer cancel()
				e.a.similar = &similarPage{ctx: ctx, cancel: cancel}
			case "partial":
				c.failMigrate[5] = errors.New("write failed")
			}
			e.a.startBatch()
			if !e.runUntil(func() bool { return e.b.phase == batchDone && e.a.inflight.Load() == 0 }, 10*time.Second) {
				t.Fatal("batch did not finish")
			}
			want := int64(20)
			if mode == "stopped" {
				want = 1
			}
			if c.migrateRPCs.Load() != want || (e.a.mangaByID(1) != nil) != (mode == "plain copy") {
				t.Fatal("unexpected migration outcome")
			}
			d := e.a.similarInfo
			if c.reads.Load() != 1 || d.links.asked != 1 || d.recheckWork || d.matched[100001].id != 0 ||
				e.a.similarEntry(&anilist.Media{ID: 3}) != e.a.mangaByID(100001) || e.a.mangaByID(100001) == nil {
				t.Fatalf("batch made %d reads (%d started), pending=%t, match=%d", c.reads.Load(), d.links.asked, d.recheckWork, d.matched[100001].id)
			}
		})
	}
}

type similarFailingLibrary struct{ *similarBindingConn }

func (*similarFailingLibrary) Library(context.Context) (backend.Library, error) {
	return backend.Library{}, errors.New("library unavailable")
}

func TestSimilarWorkLocalRegroup(t *testing.T) {
	for _, mode := range []string{"join", "undo", "reload failed", "reload superseded"} {
		t.Run(mode, func(t *testing.T) {
			c := &similarFailingLibrary{&similarBindingConn{track: backend.Track{TrackerID: 1, MangaID: 11, RemoteID: "3"}}}
			a, next := newQueuedSimilarApp(t, c)
			a.mangas = []*manga{{id: 11}, {id: 12}}
			a.setSimilarMatch(11, similarMatch{id: 1})
			w := backend.Work{ID: 1, PrimaryMangaID: 11, MangaIDs: []int{11, 12}}
			joined := backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{Work: w, Manga: backend.Manga{ID: 11}}}}
			if mode == "undo" {
				a.acceptShelfWorks(joined)
				a.droppedFromLibrary([]int{12})
				joined = backend.WorkLibrary{}
			}
			a.reloadPersonalMembership()
			if got := a.similarInfo.links.asked; got != 0 {
				t.Errorf("issued %d reads before the library reload", got)
			}
			if mode == "reload failed" || mode == "reload superseded" {
				a.loadLibrary()
				if mode == "reload superseded" {
					if !a.startLibraryWrite() {
						t.Fatal("could not interrupt the library refresh")
					}
					next()()
					a.endLibraryWrite()
				}
			} else {
				a.acceptShelfWorks(joined)
				a.acceptLibrarySnapshot(a.mangas, nil, nil, 0, 0)
			}
			for a.inflight.Load() > 0 {
				next()()
			}
			if d := a.similarInfo; d.links.asked != 1 || d.recheckWork || d.matched[11].id != 0 || a.similarEntry(&anilist.Media{ID: 3}) != a.mangas[0] {
				t.Fatalf("regrouping made %d reads, pending=%t, match=%d", d.links.asked, d.recheckWork, d.matched[11].id)
			}
		})
	}
}
