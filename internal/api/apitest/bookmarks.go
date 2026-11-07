package apitest

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
)

func (f *Server) serveBookmarks(op string, vars map[string]any) (string, bool) {
	if op != "SetBookmarks" && op != "SetPageBookmarks" {
		return "", false
	}
	if f.failWrites {
		return "!书签保存失败（测试）", true
	}
	if f.state == nil {
		f.state = map[int]Chapter{}
	}
	if op == "SetPageBookmarks" {
		id := int(vars["id"].(float64))
		key, _ := vars["key"].(string)
		value, _ := vars["value"].(string)
		if key != "sukimi.pageBookmarks."+strconv.Itoa(UserID) {
			return "!页面书签没有使用当前账号", true
		}
		c := f.chapter(id)
		c.PageBookmarks = maps.Clone(c.PageBookmarks)
		if c.PageBookmarks == nil {
			c.PageBookmarks = map[string]string{}
		}
		c.PageBookmarks[key] = value
		f.state[id] = c
		return fmt.Sprintf(`{"setChapterMetas":{"metas":[{"chapterId":%d,"key":%q,"value":%q}]}}`, id, key, value), true
	}
	bookmarked := vars["isBookmarked"].(bool)
	var out []string
	for _, raw := range vars["ids"].([]any) {
		id := int(raw.(float64))
		c := f.chapter(id)
		c.Bookmarked = bookmarked
		f.state[id] = c
		out = append(out, fmt.Sprintf(`{"id":%d,"user":{"isBookmarked":%t}}`, id, c.Bookmarked))
	}
	return `{"updateChapters":{"chapters":[` + strings.Join(out, ",") + `]}}`, true
}
