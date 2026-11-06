package apitest

import (
	"fmt"
	"strconv"
	"strings"
)

func (f *Server) serveHistoryWrite(op string, vars map[string]any) (string, bool) {
	if op != "HideHistory" {
		return "", false
	}
	if f.FailWrites {
		return "!历史写入失败（测试）", true
	}
	key, _ := vars["key"].(string)
	value, _ := vars["value"].(string)
	if key != HiddenKey {
		return "!历史标记没有使用当前账号", true
	}
	if f.Hidden == nil {
		f.Hidden = map[int]int64{}
	}
	at, _ := strconv.ParseInt(value, 10, 64)
	var metas []string
	for _, id := range vars["ids"].([]any) {
		n := int(id.(float64))
		f.Hidden[n] = at
		metas = append(metas, fmt.Sprintf(`{"chapterId":%d,"key":%q,"value":%q}`, n, key, value))
	}
	return `{"setChapterMetas":{"metas":[` + strings.Join(metas, ",") + `]}}`, true
}
