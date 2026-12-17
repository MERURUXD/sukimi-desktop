package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"

	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
	"github.com/egoist/mygo/ui"
)

// routePages 是每话的虚构页数。
const routePages = 3

// servePages 替真 Shiki 给页：它没装图源插件，取不到页。每话 routePages 页，页图按章节换颜色。
func servePages(w http.ResponseWriter, r *http.Request) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/chapters/")
	if !ok || r.Method != http.MethodGet {
		return false
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[1] != "pages" {
		return false
	}
	ch, err := strconv.Atoi(parts[0])
	if err != nil {
		return false
	}
	if len(parts) == 2 {
		var items []string
		for n := range routePages {
			items = append(items, fmt.Sprintf(`{"index":%d,"url":"/api/v1/chapters/%d/pages/%d"}`, n, ch, n))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[" + strings.Join(items, ",") + "]"))
		return true
	}
	n, _ := strconv.Atoi(parts[2])
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(fakePage(ch, n))
	return true
}

// serveSourcesAvailable 把备份带来的图源都报成装着插件的：给了页就当它们读得了，同真服务端装了插件时。
func serveSourcesAvailable(w http.ResponseWriter, r *http.Request, inner http.Handler) {
	rec := httptest.NewRecorder()
	inner.ServeHTTP(rec, r)
	var srcs []api.Source
	if err := json.Unmarshal(rec.Body.Bytes(), &srcs); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	for i := range srcs {
		srcs[i].Available = true
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(srcs)
}

var fakePages sync.Map

// fakePage 是一页虚构的图：竖版，按章节取色、按页号深浅。
func fakePage(ch, n int) []byte {
	key := [2]int{ch, n}
	if b, ok := fakePages.Load(key); ok {
		return b.([]byte)
	}
	const w, h = 300, 430
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	base := color.RGBA{uint8(120 + ch*37%120), uint8(110 + ch*53%110), uint8(130 + ch*71%100), 255}
	for y := range h {
		shade := 1 - 0.25*float64(y)/h - 0.08*float64(n)
		for x := range w {
			c := base
			c.R, c.G, c.B = uint8(float64(c.R)*shade), uint8(float64(c.G)*shade), uint8(float64(c.B)*shade)
			if (x/24+y/24)%2 == 0 {
				c.R, c.G, c.B = c.R-c.R/12, c.G-c.G/12, c.B-c.B/12
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	fakePages.Store(key, buf.Bytes())
	return buf.Bytes()
}

// readAt 从统一视图的作品打开第 k 个来源里名为 name 的一话。
func (u *unifiedHarness) readAt(k int, name string) {
	u.t.Helper()
	md := u.a.detail.member(u.ids[k])
	i := slices.IndexFunc(md.chapters, func(c chapter) bool { return c.name == name })
	if i < 0 {
		u.t.Fatalf("第 %d 个来源没有 %s", k, name)
	}
	act(func() { u.a.openChapter(md, i, "") })()
	u.until("打开 "+name, func() bool { return u.reading(k, name, 1) })
}

// reading 说阅读器正停在第 k 个来源的 name 这一话第 page 页（从 1 起），页表已经载入。
func (u *unifiedHarness) reading(k int, name string, page int) bool {
	r := u.a.reader
	if r == nil || len(r.pages) == 0 || u.a.screen != screenReader {
		return false
	}
	s, p := r.here(), r.pages[r.index]
	return s.d.m.id == u.ids[k] && s.chapter().name == name && p.num+1 == page && len(r.fetching) == 0
}

// readThrough 从当前这一话第 1 页往后翻过末页。
func (u *unifiedHarness) readThrough() {
	for range routePages {
		u.tt.Key(0, ui.KeyPageDown)
		u.tt.Frame()
	}
}

func (u *unifiedHarness) state(k int, name string) (read bool, lastPage int, readAt bool) {
	u.t.Helper()
	d, err := u.s.Admin().Manga(u.t.Context(), int64(u.ids[k]))
	if err != nil {
		u.t.Fatal(err)
	}
	for _, ch := range d.Chapters {
		if ch.Name == name {
			return ch.State.Read, ch.State.LastPage, ch.State.LastReadAt != nil
		}
	}
	u.t.Fatalf("来源 %d 没有 %s", k, name)
	return
}

func (u *unifiedHarness) flushed() bool { return !u.a.progress().Pending() }

func routeHarness(t *testing.T, srcs ...unifiedSource) *unifiedHarness {
	t.Helper()
	u := newUnifiedHarness(t, unifiedBook(srcs...))
	u.pages.Store(true)
	u.a.cfg.Reading = "ltr"
	return u
}

var (
	bamboo = func(chapters ...string) unifiedSource {
		return unifiedSource{source: "竹林书屋", title: "潮汐", chapters: chapters}
	}
	paper = func(chapters ...string) unifiedSource {
		return unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: chapters}
	}
)

// A 有 1–10 话、B 有 1–30 话：读完 A 的第 10 话接着读 B 的第 11 话，顶栏说换到了 B；
// 往回走的是路径，回到 A 的第 10 话而不是 B 的；进度只写真读了的那一版。
func TestReaderRouteSwitchesSourceWithNotice(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	u.readAt(0, "第10话")
	if !u.tt.HasText(zh.ReaderRouteMenu()) {
		t.Fatal("多来源作品的顶栏应有纠错菜单按钮")
	}
	u.readThrough()
	u.until("换到 B 的第 11 话", func() bool { return u.reading(1, "第 11 话", 1) })
	u.until("顶栏说换到了 B", func() bool { return u.tt.HasText(zh.ReaderRouteSwitched("纸上书店")) })

	u.tt.Key(0, ui.KeyPageDown)
	u.until("往后翻一页，写下 B 的第 11 话读到第 2 页", func() bool {
		_, last, _ := u.state(1, "第 11 话")
		return u.flushed() && last == 1
	})
	if read, _, _ := u.state(0, "第10话"); !read {
		t.Error("读完的 A 第 10 话应标为已读")
	}
	if read, last, at := u.state(1, "第 10 话"); read || last != 0 || at {
		t.Errorf("没读的 B 第 10 话被写了进度：已读 %v，第 %d 页，有阅读时间 %v", read, last, at)
	}

	u.click(zh.ReaderPreviousChapter())
	u.until("上一话沿路径回到 A 的第 10 话", func() bool { return u.reading(0, "第10话", 1) })
	u.click(zh.ReaderNextChapter())
	u.until("下一话又是 B 的第 11 话", func() bool { return u.reading(1, "第 11 话", 2) })
}

// A 缺第 11 话：边界可靠，从 B 补上，补完回到 A。
func TestReaderRouteFillsGapThenReturns(t *testing.T) {
	a := append(numbered("第%d话", 1, 10), numbered("第%d话", 12, 15)...)
	u := routeHarness(t, bamboo(a...), paper(numbered("第 %d 话", 1, 30)...))
	u.readAt(0, "第10话")
	u.readThrough()
	u.until("从 B 补第 11 话", func() bool {
		return u.reading(1, "第 11 话", 1) && u.tt.HasText(zh.ReaderRouteFilled("纸上书店"))
	})
	u.readThrough()
	u.until("补完回到 A 的第 12 话", func() bool {
		return u.reading(0, "第12话", 1) && u.tt.HasText(zh.ReaderRouteReturned("竹林书屋"))
	})
}

// 整话对上另一来源的上 / 下篇是冲突区：读完 A 的第 27 话停下来，列出 B 的上下篇与第 28 话，选了照读。
func TestReaderRouteConflictAsks(t *testing.T) {
	parts := append(numbered("第%d话", 1, 26), "第27话上", "第27话下")
	parts = append(parts, numbered("第%d话", 28, 30)...)
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 30)...), unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: parts})
	u.readAt(0, "第27话")
	u.readThrough()
	u.until("停下来问", func() bool {
		return u.tt.HasText(zh.ReaderRouteAskTitle()) && u.tt.HasText(zh.ReaderRouteAskConflict())
	})
	for _, row := range []string{"第27话上 · 灯塔文库", "第27话下 · 灯塔文库", "第28话 · 竹林书屋"} {
		if !u.tt.HasText(row) {
			if _, ok := u.tt.Find(row); !ok {
				t.Fatalf("候选里没有 %s：%q", row, u.tt.Texts())
			}
		}
	}
	if !u.reading(0, "第27话", routePages) {
		t.Fatal("问的时候不该换话")
	}
	u.click("第28话 · 竹林书屋")
	u.until("选了第 28 话", func() bool { return u.reading(0, "第28话", 1) && u.a.reader.ask == nil })
}

