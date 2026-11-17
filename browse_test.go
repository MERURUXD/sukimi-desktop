package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo/ui"
)

func browseHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click("浏览")
	h.until("图源", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	return h
}

// openExtensions 等扩展列表在后台载完再点分段：「扩展」后面的更新数要等列表回来才有。
func (h *harness) openExtensions() {
	h.t.Helper()
	h.until("扩展列表", func() bool { return h.a.browse.extState.loaded && !h.a.browse.extensionBusy() })
	h.click("扩展 2")
}

func browseShown(h *harness) []string {
	var out []string
	b := h.a.browse
	for _, r := range b.rows(h.a.cfg.PinnedSources, b.extLang.current(h.a.defaultExtLangs(b)), h.a.nsfwMarks().Sources) {
		switch {
		case r.title != "":
			out = append(out, "#"+r.title)
		case r.src != nil:
			out = append(out, r.src.name)
		default:
			out = append(out, r.ext.name)
		}
	}
	return out
}

func TestBrowseSourcesGroupedPinnedAndFiltered(t *testing.T) {
	h := browseHarness(t)
	want := []string{"#中文", "青空漫画", "竹林书屋", "#日文", "月見書房", "#English", "MangaHarbor", "Comic Atlas", "#多语言", "本地漫画"}
	if got := browseShown(h); !slices.Equal(got, want) {
		t.Errorf("图源 %q，应为 %q", got, want)
	}
	h.click("固定 竹林书屋 到顶上")
	if got := browseShown(h)[:3]; !slices.Equal(got, []string{"#固定", "竹林书屋", "#中文"}) {
		t.Errorf("固定后 %q", got)
	}
	if !slices.Equal(h.a.cfg.PinnedSources, []string{"2"}) {
		t.Errorf("固定的图源 %q", h.a.cfg.PinnedSources)
	}
	h.click("语言：全部语言")
	h.click("日文，1 个")
	if got := browseShown(h); !slices.Equal(got, []string{"#日文", "月見書房", "#多语言", "本地漫画"}) {
		t.Errorf("只看日文 %q", got)
	}
	if got := h.a.cfg.SourceLangs; got == nil || !slices.Equal(*got, []string{"ja"}) {
		t.Errorf("存下的图源语言 %v", got)
	}
}

// 语言筛选存本机：重新打开浏览页还是上次选的；「全部语言」和没选过要分开记
func TestBrowseLangFilterRemembered(t *testing.T) {
	h := browseHarness(t)
	h.click("语言：全部语言")
	h.click("日文，1 个")
	h.a.browse = nil
	if got := h.a.openBrowse().srcLang.current(nil); !slices.Equal(got, []string{"ja"}) {
		t.Errorf("重开后图源语言 %q", got)
	}

	f := langFilter{}
	f.picked, f.chosen = nil, true
	data, err := json.Marshal(config{SourceLangs: f.saved()})
	if err != nil {
		t.Fatal(err)
	}
	var back config
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if g := loadLangFilter(back.SourceLangs); !g.chosen || len(g.picked) != 0 {
		t.Errorf("「全部语言」存回来是 %+v（%s）", g, data)
	}
	if g := loadLangFilter(config{}.ExtLangs); g.chosen {
		t.Errorf("没选过的读回来却算选过 %+v", g)
	}
}

func TestBrowseExtensionsGrouped(t *testing.T) {
	h := browseHarness(t)
	h.openExtensions()
	got := browseShown(h)
	want := []string{"#有更新", "青空漫画", "MangaHarbor", "#已安装", "竹林书屋", "Comic Atlas", "月見書房", "#可安装", "星砂漫画", "Paper Boat", "Multi Mirror"}
	if !slices.Equal(got, want) {
		t.Errorf("扩展 %q，应为 %q", got, want)
	}
	h.tt.Frame()
	if !h.tt.HasText("全部更新") || !h.tt.HasText("v1.4.12 · 有新版本") && !h.tt.HasText("中文 · v1.4.12 · 有新版本") {
		t.Errorf("界面文字 %q", h.tt.Texts())
	}
}

