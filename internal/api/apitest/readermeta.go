package apitest

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

type mangaMeta struct {
	MangaID int    `json:"mangaId"`
	Key     string `json:"key"`
	Value   string `json:"value"`
}

// 作品元数据：目前只有阅读器的按作品设置用到。
func (f *Server) serveReaderMeta(op string, vars map[string]any) (string, bool) {
	switch op {
	case "ReaderMangaMeta":
		id := int(vars["id"].(float64))
		nodes := []mangaMeta{}
		for _, k := range slices.Sorted(maps.Keys(f.mangaMetas[id])) {
			nodes = append(nodes, mangaMeta{id, k, f.mangaMetas[id][k]})
		}
		out, _ := json.Marshal(map[string]any{"manga": map[string]any{"id": id, "meta": nodes}})
		return string(out), true
	case "ReaderMetaIndex":
		nodes := []map[string]any{}
		for _, id := range slices.Sorted(maps.Keys(f.mangaMetas)) {
			meta := []mangaMeta{}
			for _, k := range slices.Sorted(maps.Keys(f.mangaMetas[id])) {
				meta = append(meta, mangaMeta{id, k, f.mangaMetas[id][k]})
			}
			nodes = append(nodes, map[string]any{"id": id, "meta": meta})
		}
		out, _ := json.Marshal(map[string]any{"mangas": map[string]any{"nodes": nodes}})
		return string(out), true
	case "ClearReaderMeta":
		if f.failWrites {
			return "!作品元数据删除失败（测试）", true
		}
		removed := []map[string]any{}
		prefixes, _ := vars["prefixes"].([]any)
		for _, raw := range vars["ids"].([]any) {
			id := int(raw.(float64))
			for k := range f.mangaMetas[id] {
				for _, p := range prefixes {
					if pre, _ := p.(string); strings.HasPrefix(k, pre) {
						delete(f.mangaMetas[id], k)
						removed = append(removed, map[string]any{"mangaId": id, "key": k})
						break
					}
				}
			}
		}
		f.metaClears++
		out, _ := json.Marshal(map[string]any{"deleteMangaMetas": map[string]any{"metas": removed}})
		return string(out), true
	case "SetReaderMeta":
		if f.failWrites {
			return "!作品元数据写入失败（测试）", true
		}
		id := int(vars["id"].(float64))
		raw, _ := vars["metas"].([]any)
		written := []mangaMeta{}
		for _, item := range raw {
			m, _ := item.(map[string]any)
			k, kOK := m["key"].(string)
			v, vOK := m["value"].(string)
			if !kOK || !vOK {
				return "!元数据无效（测试）", true
			}
			written = append(written, mangaMeta{id, k, v})
		}
		if f.mangaMetas == nil {
			f.mangaMetas = map[int]map[string]string{}
		}
		if f.mangaMetas[id] == nil {
			f.mangaMetas[id] = map[string]string{}
		}
		for _, m := range written {
			f.mangaMetas[id][m.Key] = m.Value
		}
		out, _ := json.Marshal(map[string]any{"setMangaMetas": map[string]any{"metas": written}})
		return string(out), true
	}
	return "", false
}

// MangaMeta 返回一部作品的元数据副本。
func (f *Server) MangaMeta(id int) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.mangaMetas[id])
}

// SetMangaMeta 预置一部作品的元数据，模拟别的设备写过。
func (f *Server) SetMangaMeta(id int, key, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.mangaMetas == nil {
		f.mangaMetas = map[int]map[string]string{}
	}
	if f.mangaMetas[id] == nil {
		f.mangaMetas[id] = map[string]string{}
	}
	f.mangaMetas[id][key] = value
}

// MetaClears 是清除作品阅读设置的请求次数。
func (f *Server) MetaClears() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.metaClears
}
