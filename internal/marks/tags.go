package marks

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// 自建标签照网页版 features/tags/tags.ts：一部作品一个键 sukimi.tags.<账号>.<作品>，
// 值是 JSON {"add":[自己加的],"hide":[不想看到的来源标签，存来源原本的写法]}。
// 显示、搜索、筛选都用「来源标签去掉隐藏的，再加上自己加的」。
const Tags = "tags"

// TagMax 是标签名最长多少（按 JS 的 UTF-16 长度）：来源偶尔把一整句简介塞进标签。
const TagMax = 30

// TagEdit 是一部作品的标签改动。
type TagEdit struct {
	Add  []string
	Hide []string
}

func (e TagEdit) empty() bool { return len(e.Add) == 0 && len(e.Hide) == 0 }

// CleanTag 去掉首尾空白、合并中间空白、截到 TagMax；空串表示无效。同网页版 cleanTag。
func CleanTag(s string) string {
	s = strings.Join(strings.FieldsFunc(s, jsSpace), " ")
	units := utf16.Encode([]rune(s))
	if len(units) <= TagMax {
		return s
	}
	cut := units[:TagMax]
	if utf16.IsSurrogate(rune(cut[TagMax-1])) && cut[TagMax-1] < 0xdc00 {
		cut = cut[:TagMax-1] // 不留半个字
	}
	return string(utf16.Decode(cut))
}