// 别的来源独有的番外只提示、不自动进入；点「查看」再选才读。
func TestReaderRouteSpecialElsewhereIsOnlyAHint(t *testing.T) {
	u := routeHarness(t, bamboo("第1话", "第2话", "第3话"), paper("第 1 话", "第 2 话", "番外 夏日祭", "第 3 话"))
	u.readAt(0, "第2话")
	u.readThrough()
	u.until("接着读 A 的第 3 话，提示其他来源有番外", func() bool {
		return u.reading(0, "第3话", 1) && u.tt.HasText(zh.ReaderRouteExtras())
	})
	if u.tt.HasText(zh.ReaderRouteSwitched("纸上书店")) {
		t.Fatal("没换来源，不该说换到了 B")
	}
	u.click(zh.ReaderRouteExtrasOpen())
	u.until("列出番外", func() bool {
		return u.tt.HasText(zh.ReaderRouteExtrasTitle()) && u.tt.HasText(zh.ReaderRouteExtrasNote())
	})
	u.click("番外 夏日祭 · 纸上书店")
	u.until("读番外", func() bool { return u.reading(1, "番外 夏日祭", 1) })
	// 番外排在第 3 话前面：刚进第 3 话就回头看番外，第 3 话不算读完，看完番外接着读它
	u.until("写完", u.flushed)
	if read, last, _ := u.state(0, "第3话"); read || last != 0 {
		t.Errorf("回头看番外时 A 的第 3 话被记成读完：已读 %v，第 %d 页", read, last)
	}
	u.readThrough()
	u.until("看完番外接着读 A 的第 3 话", func() bool { return u.reading(0, "第3话", 1) })
}

