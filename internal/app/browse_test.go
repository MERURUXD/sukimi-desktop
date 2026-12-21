package app

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func browseHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavBrowse())
	h.until("source", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	return h
}

// openExtensions waits for the background list load before switching tabs: the update count beside Extensions is only available afterward.
func (h *harness) openExtensions() {
	h.t.Helper()
	h.until("extension list", func() bool { return h.a.browse.extState.loaded && !h.a.browse.extensionBusy() })
	h.click(zh.BrowseExtensionsTab(2))
}

func browseShown(h *harness) []string {
	var out []string
	b := h.a.browse
	for _, r := range b.rows(h.a.cfg.PinnedSources, b.extLang.current(h.a.defaultExtLangs(b)), h.a.nsfwMarks()) {
		switch {
		case r.group != "":
			out = append(out, "#"+browseGroupTitle(locales.In("zh-Hans"), r.group))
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
	want := []string{"#" + zh.BrowseLanguageChinese(), "青空漫画", "竹林书屋", "#" + zh.BrowseLanguageJapanese(), "月見書房", "#" + zh.BrowseLanguageEnglish(), "MangaHarbor", "#" + zh.BrowseLanguageMultiple(), "本地漫画", "#" + zh.BrowseLanguageNSFW(zh.BrowseLanguageEnglish()), "Comic Atlas"}
	if got := browseShown(h); !slices.Equal(got, want) {
		t.Errorf("sources: got %q, want %q", got, want)
	}
	h.click(zh.BrowsePinSource("竹林书屋"))
	if got := browseShown(h)[:3]; !slices.Equal(got, []string{"#" + zh.BrowseGroupPinned(), "竹林书屋", "#" + zh.BrowseLanguageChinese()}) {
		t.Errorf("sources after pinning: %q", got)
	}
	if !slices.Equal(h.a.cfg.PinnedSources, []string{"2"}) {
		t.Errorf("pinned sources: %q", h.a.cfg.PinnedSources)
	}
	h.click(zh.BrowseLanguageFilter(zh.BrowseAllLanguages()))
	h.click(zh.BrowseLanguageChip(zh.BrowseLanguageJapanese(), 1))
	if got := browseShown(h); !slices.Equal(got, []string{"#" + zh.BrowseLanguageJapanese(), "月見書房", "#" + zh.BrowseLanguageMultiple(), "本地漫画"}) {
		t.Errorf("sources filtered to Japanese: %q", got)
	}
	if got := h.a.cfg.SourceLangs; got == nil || !slices.Equal(*got, []string{"ja"}) {
		t.Errorf("saved source languages: %v", got)
	}
}

// Persist the language filter across Browse visits. Distinguish All Languages from a filter that has never been set.
func TestBrowseLangFilterRemembered(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowseLanguageFilter(zh.BrowseAllLanguages()))
	h.click(zh.BrowseLanguageChip(zh.BrowseLanguageJapanese(), 1))
	h.a.browse = nil
	if got := h.a.openBrowse().srcLang.current(nil); !slices.Equal(got, []string{"ja"}) {
		t.Errorf("source languages after reopening: %q", got)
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
		t.Errorf("restored All languages filter: %+v (%s)", g, data)
	}
	if g := loadLangFilter(config{}.ExtLangs); g.chosen {
		t.Errorf("the restored filter reports a selection although none was made: %+v", g)
	}
}

func TestBrowseExtensionsGrouped(t *testing.T) {
	h := browseHarness(t)
	h.openExtensions()
	got := browseShown(h)
	want := []string{"#" + zh.BrowseGroupUpdates(), "青空漫画", "MangaHarbor", "#" + zh.BrowseGroupInstalled(), "竹林书屋", "Comic Atlas", "月見書房", "#" + zh.BrowseGroupAvailable(), "星砂漫画", "Paper Boat", "Multi Mirror"}
	if !slices.Equal(got, want) {
		t.Errorf("extensions: got %q, want %q", got, want)
	}
	h.tt.Frame()
	if !h.tt.HasText(zh.BrowseUpdateAll()) || !h.tt.HasText(zh.BrowseExtensionSubtitleWithUpdate(zh.BrowseLanguageChinese(), "1.4.12")) {
		t.Errorf("visible text: %q", h.tt.Texts())
	}
}

func TestBrowseExtensionLanguages(t *testing.T) {
	h := browseHarness(t)
	h.a.sysLangs = []string{"fr-FR"}
	h.openExtensions()
	avail := func() []string {
		got := browseShown(h)
		return got[slices.Index(got, "#"+zh.BrowseGroupAvailable())+1:]
	}
	if got := avail(); !slices.Equal(got, []string{"星砂漫画", "Paper Boat", "Multi Mirror", "Lune Scans"}) {
		t.Errorf("installable extensions by default: got %q, want only Chinese, English, the system language (French), and multilingual extensions", got)
	}
	h.click(zh.BrowseLanguageFilter(zh.BrowseLanguageCount(3)))
	h.click(zh.BrowseLanguageChip(zh.BrowseLanguageKorean(), 1))
	if got := avail(); !slices.Contains(got, "봄툰 미러") || slices.Contains(got, "Truyện Mới") {
		t.Errorf("installable extensions after selecting Korean: %q", got)
	}
	h.click(zh.BrowseAllLanguages())
	if got := avail(); len(got) != 6 {
		t.Errorf("installable extensions with all languages selected: %q", got)
	}
	h.click(zh.BrowseLanguageRestoreDefault())
	if got := avail(); len(got) != 4 {
		t.Errorf("installable extensions after restoring defaults: %q", got)
	}
	if got := browseShown(h); !slices.Contains(got, "月見書房") {
		t.Error("The language filter hid an installed Japanese extension")
	}
}

func TestBrowseRatingBadges(t *testing.T) {
	sources := sourcesOf([]backend.Source{{Rating: backend.Safe}, {Rating: backend.Mixed}})
	exts := extensionsOf([]backend.Extension{{Rating: backend.Adult}})
	tt := newTester(func() {
		ui.Row().Children(func() {
			for _, src := range sources {
				ratingTag(zh, src.rating)
			}
			ratingTag(zh, exts[0].rating)
		})
	})
	tt.Frame()
	if tt.HasText(zh.BrowseRatingSafe()) || !tt.HasText(zh.BrowseRatingMixed()) || !tt.HasText(zh.BrowseRatingAdult()) {
		t.Fatalf("unexpected rating badge: %q", tt.Texts())
	}
}

func TestSourcePagePagesSearchAndBack(t *testing.T) {
	h := browseHarness(t)
	h.click(zh.BrowseOpenSource("青空漫画"))
	p := h.a.browse.open
	h.until("first page", func() bool { return p != nil && !p.loading && len(p.items) == apitest.SourcePageSize })
	if !p.inLib[1] || p.inLib[601] {
		t.Error("Incorrect in-library marker")
	}
	h.until("fetch completion", func() bool {
		p.list.ScrollToEnd()
		return !p.more && !p.loading
	})
	if len(p.items) != apitest.SourcePages*apitest.SourcePageSize {
		t.Errorf("got %d titles", len(p.items))
	}
	h.typeInto(zh.BrowseSearchInSource("青空漫画"), "作品 61")
	h.tt.Key(0, ui.KeyEnter)
	h.until("search results", func() bool { return p.tab == 2 && !p.loading && len(p.items) > 0 })
	for _, m := range p.items {
		if !strings.Contains(m.title, "作品 61") {
			t.Errorf("search results contain %q", m.title)
		}
	}
	h.tt.Key(backMods, backKey)
	h.tt.Frame()
	if h.a.browse.open != nil {
		t.Errorf("%s did not return to Browse", backKeyName)
	}
}

func TestSourceCardOpensDetailAndReturns(t *testing.T) {
	heavyTest(t)
	h := browseHarness(t)
	h.click(zh.BrowseOpenSource("青空漫画"))
	h.until("first page", func() bool { p := h.a.browse.open; return p != nil && len(p.items) > 0 })
	setPrefs(h.tt, ui.Preferences{TextScale: 1}) // Disable Reduce Motion for the cover flight.
	h.tt.Frame()
	h.click(zh.BrowseCardOpenLabel("虚构作品 603"))
	if f := h.a.flight; f == nil || !f.toDetail || f.from.W == 0 || f.section != sectionBrowse {
		t.Fatalf("Opening details from a source card did not animate the cover: %+v", f)
	}
	h.until("manga details", func() bool { return h.a.detail != nil && h.a.detail.m.id == 603 && !h.a.detail.loading })
	if h.a.section != sectionBrowse {
		t.Fatalf("sidebar section on the details page: got %q, want Browse", h.a.section)
	}
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEscape)
	if f := h.a.flight; f == nil || f.toDetail || f.slot != "source" {
		t.Fatalf("Returning to the source did not animate the cover back to its card: %+v", f)
	}
	h.tt.Frame()
	if f := h.a.flight; f == nil || f.to.W == 0 {
		t.Fatal("The return animation could not find the source card")
	}
	h.until("return to the source", func() bool { return h.a.shownDetail() == nil && h.a.browse.open != nil })
	h.click(zh.BrowseCardOpenLabel("虚构作品 603"))
	h.until("manga details reopened", func() bool { return h.a.shownDetail() != nil })
	h.tt.Key(backMods, backKey) // Back closes only the details, not the source view underneath.
	h.tt.Frame()
	if h.a.detail != nil || h.a.browse.open == nil {
		t.Fatalf("after navigating back: details=%v, source=%v; want the source page", h.a.detail != nil, h.a.browse.open != nil)
	}
}

