package app

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func sourceIslandRefreshFixture(tb testing.TB) (*sourcePage, *ui.Tester) {
	tb.Helper()
	resetEpoch()
	p := &sourcePage{src: source{id: "1", name: "虚构来源", lang: "zh", latest: true}, items: benchLibrary(24), page: 1}
	a := &app{cfg: &config{}, section: sectionBrowse, browse: &browse{open: p}, reduceMotion: true, stripsUnder: ui.NewSignal(0)}
	tt := newTester(func() {
		a.sourceView(p)
		a.sourceBar(p)
	})
	tb.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	p.list.ScrollToEnd()
	tt.Advance(100 * time.Millisecond)
	if _, ok := tt.AccessNamed(zh.SettingsPickerAria(zh.BrowseSourceList(), zh.BrowseActionPopular())); !ok {
		tb.Fatalf("source island not visible: %q", tt.Texts())
	}
	return p, tt
}

func sourceRetryRefreshFixture(tb testing.TB) (*sourcePage, *ui.Tester) {
	tb.Helper()
	a, tt := gridRefreshFixture(tb, sectionBrowse, 1)
	p := a.browse.open
	p.page, p.more, p.err = 1, true, locales.Messages.BrowseSourceResponseIncomplete
	touch()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessNamed(zh.CommonRetry()); !ok {
		tb.Fatalf("source retry not visible: %q", tt.Texts())
	}
	return p, tt
}

// MyGo can restore focus by path even when the focused accessibility node was replaced.
func checkSourceCoverFocus(t *testing.T, tt *ui.Tester, role ui.AccessRole, label string) {
	t.Helper()
	before, ok := tt.AccessByRole(role, label)
	if !ok || !before.Focused {
		t.Fatalf("%q did not have focus before cover refresh", label)
	}
	touchCovers()
	tt.Frame()
	if after, ok := tt.AccessByRole(role, label); !ok || !after.Focused || after.ID != before.ID {
		t.Errorf("cover refresh changed %q from node %d to %d, focused %v", label, before.ID, after.ID, after.Focused)
	}
}

func TestSourceIslandCoverRefresh(t *testing.T) {
	p, tt := sourceIslandRefreshFixture(t)
	p.setSearch("星图")
	touch()
	tt.Frame()
	label := zh.SettingsPickerAria(zh.BrowseSourceList(), zh.BrowseSearchResultsTab())
	if err := tt.Focus(label); err != nil {
		t.Fatal(err)
	}
	checkSourceCoverFocus(t, tt, ui.RoleButton, label)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(50 * time.Millisecond)
	tt.Key(0, ui.KeyDown)
	checkSourceCoverFocus(t, tt, ui.RoleMenuItem, zh.BrowseActionLatest())
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if p.tab != 1 || !tt.HasText(zh.BrowseConnectBeforeBrowse()) {
		t.Fatalf("selecting Latest without a connection: tab %d, %q", p.tab, tt.Texts())
	}
	checkReactiveInvariants(t, tt)
}

func TestSourceFooterCoverRefresh(t *testing.T) {
	p, tt := sourceRetryRefreshFixture(t)
	if err := tt.Focus(zh.CommonRetry()); err != nil {
		t.Fatal(err)
	}
	checkSourceCoverFocus(t, tt, ui.RoleButton, zh.CommonRetry())
	tt.SetLocale("en")
	tt.Frame()
	en := locales.In("en")
	if !tt.HasText(en.BrowseSourceResponseIncomplete()) || !tt.HasText(en.CommonRetry()) {
		t.Fatalf("stale error after locale change: %q", tt.Texts())
	}
	p.loading, p.err = true, nil
	touch()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleProgress, en.CommonLoading()); !ok || tt.HasText(en.CommonRetry()) {
		t.Fatalf("missing progress or stale retry: %q", tt.Texts())
	}
	p.items, p.loading, p.more = nil, false, false
	p.setSearch("星图")
	touch()
	tt.Frame()
	tt.Frame()
	if !tt.HasText(en.CommonNoSearchResults()) {
		t.Fatalf("missing empty search state: %q", tt.Texts())
	}
	checkReactiveInvariants(t, tt)
}

func BenchmarkSourceCoverRefresh(b *testing.B) {
	for _, tc := range []struct {
		name string
		view func(testing.TB) (*sourcePage, *ui.Tester)
	}{{"island", sourceIslandRefreshFixture}, {"retry", sourceRetryRefreshFixture}} {
		b.Run(tc.name, func(b *testing.B) {
			_, tt := tc.view(b)
			before := tt.Stats()
			b.ReportAllocs()
			for b.Loop() {
				touchCovers()
				tt.Frame()
			}
			b.ReportMetric(float64(tt.Stats().Made-before.Made)/float64(b.N), "nodes/op")
		})
	}
}