// 纠错：换这一话的版本（从那一版的进度起），回到换来源之前，内容重复时跳过（不标已读、不写进度）。
func TestReaderRouteCorrections(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	openMenu := func() {
		u.t.Helper()
		u.tt.Advance(time.Second)
		u.click(zh.ReaderRouteMenu())
		u.until("纠错菜单", func() bool { return u.tt.HasText(zh.ReaderRoutePick()) })
	}

	u.readAt(0, "第5话")
	openMenu()
	u.click(zh.ReaderRouteSwitchVersion())
	u.until("列出另一个版本", func() bool { return u.tt.HasText(zh.ReaderRouteVersionsNote()) })
	u.click("第 5 话 · 纸上书店")
	u.until("换成 B 的第 5 话", func() bool { return u.reading(1, "第 5 话", 1) })
	u.click(zh.ReaderNextChapter())
	u.until("换版本后沿 B 读", func() bool { return u.reading(1, "第 6 话", 1) })

	u.readAt(0, "第10话")
	u.readThrough()
	u.until("换到 B 的第 11 话", func() bool { return u.reading(1, "第 11 话", 1) })
	openMenu()
	u.click(zh.ReaderRouteBack())
	u.until("回到换来源之前的 A 第 10 话", func() bool { return u.reading(0, "第10话", 1) })

	u.click(zh.ReaderNextChapter())
	u.until("又到 B 的第 11 话", func() bool { return u.reading(1, "第 11 话", 1) })
	openMenu()
	u.click(zh.ReaderRouteSkip())
	u.until("跳过 B 的第 11 话，读第 12 话", func() bool { return u.reading(1, "第 12 话", 1) })
	u.until("写完", u.flushed)
	if read, last, at := u.state(1, "第 11 话"); read || last != 0 || at {
		t.Errorf("跳过的那一话被写了进度：已读 %v，第 %d 页，有阅读时间 %v", read, last, at)
	}
	u.click(zh.ReaderPreviousChapter())
	u.until("跳过的仍在路径上，往回翻得到", func() bool { return u.reading(1, "第 11 话", 1) })
}

