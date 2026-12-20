package locales

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"
)

func TestEnglishCatalogIsComplete(t *testing.T) {
	source := catalogEntries(t, "zh-Hans")
	english := catalogEntries(t, "en")
	if !slices.Equal(slices.Sorted(maps.Keys(source)), slices.Sorted(maps.Keys(english))) {
		t.Fatal("Simplified Chinese and English catalogs must contain the same set of messages")
	}
	for key, zh := range source {
		if !maps.Equal(argNames(t, zh), argNames(t, english[key])) {
			t.Errorf("Simplified Chinese and English placeholders differ for %s", key)
		}
	}
}

func catalogEntries(t *testing.T, tag string) map[string]string {
	t.Helper()
	data, err := files.ReadFile(tag + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	messages := make(map[string]string)
	for key, value := range raw {
		if strings.HasPrefix(key, "@") {
			continue
		}
		var message string
		if err := json.Unmarshal(value, &message); err != nil || strings.TrimSpace(message) == "" {
			t.Fatalf("%s has invalid text for %s", tag, key)
		}
		messages[key] = message
	}
	return messages
}

func argNames(t *testing.T, text string) map[string]bool {
	t.Helper()
	message, err := i18n.ParseMessage(text)
	if err != nil {
		t.Fatal(err)
	}
	names := make(map[string]bool)
	for _, arg := range message.Args() {
		names[arg.Name] = true
	}
	return names
}

// Check only the catalog choices promised by the app. Dates and numbers may still use separate regional formats.
func TestCatalogLanguageFallback(t *testing.T) {
	for _, tag := range []string{"en-XA", "ar-XB"} {
		if lang := In(tag).CatalogLanguage(); lang != Catalog.Source() {
			t.Errorf("Pseudo-locale %q should use the source catalog; got %q", tag, lang)
		}
	}
	for tag, want := range map[string]string{
		"": "书库", "zh-CN": "书库", "zh-Hans": "书库",
		"en-US": "Library", "en_GB": "Library",
		"qaa-QM": "书库",
	} {
		if got := In(tag).NavLibrary(); got != want {
			t.Errorf("Library navigation label in %q is %q, want %q", tag, got, want)
		}
	}
}

// design/foundations.md specifies "来源 / Source" for UI copy. Keep any future
// protocol or technical exceptions explicit here with a comment.
var zhSourceTermExceptions = map[string]string{}

func TestSimplifiedChineseTerminology(t *testing.T) {
	entries := catalogEntries(t, "zh-Hans")
	for _, key := range slices.Sorted(maps.Keys(entries)) {
		if _, ok := zhSourceTermExceptions[key]; ok {
			continue
		}
		if strings.Contains(entries[key], "图源") {
			t.Errorf("zh-Hans %s uses deprecated term \"图源\" instead of \"来源\": %q", key, entries[key])
		}
	}
}
