// Package marks 是和网页版共用的作品标记（稍后再看、特别关心等）的键名与解析规则，
// 标记存在当前账号的全局元数据里，一样东西一个键：sukimi.<功能>.<对象 id>。
// Suwayomi 的全局元数据各账号共用，线上的键在功能后面还有账号号（sukimi.<功能>.<账号>.<对象>），
// 由它的实现拼。规则照抄网页版 features/<功能>/<功能>.ts，键名、取值差一个字两边就互相看不到。
package marks

import (
	"math"
	"strconv"
	"strings"
)

const (
	Later    = "later"
	Favorite = "favorite"
)

// ShelfKey 是分类元数据里的「搁置」，值为 "1"。
const ShelfKey = "sukimi.shelf"

func Prefix(feature string) string {
	return "sukimi." + feature + "."
}

func Key(feature string, id int) string {
	return Prefix(feature) + strconv.Itoa(id)
}

// 键与值按网页版 Number() 解析，避免比网页版更严导致漏认。
func Times(feature string, metas map[string]string) map[int]int64 {
	prefix := Prefix(feature)
	out := map[int]int64{}
	for key, value := range metas {
		rest, ok := strings.CutPrefix(key, prefix)
		if !ok {
			continue
		}
		id, ok := jsNumber(rest)
		if !ok || id <= 0 || id != math.Trunc(id) || id > maxSafe {
			continue
		}
		at, ok := jsNumber(value)
		if !ok || at < 0 {
			continue
		}
		// 取整不改变和整数秒的先后比较，见 CaughtUp
		out[int(id)] = int64(math.Floor(at))
	}
	return out
}

// CaughtUp：加入稍后再看之后把已有章节都读完了，可以自动移出。
// 没有章节（不在书库的作品常常还没抓过章节）时未读数也是 0，不能算读完；
// 加入前就读完的（比如追平了等更新），要等加入之后再读过才算，否则一加入就被移走。
// lastReadAt、at 都是秒。
func CaughtUp(hasChapters bool, unread int, lastReadAt, at int64) bool {
	return hasChapters && unread == 0 && lastReadAt > at
}

const maxSafe = 1<<53 - 1 // JS 的 Number.MAX_SAFE_INTEGER

// jsNumber 近似 JS 的 Number(s)：有限的数才算。
func jsNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, true
	}
	if strings.ContainsAny(s, "_pPxX") || strings.EqualFold(strings.TrimLeft(s, "+-"), "inf") ||
		strings.EqualFold(strings.TrimLeft(s, "+-"), "infinity") {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}