// 有来源的章节没取到：同一来源接着的照读，读到头不说「最后一话」，因为没取到的来源后面可能还有。
func TestReaderRoutePartialDoesNotGuess(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...)), 1)
	u.pages.Store(true)
	u.a.cfg.Reading = "ltr"
	u.readAt(0, "第9话")
	u.readThrough()
	u.until("同一来源的第 10 话照读", func() bool { return u.reading(0, "第10话", 1) })
	u.readThrough()
	u.until("说没法确认", func() bool { return u.tt.HasText(zh.ReaderRouteUnsure()) })
	if u.a.reader.end != nil || u.tt.HasText(zh.ReaderLastChapter()) || !u.reading(0, "第10话", routePages) {
		t.Fatal("有来源没取到时不该说读到了最后一话，也不该换话")
	}
}

// 单来源作品照旧：没有纠错菜单，按来源顺序接着读，没有换源提示。
func TestReaderRouteSingleSourceUnchanged(t *testing.T) {
	u := routeHarness(t, bamboo("第1话", "番外 夏日祭", "第2话"))
	u.readAt(0, "第1话")
	if u.a.reader.rt != nil || u.tt.HasText(zh.ReaderRouteMenu()) {
		t.Fatal("单来源不该有会话路径或纠错菜单")
	}
	u.readThrough()
	u.until("番外照来源顺序读", func() bool { return u.reading(0, "番外 夏日祭", 1) })
	u.click(zh.ReaderNextChapter())
	u.until("第 2 话", func() bool { return u.reading(0, "第2话", 1) })
	u.readThrough()
	u.until("读完最后一话进完成界面", func() bool { return u.a.reader.end != nil && u.tt.HasText(zh.ReaderEndLast()) })
}

// 长条：预取把 B 的第 11 话接在 A 的第 10 话后面，还没读到时不提示；滚进去才算换了来源。
func TestReaderRouteStripEntersOnRead(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	u.a.cfg.Reading = "strip"
	u.readAt(0, "第10话")
	r := u.a.reader
	u.until("预取接上 B 的第 11 话", func() bool {
		return len(r.path) == 2 && r.path[1].d.m.id == u.ids[1] && r.path[1].chapter().name == "第 11 话"
	})
	if u.tt.HasText(zh.ReaderRouteSwitched("纸上书店")) {
		t.Fatal("还在读 A 的第 10 话就提示换了来源")
	}
	for range routePages {
		u.tt.Key(0, ui.KeyDown)
		u.tt.Frame()
	}
	u.until("滚进 B 的第 11 话才提示", func() bool {
		return u.reading(1, "第 11 话", 1) && u.tt.HasText(zh.ReaderRouteSwitched("纸上书店"))
	})
}

