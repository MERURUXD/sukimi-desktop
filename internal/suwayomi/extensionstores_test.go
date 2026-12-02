package suwayomi

import (
	"context"
	"reflect"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func TestExtensionStoresRoundTrip(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	s := librarySession(t, f)
	before, err := ExtensionStores(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	stores := before.ExtensionStores.Nodes
	if len(stores) != 2 || stores[0].Name != "虚构主仓库" || stores[0].BadgeLabel != "主" || stores[0].IsLegacy || !stores[1].IsLegacy {
		t.Fatalf("仓库资料不完整：%+v", stores)
	}
	exts, err := Extensions(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	url := "https://extensions.example.test/added/index.json"
	added, err := AddExtensionStore(ctx, s, url)
	if err != nil || added.AddExtensionStore == nil || added.AddExtensionStore.ExtensionStore.IndexUrl != url {
		t.Fatalf("添加仓库失败：%v", err)
	}
	loaded, err := ExtensionStores(ctx, s)
	if err != nil || len(loaded.ExtensionStores.Nodes) != 3 || loaded.ExtensionStores.Nodes[2].IndexUrl != url || loaded.ExtensionStores.Nodes[2].Name != added.AddExtensionStore.ExtensionStore.Name {
		t.Fatalf("重读仓库未保留添加结果：%v", err)
	}
	if _, err := AddExtensionStore(ctx, s, url); err == nil {
		t.Fatal("重复仓库未被拒绝")
	}
	removed, err := RemoveExtensionStore(ctx, s, url)
	if err != nil || removed.RemoveExtensionStore == nil || removed.RemoveExtensionStore.ExtensionStore == nil || removed.RemoveExtensionStore.ExtensionStore.IndexUrl != url {
		t.Fatalf("移除仓库失败：%v", err)
	}
	removed, err = RemoveExtensionStore(ctx, s, url)
	if err != nil || removed.RemoveExtensionStore == nil || removed.RemoveExtensionStore.ExtensionStore != nil {
		t.Fatalf("再次移除没有返回合法的空结果：%v", err)
	}
	after, err := ExtensionStores(ctx, s)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("移除后没有恢复原仓库列表：%v", err)
	}
	afterExts, err := Extensions(ctx, s)
	if err != nil || !reflect.DeepEqual(exts, afterExts) || f.Requests("ChangeExtension") != 0 {
		t.Fatalf("仓库操作改变了扩展安装状态：%v", err)
	}
}

func TestExtensionStoreFailuresPreserveData(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("NONE")
	s := librarySession(t, f)
	before, err := ExtensionStores(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	f.SetFailWrites(true)
	if _, err := AddExtensionStore(ctx, s, "https://extensions.example.test/failed.json"); err == nil {
		t.Fatal("添加失败未返回错误")
	}
	if _, err := RemoveExtensionStore(ctx, s, before.ExtensionStores.Nodes[0].IndexUrl); err == nil {
		t.Fatal("移除失败未返回错误")
	}
	after, err := ExtensionStores(ctx, s)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("失败写入改变了仓库：%v", err)
	}
	f.SetFailWrites(false)
	if _, err := RemoveExtensionStore(ctx, s, before.ExtensionStores.Nodes[0].IndexUrl); err != nil {
		t.Fatalf("移除失败后不能重试：%v", err)
	}
	if _, err := AddExtensionStore(ctx, s, "https://extensions.example.test/failed.json"); err != nil {
		t.Fatalf("添加失败后不能重试：%v", err)
	}
}

func TestExtensionStoresEmptyAndIsolated(t *testing.T) {
	ctx := context.Background()
	empty := apitest.New("NONE")
	empty.SetExtensionStores(nil)
	r, err := ExtensionStores(ctx, librarySession(t, empty))
	if err != nil || len(r.ExtensionStores.Nodes) != 0 {
		t.Fatalf("空仓库列表被默认数据替代：%v", err)
	}
	r, err = ExtensionStores(ctx, librarySession(t, apitest.New("NONE")))
	if err != nil || len(r.ExtensionStores.Nodes) != 2 {
		t.Fatalf("另一个服务端的仓库被修改：%v", err)
	}
}

func TestExtensionStoresRefreshAuthentication(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	f.ExpireAll()
	if _, err := ExtensionStores(ctx, s); err != nil {
		t.Fatalf("续期后无法读取仓库：%v", err)
	}
	url := "https://extensions.example.test/auth/index.json"
	f.ExpireAll()
	if _, err := AddExtensionStore(ctx, s, url); err != nil {
		t.Fatalf("续期后无法添加仓库：%v", err)
	}
	f.ExpireAll()
	if _, err := RemoveExtensionStore(ctx, s, url); err != nil {
		t.Fatalf("续期后无法移除仓库：%v", err)
	}
	if f.Refreshes() != 3 {
		t.Fatalf("仓库请求续期次数不符：%d", f.Refreshes())
	}
}
