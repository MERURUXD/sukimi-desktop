package app

import (
	"github.com/egoist/mygo/ui"
	"os"
	"slices"
	"testing"
)

func prefsSheetHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.openSourcePreferences("1")
	h.a.prefsOpen = true
	h.until("settings panel", func() bool { return h.tt.HasText("保留彩图") })
	return h
}

// The title itself is not clickable. Locate the control on the right using row height and the panel's right edge.
func clickPrefControl(h *harness, name string) {
	h.t.Helper()
	r, ok := h.tt.Find(name)
	if !ok {
		h.t.Fatalf("Did not find %q; visible text %q", name, h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: 500 + 280 - 20 - 24, Y: r.Y + r.H/2})
	h.tt.Frame()
}

func typePref(h *harness, name, text string) {
	h.t.Helper()
	r, ok := h.tt.Find(name)
	if !ok {
		h.t.Fatalf("Did not find %q; visible text %q", name, h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: 500, Y: r.Y + r.H + 10 + 18})
	h.tt.Frame()
	typeKeys(h.tt, text)
}

func TestSourcePrefsSheetWritesEachKind(t *testing.T) {
	h := prefsSheetHarness(t)
	p := h.a.sourcePrefs
	if h.tt.HasText("隐藏项") {
		t.Fatal("Hidden preference was displayed")
	}
	clickPrefControl(h, "紧凑页码")
	h.until("switch", func() bool {
		return !p.writing && sourcePreferenceFind(t, p, "compact").value == sourcePreferenceBool(true)
	})
	h.click("中文")
	h.until("multi-select", func() bool {
		v, _ := sourcePreferenceFind(t, p, "languages").value.(sourcePreferenceMulti)
		return !p.writing && slices.Equal([]string(v), []string{"zh"})
	})
	h.click(zh.SettingsPickerAria("图片质量", "retired"))
	h.until("menu", func() bool { return len(h.a.menus) > 0 })
	h.click("标准")
	h.until("single selection", func() bool {
		return !p.writing && sourcePreferenceFind(t, p, "quality").value == sourcePreferenceText("std")
	})
	typePref(h, "站点域名", "https://mirror.example.test")
	h.until("draft", func() bool { return h.tt.HasText(zh.BrowseSourcePreferenceUndo()) })
	if sourcePreferenceFind(t, p, "domain").value != sourcePreferenceText("") {
		t.Fatal("Text preference was written without clicking Save")
	}
	h.click(zh.BrowseSourcePreferenceSave())
	h.until("text", func() bool {
		return !p.writing && sourcePreferenceFind(t, p, "domain").value == sourcePreferenceText("https://mirror.example.test")
	})
	if h.tt.HasText(zh.BrowseSourcePreferenceUndo()) || !h.tt.HasText(zh.BrowseSourcePreferencesSaved()) {
		t.Fatal("Draft actions remained visible or no saved notice appeared after saving")
	}
}

func TestSourcePrefsSheetUndoDraft(t *testing.T) {
	h := prefsSheetHarness(t)
	// One accessible label and one visible title.
	named, n := zh.BrowseSourcePreferencesTitleNamed(h.a.sourcePrefs.title), 0
	for _, text := range h.tt.Texts() {
		if text == named {
			n++
		}
	}
	if h.a.sourcePrefs.title == "" || n != 2 {
		t.Errorf("After loading, the dialog title should include the source name (%q appears %d times); visible text: %q", named, n, h.tt.Texts())
	}
	typePref(h, "站点域名", "x")
	h.until("draft", func() bool { return h.tt.HasText(zh.BrowseSourcePreferenceUndo()) })
	h.click(zh.BrowseSourcePreferenceUndo())
	h.until("undo", func() bool {
		return !h.tt.HasText(zh.BrowseSourcePreferenceUndo()) && sourcePreferenceFind(t, h.a.sourcePrefs, "domain").draft == ""
	})
}

func TestSourcePrefsSheetVisual(t *testing.T) {
	if os.Getenv("SUKIMI_UI_ARTIFACTS") == "" {
		t.Skip("run only when exporting UI screenshots")
	}
	h := prefsSheetHarness(t)
	saveShot(t, h, "source-prefs.png")
	typePref(h, "站点域名", "https://mirror.example.test")
	h.until("draft", func() bool { return h.tt.HasText(zh.BrowseSourcePreferenceUndo()) })
	saveShot(t, h, "source-prefs-draft.png")
}

func TestSourcePrefsSheetEnglish(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.sourcePrefs = &sourcePreferences{
		sourceID: "1",
		title:    "Fictional Source",
		state:    loadState{loaded: true},
		items: []sourcePreference{{
			position: 0,
			kind:     sourcePrefText,
			key:      "domain",
			title:    "Domain",
			summary:  "Mirror address",
			visible:  true,
			enabled:  true,
			value:    sourcePreferenceText(""),
			draft:    "https://mirror.example.test",
		}},
	}
	h.a.prefsOpen = true
	h.tt = newTester(h.a.sourcePrefsSheet)
	t.Cleanup(h.tt.Close)
	h.tt.SetLocale("en")
	h.tt.Frame()
	for _, want := range []string{
		"Fictional Source settings", "Domain", "Mirror address", "Undo", "Save",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("English source settings are missing %q; visible text: %q", want, h.tt.Texts())
		}
	}
	if h.tt.HasText("undo-preference") {
		t.Errorf("The UI exposed an internal button identifier; UI text: %q", h.tt.Texts())
	}
}

// Typing into source settings while external touch calls occur must not rebuild the field or steal focus.
func TestSourcePrefsTypingKeepsFocus(t *testing.T) {
	h := prefsSheetHarness(t)
	typePref(h, "站点域名", "ab")
	touch()
	h.tt.Frame()
	typeKeys(h.tt, "cd")
	h.tt.Frame()
	if got := sourcePreferenceFind(t, h.a.sourcePrefs, "domain").draft; got != "abcd" {
		t.Fatalf("External refresh interrupted typing in source settings: got %q, want %q", got, "abcd")
	}
}