// 在冲突区里换版本到后面一行（A 的第 27 话第 1 页换成 B 的第 27 话下）：A 的第 27 话没读完，不记成读完。
func TestReaderRouteSwitchVersionLeavesUnfinished(t *testing.T) {
	parts := append(numbered("第%d话", 1, 26), "第27话上", "第27话下")
	parts = append(parts, numbered("第%d话", 28, 30)...)
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 30)...), unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: parts})
	u.readAt(0, "第27话")
	u.tt.Advance(time.Second)
	u.click(zh.ReaderRouteMenu())
	u.until("纠错菜单", func() bool { return u.tt.HasText(zh.ReaderRouteSwitchVersion()) })
	u.click(zh.ReaderRouteSwitchVersion())
	u.until("列出其他版本", func() bool { return u.tt.HasText(zh.ReaderRouteVersionsNote()) })
	u.click("第27话下 · 灯塔文库")
	u.until("换成 B 的第 27 话下", func() bool { return u.reading(1, "第27话下", 1) })
	u.until("写完", u.flushed)
	if read, last, _ := u.state(0, "第27话"); read || last != 0 {
		t.Errorf("换版本离开的 A 第 27 话被记成读完：已读 %v，第 %d 页", read, last)
	}
}

// 阅读器先按单来源预取接上了 A 的第 12 话，随后才有路径（A 缺第 11 话）：还没读到的预取作废，
// 读完第 10 话接着读 B 补的第 11 话，不悄悄跳过。
func TestReaderRouteRevalidatesPrefetch(t *testing.T) {
	u := routeHarness(t, bamboo(append(numbered("第%d话", 1, 10), "第12话")...), paper(numbered("第 %d 话", 1, 30)...))
	u.readAt(0, "第10话")
	r := u.a.reader
	md := u.a.detail.member(u.ids[0])
	i := slices.IndexFunc(md.chapters, func(c chapter) bool { return c.name == "第12话" })
	act(func() {
		r.rt = nil // 作品有几个来源还不知道时打开的阅读器：没有路径，按来源顺序预取
		u.a.fetchChapter(r, step{d: md, id: md.chapters[i].id}, joinAppend)
	})()
	u.until("按来源顺序预取接上了第 12 话", func() bool { return len(r.fetching) == 0 && len(r.path) == 2 })
	act(u.a.readerMoved)() // 成员的章节到了，阅读器被叫回，此时才有路径
	if r.rt == nil || len(r.path) != 1 {
		t.Fatalf("启用路径后预取的第 12 话应作废：路径 %v，接着 %d 话", r.rt != nil, len(r.path))
	}
	u.readThrough()
	u.until("补读 B 的第 11 话", func() bool { return u.reading(1, "第 11 话", 1) })
}

// 作品有几个来源晚于阅读器知道、还没翻过页就点「下一话」（A 缺第 11 话）：先开始路径，换到 B 的第 11 话，
// 不按单来源跳到 A 的第 12 话。
func TestReaderRouteStartsBeforeStepping(t *testing.T) {
	u := routeHarness(t, bamboo(append(numbered("第%d话", 1, 10), "第12话")...), paper(numbered("第 %d 话", 1, 30)...))
	u.readAt(0, "第10话")
	act(func() { u.a.reader.rt = nil })() // 打开时还不知道有几个来源
	u.click(zh.ReaderNextChapter())
	u.until("换到 B 的第 11 话", func() bool { return u.reading(1, "第 11 话", 1) })
}

