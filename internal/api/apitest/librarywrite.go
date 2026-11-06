package apitest

import (
	"fmt"
	"strings"
)

func (f *Server) serveLibraryWrite(op string, vars map[string]any) (string, bool) {
	switch op {
	case "LibraryChapterStates":
		var nodes []string
		for _, id := range vars["ids"].([]any) {
			for _, c := range f.chapters(int(id.(float64))) {
				nodes = append(nodes, fmt.Sprintf(`{"id":%d,"user":{"isRead":%t,"lastPageRead":%d}}`, c.ID, c.Read, c.LastPage))
			}
		}
		return `{"chapters":{"nodes":[` + strings.Join(nodes, ",") + `]}}`, true
	case "RemoveLibraryMangas":
		if f.FailWrites {
			return "!书库写入失败（测试）", true
		}
		if f.removedMangas == nil {
			f.removedMangas = map[int]bool{}
		}
		var nodes []string
		for _, id := range vars["ids"].([]any) {
			n := int(id.(float64))
			f.removedMangas[n] = true
			nodes = append(nodes, fmt.Sprintf(`{"id":%d,"user":{"inLibrary":false}}`, n))
		}
		return `{"updateMangas":{"mangas":[` + strings.Join(nodes, ",") + `]}}`, true
	}
	return "", false
}

func (f *Server) SetFailWrites(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.FailWrites = fail
}