// jsSpace 近似 JS 正则的 \s：Unicode 空白再加 BOM。
func jsSpace(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' }

// sameTag：不分大小写，Romance 和 romance 算同一个。
func sameTag(a, b string) bool { return strings.ToLower(a) == strings.ToLower(b) }

func hasTag(list []string, name string) bool {
	return slices.ContainsFunc(list, func(x string) bool { return sameTag(x, name) })
}

func uniqTags(list []string) []string {
	var out []string
	for _, x := range list {
		if name := CleanTag(x); name != "" && !hasTag(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// ParseTags 取出某账号的「作品 id → 改动」；别的账号的键、写坏的键和值直接忽略，同网页版 parseTags。
func ParseTags(user int, metas map[string]string) map[int]TagEdit {
	prefix := Prefix(Tags, user)
	out := map[int]TagEdit{}
	exact := map[int]bool{}
	for key, value := range metas {
		rest, ok := strings.CutPrefix(key, prefix)
		if !ok {
			continue
		}
		n, ok := jsNumber(rest)
		if !ok || n <= 0 || n != math.Trunc(n) || n > maxSafe {
			continue
		}
		id := int(n)
		// 「01」和「1」都指作品 1 时以规范的键为准：写的时候只写它
		canonical := rest == strconv.Itoa(id)
		if exact[id] && !canonical {
			continue
		}
		edit, ok := parseTagValue(value)
		if !ok || edit.empty() {
			continue
		}
		exact[id] = exact[id] || canonical
		out[id] = edit
	}
	return out
}

func parseTagValue(value string) (TagEdit, bool) {
	var raw any
	if err := json.Unmarshal([]byte(value), &raw); err != nil {
		return TagEdit{}, false
	}
	var edit TagEdit
	switch v := raw.(type) {
	case map[string]any:
		edit.Add, edit.Hide = uniqTags(jsonStrings(v["add"])), uniqTags(jsonStrings(v["hide"]))
	case []any: // 数组在 JS 里也是对象，只是没有 add、hide
	default:
		return TagEdit{}, false
	}
	return edit, true
}

// jsonStrings 是 JSON 数组里的字符串，别的类型的项丢掉；不是数组就是空。
func jsonStrings(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// SerializeTags 是要写入的值；什么改动都没有时返回 ""，由调用方删掉这个键。
func SerializeTags(e TagEdit) string {
	if e.empty() {
		return ""
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // 和 JS 的 JSON.stringify 一样不转 < > &
	_ = enc.Encode(struct {
		Add  []string `json:"add"`
		Hide []string `json:"hide"`
	}{orEmpty(e.Add), orEmpty(e.Hide)})
	return strings.TrimSuffix(b.String(), "\n")
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// SourceTags 是来源标签原样去重后分成显示的和隐藏的。
func SourceTags(genre []string, e TagEdit) (shown, hidden []string) {
	for _, g := range uniqTags(genre) {
		if hasTag(e.Hide, g) {
			hidden = append(hidden, g)
		} else {
			shown = append(shown, g)
		}
	}
	return shown, hidden
}

// TagsOf 是最终的标签：来源标签去掉隐藏的，后面接自己加的；和来源重复的不再列一次。
func TagsOf(genre []string, e TagEdit) []string {
	shown, _ := SourceTags(genre, e)
	out := slices.Clone(shown)
	for _, a := range e.Add {
		if !hasTag(shown, a) {
			out = append(out, a)
		}
	}
	return out
}

// HasTag：作品上已经有这个标签（显示中的来源标签或自己加的）。
func HasTag(genre []string, e TagEdit, name string) bool {
	return hasTag(TagsOf(genre, e), CleanTag(name))
}

// AddTag 加一个标签；和被隐藏的来源标签同名时直接取消隐藏，不重复存一份。
func AddTag(e TagEdit, name string) TagEdit {
	tag := CleanTag(name)
	switch {
	case tag == "":
		return e
	case hasTag(e.Hide, tag):
		return TagEdit{Add: e.Add, Hide: without(e.Hide, tag)}
	case hasTag(e.Add, tag):
		return e
	}
	return TagEdit{Add: append(slices.Clone(e.Add), tag), Hide: e.Hide}
}

// RemoveTag 去掉一个自己加的标签。
func RemoveTag(e TagEdit, name string) TagEdit {
	return TagEdit{Add: without(e.Add, name), Hide: e.Hide}
}

// HideSource 隐藏或恢复一个来源标签。
func HideSource(e TagEdit, name string, hide bool) TagEdit {
	rest := without(e.Hide, name)
	if hide {
		rest = append(rest, name)
	}
	return TagEdit{Add: e.Add, Hide: rest}
}

func without(list []string, name string) []string {
	var out []string
	for _, x := range list {
		if !sameTag(x, name) {
			out = append(out, x)
		}
	}
	return out
}

// TagCount 是一个标签用在几部上。
type TagCount struct {
	Name  string
	Count int
}

// TagUsage 是所有作品里自己加过的标签和各用在几部上（不在书库的也算），用得多的在前；
// 大小写不同的算一个，显示先见到的写法。作品按 id 先后看。
func TagUsage(edits map[int]TagEdit) []TagCount {
	var out []TagCount
	at := map[string]int{}
	for _, id := range sortedIDs(edits) {
		for _, a := range edits[id].Add {
			k := strings.ToLower(a)
			if i, ok := at[k]; ok {
				out[i].Count++
				continue
			}
			at[k] = len(out)
			out = append(out, TagCount{a, 1})
		}
	}
	slices.SortStableFunc(out, func(x, y TagCount) int { return y.Count - x.Count })
	return out
}

func sortedIDs(edits map[int]TagEdit) []int {
	ids := make([]int, 0, len(edits))
	for id := range edits {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// RenameTag 把自己加的一个标签改名，位置不变；改成已有的名字就是合并。
// 和这部隐藏的来源标签同名时不去取消隐藏：批量改名只动自己的标签。
func RenameTag(e TagEdit, from, to string) TagEdit {
	name := CleanTag(to)
	if name == "" || !hasTag(e.Add, from) {
		return e
	}
	add := make([]string, len(e.Add))
	for i, x := range e.Add {
		add[i] = x
		if sameTag(x, from) {
			add[i] = name
		}
	}
	return TagEdit{Add: uniqTags(add), Hide: e.Hide}
}

// ChangedTags 对每部作品套用同一个改动，只返回真的变了的：作品 id → 新的值（"" 是删掉这个键）。
func ChangedTags(edits map[int]TagEdit, change func(TagEdit) TagEdit) map[int]string {
	out := map[int]string{}
	for id, e := range edits {
		if v := SerializeTags(change(e)); v != SerializeTags(e) {
			out[id] = v
		}
	}
	return out
}

// FilterTags 是筛选、统计用的标签：来源标签按口味屏的规则归一（同义合并、去掉「连载中」这类词），
// 自己加的只做同义合并：是特意写上的，哪怕是「完结」也要能筛出来。
func FilterTags(genre []string, e TagEdit) []string {
	shown, _ := SourceTags(genre, e)
	var out []string
	for _, name := range append(GenresOf(shown), canonicalAll(e.Add)...) {
		if !hasTag(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func canonicalAll(list []string) []string {
	out := make([]string, len(list))
	for i, x := range list {
		out[i] = CanonicalTag(x)
	}
	return out
}

// MatchTags：包含的标签满足任一即可（没选包含时不限），排除的一个都不能有。picks 是名字 → 1 包含、2 排除。
func MatchTags(names []string, picks map[string]int) bool {
	own := map[string]bool{}
	for _, n := range names {
		own[strings.ToLower(n)] = true
	}
	include, hit := false, false
	for name, pick := range picks {
		k := strings.ToLower(name)
		switch pick {
		case 1:
			include = true
			hit = hit || own[k]
		case 2:
			if own[k] {
				return false
			}
		}
	}
	return !include || hit
}

// 口味归一照网页版 features/gallery/taste.ts。

// stopTags 是不算题材的标签（小写比较）。
var stopTags = map[string]bool{}

// tagAlias 是同义写法 → 归一后的中文名（小写比较）。
var tagAlias = map[string]string{}

func init() {
	for _, s := range []string{
		"漫画", "连载", "连载中", "完结", "已完结", "热门", "推荐", "全彩", "彩色", "其他", "未分类", "日漫", "国漫", "韩漫",
		"manga", "manhua", "manhwa", "comic", "comics", "webtoon", "ongoing", "completed", "other", "others", "full color",
	} {
		stopTags[s] = true
	}
	// 第一列是归一后的中文名，其余是各来源常见的写法
	for _, row := range [][]string{
		{"恋爱", "romance", "爱情", "恋爱"},
		{"喜剧", "comedy", "搞笑", "喜剧"},
		{"校园", "school life", "school", "校园", "学园"},
		{"日常", "slice of life", "日常", "生活"},
		{"奇幻", "fantasy", "奇幻", "魔幻", "魔法"},
		{"科幻", "sci-fi", "science fiction", "科幻"},
		{"悬疑", "mystery", "悬疑", "推理"},
		{"冒险", "adventure", "冒险"},
		{"动作", "action", "动作"},
		{"剧情", "drama", "剧情"},
		{"恐怖", "horror", "恐怖"},
		{"运动", "sports", "sport", "运动", "体育", "竞技"},
		{"美食", "cooking", "gourmet", "美食"},
		{"治愈", "healing", "iyashikei", "治愈"},
		{"历史", "historical", "history", "历史"},
		{"异世界", "isekai", "异世界", "穿越"},
		{"音乐", "music", "音乐"},
		{"心理", "psychological", "心理"},
		{"百合", "yuri", "girls love", "girls' love", "百合"},
		{"耽美", "yaoi", "boys love", "boys' love", "bl", "耽美"},
	} {
		for _, k := range row[1:] {
			tagAlias[k] = row[0]
		}
	}
}

func squash(s string) string { return strings.Join(strings.FieldsFunc(s, jsSpace), " ") }

// CanonicalTag 把同义写法归一成一个名字（Romance、爱情 → 恋爱）；不在表里的原样返回。
func CanonicalTag(raw string) string {
	t := squash(raw)
	if name, ok := tagAlias[strings.ToLower(t)]; ok {
		return name
	}
	return t
}

// IsStopTag：「漫画」「连载中」这类不算题材的词。
func IsStopTag(name string) bool { return stopTags[strings.ToLower(squash(name))] }

// GenresOf 是一部作品的题材：归一、去掉无意义的标签、去重。
func GenresOf(raw []string) []string {
	var out []string
	for _, g := range raw {
		t := squash(g)
		if t == "" || stopTags[strings.ToLower(t)] {
			continue
		}
		if name := CanonicalTag(t); !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
