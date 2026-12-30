package app

import (
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// rect finds a button or field as assistive technology does, which passes over its tooltip.
func (h *harness) rect(label string) ui.Rect {
	h.t.Helper()
	for _, n := range h.tt.AccessAll() {
		if n.Name == label && (n.Role == ui.RoleButton || n.Role == ui.RoleToggleButton || n.Role == ui.RoleTextField) {
			return n.Bounds
		}
	}
	h.t.Fatalf("could not find %q; visible text: %q", label, h.tt.Texts())
	return ui.Rect{}
}

func searchLibrary(t *testing.T) *harness {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 12
	h.tt.Resize(float32(1280), float32(700))
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 12 })
	h.tt.Advance(time.Second)
	return h
}

func TestSearchRevealCoversButtons(t *testing.T) {
	h := searchLibrary(t)
	button, sort, check := h.rect(zh.LibrarySearch()), h.rect(h.a.librarySortAria(zh)), h.rect(zh.LibraryCheckUpdates())
	if button.W != ctrlH {
		t.Errorf("closed search is %v wide, want a %v button", button.W, ctrlH)
	}
	h.click(zh.LibrarySearch())
	h.tt.Advance(time.Second)
	if !h.tt.Focused(zh.LibrarySearch()) {
		t.Fatal("opening the search should focus its field")
	}
	field := h.rect(zh.LibrarySearch())
	if field.X < button.X || field.X > button.X+ctrlH || field.X+field.W < check.X {
		t.Errorf("open field %+v should run from the button %+v over the last control %+v", field, button, check)
	}
	before := h.a.shelf.desc
	h.tt.ClickAt(ui.Point{X: sort.X + sort.W/2, Y: sort.Y + sort.H/2})
	h.tt.Advance(time.Second)
	if !h.tt.Focused(zh.LibrarySearch()) || h.a.shelf.desc != before {
		t.Error("a press where the sort button was should reach the open field")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if r := h.rect(zh.LibrarySearch()); r != button {
		t.Errorf("Escape should close the field back to %+v, got %+v", button, r)
	}
	if !h.tt.Focused(zh.LibrarySearch()) {
		t.Error("Escape should leave the focus on the search button")
	}
	if r := h.rect(h.a.librarySortAria(zh)); r != sort {
		t.Errorf("sort button moved from %+v to %+v", sort, r)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Advance(time.Second)
	typeKeys(h.tt, "1")
	if h.a.shelf.query != "1" {
		t.Errorf("the keyboard should open the search and type into it, got %q", h.a.shelf.query)
	}
}

func TestSearchRevealKeepsQueryBesideButtons(t *testing.T) {
	h := searchLibrary(t)
	sort := h.rect(h.a.librarySortAria(zh))
	h.search("虚构作品 12")
	h.tt.Advance(time.Second)
	h.tt.ClickAt(ui.Point{X: 900, Y: 680})
	h.tt.Advance(time.Second)
	if h.tt.Focused(zh.LibrarySearch()) {
		t.Fatal("a press outside should take the focus from the field")
	}
	field := h.rect(zh.LibrarySearch())
	if field.W < 40 || field.X+field.W > sort.X {
		t.Errorf("closed field with a query is %+v, want it readable left of the sort button %+v", field, sort)
	}
	if r := h.rect(h.a.librarySortAria(zh)); r != sort {
		t.Errorf("sort button moved from %+v to %+v", sort, r)
	}
	h.click(zh.LibraryMultiSelect())
	if !h.a.picking {
		t.Error("the controls should work beside a query")
	}
	h.click(zh.LibraryMultiSelect())
	h.click(zh.CommonClearSearch())
	h.tt.Advance(time.Second)
	if r := h.rect(zh.LibrarySearch()); h.a.shelf.query != "" || r.W != ctrlH {
		t.Errorf("clearing should bring the button back, got query %q and %+v", h.a.shelf.query, r)
	}
	h.search("1")
	h.click(zh.CommonClearSearch())
	h.tt.Advance(time.Second)
	if !h.tt.Focused(zh.LibrarySearch()) {
		t.Error("clearing an open field should keep it open")
	}
}

// The keyboard follows the toolbar from left to right, also out of the field that covers the buttons.
func TestSearchRevealTabOrder(t *testing.T) {
	h := searchLibrary(t)
	focused := func(what, label string) {
		t.Helper()
		h.tt.Advance(time.Second)
		if !h.tt.Focused(label) {
			t.Fatalf("%s: the focus should be on %q", what, label)
		}
	}
	h.click(zh.LibrarySearch())
	h.tt.Key(0, ui.KeyEscape)
	focused("closed", zh.LibrarySearch())
	h.tt.Key(0, ui.KeyTab)
	focused("Tab from the button", h.a.librarySortAria(zh))
	h.tt.Key(ui.Shift, ui.KeyTab)
	focused("Shift+Tab from the sort button", zh.LibrarySearch())
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyTab)
	focused("Tab from the open field", h.a.librarySortAria(zh))
	if r := h.rect(zh.LibrarySearch()); r.W != ctrlH {
		t.Errorf("the field should close behind the focus, got %+v", r)
	}
	h.search("1")
	h.tt.Key(0, ui.KeyTab)
	focused("Tab from a query", zh.CommonClearSearch())
	h.tt.Key(0, ui.KeyTab)
	focused("Tab from the clear button", h.a.librarySortAria(zh))
}

func TestSearchRevealSubmittedEscapeCollapsesNonEmpty(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.tt.Resize(float32(1280), float32(700))
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.post(act(func() {
		h.a.section = sectionBrowse
		h.a.openSource(source{id: "1", name: "虚构图源", latest: true}, backend.Popular)
	}))
	h.until("source page", func() bool {
		return h.a.browse != nil && h.a.browse.open != nil && !h.a.browse.open.loading && len(h.a.browse.open.items) > 0
	})
	p := h.a.browse.open
	h.tt.Advance(time.Second)

	searchLabel := zh.BrowseSearchInSource("虚构图源")
	filterLabel := zh.BrowseFilter()
	hasAccess := func(label string, role ui.AccessRole) bool {
		for _, n := range h.tt.AccessAll() {
			if n.Name == label && n.Role == role {
				return true
			}
		}
		return false
	}
	focusedNode := func() (ui.AccessInfo, bool) {
		for _, n := range h.tt.AccessAll() {
			if n.Focused {
				return n, true
			}
		}
		return ui.AccessInfo{}, false
	}

	button := h.rect(searchLabel)
	filter := h.rect(filterLabel)
	if button.W != ctrlH {
		t.Fatalf("closed source search is %v wide, want %v", button.W, ctrlH)
	}

	// 1. Never submitted (p.searched == ""): typing draft "abc" then Escape during IME composition must not blur, revert, or commit.
	h.click(searchLabel)
	h.tt.Advance(time.Second)
	if !h.tt.Focused(searchLabel) {
		t.Fatal("opening source search should focus its field")
	}
	typeKeys(h.tt, "abc")
	h.tt.Advance(time.Second)
	if p.input != "abc" || p.searched != "" {
		t.Fatalf("input=%q searched=%q, want %q / %q", p.input, p.searched, "abc", "")
	}
	if hasAccess(filterLabel, ui.RoleButton) {
		t.Fatal("filter button should be AccessHidden while search capsule is open")
	}
	reqsComposing := h.fake.Requests("FetchSourceManga")
	h.tt.Compose("か", 1)
	h.tt.KeyPress(0, ui.KeyEscape)
	h.tt.KeyRelease(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if !h.tt.Focused(searchLabel) || p.input != "abc" || p.searched != "" || h.fake.Requests("FetchSourceManga") != reqsComposing {
		t.Fatalf("Escape while composing blurred, changed input, or submitted: focused=%v input=%q searched=%q reqs=%d/%d",
			h.tt.Focused(searchLabel), p.input, p.searched, h.fake.Requests("FetchSourceManga"), reqsComposing)
	}
	h.tt.Compose("", 0)

	// Explicit non-composing Escape with no prior submitted query cancels draft to "", collapses to 36x36 button, and focuses it.
	reqsBefore := h.fake.Requests("FetchSourceManga")
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if p.input != "" || p.searched != "" {
		t.Errorf("Escape on unsubmitted draft should revert to empty: input=%q searched=%q", p.input, p.searched)
	}
	if h.fake.Requests("FetchSourceManga") != reqsBefore {
		t.Errorf("Escape on unsubmitted draft triggered search request: got %d, want %d", h.fake.Requests("FetchSourceManga"), reqsBefore)
	}
	if r := h.rect(searchLabel); r != button {
		t.Errorf("Escape on unsubmitted draft should close back to %+v, got %+v", button, r)
	}
	if !h.tt.Focused(searchLabel) || !hasAccess(searchLabel, ui.RoleButton) {
		t.Fatal("Escape on unsubmitted draft should move focus to the visible 36x36 search button")
	}
	if !hasAccess(filterLabel, ui.RoleButton) {
		t.Fatal("filter button should return to AccessAll after unsubmitted draft Escape")
	}

	// 2. Submit query A ("作品 1"), then edit uncommitted draft B ("作品 12"):
	//    normal blur (outside click and Tab) preserves draft B without issuing a new request.
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Advance(time.Second)
	typeKeys(h.tt, "作品 1")
	h.tt.Key(0, ui.KeyEnter)
	h.until("submitted search", func() bool { return !p.loading && p.searched == "作品 1" && len(p.items) > 0 })
	reqs := h.fake.Requests("FetchSourceManga")
	submittedTitles := titles(p.items)
	openField := h.rect(searchLabel)

	typeKeys(h.tt, "2")
	h.tt.Advance(time.Second)
	if p.input != "作品 12" {
		t.Fatalf("draft input = %q, want %q", p.input, "作品 12")
	}
	// Normal blur via outside click keeps uncommitted draft B.
	h.tt.ClickAt(ui.Point{X: 900, Y: 680})
	h.tt.Advance(time.Second)
	if p.input != "作品 12" || p.searched != "作品 1" {
		t.Errorf("outside-click blur should preserve draft B: input=%q searched=%q", p.input, p.searched)
	}
	if h.fake.Requests("FetchSourceManga") != reqs {
		t.Errorf("outside-click blur triggered search request: got %d, want %d", h.fake.Requests("FetchSourceManga"), reqs)
	}
	// Normal blur via Tab also keeps uncommitted draft B and moves focus to filter.
	h.click(searchLabel)
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyTab)
	h.tt.Advance(time.Second)
	if p.input != "作品 12" || p.searched != "作品 1" {
		t.Errorf("Tab blur should preserve draft B: input=%q searched=%q", p.input, p.searched)
	}
	if !h.tt.Focused(filterLabel) {
		t.Errorf("Tab from open submitted field should focus %q", filterLabel)
	}

	// 3. Explicit non-composing Escape on draft B ("作品 12") restores submitted A ("作品 1"),
	//    collapses to compact width, keeps A's results without a new request, and keeps meaningful toolbar focus & Tab order.
	h.click(searchLabel)
	h.tt.Advance(time.Second)
	if !h.tt.Focused(searchLabel) {
		t.Fatal("clicking compact field should focus and expand it")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if p.input != "作品 1" || p.searched != "作品 1" {
		t.Errorf("Escape on draft B should restore A: input=%q searched=%q, want %q / %q", p.input, p.searched, "作品 1", "作品 1")
	}
	fieldVal := ""
	for _, n := range h.tt.AccessAll() {
		if n.Name == searchLabel && n.Role == ui.RoleTextField {
			fieldVal = n.Value
			break
		}
	}
	if fieldVal != "作品 1" {
		t.Errorf("collapsed TextField accessible value = %q, want %q", fieldVal, "作品 1")
	}
	if h.fake.Requests("FetchSourceManga") != reqs || len(p.items) != len(submittedTitles) {
		t.Errorf("Escape altered submitted search results: reqs=%d (want %d), items=%d (want %d)",
			h.fake.Requests("FetchSourceManga"), reqs, len(p.items), len(submittedTitles))
	}
	if h.tt.Focused(searchLabel) {
		t.Fatal("Escape on non-empty submitted search should blur the field and not focus the hidden search button")
	}
	if hasAccess(searchLabel, ui.RoleButton) {
		t.Fatal("hidden search button should stay AccessHidden while compact field holds submitted query")
	}
	closedField := h.rect(searchLabel)
	if closedField.W >= openField.W || closedField.W < 40 || closedField.W > searchRestW || closedField.X+closedField.W > filter.X {
		t.Errorf("collapsed field %+v should shrink from %+v to compact width left of filter %+v", closedField, openField, filter)
	}
	if !hasAccess(filterLabel, ui.RoleButton) {
		t.Fatal("filter button should return to AccessAll after Escape collapses the search capsule")
	}
	if r := h.rect(filterLabel); r != filter {
		t.Errorf("filter button moved from %+v to %+v", filter, r)
	}
	if !h.tt.Focused(filterLabel) {
		got, ok := focusedNode()
		t.Fatalf("Escape on non-empty submitted search should move focus to visible %q, got focused=%v (%+v)", filterLabel, ok, got)
	}

	// Verify natural Tab / Shift+Tab navigation after non-empty collapse without accidentally re-expanding the capsule.
	h.tt.Key(0, ui.KeyTab)
	h.tt.Advance(time.Second)
	if h.tt.Focused(searchLabel) {
		t.Fatal("Tab after non-empty collapse must not re-expand the search capsule")
	}
	if r := h.rect(searchLabel); r != closedField {
		t.Errorf("Tab after non-empty collapse changed collapsed field rect from %+v to %+v", closedField, r)
	}
	if n, ok := focusedNode(); !ok || n.Name == filterLabel {
		t.Errorf("Tab after non-empty collapse should advance focus past %q, got focused=%v (%+v)", filterLabel, ok, n)
	}
	h.tt.Key(ui.Shift, ui.KeyTab)
	h.tt.Advance(time.Second)
	if !h.tt.Focused(filterLabel) {
		t.Errorf("Shift+Tab should return focus to %q", filterLabel)
	}

	// 4. Escape when input already matches submitted A ("作品 1") also collapses to compact state and preserves A.
	h.click(searchLabel)
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if p.input != "作品 1" || p.searched != "作品 1" || h.fake.Requests("FetchSourceManga") != reqs {
		t.Errorf("Escape on matching submitted query altered state: input=%q searched=%q reqs=%d", p.input, p.searched, h.fake.Requests("FetchSourceManga"))
	}
	if r := h.rect(searchLabel); r != closedField {
		t.Errorf("Escape on matching submitted query should keep compact rect %+v, got %+v", closedField, r)
	}
	if !h.tt.Focused(filterLabel) {
		t.Errorf("Escape on matching submitted query should focus %q", filterLabel)
	}

	// 5. After submitting an empty query (p.searched == ""), Escape on empty field collapses to 36x36 button and focuses it.
	h.click(searchLabel)
	h.tt.Advance(time.Second)
	h.tt.Key(0, ui.KeyEnd)
	for range len([]rune(p.input)) {
		h.tt.Key(0, ui.KeyBackspace)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("empty submitted search", func() bool { return !p.loading && p.searched == "" })
	h.tt.Advance(time.Second)
	if p.input != "" {
		t.Fatalf("expected empty input after submitting empty search, got %q", p.input)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if r := h.rect(searchLabel); r != button {
		t.Errorf("empty Escape should close back to %+v, got %+v", button, r)
	}
	if !h.tt.Focused(searchLabel) || !hasAccess(searchLabel, ui.RoleButton) {
		t.Fatal("empty Escape should leave focus on the visible search button")
	}
}

// Live search (Submitted: false) keeps its two-step Escape behavior: first Escape clears, second closes to the button.
func TestSearchRevealLiveEscapeRegression(t *testing.T) {
	h := searchLibrary(t)
	button := h.rect(zh.LibrarySearch())
	h.search("虚构作品 1")
	h.tt.Advance(time.Second)
	if h.a.shelf.query != "虚构作品 1" || !h.tt.Focused(zh.LibrarySearch()) {
		t.Fatalf("unexpected library search state: query=%q focused=%v", h.a.shelf.query, h.tt.Focused(zh.LibrarySearch()))
	}
	// First Escape clears the live search query and keeps the field open and focused.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if h.a.shelf.query != "" || !h.tt.Focused(zh.LibrarySearch()) {
		t.Fatalf("first Escape on live search should clear and keep focus: query=%q focused=%v", h.a.shelf.query, h.tt.Focused(zh.LibrarySearch()))
	}
	// Second Escape on the now-empty field closes back to the 36x36 search button with focus on it.
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Advance(time.Second)
	if r := h.rect(zh.LibrarySearch()); r != button {
		t.Errorf("second Escape on live search should close to %+v, got %+v", button, r)
	}
	if !h.tt.Focused(zh.LibrarySearch()) {
		t.Fatal("second Escape on live search should leave focus on the search button")
	}
}

// Escape while an IME is composing inside kitTextInput must not clear drafts or leak to
// ancestor menu handlers, filter-drill OverlayShortcuts, or global mainEscape.
func TestKitTextInputComposingEscapeDoesNotLeak(t *testing.T) {
	t.Run("menuSearch", func(t *testing.T) {
		a := &app{}
		items := make([]menuChoice, 15)
		for i := range items {
			items[i] = menuChoice{label: fmt.Sprintf("虚构分类 %d", i+1)}
		}
		tt := newTester(func() {
			themeScope(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(40)).Children(func() {
					btn := ui.Button("筛选分类")
					a.choiceMenu("composing-esc-menu", btn, style.AnchorTopLeft, "分类菜单", popSource{glass: true}, items)
				})
			})
		})
		defer tt.Close()
		setPrefs(tt, ui.Preferences{ReduceMotion: true, TextScale: 1})
		tt.Frame()

		if err := tt.Focus("筛选分类"); err != nil {
			t.Fatalf("focus anchor: %v", err)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		tt.Advance(50 * time.Millisecond)

		m := a.menus["composing-esc-menu"]
		if m == nil || !m.open || !tt.Focused(zh.CommonSearch()) {
			t.Fatalf("searchable menu did not open with focus on search: open=%v focused=%v", m != nil && m.open, tt.Focused(zh.CommonSearch()))
		}
		typeKeys(tt, "虚构")
		tt.Frame()
		if m.query != "虚构" {
			t.Fatalf("menu query = %q, want %q", m.query, "虚构")
		}

		// Composing Escape reaching the UI engine (KeyPress bypasses Tester.Key's composingKey filter)
		// must keep the menu open, preserve the draft, and keep focus on menuSearch.
		tt.Compose("か", 1)
		tt.KeyPress(0, ui.KeyEscape)
		tt.KeyRelease(0, ui.KeyEscape)
		tt.Advance(50 * time.Millisecond)
		if !m.open {
			t.Fatal("Escape while composing closed the searchable menu")
		}
		if m.query != "虚构" {
			t.Errorf("Escape while composing altered menu query to %q, want %q", m.query, "虚构")
		}
		if !tt.Focused(zh.CommonSearch()) {
			t.Fatal("Escape while composing moved focus off menuSearch")
		}
		tt.Compose("", 0)

		// Non-composing two-step Escape: first clears query, second closes menu.
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if !m.open || m.query != "" || !tt.Focused(zh.CommonSearch()) {
			t.Fatalf("first non-composing Escape should clear query and keep menu open: open=%v query=%q focused=%v", m.open, m.query, tt.Focused(zh.CommonSearch()))
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
		if m.open {
			t.Fatal("second non-composing Escape should close the menu")
		}
	})

	t.Run("filterSearch", func(t *testing.T) {
		children := make([]map[string]any, 12)
		for i := range children {
			children[i] = map[string]any{"__typename": "CheckBoxFilter", "name": fmt.Sprintf("标签 %d", i+1), "checkBoxDefault": false}
		}
		h, p := sourcePanelHarnessWith(t, []map[string]any{
			{"__typename": "GroupFilter", "name": "题材", "filters": children},
			{"__typename": "SortFilter", "name": "顺序", "values": []string{"编号"}, "sortDefault": nil},
		})
		h.click(zh.FilterOpenRow("题材", zh.BrowseFilterAny()))
		h.until("drilled into group", func() bool { return h.tt.HasText("标签 1") })

		searchLabel := zh.BrowseFilterFind()
		fieldVal := func() (string, bool) {
			for _, n := range h.tt.AccessAll() {
				if n.Name == searchLabel && n.Role == ui.RoleTextField {
					return n.Value, true
				}
			}
			return "", false
		}
		h.click(searchLabel)
		h.tt.Frame()
		if !h.tt.Focused(searchLabel) {
			t.Fatalf("clicking %q should focus filterSearch", searchLabel)
		}
		typeKeys(h.tt, "标签 1")
		h.tt.Frame()
		if v, ok := fieldVal(); !ok || v != "标签 1" {
			t.Fatalf("filterSearch value = %q (ok=%v), want %q", v, ok, "标签 1")
		}

		// Composing Escape reaching the UI engine must not pop the filter drill level, close the panel, or clear the draft.
		h.tt.Compose("か", 1)
		h.tt.KeyPress(0, ui.KeyEscape)
		h.tt.KeyRelease(0, ui.KeyEscape)
		h.tt.Advance(50 * time.Millisecond)
		if !p.filters.editing {
			t.Fatal("Escape while composing closed the filter panel")
		}
		if v, ok := fieldVal(); !ok || v != "标签 1" {
			t.Fatalf("Escape while composing popped filter level or altered draft: value=%q ok=%v", v, ok)
		}
		if !h.tt.Focused(searchLabel) {
			t.Fatal("Escape while composing moved focus off filterSearch")
		}
		h.tt.Compose("", 0)

		// Non-composing two-step Escape: first clears query, second pops back to root filter level.
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		if v, ok := fieldVal(); !ok || v != "" || !p.filters.editing {
			t.Fatalf("first non-composing Escape should clear filterSearch and stay in child level: value=%q ok=%v editing=%v", v, ok, p.filters.editing)
		}
		h.tt.Key(0, ui.KeyEscape)
		h.until("returned to root filter level", func() bool { return hasLabel(h, zh.FilterOpenRow("题材", zh.BrowseFilterAny())) })
		if !p.filters.editing {
			t.Fatal("second non-composing Escape should pop to root level without closing the panel")
		}
	})

	t.Run("mainEscape", func(t *testing.T) {
		h := searchLibrary(t)
		h.click(zh.LibraryMultiSelect())
		h.tt.Frame()
		if !h.a.picking {
			t.Fatal("expected library multi-select to be active")
		}
		h.search("1")
		h.tt.Advance(time.Second)

		// Composing Escape reaching the UI engine must not clear query, collapse search, or leak to global mainEscape (which exits picking).
		h.tt.Compose("か", 1)
		h.tt.KeyPress(0, ui.KeyEscape)
		h.tt.KeyRelease(0, ui.KeyEscape)
		h.tt.Advance(50 * time.Millisecond)
		if !h.a.picking {
			t.Fatal("Escape while composing leaked to global mainEscape and exited library multi-select")
		}
		if h.a.shelf.query != "1" || !h.tt.Focused(zh.LibrarySearch()) {
			t.Fatalf("Escape while composing altered search state: query=%q focused=%v", h.a.shelf.query, h.tt.Focused(zh.LibrarySearch()))
		}
		h.tt.Compose("", 0)
	})
}

// Before the capsule has grown over them, the fading buttons must not take a press.
func TestSearchRevealShieldsFadingButtons(t *testing.T) {
	h := searchLibrary(t)
	multi := h.rect(zh.LibraryMultiSelect())
	h.click(zh.LibrarySearch())
	h.tt.ClickAt(multi.Center())
	h.tt.Advance(time.Second)
	if h.a.picking || !h.tt.Focused(zh.LibrarySearch()) {
		t.Errorf("a press on a fading button reached it (picking %v) or closed the search", h.a.picking)
	}
}

// A reversal on the way must end like a plain open or close.
func TestSearchRevealReverses(t *testing.T) {
	h := searchLibrary(t)
	button := h.rect(zh.LibrarySearch())
	for range 3 {
		h.click(zh.LibrarySearch())
		h.tt.Advance(80 * time.Millisecond)
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Advance(48 * time.Millisecond)
	}
	h.tt.Advance(time.Second)
	if r := h.rect(zh.LibrarySearch()); r != button {
		t.Errorf("search settled at %+v, want %+v", r, button)
	}
	h.click(h.a.librarySortAria(zh))
	h.until("sort menu", func() bool { return h.tt.HasText(librarySortLabel(zh, librarySorts[1].key)) })
}

// The pointer rests on the field it opened; the hover wash would turn the glass into the color of the page.
func TestSearchRevealStaysBrightUnderPointer(t *testing.T) {
	useGlassStyle(t, glassRegular)
	h := searchLibrary(t)
	h.tt.SetDark(false)
	r := h.rect(zh.LibrarySearch())
	h.click(zh.LibrarySearch())
	h.tt.Advance(time.Second)
	x, y := int(r.X+r.W/2), int(r.Y+5)
	fullGlass(t)
	setForTest(t, &glassTestClips, samplePointClips(image.Pt(x, y)))
	h.tt.MoveTo(ui.Point{X: r.X + r.W/2 + 1, Y: r.Y + r.H/2})
	h.tt.Advance(time.Second)
	img := h.tt.Image()
	if field, page := img.RGBAAt(x, y), img.RGBAAt(int(r.X)-6, y); colorGap(field, page) < 6 {
		t.Errorf("open field is %v on a page of %v; it should stand out", field, page)
	}
}

func TestSearchRevealFitsNarrowWindow(t *testing.T) {
	for _, lang := range []string{"zh-Hans", "en"} {
		t.Run(lang, func(t *testing.T) {
			h := searchLibrary(t)
			h.tt.SetLocale(lang)
			m := locales.In(lang)
			h.tt.Resize(860, 700)
			check := func(label, tab string) {
				t.Helper()
				h.until(label, func() bool { _, ok := h.tt.Find(label); return ok })
				h.click(label)
				h.tt.Advance(time.Second)
				r := h.rect(label)
				if r.W < 120 || r.X+r.W > 860-shelfRight {
					t.Errorf("open %q is %+v, want it usable inside the page", label, r)
				}
				if tb, ok := h.tt.Find(tab); tab != "" && ok && tb.X+tb.W > r.X {
					t.Errorf("open %q at %+v overlaps tab %q at %+v", label, r, tab, tb)
				}
			}
			check(m.LibrarySearch(), "")
			h.post(act(func() { h.a.section = sectionHistory }))
			check(m.HistorySearch(), "")
		})
	}
}

// TestSearchRevealVideo records the library toolbar at its real speed: open and close, then with a query, then a quick reversal.
// Set SUKIMI_SEARCH_VIDEO to a directory to enable it; it needs ffmpeg and shades glass on the CPU.
func TestSearchRevealVideo(t *testing.T) {
	dir := os.Getenv("SUKIMI_SEARCH_VIDEO")
	if dir == "" {
		t.Skip("Only exports previews when SUKIMI_SEARCH_VIDEO is set")
	}
	const width = 960
	strip := ui.Rect{X: pageLeft - 16, Y: 74, W: width - pageLeft + 16, H: 72}
	for _, dark := range []bool{false, true} {
		useGlassStyle(t, glassRegular)
		h := searchLibrary(t)
		h.tt.Resize(width, 700)
		h.tt.SetScale(2)
		h.tt.SetDark(dark)
		setPrefs(h.tt, ui.Preferences{TextScale: 1})
		h.tt.Advance(time.Second)
		fullGlass(t)
		setForTest(t, &glassTestClips, []ui.Rect{strip})
		tmp, n := t.TempDir(), 0
		play := func(frames int) {
			for range frames {
				h.tt.Frame()
				writePNG(t, filepath.Join(tmp, fmt.Sprintf("%04d.png", n)), cropDIP(h.tt, width, strip.X, strip.Y, strip.W, strip.H))
				n++
			}
		}
		center := h.rect(zh.LibrarySearch()).Center()
		outside := ui.Point{X: 700, Y: 690}
		press := func(p ui.Point, frames int) {
			h.tt.MoveTo(p)
			h.tt.Press(p, 0)
			play(4)
			h.tt.Release(p)
			play(frames)
		}
		play(30)
		press(center, 70)
		h.tt.Key(0, ui.KeyEscape)
		play(70)
		press(center, 50)
		for _, r := range "虚构作品" {
			typeKeys(h.tt, string(r))
			play(9)
		}
		play(30)
		press(outside, 70)
		h.click(zh.CommonClearSearch())
		play(60)
		press(center, 6)
		h.tt.Key(0, ui.KeyEscape)
		play(60)
		name := "search-" + pickString(dark, "dark", "light")
		cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", "62.5", // Tester.Frame moves 16 ms.
			"-i", filepath.Join(tmp, "%04d.png"), "-c:v", "libx264", "-crf", "14", "-pix_fmt", "yuv420p", filepath.Join(dir, name+".mp4"))
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %s: %v: %s", name, err, b)
		}
	}
}

func measureExpandBar36f(t *testing.T, reduceMotion bool) ui.Stats {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 12
	h.tt.Resize(1280, 800)
	h.tt.SetScale(2)
	setPrefs(h.tt, ui.Preferences{ReduceMotion: reduceMotion, TextScale: 1})
	h.connect()
	h.until("library", func() bool { return len(h.a.visible) == 12 })
	h.tt.Advance(time.Second)

	center := h.rect(zh.LibrarySearch()).Center()
	before := h.tt.Stats()
	h.tt.ClickAt(center)
	for range 18 {
		h.tt.Frame()
	}
	h.tt.Key(0, ui.KeyEscape)
	for range 18 {
		h.tt.Frame()
	}
	after := h.tt.Stats()
	return ui.Stats{
		Frames:   after.Frames - before.Frames,
		Made:     after.Made - before.Made,
		Measured: after.Measured - before.Measured,
		Arranged: after.Arranged - before.Arranged,
		Shaped:   after.Shaped - before.Shaped,
		Painted:  after.Painted - before.Painted,
		Reused:   after.Reused - before.Reused,
		Moved:    after.Moved - before.Moved,
		Bindings: after.Bindings - before.Bindings,
		Hovers:   after.Hovers - before.Hovers,
		Restyled: after.Restyled - before.Restyled,
		Layers:   after.Layers - before.Layers,
	}
}

func TestExpandBlurRadius(t *testing.T) {
	cases := []struct {
		name string
		v    float32
		want float32
	}{
		{"negative", -0.2, 0},
		{"zero", 0, 0},
		{"below_fade_cutoff", 0.04, 0},
		{"at_fade_cutoff", expandBlurMinFade, 0},
		{"above_fade_cutoff", 0.1, expandBlur * 0.9},
		{"midpoint", 0.5, expandBlur * 0.5},
		{"just_above_blur_min", 0.9, expandBlur * 0.1},
		{"below_blur_min", 0.95, 0},
		{"near_one", 0.99, 0},
		{"one", 1, 0},
		{"above_one", 1.2, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := expandBlurRadius(tc.v)
			if diff := got - tc.want; diff < -1e-4 || diff > 1e-4 {
				t.Errorf("expandBlurRadius(%v) = %v, want %v", tc.v, got, tc.want)
			}
		})
	}
}