// 不经详情页（首页、历史、更新、下载）打开多来源作品的一话：阅读器自带作品详情、自己取各成员的章节，
// 读完 A 的第 10 话照样换到 B 的第 11 话；关掉阅读器后它随之作废。
func TestReaderRouteWithoutDetail(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	d := u.a.detail
	id := d.chapters[slices.IndexFunc(d.chapters, func(c chapter) bool { return c.name == "第10话" })].id
	act(func() { u.a.closeDetail() })()
	u.settle()
	act(func() {
		u.a.readChapterByID(u.a.mangaRef(u.ids[0], "潮汐", ""), id, entryKey(entryHistory, id), func() {})
	})()
	u.until("打开 A 的第 10 话", func() bool { return u.reading(0, "第10话", 1) })
	if u.a.detail != nil {
		t.Fatal("不该为此打开详情页")
	}
	u.until("纠错菜单出现：作品有几个来源", func() bool { return u.tt.HasText(zh.ReaderRouteMenu()) })
	u.readThrough()
	u.until("换到 B 的第 11 话", func() bool {
		return u.reading(1, "第 11 话", 1) && u.tt.HasText(zh.ReaderRouteSwitched("纸上书店"))
	})
	home := u.a.reader.home
	act(func() { u.a.leaveReader() })()
	if len(u.a.workHomes()) != 0 || home.work.ctx.Err() == nil {
		t.Fatal("关掉阅读器后，它自带的作品详情应作废")
	}
}

// homeRead 是首页继续阅读卡片：读完了第 k 个来源的 last，服务端给的下一话是 next。
func (u *unifiedHarness) homeRead(k int, last, next string) homeRead {
	u.t.Helper()
	md := u.a.detail.member(u.ids[k])
	id := func(name string) int {
		i := slices.IndexFunc(md.chapters, func(c chapter) bool { return c.name == name })
		if i < 0 {
			u.t.Fatalf("第 %d 个来源没有 %s", k, name)
		}
		return md.chapters[i].id
	}
	var r homeRead
	r.Manga, r.title = u.ids[k], md.m.title
	r.Chapter = home.Chapter{ID: id(last), Name: last, Read: true}
	r.Target = home.Target{Chapter: home.Chapter{ID: id(next), Name: next}, Next: true}
	return r
}

// A 缺第 10 话，读完 A 的第 9 话后服务端给的下一话是 A 的第 11 话：从首页续读先按路径定下一话，补读 B 的第 10 话，
// 顶栏说这一话来自 B；接着读回到 A 的第 11 话。
func TestHomeResumeFillsGap(t *testing.T) {
	a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
	u := routeHarness(t, bamboo(a...), paper(numbered("第 %d 话", 1, 30)...))
	r := u.homeRead(0, "第9话", "第11话")
	act(func() { u.a.closeDetail() })()
	u.until("书库知道这部有几个来源", func() bool { return u.a.multiWork(u.ids[0]) })
	p := &homePage{}
	act(func() { u.a.homeContinue(p, r) })()
	u.until("补读 B 的第 10 话", func() bool {
		return u.reading(1, "第 10 话", 1) && u.tt.HasText(zh.ReaderRouteFilled("纸上书店"))
	})
	if p.opening != 0 || u.a.resuming != nil {
		t.Fatal("打开后卡片不该还在「打开中」，续读也该收起")
	}
	u.readThrough()
	u.until("补完回到 A 的第 11 话", func() bool { return u.reading(0, "第11话", 1) })
	u.click(zh.ReaderPreviousChapter())
	u.until("上一话沿路径回到 B 的第 10 话", func() bool { return u.reading(1, "第 10 话", 1) })
}

// 本机快照里 A 只到第 9 话，服务端已经出了第 10 话：从首页续读等 A 的最新列表到了才规划，接着读 A 的第 10 话，
// 不按快照以为 A 缺这一话、从 B 补。
func TestHomeResumeWaitsForFreshList(t *testing.T) {
	heavyTest(t)
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	r := u.homeRead(0, "第9话", "第10话")
	u.useSnaps()
	act(func() {
		d := u.a.detail
		d.chapters = slices.DeleteFunc(slices.Clone(d.chapters), func(c chapter) bool { return c.name == "第10话" })
		u.a.closeDetail() // 关掉时按这份存快照
	})()
	u.until("A 的快照只到第 9 话", func() bool {
		snap, ok := loadDetailSnap(u.a.snaps, u.a.account, u.a.conn.Kind(), u.ids[0])
		return ok && len(snap.Chapters) == 9
	})
	u.until("书库知道这部有几个来源", func() bool { return u.a.multiWork(u.ids[0]) })
	u.mu.Lock()
	u.slow = map[int]time.Duration{u.ids[0]: 300 * time.Millisecond} // A 的最新列表比 B 的章节晚到
	u.mu.Unlock()
	act(func() { u.a.homeContinue(&homePage{}, r) })()
	u.until("读 A 的第 10 话", func() bool { return u.reading(0, "第10话", 1) })
}

