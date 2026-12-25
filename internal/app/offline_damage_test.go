package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
)

// Damaged offline files are reported once per opened store, named in Settings,
// and refused once when the user saves several chapters of that title.
func TestOfflineDamageIsReported(t *testing.T) {
	const addr = "https://offline.example"
	root, acct := t.TempDir(), suwayomiAccount(addr)
	st, err := offline.Open(root, acct, addr)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []offline.Manga{{ID: 7, Title: "星海"}, {ID: 8, Title: "雨巷"}} {
		if err := st.PutManga(m, 1); err != nil {
			t.Fatal(err)
		}
	}
	dir := offline.Dir(root, acct)
	for name, content := range map[string]string{"m7/manga.json": "", "m8/manga.json": `{"id":8,"title":"雨巷","chap`, "pending.json": ""} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if st, err = offline.Open(root, acct, addr); err != nil {
		t.Fatal(err)
	}

	a := &app{
		offlineRoot: root,
		cfg:         &config{Server: addr, OfflineDir: root, Account: &acct},
		conn:        suwayomi.NewSession(addr, backend.AuthNone, &backend.MemoryTokens{}, nil),
	}
	a.useAccount(acct, st, root, nil)
	a.off = nil
	a.useAccount(acct, st, root, nil) // Reconnecting reuses the store and must not repeat the notices.
	if len(a.toasts) != 2 || a.toasts[0].Title != zh.OfflineDamagedWorks(2) || a.toasts[1].Title != zh.OfflineDamagedQueue() {
		t.Fatalf("notices = %+v", a.toasts)
	}

	tt := newTester(a.offlineSettings)
	folder := func(m string) string { return filepath.Join("offline", filepath.Base(dir), m) }
	for _, want := range []string{
		zh.SettingsOfflineDamagedUnknown(folder("m7")),
		zh.SettingsOfflineDamagedWork("雨巷", folder("m8")),
		zh.SettingsOfflineDamagedQueue(st.SetAside()[0]),
	} {
		if !tt.HasText(want) {
			t.Errorf("Settings did not show %q; got %q", want, tt.Texts())
		}
	}

	a.toasts = nil
	d := &detail{m: &manga{id: 7, title: "星海"}, chapters: []chapter{{id: 71, name: "第 1 话"}, {id: 72, name: "第 2 话"}}}
	a.saveOffline(d, []int{0, 1})
	if len(a.toasts) != 1 || !strings.Contains(a.toasts[0].Title, folder("m7")) || len(a.off.jobs) != 0 {
		t.Fatalf("notices = %+v, queued = %d", a.toasts, len(a.off.jobs))
	}
}
