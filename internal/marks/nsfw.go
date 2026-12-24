package marks

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// NSFW follows the web app's features/nsfw/nsfw.ts rules, with one key per manga entry, category, or source.
// The final two key segments are m.<manga id>, c.<category id>, or s.<source id>.
// For a manga entry, "1" marks it NSFW, "0" overrides inherited marking, and a missing key means inherit from the category and source.
// Categories accept only "1". A source value of "0" disables source-wide marking; removing the key restores that source's rating default.
const NSFW = "nsfw"

func NSFWMangaKey(id int) string     { return nsfwMangaPrefix + strconv.Itoa(id) }
func NSFWCategoryKey(id int) string  { return Prefix(NSFW) + "c." + strconv.Itoa(id) }
func NSFWSourceKey(id string) string { return Prefix(NSFW) + "s." + id }

var nsfwMangaPrefix = Prefix(NSFW) + "m."

// NSFWMangaValue returns values[NSFWMangaKey(id)] without building the key, for checks over a whole library.
func NSFWMangaValue(values map[string]string, id int) string {
	var buf [64]byte
	return values[string(strconv.AppendInt(append(buf[:0], nsfwMangaPrefix...), int64(id), 10))]
}

type NSFWMarks struct {
	Manga        map[int]bool // true marks the entry, false opts out of inherited marking, and no entry means inherit.
	Categories   map[int]bool
	Sources      map[string]bool
	AdultSources map[string]bool
}

var sourceID = regexp.MustCompile(`^[1-9][0-9]*$`)

// ParseNSFW follows the web app's parseNsfw and ignores invalid keys and values.
func ParseNSFW(metas map[string]string) NSFWMarks {
	prefix := Prefix(NSFW)
	out := NSFWMarks{Manga: map[int]bool{}, Categories: map[int]bool{}, Sources: map[string]bool{}}
	for key, value := range metas {
		rest, ok := strings.CutPrefix(key, prefix)
		if !ok {
			continue
		}
		parts := strings.Split(rest, ".")
		if len(parts) != 2 || parts[1] == "" {
			continue
		}
		kind, raw := parts[0], parts[1]
		if kind == "s" {
			if (value == "1" || value == "0") && sourceID.MatchString(raw) {
				out.Sources[raw] = value == "1"
			}
			continue
		}
		// For manga and category IDs, preserve the web app's String(Number(raw)) === raw rule: positive safe decimal integers without leading zeros.
		id, err := strconv.Atoi(raw)
		if err != nil || id <= 0 || id > maxSafe || strconv.Itoa(id) != raw {
			continue
		}
		switch {
		case kind == "m" && (value == "1" || value == "0"):
			out.Manga[id] = value == "1"
		case kind == "c" && value == "1":
			out.Categories[id] = true
		}
	}
	return out
}

type NSFWReason int

const (
	NotNSFW NSFWReason = iota
	NSFWManual
	NSFWCategory
	NSFWSource
)

func (k NSFWMarks) SourceMarked(source string) bool {
	if on, ok := k.Sources[source]; ok {
		return on
	}
	return k.AdultSources[source]
}

// Category marks take precedence over source marks, matching the web version.
func (k NSFWMarks) Inherited(categories []int, source string) NSFWReason {
	if slices.ContainsFunc(categories, func(id int) bool { return k.Categories[id] }) {
		return NSFWCategory
	}
	if source != "" && k.SourceMarked(source) {
		return NSFWSource
	}
	return NotNSFW
}

func (k NSFWMarks) Reason(id int, categories []int, source string) NSFWReason {
	if manual, ok := k.Manga[id]; ok {
		if manual {
			return NSFWManual
		}
		return NotNSFW
	}
	return k.Inherited(categories, source)
}

// Write returns "" to remove the manual override when the requested state matches the inherited state.
func (k NSFWMarks) Write(categories []int, source string, want bool) string {
	inherited := k.Inherited(categories, source) != NotNSFW
	switch {
	case inherited == want:
		return ""
	case want:
		return "1"
	default:
		return "0"
	}
}
