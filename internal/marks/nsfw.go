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
// 分类、来源的值 "1" 是整个算 NSFW，取消就删键。
const NSFW = "nsfw"

// NSFWMangaKey、NSFWCategoryKey、NSFWSourceKey 是三种对象的键。
func NSFWMangaKey(user, id int) string         { return Prefix(NSFW, user) + "m." + strconv.Itoa(id) }
func NSFWCategoryKey(user, id int) string      { return Prefix(NSFW, user) + "c." + strconv.Itoa(id) }
func NSFWSourceKey(user int, id string) string { return Prefix(NSFW, user) + "s." + id }

// NSFWMarks 是某账号的 NSFW 标记。
type NSFWMarks struct {
	Manga      map[int]bool // 作品 id → 手动标记（true）或手动放行（false）
	Categories map[int]bool // 整个算 NSFW 的分类
	Sources    map[string]bool
}

var sourceID = regexp.MustCompile(`^[1-9][0-9]*$`)

// ParseNSFW 取出某账号的标记；别的账号的键、写坏的键和值直接忽略，规则逐条照网页版 parseNsfw。
func ParseNSFW(user int, metas map[string]string) NSFWMarks {
	prefix := Prefix(NSFW, user)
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
			if value == "1" && sourceID.MatchString(raw) {
				out.Sources[raw] = true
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

// NSFWReason 是一部作品为什么算 NSFW。
type NSFWReason int

const (
	NotNSFW NSFWReason = iota
	NSFWManual
	NSFWCategory
	NSFWSource
)

// Inherited：不看单部的手动标记，这部是不是因为分类或来源算 NSFW。分类先于来源，同网页版。
func (k NSFWMarks) Inherited(categories []int, source string) NSFWReason {
	if slices.ContainsFunc(categories, func(id int) bool { return k.Categories[id] }) {
		return NSFWCategory
	}
	if source != "" && k.Sources[source] {
		return NSFWSource
	}
	return NotNSFW
}

// Reason：手动标记优先于分类和来源。
func (k NSFWMarks) Reason(id int, categories []int, source string) NSFWReason {
	if manual, ok := k.Manga[id]; ok {
		if manual {
			return NSFWManual
		}
		return NotNSFW
	}
	return k.Inherited(categories, source)
}

// Write 是把一部设成 want 要写的值：和分类、来源的判定一致时删掉手动键（返回 ""），以后跟着它们走。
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
