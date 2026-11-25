package apitest

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// 与迁移逻辑共用 globalMetas。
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
	case "GlobalMetasByKeys":
		raw, ok := vars["keys"].([]any)
		if !ok {
			return "!元数据键列表无效（测试）", true
		}
		nodes := []migrationMeta{}
		keys := make([]string, 0, len(raw))
		for _, item := range raw {
			key, ok := item.(string)
			if !ok {
				return "!元数据键列表无效（测试）", true
			}
			keys = append(keys, key)
			if value, exists := f.globalMetas[key]; exists {
				nodes = append(nodes, migrationMeta{Key: key, Value: value})
			}
		}
		// 调用方已持有 f.mu，这里直接记下，供 LastMetaKeys 断言读了哪些键
		f.metaKeys = keys
		response = map[string]any{"metas": map[string]any{"nodes": nodes}}
	case "SetGlobalMeta":
		if f.writeFailsLocked("SetGlobalMeta") {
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
		if f.writeFailsLocked("SetGlobalMetas") {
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
		if f.writeFailsLocked("DeleteGlobalMetas") {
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

// 仅统计收到的写入与删除请求数，不含预置数据。
func (f *Server) MetaWrites() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.metaWrites
}
