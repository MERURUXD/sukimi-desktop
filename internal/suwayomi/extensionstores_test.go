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
		t.Fatalf("Incomplete repository details: %+v", stores)
	}
	exts, err := Extensions(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	url := "https://extensions.example.test/added/index.json"
	added, err := AddExtensionStore(ctx, s, url)
	if err != nil || added.AddExtensionStore == nil || added.AddExtensionStore.ExtensionStore.IndexUrl != url {
		t.Fatalf("Adding the repository failed: %v", err)
	}
	loaded, err := ExtensionStores(ctx, s)
	if err != nil || len(loaded.ExtensionStores.Nodes) != 3 || loaded.ExtensionStores.Nodes[2].IndexUrl != url || loaded.ExtensionStores.Nodes[2].Name != added.AddExtensionStore.ExtensionStore.Name {
		t.Fatalf("Reloading the repositories lost the addition: %v", err)
	}
	if _, err := AddExtensionStore(ctx, s, url); err == nil {
		t.Fatal("A duplicate repository was not rejected")
	}
	removed, err := RemoveExtensionStore(ctx, s, url)
	if err != nil || removed.RemoveExtensionStore == nil || removed.RemoveExtensionStore.ExtensionStore == nil || removed.RemoveExtensionStore.ExtensionStore.IndexUrl != url {
		t.Fatalf("Removing the repository failed: %v", err)
	}
	removed, err = RemoveExtensionStore(ctx, s, url)
	if err != nil || removed.RemoveExtensionStore == nil || removed.RemoveExtensionStore.ExtensionStore != nil {
		t.Fatalf("Removing it again did not return a valid empty result: %v", err)
	}
	after, err := ExtensionStores(ctx, s)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("Removal did not restore the original repository list: %v", err)
	}
	afterExts, err := Extensions(ctx, s)
	if err != nil || !reflect.DeepEqual(exts, afterExts) || f.Requests("ChangeExtension") != 0 {
		t.Fatalf("Repository changes altered extension installation state: %v", err)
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
		t.Fatal("Failing to add a repository did not return an error")
	}
	if _, err := RemoveExtensionStore(ctx, s, before.ExtensionStores.Nodes[0].IndexUrl); err == nil {
		t.Fatal("Failing to remove a repository did not return an error")
	}
	after, err := ExtensionStores(ctx, s)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("Failed writes changed the repository list: %v", err)
	}
	f.SetFailWrites(false)
	if _, err := RemoveExtensionStore(ctx, s, before.ExtensionStores.Nodes[0].IndexUrl); err != nil {
		t.Fatalf("Removal could not be retried after a failure: %v", err)
	}
	if _, err := AddExtensionStore(ctx, s, "https://extensions.example.test/failed.json"); err != nil {
		t.Fatalf("Addition could not be retried after a failure: %v", err)
	}
}

func TestExtensionStoresEmptyAndIsolated(t *testing.T) {
	ctx := context.Background()
	empty := apitest.New("NONE")
	empty.SetExtensionStores(nil)
	r, err := ExtensionStores(ctx, librarySession(t, empty))
	if err != nil || len(r.ExtensionStores.Nodes) != 0 {
		t.Fatalf("The empty repository list was replaced by default data: %v", err)
	}
	r, err = ExtensionStores(ctx, librarySession(t, apitest.New("NONE")))
	if err != nil || len(r.ExtensionStores.Nodes) != 2 {
		t.Fatalf("Another server's repositories were modified: %v", err)
	}
}

func TestExtensionStoresRefreshAuthentication(t *testing.T) {
	ctx := context.Background()
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	f.ExpireAll()
	if _, err := ExtensionStores(ctx, s); err != nil {
		t.Fatalf("Could not read repositories after token refresh: %v", err)
	}
	url := "https://extensions.example.test/auth/index.json"
	f.ExpireAll()
	if _, err := AddExtensionStore(ctx, s, url); err != nil {
		t.Fatalf("Could not add a repository after token refresh: %v", err)
	}
	f.ExpireAll()
	if _, err := RemoveExtensionStore(ctx, s, url); err != nil {
		t.Fatalf("Could not remove a repository after token refresh: %v", err)
	}
	if f.Refreshes() != 3 {
		t.Fatalf("Unexpected refresh count for repository requests: %d", f.Refreshes())
	}
}
