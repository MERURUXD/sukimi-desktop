package apitest

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// serveGlobalMeta 回答全局元数据的按前缀查、单键写、批量写、批量删，和稍后再看列表按 id 取作品。
// 和迁移搬标记共用 globalMetas，迁移搬过去的标记在列表里看得到。
func (f *Server) serveGlobalMeta(op string, vars map[string]any) (string, bool) {
	var response map[string]any
	switch op {
	case "GlobalMetas":
		prefix, ok := vars["prefix"].(string)
		if !ok {
			return "!元数据前缀无效（测试）", true
		}
		nodes := []migrationMeta{}
		for _, key := range slices.Sorted(maps.Keys(f.globalMetas)) {
			if strings.HasPrefix(key, prefix) {
				nodes = append(nodes, migrationMeta{Key: key, Value: f.globalMetas[key]})
			}
		}
		response = map[string]any{"metas": map[string]any{"nodes": nodes}}
	case "SetGlobalMeta":
		if f.failWrites {
			return "!元数据写入失败（测试）", true
		}
		key, keyOK := vars["key"].(string)
		value, valueOK := vars["value"].(string)
		if !keyOK || !valueOK {
			return "!元数据无效（测试）", true
		}
		if f.globalMetas == nil {
			f.globalMetas = map[string]string{}
		}
		f.globalMetas[key] = value
		f.metaWrites++
		response = map[string]any{"setGlobalMeta": map[string]any{"meta": migrationMeta{Key: key, Value: value}}}
	case "SetGlobalMetas":
		if f.failWrites {
			return "!元数据写入失败（测试）", true
		}
		raw, ok := vars["metas"].([]any)
		if !ok {
			return "!元数据无效（测试）", true
		}
		// 先全部校验再写：服务端一个请求要么都写上要么都没写
		written := []migrationMeta{}
		for _, item := range raw {
			meta, _ := item.(map[string]any)
			key, keyOK := meta["key"].(string)
			value, valueOK := meta["value"].(string)
			if !keyOK || !valueOK {
				return "!元数据无效（测试）", true
			}
			written = append(written, migrationMeta{Key: key, Value: value})
		}
		if f.globalMetas == nil {
			f.globalMetas = map[string]string{}
		}
		for _, meta := range written {
			f.globalMetas[meta.Key] = meta.Value
		}
		f.metaWrites++
		response = map[string]any{"setGlobalMetas": map[string]any{"metas": written}}
	case "DeleteGlobalMetas":
		if f.failWrites {
			return "!元数据删除失败（测试）", true
		}
		keys, ok := vars["keys"].([]any)
		if !ok {
			return "!元数据键无效（测试）", true
		}
		removed := []map[string]string{}
		for _, raw := range keys {
			key, _ := raw.(string)
			if _, ok := f.globalMetas[key]; ok {
				delete(f.globalMetas, key)
				removed = append(removed, map[string]string{"key": key})
			}
		}
		f.metaWrites++
		response = map[string]any{"deleteGlobalMetas": map[string]any{"metas": removed}}
	case "MangasByIds":
		ids, ok := vars["ids"].([]any)
		if !ok {
			return "!作品编号无效（测试）", true
		}
		var nodes []string
		for _, raw := range ids {
			if id, ok := trackInt(raw); ok && id > 0 {
				nodes = append(nodes, f.libraryMangaJSON(id))
			}
		}
		return `{"mangas":{"nodes":[` + strings.Join(nodes, ",") + `]}}`, true
	default:
		return "", false
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		return "!元数据响应无法编码（测试）", true
	}
	return string(encoded), true
}

// MetaWrites 是收到的全局元数据写入和删除请求数，预置的不算。
func (f *Server) MetaWrites() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.metaWrites
}