func TestBrowseNSFWSourcesGroupedLast(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.fake.SetGlobalMeta(apitest.AccountKey(apitest.UserID, marks.NSFWSourceKey("2")), "1")
	h.connect()
	h.until("mark", func() bool { return h.a.marksReady(marks.NSFW) })
	h.click(zh.NavBrowse())
	h.until("source", func() bool { return h.a.browse != nil && h.a.browse.srcState.loaded })
	got := browseShown(h)
	want := []string{"#" + zh.BrowseLanguageChinese(), "青空漫画", "#" + zh.BrowseLanguageJapanese(), "月見書房", "#" + zh.BrowseLanguageEnglish(), "MangaHarbor", "#" + zh.BrowseLanguageMultiple(), "本地漫画", "#" + zh.BrowseLanguageNSFW(zh.BrowseLanguageChinese()), "竹林书屋", "#" + zh.BrowseLanguageNSFW(zh.BrowseLanguageEnglish()), "Comic Atlas"}
	if !slices.Equal(got, want) {
		t.Errorf("sources: got %q, want %q", got, want)
	}
}

func TestBrowseRowsKeepStableGroupCodes(t *testing.T) {
	b := &browse{sources: []source{
		{id: "1", name: "中文图源", lang: "zh"},
		{id: "2", name: "日文图源", lang: "ja"},
		{id: "3", name: "English source", lang: "en"},
		{id: "0", name: "Local source", lang: "localsourcelang"},
	}}
	var sourceGroups []string
	for _, row := range b.rows(nil, nil, marks.NSFWMarks{}) {
		if row.group != "" {
			sourceGroups = append(sourceGroups, row.group)
		}
	}
	wantSourceGroups := []string{
		browseLanguageGroup("zh", false),
		browseLanguageGroup("ja", false),
		browseLanguageGroup("en", false),
		browseLanguageGroup("all", false),
	}
	if !slices.Equal(sourceGroups, wantSourceGroups) {
		t.Fatalf("source group codes: got %q, want %q", sourceGroups, wantSourceGroups)
	}
	sourceGroups = sourceGroups[:0]
	for _, row := range b.rows(nil, nil, marks.NSFWMarks{Sources: map[string]bool{"1": true}}) {
		if row.group != "" {
			sourceGroups = append(sourceGroups, row.group)
		}
	}
	wantSourceGroups = []string{
		browseLanguageGroup("ja", false),
		browseLanguageGroup("en", false),
		browseLanguageGroup("all", false),
		browseLanguageGroup("zh", true),
	}
	if !slices.Equal(sourceGroups, wantSourceGroups) {
		t.Fatalf("source group codes with NSFW sources: got %q, want %q", sourceGroups, wantSourceGroups)
	}

	b = &browse{tab: 1, exts: []extension{
		{pkg: "update", name: "Update", lang: "en", installed: true, update: true},
		{pkg: "installed", name: "Installed", lang: "en", installed: true},
		{pkg: "available", name: "Available", lang: "en"},
	}}
	var extensionGroups []string
	for _, row := range b.rows(nil, nil, marks.NSFWMarks{}) {
		if row.group != "" {
			extensionGroups = append(extensionGroups, row.group)
		}
	}
	if want := []string{browseGroupUpdates, browseGroupInstalled, browseGroupAvailable}; !slices.Equal(extensionGroups, want) {
		t.Fatalf("extension group codes: got %q, want %q", extensionGroups, want)
	}
}