func TestSearchRevealAnimationWorkBudget(t *testing.T) {
	anim := measureExpandBar36f(t, false)
	rm := measureExpandBar36f(t, true)
	af := float64(max(anim.Frames, 1))
	rf := float64(max(rm.Frames, 1))
	t.Logf("anim@2x (%df): Meas/f=%.2f Arr/f=%.2f Restyle/f=%.2f Bind/f=%.2f Paint/f=%.2f Layers/f=%.2f",
		anim.Frames, float64(anim.Measured)/af, float64(anim.Arranged)/af, float64(anim.Restyled)/af, float64(anim.Bindings)/af, float64(anim.Painted)/af, float64(anim.Layers)/af)
	t.Logf("reduceMotion@2x (%df): Meas/f=%.2f Arr/f=%.2f Restyle/f=%.2f Bind/f=%.2f Paint/f=%.2f Layers/f=%.2f",
		rm.Frames, float64(rm.Measured)/rf, float64(rm.Arranged)/rf, float64(rm.Restyled)/rf, float64(rm.Bindings)/rf, float64(rm.Painted)/rf, float64(rm.Layers)/rf)

	if got := float64(anim.Bindings) / af; got >= 10.0 {
		t.Errorf("anim Bindings/f = %.2f, want < 10.0 (bar.MinWidth should not subscribe to grow when closed >= o.Width)", got)
	}
	if anim.Layers > 20 {
		t.Errorf("anim Layers = %d over %d frames (%.2f/f), want <= 20 (blur threshold should clip near-zero and faded layers)", anim.Layers, anim.Frames, float64(anim.Layers)/af)
	}
	if rm.Layers != 0 {
		t.Errorf("reduceMotion Layers = %d, want 0", rm.Layers)
	}
	if rm.Frames > 4 {
		t.Errorf("reduceMotion Frames = %d, want <= 4", rm.Frames)
	}
}
