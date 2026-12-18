package apitest

import (
	"fmt"
	"strconv"
	"strings"
)

func (f *Server) SetExtension(e Extension) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.initExtensions()
	f.extensionState[e.Pkg] = e
}

func (f *Server) initExtensions() {
	if f.extensionState == nil {
		f.extensionState = make(map[string]Extension, len(FakeExtensions))
		for _, e := range FakeExtensions {
			f.extensionState[e.Pkg] = e
		}
	}
}

func extensionJSON(e Extension, index int) string {
	return fmt.Sprintf(`{"pkgName":%q,"name":%q,"lang":%q,"versionName":%q,"iconUrl":"/api/v1/extension/%d/thumbnail",`+
		`"isInstalled":%t,"hasUpdate":%t,"isObsolete":false,"contentWarning":%q}`,
		e.Pkg, e.Name, e.Lang, e.Version, 100+index, e.Installed, e.Update, warning(e.NSFW))
}

// Call before serveMore to share extension state, while holding f.mu.
func (f *Server) serveExtensions(op string, vars map[string]any) (string, bool) {
	switch op {
	case "ChangeExtension", "UpgradeExtensions", "Extensions", "Sources":
	default:
		return "", false
	}
	f.initExtensions()
	if f.failOps[op] && (op == "Extensions" || op == "Sources") {
		return "!" + op + " unavailable", true
	}
	if op == "Extensions" {
		var out []string
		for i, original := range FakeExtensions {
			if e, ok := f.extensionState[original.Pkg]; ok {
				out = append(out, extensionJSON(e, i))
			}
		}
		return `{"extensions":{"nodes":[` + strings.Join(out, ",") + `]}}`, true
	}
	if op == "Sources" {
		var out []string
		for i, original := range FakeExtensions {
			e, ok := f.extensionState[original.Pkg]
			if !ok || !e.Installed {
				continue
			}
			id := 10 + i
			for _, s := range FakeSources {
				if s.Extension == e.Name {
					id = s.ID
					break
				}
			}
			out = append(out, fmt.Sprintf(`{"id":"%d","displayName":%q,"lang":%q,"iconUrl":"/api/v1/source/%d/thumbnail",`+
				`"supportsLatest":true,"contentWarning":%q,"extension":{"name":%q,"versionName":%q}}`,
				id, e.Name, e.Lang, 100+i, warning(e.NSFW), e.Name, e.Version))
		}
		out = append(out, `{"id":"0","displayName":"本地漫画","lang":"localsourcelang","iconUrl":"/api/v1/source/105/thumbnail","supportsLatest":false,`+
			`"contentWarning":"SAFE","extension":{"name":"","versionName":""}}`)
		return `{"sources":{"nodes":[` + strings.Join(out, ",") + `]}}`, true
	}
	if f.failWrites {
		return "!扩展写入失败（测试）", true
	}
	action := "update"
	var ids []string
	if op == "ChangeExtension" {
		id, _ := vars["id"].(string)
		ids = []string{id}
		patch, _ := vars["patch"].(map[string]any)
		action = ""
		for key, value := range patch {
			if value == nil {
				continue
			}
			if (key != "install" && key != "update" && key != "uninstall") || value != true || action != "" {
				return "!扩展命令必须互斥", true
			}
			action = key
		}
		if action == "" {
			return "!缺少扩展命令", true
		}
	} else {
		values, _ := vars["ids"].([]any)
		for _, value := range values {
			id, _ := value.(string)
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return "!未指定扩展", true
	}
	var out []string
	for _, id := range ids {
		e, ok := f.extensionState[id]
		if !ok {
			return "!扩展不存在（测试）", true
		}
		switch action {
		case "install":
			e.Installed, e.Update = true, false
		case "uninstall":
			e.Installed, e.Update = false, false
		case "update":
			if !e.Installed || !e.Update {
				return "!扩展未安装或没有更新（测试）", true
			}
			e.Update = false
			parts := strings.Split(e.Version, ".")
			last, _ := strconv.Atoi(parts[len(parts)-1])
			parts[len(parts)-1] = strconv.Itoa(last + 1)
			e.Version = strings.Join(parts, ".")
		}
		f.extensionState[id] = e
		out = append(out, extensionJSON(e, 0))
	}
	if op == "ChangeExtension" {
		return `{"updateExtension":{"extension":` + out[0] + `}}`, true
	}
	return `{"updateExtensions":{"extensions":[` + strings.Join(out, ",") + `]}}`, true
}
