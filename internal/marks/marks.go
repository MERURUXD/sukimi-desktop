// Package marks 是和网页版共用的作品标记（稍后再看、特别关心等）的键名与解析规则，
// 标记存在服务端的全局元数据里，一样东西一个键：sukimi.<功能>.<账号 id>.<对象 id>。
// 规则照抄网页版 features/<功能>/<功能>.ts，键名、取值差一个字两边就互相看不到。
package marks

import (
	"math"
	"strconv"
	"strings"
)

// 功能名，即键的第二段。
const (
	Later    = "later"
	Favorite = "favorite"
)

// Prefix 是某账号某功能的键前缀。没登录的服务端上账号 id 是 0，同样适用。
func Prefix(feature string, user int) string {
	return "sukimi." + feature + "." + strconv.Itoa(user) + "."
}

// Key 是某账号给某个对象（多是作品 id）打的标记的键。
func Key(feature string, user, id int) string {
	return Prefix(feature, user) + strconv.Itoa(id)
}

// Times 从全局元数据里取出某账号某功能的「对象 id → 时间（秒）」，稍后再看、特别关心的值都是时间。
// 别的账号的键、别的客户端写坏的键和值直接忽略。解析照网页版的 Number()：
// 前后空白不算、空串是 0、小数和指数写法也认，所以不比网页版严，网页版列得出的这里也列得出。
func Times(feature string, user int, metas map[string]string) map[int]int64 {
	prefix := Prefix(feature, user)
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