func TestBrowseExtensionLanguages(t *testing.T) {
	h := browseHarness(t)
	h.a.sysLangs = []string{"fr-FR"}
	h.openExtensions()
	avail := func() []string {
		got := browseShown(h)
		return got[slices.Index(got, "#可安装")+1:]
	}
	if got := avail(); !slices.Equal(got, []string{"星砂漫画", "Paper Boat", "Multi Mirror", "Lune Scans"}) {
		t.Errorf("默认可安装 %q（应只有中文、英文、系统的法文和多语言）", got)
	}
	h.click("语言：3 种语言")
	h.click("韩文，1 个")
	if got := avail(); !slices.Contains(got, "봄툰 미러") || slices.Contains(got, "Truyện Mới") {
		t.Errorf("勾上韩文后 %q", got)
	}
	h.click("全部语言")
	if got := avail(); len(got) != 6 {
		t.Errorf("全部语言 %q", got)
	}
	h.click("恢复默认")
	if got := avail(); len(got) != 4 {
		t.Errorf("恢复默认 %q", got)
	}
	if got := browseShown(h); !slices.Contains(got, "月見書房") {
		t.Error("已安装的日文扩展被语言筛掉了")
	}
}

func TestSourcePagePagesSearchAndBack(t *testing.T) {
	h := browseHarness(t)
	h.click("打开图源 青空漫画")
	p := h.a.browse.open
	h.until("第一页", func() bool { return p != nil && !p.loading && len(p.items) == apitest.SourcePageSize })
	if !p.inLib[1] || p.inLib[601] {
		t.Error("在书库的标记不对")
	}
	h.until("取完", func() bool {
		p.list.ScrollToEnd()
		return !p.more && !p.loading
	})
	if len(p.items) != apitest.SourcePages*apitest.SourcePageSize {
		t.Errorf("取到 %d 部", len(p.items))
	}
	h.typeInto("在青空漫画里搜", "作品 61")
	h.tt.Key(0, ui.KeyEnter)
	h.until("搜索结果", func() bool { return p.tab == 2 && !p.loading && len(p.items) > 0 })
	for _, m := range p.items {
		if !strings.Contains(m.title, "作品 61") {
			t.Errorf("搜索结果里有 %q", m.title)
		}
	}
	h.tt.Key(ui.Alt, ui.KeyLeft)
	h.tt.Frame()
	if h.a.browse.open != nil {
		t.Error("Alt+← 没有回到浏览")
	}
}

func TestSourceCardOpensDetailAndReturns(t *testing.T) {
	h := browseHarness(t)
	h.click("打开图源 青空漫画")
	h.until("第一页", func() bool { p := h.a.browse.open; return p != nil && len(p.items) > 0 })
	h.tt.Frame()
	h.click("虚构作品 603，打开详情")
	h.until("详情", func() bool { return h.a.detail != nil && h.a.detail.m.id == 603 && !h.a.detail.loading })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到图源", func() bool { return h.a.section == sectionBrowse && h.a.browse.open != nil })
}

func TestBrowseNSFWSourcesGroupedLast(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.fake.SetGlobalMeta(marks.NSFWSourceKey(apitest.UserID, "2"), "1")
	h.connect()
	h.until("标记", func() bool { return h.a.marksReady(marks.NSFW) })
	h.click("浏览")
	h.until("图源", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	got := browseShown(h)
	want := []string{"#中文", "青空漫画", "#日文", "月見書房", "#English", "MangaHarbor", "Comic Atlas", "#多语言", "本地漫画", "#中文 · NSFW", "竹林书屋"}
	if !slices.Equal(got, want) {
		t.Errorf("图源 %q，应为 %q", got, want)
	}
}