func TestBrowseLangFilterKeepsStableCodes(t *testing.T) {
	f := loadLangFilter(nil)
	if got := f.current([]string{"zh", "en"}); !slices.Equal(got, []string{"zh", "en"}) {
		t.Fatalf("unexpected default language filter: %q", got)
	}
	f.toggle("ja", []string{"zh", "en"})
	if saved := f.saved(); saved == nil || !slices.Equal(*saved, []string{"zh", "en", "ja"}) {
		t.Fatalf("unexpected saved language codes: %v", saved)
	}
	f.picked, f.chosen = nil, true
	if saved := f.saved(); saved == nil || len(*saved) != 0 {
		t.Fatalf("All languages was not preserved as an empty slice: %v", saved)
	}
}

func TestBrowseEnglishTextAndPlurals(t *testing.T) {
	m := locales.In("en")
	for _, test := range []struct {
		got, want string
	}{
		{m.BrowseLanguageCount(1), "1 language"},
		{m.BrowseLanguageCount(2), "2 languages"},
		{m.BrowseResultCount(1), "1 title"},
		{m.BrowseResultCount(2), "2 titles"},
		{m.BrowseFilterWithCount(1), "Filter (1 active)"},
		{m.BrowseFilterWithCount(2), "Filters (2 active)"},
		{m.BrowseSearchTimeout(1), "Error: the source did not respond within 1 second."},
		{m.BrowseExtensionBusy(string(extensionInstall)), "Installing extensions…"},
		{browseErrorText(m, newBrowseError(browseErrPreferencePosition)), "This source setting position is invalid."},
	} {
		if test.got != test.want {
			t.Errorf("English text: got %q, want %q", test.got, test.want)
		}
	}
	if got := browseErrorText(zh, newBrowseError(browseErrSourceFiltersIncomplete)); got != "来源筛选分组过深，部分选项未载入，暂不能应用" {
		t.Fatalf("incorrect source language label in Chinese: %q", got)
	}

	h := newHarness(t, "NONE", nil, "")
	h.a.section = sectionBrowse
	h.a.browse = &browse{
		sources:  []source{{id: "1", name: "Fictional Source", lang: "ja", ext: "Fictional Extension"}},
		srcState: loadState{loaded: true},
		extState: loadState{loaded: true},
	}
	h.tt.Close()
	h.tt = newTester(func() {
		h.a.browseView()
		h.a.browseBar()
	})
	h.tt.SetLocale("en")
	h.tt.Frame()
	for _, want := range []string{
		"Browse", "Sources", "Extensions",
		"Japanese", "Fictional Source", "Extension: Fictional Extension",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("English Browse page is missing %q; visible text: %q", want, h.tt.Texts())
		}
	}
}

