package apitest

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
)

func (f *Server) serveHistoryWrite(op string, vars map[string]any) (string, bool) {
	if op != "HideHistory" {
		return "", false
	}
	if f.failWrites {
		return "!历史写入失败（测试）", true
	}
	key, _ := vars["key"].(string)
	value, _ := vars["value"].(string)
	if key != HiddenKey {
		return "!历史标记没有使用当前账号", true
	}
	if f.hiddenHistory == nil {
		f.hiddenHistory = map[int]int64{}
	}
	at, _ := strconv.ParseInt(value, 10, 64)
	var metas []string
	for _, id := range vars["ids"].([]any) {
		n := int(id.(float64))
		f.hiddenHistory[n] = at
		metas = append(metas, fmt.Sprintf(`{"chapterId":%d,"key":%q,"value":%q}`, n, key, value))
	}
	return `{"setChapterMetas":{"metas":[` + strings.Join(metas, ",") + `]}}`, true
}

// SetHiddenHistory replaces the fixture atomically with respect to ongoing requests.
func (f *Server) SetHiddenHistory(hidden map[int]int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hiddenHistory = maps.Clone(hidden)
}

func (f *Server) HiddenAt(chapter int) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hiddenHistory[chapter]
}
