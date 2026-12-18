package apitest

import (
	"encoding/json"
	"net/url"
	"slices"
)

// URLs are inert identifiers; the fixture does not fetch them.
type ExtensionStore struct {
	IndexURL   string `json:"indexUrl"`
	Name       string `json:"name"`
	BadgeLabel string `json:"badgeLabel"`
	Legacy     bool   `json:"isLegacy"`
}

func (f *Server) initExtensionStores() {
	if f.extensionStores == nil {
		f.extensionStores = []ExtensionStore{
			{"https://extensions.example.test/primary/index.min.json", "虚构主仓库", "主", false},
			{"https://extensions.example.test/legacy/index.min.json", "虚构旧仓库", "旧", true},
		}
	}
}

// An empty input does not restore the defaults.
func (f *Server) SetExtensionStores(stores []ExtensionStore) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.extensionStores = append([]ExtensionStore{}, stores...)
}

func (f *Server) serveExtensionStores(op string, vars map[string]any) (string, bool) {
	switch op {
	case "ExtensionStores", "AddExtensionStore", "RemoveExtensionStore":
	default:
		return "", false
	}
	f.initExtensionStores()
	if op == "ExtensionStores" {
		b, _ := json.Marshal(f.extensionStores)
		return `{"extensionStores":{"nodes":` + string(b) + `}}`, true
	}
	if f.failWrites {
		return "!扩展仓库写入失败（测试）", true
	}
	indexURL, _ := vars["url"].(string)
	u, err := url.Parse(indexURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "!扩展仓库地址无效（测试）", true
	}
	i := slices.IndexFunc(f.extensionStores, func(s ExtensionStore) bool { return s.IndexURL == indexURL })
	var store *ExtensionStore
	field := "removeExtensionStore"
	if op == "AddExtensionStore" {
		if i >= 0 {
			return "!扩展仓库已存在（测试）", true
		}
		field = "addExtensionStore"
		store = &ExtensionStore{IndexURL: indexURL, Name: "虚构新仓库", BadgeLabel: "新"}
		f.extensionStores = append(f.extensionStores, *store)
	} else if i >= 0 {
		removed := f.extensionStores[i]
		store = &removed
		f.extensionStores = slices.Delete(f.extensionStores, i, i+1)
	}
	b, _ := json.Marshal(store)
	return `{"` + field + `":{"extensionStore":` + string(b) + `}}`, true
}