func TestExtensionRowShowsLocalizedInstallText(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	e := &extension{pkg: "fake.extension", name: "Fictional Extension", lang: "en"}
	h.tt.Close()
	h.tt = newTester(func() {
		c := ui.Current()
		h.a.extRow(locales.In(c.Locale()), e)
	})
	for _, test := range []struct{ locale, install string }{
		{"zh-Hans", zh.BrowseActionInstall()},
		{"en", "Install"},
	} {
		h.tt.SetLocale(test.locale)
		h.tt.Frame()
		texts := h.tt.Texts()
		if !slices.Contains(texts, test.install) || slices.Contains(texts, "install") {
			t.Errorf("%s should show the install label %q; visible text: %q", test.locale, test.install, texts)
		}
	}
}

// Without Latest, a source has two segments. Submitting a search or switching from the sticky menu updates both the list and header selection; Popular still works.
func TestSourceTabsFollowListingWithoutLatest(t *testing.T) {
	h := browseHarness(t)
	h.post(act(func() { h.a.openSource(source{id: "1", name: "虚构图源"}, backend.Popular) }))
	h.until("source page", func() bool { p := h.a.browse.open; return p != nil && !p.loading && len(p.items) > 0 })
	p := h.a.browse.open
	search := func() {
		h.post(act(func() { h.a.searchSource(p, "作品") }))
		h.until("search results", func() bool { return p.tab == 2 && !p.loading })
		h.until("search results selected in the page header", func() bool { return segSelected(h, zh.BrowseSearchResultsTab()) })
	}
	search()
	h.click(zh.BrowseActionPopular())
	h.until("return to Popular", func() bool { return p.tab == 0 && segSelected(h, zh.BrowseActionPopular()) })
	// Submit another search from Popular when search results already exist.
	search()
	h.click(zh.BrowseActionPopular())
	h.until("Popular accessible again", func() bool { return p.tab == 0 && !p.loading })
	// Switch from the sticky menu; the header selection follows.
	search()
	h.post(act(func() { p.tab = 0; h.a.loadSourcePage(p, true) }))
	h.until("page heading updates with the menu", func() bool {
		return segSelected(h, zh.BrowseActionPopular()) && !segSelected(h, zh.BrowseSearchResultsTab())
	})
}

