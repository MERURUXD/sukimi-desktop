package marks

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// NSFW 的标记照网页版 features/nsfw/nsfw.ts：一部作品、一个分类或一个来源一个键，
// 键的最后两段是 m.<作品 id>、c.<分类 id>、s.<来源 id>。
// 作品的值 "1" 是手动标记，"0" 是手动放行（分类或来源判定为 NSFW 时单独放过这一部），没有键就跟着分类和来源；
// 分类只认 "1"；来源的 "0" 关闭整源标记，删键恢复分级默认值。
const NSFW = "nsfw"

func NSFWMangaKey(id int) string     { return Prefix(NSFW) + "m." + strconv.Itoa(id) }
func NSFWCategoryKey(id int) string  { return Prefix(NSFW) + "c." + strconv.Itoa(id) }
func NSFWSourceKey(id string) string { return Prefix(NSFW) + "s." + id }

type NSFWMarks struct {
	Manga        map[int]bool // true 为手动标记，false 为手动放行
	Categories   map[int]bool
	Sources      map[string]bool
	AdultSources map[string]bool
}

var sourceID = regexp.MustCompile(`^[1-9][0-9]*$`)

// ParseNSFW 对齐网页版 parseNsfw，忽略无效键与值。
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
		// 网页版要求 String(Number(raw)) === raw：只认不带前导零、正的十进制整数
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

// 分类优先于来源，对齐网页版。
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

// 返回 "" 表示删除手动键（与继承判定一致时）。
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