// B 的章节没取到：从 A 的第 9 话接 A 的第 11 话跳了号，拿不准，不打开阅读器，退回 A 的详情让读者在章节列表里选。
func TestHomeResumePartialDoesNotGuess(t *testing.T) {
	a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
	u := newUnifiedHarness(t, unifiedBook(bamboo(a...), paper(numbered("第 %d 话", 1, 30)...)), 1)
	u.pages.Store(true)
	r := u.homeRead(0, "第9话", "第11话")
	act(func() { u.a.closeDetail() })()
	u.until("书库知道这部有几个来源", func() bool { return u.a.multiWork(u.ids[0]) })
	p := &homePage{}
	act(func() { u.a.homeContinue(p, r) })()
	u.until("退回详情并说明", func() bool {
		d := u.a.detail
		return d != nil && d.m.id == u.ids[0] && u.tt.HasText(zh.WorkResumeUnsure())
	})
	if u.a.reader != nil || p.opening != 0 || u.a.resuming != nil {
		t.Fatal("拿不准时不该打开阅读器，卡片与续读都该收起")
	}
}

// 单来源作品从首页续读照旧打开服务端给的下一话，不为此等别的来源。
func TestHomeResumeSingleSourceUnchanged(t *testing.T) {
	u := routeHarness(t, bamboo(append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)...))
	r := u.homeRead(0, "第9话", "第11话")
	act(func() { u.a.closeDetail() })()
	act(func() { u.a.homeContinue(&homePage{}, r) })()
	u.until("打开 A 的第 11 话", func() bool { return u.reading(0, "第11话", 1) })
	if u.a.reader.rt != nil {
		t.Fatal("单来源不该有会话路径")
	}
}

// 详情页的「继续阅读」同样：读完 A 的第 9 话（A 缺第 10 话）后，续读补读 B 的第 10 话，不打开 A 的第 11 话。
func TestDetailResumeFillsGap(t *testing.T) {
	a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
	u := routeHarness(t, bamboo(a...), paper(numbered("第 %d 话", 1, 30)...))
	u.readAt(0, "第9话")
	for range routePages - 1 {
		u.tt.Key(0, ui.KeyPageDown)
		u.tt.Frame()
	}
	u.until("读到 A 第 9 话末页并写下读完", func() bool {
		read, _, _ := u.state(0, "第9话")
		return u.reading(0, "第9话", routePages) && u.flushed() && read
	})
	act(func() { u.a.leaveReader() })()
	u.settle()
	u.click(zh.CommonContinueReading())
	u.until("补读 B 的第 10 话", func() bool {
		return u.reading(1, "第 10 话", 1) && u.tt.HasText(zh.ReaderRouteFilled("纸上书店"))
	})
	if u.a.resuming != nil || u.a.detail.work.reading {
		t.Fatal("打开后续读该收起")
	}
}

// 从右键菜单「继续阅读」同详情主按钮：跨来源续读，补读 B 的第 10 话，不在 A 里自己找下一话。
func TestMenuResumeFollowsWork(t *testing.T) {
	a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
	u := routeHarness(t, bamboo(a...), paper(numbered("第 %d 话", 1, 30)...))
	u.readThroughOnly("第9话")
	act(u.a.closeDetail)()
	u.settle()
	act(func() {
		m := u.a.mangaByID(u.ids[0])
		u.a.resumeItem(m, func() *detail { return u.a.openDetail(m) }).do()
	})()
	u.until("补读 B 的第 10 话", func() bool {
		return u.reading(1, "第 10 话", 1) && u.tt.HasText(zh.ReaderRouteFilled("纸上书店"))
	})
}