// segSelected reads a segment's accessibility state. A text lookup with tt.Checked would find the label inside the segment first.
func segSelected(h *harness, name string) bool {
	info, ok := h.tt.AccessNamed(name)
	return ok && info.Segment && info.Checked
}

// The Sources tab has no search field because title search lives in the sidebar. The Extensions field follows tab visibility.
func TestBrowseSearchBoxOnlyOnExtensions(t *testing.T) {
	h := browseHarness(t)
	has := func() bool {
		_, ok := h.tt.Find(zh.BrowseSearchExtensions())
		return ok
	}
	if has() {
		t.Fatal("The Sources tab showed a search box")
	}
	h.openExtensions()
	h.settle()
	h.typeInto(zh.BrowseSearchExtensions(), "星砂")
	if got := h.a.browse.query; got != "星砂" {
		t.Fatalf("extension search box value: %q", got)
	}
	h.click(zh.BrowseSourcesTab())
	h.settle()
	if has() || h.a.browse.tab != 0 {
		t.Fatal("The search box remained after switching back to Sources")
	}
}

func TestBrowseSourceHidesRedundantExtName(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.section = sectionBrowse
	h.a.browse = &browse{
		sources:  []source{{id: "1", name: "SameName", lang: "ja", ext: "SameName"}},
		srcState: loadState{loaded: true},
		extState: loadState{loaded: true},
	}
	h.tt.Close()
	h.tt = newTester(func() {
		h.a.browseView()
		h.a.browseBar()
	})
	h.tt.SetLocale("zh-Hans")
	h.tt.Frame()
	if h.tt.HasText(zh.BrowseSourceSubtitle(zh.BrowseLanguageJapanese(), "SameName")) {
		t.Errorf("redundant extension name should be omitted from source subtitle: %v", h.tt.Texts())
	}
	if !h.tt.HasText(zh.BrowseLanguageJapanese()) {
		t.Errorf("expected the Japanese language subtitle: %v", h.tt.Texts())
	}
}