// readThroughOnly 读完 A 的 name 这一话（写下读完）就退出阅读器，回到详情，不接着读下一话。
func (u *unifiedHarness) readThroughOnly(name string) {
	u.t.Helper()
	u.readAt(0, name)
	for range routePages - 1 {
		u.tt.Key(0, ui.KeyPageDown)
		u.tt.Frame()
	}
	u.until("读到末页并写下读完", func() bool {
		read, _, _ := u.state(0, name)
		return u.reading(0, name, routePages) && u.flushed() && read
	})
	act(func() { u.a.leaveReader() })()
	u.settle()
}

// 续读定下的那一话撤下了、也没有副本：不打开阅读器，同解析单个来源时一样请读者选。
func TestDetailResumeChecksDestination(t *testing.T) {
	a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
	u := routeHarness(t, bamboo(a...), paper(numbered("第 %d 话", 1, 30)...))
	u.readThroughOnly("第9话")
	act(func() {
		md := u.a.detail.member(u.ids[1])
		md.chapters[slices.IndexFunc(md.chapters, func(c chapter) bool { return c.name == "第 10 话" })].missing = true
	})()
	u.settle()
	u.click(zh.CommonContinueReading())
	u.until("请读者选", func() bool {
		w := u.a.detail.work
		return w.open && w.mode == workSheetChooseRead && !w.reading
	})
	if u.a.reader != nil {
		t.Fatal("撤下了的那一话不该打开")
	}
}

// 核对续读定下的那一话读不读得了时，读者打开了作品来源浮层：结果作废，不在浮层上打开阅读器，也不换掉浮层。
func TestDetailResumeYieldsToSourcesSheet(t *testing.T) {
	heavyTest(t)
	a := append(numbered("第%d话", 1, 9), numbered("第%d话", 11, 15)...)
	u := routeHarness(t, bamboo(a...), paper(numbered("第 %d 话", 1, 30)...))
	u.readThroughOnly("第9话")
	u.mu.Lock()
	u.slowPlugins = 400 * time.Millisecond // 解析续读的目标不核对图源，列插件的只有核对定下的那一话
	u.mu.Unlock()
	u.click(zh.CommonContinueReading())
	w := u.a.detail.work
	u.until("在核对续读定下的那一话", func() bool { return u.slowLists.Load() > 0 && w.reading })
	act(func() { u.a.openWorkSources(u.a.detail) })()
	request := u.a.readerRequest
	u.until("核对完", func() bool { return !w.reading })
	u.settle()
	if u.a.readerRequest != request || !w.open || w.mode != workSheetSources {
		t.Fatalf("动了来源浮层后续读应作废：开过阅读器 %v，浮层 %v / %v", u.a.readerRequest != request, w.open, w.mode)
	}
}

// 换账号、断开时还在等的续读一并作废：旧会话的作品详情不再算开着的，不会写进新会话的快照。
func TestResumeDroppedOnSessionReset(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 10)...), paper(numbered("第 %d 话", 1, 30)...))
	home := &detail{m: u.a.mangaRef(u.ids[0], "潮汐", "")}
	act(func() {
		u.a.resumeWork(&resume{
			home: home, last: workch.Ref{Manga: u.ids[0], Chapter: 1},
			valid: func() bool { return true }, done: func() {}, single: func(func()) {}, unsure: func() {},
		})
		if !slices.Contains(u.a.liveDetails(), home) {
			t.Error("续读等着的作品详情应算开着的")
		}
		u.a.resetSession()
	})()
	if u.a.resuming != nil || slices.Contains(u.a.liveDetails(), home) {
		t.Fatal("重置会话后续读应作废")
	}
}
