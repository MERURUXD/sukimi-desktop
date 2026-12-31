package app

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/offline"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

func (h *harness) openStore(owner backend.Account) *offline.Store {
	h.t.Helper()
	st, err := offline.Open(h.a.offlineRoot, owner, h.url)
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}

// pendingOn queues completed progress for chapter in manga in the offline store st and returns the pending file's raw contents.
func (h *harness) pendingOn(st *offline.Store, manga, chapter int) []byte {
	h.t.Helper()
	if err := st.PutManga(offline.Manga{ID: manga, Title: "虚构作品", Chapters: []offline.Chapter{{ID: chapter, Order: 3, Name: "第 3 话"}}}, 1); err != nil {
		h.t.Fatal(err)
	}
	if err := st.Record(offline.Progress{Chapter: chapter, Page: 3, Read: true, At: 1_700_000_000}, true); err != nil {
		h.t.Fatal(err)
	}
	return h.pendingFile(st.Owner())
}

func (h *harness) pendingFile(owner backend.Account) []byte {
	h.t.Helper()
	b, err := os.ReadFile(filepath.Join(offline.Dir(h.a.offlineRoot, owner), "pending.json"))
	if err != nil {
		h.t.Fatal(err)
	}
	return b
}

// onlyOursSent waits for ours to reach account c, then verifies that theirs never reached the server and its pending file is unchanged.
func (h *harness) onlyOursSent(c *client.Client, manga, ours, theirs int, owner backend.Account, before []byte) {
	h.t.Helper()
	h.until("this account's progress to reach the server", func() bool { return shikiRead(h.t, c, manga, ours) })
	if shikiRead(h.t, c, manga, theirs) {
		h.t.Fatal("another account's pending progress marked this chapter as read on the server")
	}
	if after := h.pendingFile(owner); string(after) != string(before) {
		h.t.Fatalf("another account's pending progress changed:\nbefore %s\nafter %s", before, after)
	}
}

// Replacing Suwayomi with Shiki at the same address does not give the old pending progress a valid target; those chapter IDs refer to another server's works.
// Use a chapter ID that also exists on Shiki. Do not send or clear the old progress; it should still upload if Suwayomi returns.
func TestShikiAtTheSameAddressLeavesSuwayomiPendingAlone(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	manga, chapters := shikiChapters(t, admin)
	theirs, ours := chapters[1], chapters[2]
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.a.cfg.Server = h.url
	suwayomi := h.owner()
	before := h.pendingOn(h.openStore(suwayomi), manga, theirs)
	me, err := admin.Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := h.shikiAccount(s, me.ID)
	h.pendingOn(h.openStore(want), manga, ours)

	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.onlyOursSent(admin, manga, ours, theirs, suwayomi, before)
	if st := h.a.offStore(); st == nil || st.Owner() != want {
		t.Fatalf("the Shiki session should use its own account's local copy: %+v", st)
	}
	if h.a.cfg.Account == nil || *h.a.cfg.Account != want {
		t.Fatalf("config should remember the connected account so its offline copy can be found when unreachable: %+v", h.a.cfg.Account)
	}
}

// If Shiki account A expires and B signs in on this computer, never send A's pending progress under B.
func TestNextShikiUserDoesNotGetLastUsersPending(t *testing.T) {
	heavyTest(t)
	s := shikitest.Start(t)
	aliceID, bobID := s.AddUser("alice", "alice-pass"), s.AddUser("bob", "bob-pass")
	bob := s.Login("bob", "bob-pass")
	s.Import(s.Login("alice", "alice-pass"), shikiBook())
	s.Import(bob, shikiBook())
	manga, chapters := shikiChapters(t, bob)
	theirs, ours := chapters[1], chapters[2]

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin("alice", "alice-pass")
	alice := h.shikiAccount(s, aliceID)
	st := h.a.offStore()
	if st == nil || st.Owner() != alice {
		t.Fatalf("signing in as A should open A's offline copy: %+v", st)
	}
	// Keep this item in UI memory. It survives session expiry, but B must not reuse it after sign-in.
	before := h.pendingOn(st, manga, theirs)
	h.pendingOn(h.openStore(h.shikiAccount(s, bobID)), manga, ours)

	if err := s.Admin().DeleteUser(context.Background(), aliceID); err != nil {
		t.Fatal(err)
	}
	h.a.loadLibrary()
	h.until("return to sign-in", func() bool { return h.a.screen == screenLogin })
	act(func() { h.a.username = "" })() // The previous account's username is still in the field.
	h.shikiLogin("bob", "bob-pass")
	h.onlyOursSent(bob, manga, ours, theirs, alice, before)
	if st := h.a.offStore(); st == nil || st.Owner() != h.shikiAccount(s, bobID) {
		t.Fatalf("signing in as B should switch to B's offline copy: %+v", st)
	}
}

// Old config stores only the address, not an account. If the owner cannot be resolved, do not open the offline shelf on a failed connection; wait for a successful account lookup.
func TestUnresolvedAccountOpensNoShelf(t *testing.T) {
	h, id := offlineHarness(t)
	h.saveToThisComputer(zh.DetailChapterRowUnread("第 3 话"), id)
	h.a.cfg.Account = &backend.Account{Instance: backend.SuwayomiAt(h.url)}

	h.down.Store(true)
	h.a.connect()
	h.until("connection failure", func() bool { return !h.a.busy })
	if h.a.screen == screenOffline || h.a.offStore() != nil {
		t.Fatal("offline shelf should not open before the account is resolved")
	}
}

// Legacy Suwayomi offline copies were scoped by address, not account. Assign the whole store to the first resolved account and send its pending progress under that account.
func TestUpgradeClaimsTheAddressCopyForTheFirstAccount(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cfg.Server = h.url
	h.fake.Chapters, h.fake.Pages = 3, 4
	h.a.cfg.Account = &backend.Account{Instance: backend.SuwayomiAt(h.url)}
	legacy := backend.SuwayomiAt(h.url).Unclaimed()
	id := apitest.ChapterID(2, 3)
	h.pendingOn(h.openStore(legacy), 2, id)

	h.connect()
	h.until("report back after claiming work", func() bool {
		st := h.a.offStore()
		return st != nil && st.Owner() == h.owner() && h.fake.ChapterState(id).Read && len(st.Pending()) == 0
	})
	if _, err := os.Stat(offline.Dir(h.a.offlineRoot, legacy)); !os.IsNotExist(err) {
		t.Fatalf("the entire directory stored by address should be assigned to the account: %v", err)
	}
	if got := h.a.cfg.lastAccount(); got != h.owner() {
		t.Fatalf("config should remember the resolved account: %+v", got)
	}
}

// If account lookup fails, do not open the offline copy or move the address-scoped store. Leave it for the account resolved later.
func TestAccountLookupFailureLeavesTheAddressCopyAlone(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cfg.Server = h.url
	h.fake.UserError = "服务端出错"
	legacy := backend.SuwayomiAt(h.url).Unclaimed()
	before := h.pendingOn(h.openStore(legacy), 2, apitest.ChapterID(2, 3))

	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 2") })
	h.settle()
	if h.a.offStore() != nil || h.a.account.Resolved() {
		t.Fatalf("a failed account lookup should not open an offline copy: %+v", h.a.account)
	}
	if after := h.pendingFile(legacy); string(after) != string(before) || h.fake.ChapterState(apitest.ChapterID(2, 3)).Read {
		t.Fatal("a failed account lookup should neither change address-scoped data nor send its progress")
	}
}

// Older Suwayomi has no account lookup. Treat it as single-user account 0 and keep using the address-scoped store in place.
func TestLegacySuwayomiKeepsTheAddressCopy(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.cfg.Server = h.url
	h.fake.Chapters, h.fake.Pages = 3, 4
	h.fake.UserError = "Cannot query field 'user' on type 'Query'"
	legacy := backend.SuwayomiAt(h.url).Unclaimed()
	id := apitest.ChapterID(2, 3)
	h.pendingOn(h.openStore(legacy), 2, id)

	h.connect()
	h.until("result received", func() bool {
		st := h.a.offStore()
		// Wait until the server has the read flag and the local pending entry is cleared.
		return st != nil && st.Owner() == legacy && h.fake.ChapterState(id).Read && len(st.Pending()) == 0
	})
}

// Switching accounts on the same Suwayomi server must not send progress left by the old account under the new one.
func TestNextSuwayomiUserDoesNotGetLastUsersPending(t *testing.T) {
	h, id := offlineHarness(t)
	first := h.a.offStore()
	if first == nil || first.Owner() != h.owner() {
		t.Fatalf("expected the offline copy for account %d: %+v", apitest.UserID, first)
	}
	before := h.pendingOn(first, 2, id)

	h.fake.SetUser(apitest.UserID + 1)
	h.down.Store(true) // Block progress upload first, then allow it after switching accounts.
	h.a.connect()
	h.until("connection failure", func() bool { return !h.a.busy })
	h.down.Store(false)
	h.a.connect()
	next := backend.AccountOf(backend.SuwayomiAt(h.url), apitest.UserID+1)
	h.until("the new account's offline copy", func() bool {
		st := h.a.offStore()
		return h.a.screen == screenMain && st != nil && st.Owner() == next
	})
	h.settle()
	if h.fake.ChapterState(id).Read {
		t.Fatal("the previous account's pending progress was sent for the current account")
	}
	if after := h.pendingFile(h.owner()); string(after) != string(before) {
		t.Fatalf("the previous account's pending progress changed:\nbefore %s\nafter %s", before, after)
	}
}

// While connected to Shiki, persist the account in config so the app can open that account's offline copies even after an offline restart.
func TestShikiShelfFollowsTheSavedAccount(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	manga, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	want := h.a.account
	if got := loadConfig(filepath.Dir(h.a.cfg.path)).lastAccount(); got != want || want.Kind != backend.Shiki {
		t.Fatalf("account saved in config is %+v; want %+v", got, want)
	}
	// Save a chapter directly to the offline store; this Shiki has no source plugin to fetch page images.
	st := h.a.offStore()
	if err := st.PutManga(offline.Manga{ID: manga, Title: "星海", Chapters: []offline.Chapter{{ID: chapters[0], Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(manga, chapters[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add(marginPNG(t, 60, 90, image.Rect(5, 5, 55, 85))); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(1); err != nil {
		t.Fatal(err)
	}

	h.down.Store(true)
	h.a.cfg = loadConfig(filepath.Dir(h.a.cfg.path))
	h.a.connect()
	h.until("offline shelf", func() bool { return h.a.screen == screenOffline && h.tt.HasText("星海") })
	if st := h.a.offStore(); st.Owner() != want {
		t.Fatalf("an unreachable server should open the last account's offline copy: %+v", st.Owner())
	}
}

// After Shiki replaces Suwayomi at the same address, the old Suwayomi offline directory cannot be opened. List it in Settings and delete it after confirmation without touching Shiki's store.
func TestSettingsListsAndDeletesCopiesLeftByTheOldBackend(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	manga, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.a.cfg.Server = h.url
	suwayomi := h.owner()
	h.pendingOn(h.openStore(suwayomi), manga, chapters[1])
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.pendingOn(h.a.offStore(), manga, chapters[2])

	h.openSettings(zh.SettingsTabStorage())
	h.click(zh.SettingsOfflineReading())
	title := zh.SettingsOfflineOrphan("Suwayomi")
	h.until("copies left by Suwayomi to be listed", func() bool { return h.tt.HasText(title) })
	h.click(zh.SettingsDelete())
	h.until("confirmation", func() bool { return h.tt.HasText(zh.SettingsOfflineOrphanPrompt()) })
	h.settle() // Outlast the repeated-click guard.
	h.click(zh.SettingsDelete())
	h.until("the deleted copy to disappear from the list", func() bool { return !h.tt.HasText(title) && !h.a.offlineOrphans.busy })
	if _, err := os.Stat(offline.Dir(h.a.offlineRoot, suwayomi)); !os.IsNotExist(err) {
		t.Fatalf("the directory left by Suwayomi should be removed: %v", err)
	}
	if st := h.a.offStore(); st == nil || len(st.Pending()) == 0 && !shikiRead(t, admin, manga, chapters[2]) {
		t.Fatal("the Shiki account's local copy should not change")
	}
}

// If the session switches while counting old directories from another server, completion must reenable Change and must not leave the previous server's list visible.
func TestOfflineOrphanCountSurvivesSessionReset(t *testing.T) {
	h, _ := offlineHarness(t)
	h.a.offlineOrphans.items = []offline.Orphan{{Owner: h.owner(), Chapters: 1}}
	h.a.loadOfflineOrphans()
	if !h.a.offlineOrphans.busy {
		t.Fatal("test precondition: count in progress")
	}
	h.a.resetSession()
	if h.a.offlineOrphans.items != nil {
		t.Fatal("directories for the old server address remained listed after the session changed")
	}
	h.until("unblock after counting", func() bool { return !h.a.offlineOrphans.busy })
}

type failingUserConn struct {
	backend.Conn
	fail *atomic.Bool
}

func (c failingUserConn) CurrentUser(ctx context.Context) (int, error) {
	if c.fail.Load() {
		return 0, errors.New("account lookup failed")
	}
	return c.Conn.CurrentUser(ctx)
}

func saveOfflineChapter(t *testing.T, st *offline.Store, manga int, title string, chapter int) {
	t.Helper()
	if err := st.PutManga(offline.Manga{ID: manga, Title: title, Chapters: []offline.Chapter{{ID: chapter, Order: 1, Name: "第 1 话"}}}, 1); err != nil {
		t.Fatal(err)
	}
	w, err := st.Begin(manga, chapter)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add(marginPNG(t, 60, 90, image.Rect(5, 5, 55, 85))); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
}

// Signing out forgets the previous user and keeps offline fallback locked until a resolved account enters main.
// If account B signs in while CurrentUser fails and then goes offline, A's offline copy must stay inaccessible and untouched on disk.
func TestSignOutUnresolvedLoginKeepsOfflineLocked(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 4
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin && !h.a.busy })
	h.login(apitest.Password)
	h.until("account A main screen", func() bool { return h.a.screen == screenMain && h.a.offStore() != nil })

	alice := h.owner()
	if h.a.account != alice || h.a.offStore().Owner() != alice {
		t.Fatalf("expected account A %+v, got account=%+v store=%+v", alice, h.a.account, h.a.offStore())
	}
	chID := apitest.ChapterID(2, 1)
	saveOfflineChapter(t, h.a.offStore(), 2, "虚构作品 2", chID)
	aliceDir := offline.Dir(h.a.offlineRoot, alice)

	act(func() { h.a.signOut() })()
	cfgDir := filepath.Dir(h.a.cfg.path)
	saved := loadConfig(cfgDir)
	if !saved.OfflineLocked || saved.lastAccount().Resolved() || saved.lastAccount().Instance != alice.Instance {
		t.Fatalf("signOut should lock offline and forget user while preserving instance: locked=%v last=%+v", saved.OfflineLocked, saved.lastAccount())
	}

	// Account B signs in on the same server while CurrentUser fails transiently.
	h.fake.SetUser(apitest.UserID + 1)
	h.fake.UserError = "服务端出错"
	h.until("sign-in screen after sign-out", func() bool { return h.a.screen == screenLogin && !h.a.busy })
	act(func() { h.a.username = "" })()
	h.login(apitest.Password)
	h.until("account B unresolved main screen", func() bool { return h.a.screen == screenMain && !h.a.busy })

	saved = loadConfig(cfgDir)
	if !saved.OfflineLocked || saved.lastAccount().Resolved() {
		t.Fatalf("unresolved login after sign-out must keep offline locked and user unresolved: locked=%v last=%+v", saved.OfflineLocked, saved.lastAccount())
	}

	// Simulate an offline restart. Account A's offline copy must not open, and its files must remain on disk.
	h.down.Store(true)
	h.a.cfg = loadConfig(cfgDir)
	h.a.connect()
	h.until("offline reconnect failure", func() bool { return !h.a.busy })
	if h.a.screen == screenOffline || h.a.offStore() != nil {
		t.Fatalf("offline reconnect exposed previous account copy: screen=%v store=%+v", h.a.screen, h.a.offStore())
	}
	if _, err := os.Stat(aliceDir); err != nil {
		t.Fatalf("account A's offline copy should remain preserved on disk: %v", err)
	}

	// Recovery as account B: once CurrentUser succeeds, B's identity is saved and OfflineLocked is cleared.
	h.fake.UserError = ""
	h.down.Store(false)
	h.a.connect()
	bob := backend.AccountOf(backend.SuwayomiAt(h.url), apitest.UserID+1)
	h.until("account B resolved", func() bool {
		st := h.a.offStore()
		return h.a.screen == screenMain && st != nil && st.Owner() == bob
	})
	saved = loadConfig(cfgDir)
	if saved.OfflineLocked || saved.lastAccount() != bob {
		t.Fatalf("resolved login should unlock offline and remember B: locked=%v last=%+v", saved.OfflineLocked, saved.lastAccount())
	}

	// Same-account recovery: account A signs out and signs back in with CurrentUser succeeding; A's preserved offline copy works again.
	act(func() { h.a.signOut() })()
	h.fake.SetUser(apitest.UserID)
	h.until("sign-in screen before A recovery", func() bool { return h.a.screen == screenLogin && !h.a.busy })
	act(func() { h.a.username = "" })()
	h.login(apitest.Password)
	h.until("account A recovered", func() bool {
		st := h.a.offStore()
		return h.a.screen == screenMain && st != nil && st.Owner() == alice
	})
	h.down.Store(true)
	h.a.cfg = loadConfig(cfgDir)
	h.a.connect()
	h.until("account A offline shelf", func() bool { return h.a.screen == screenOffline && h.a.offStore() != nil })
	if h.a.offStore().Owner() != alice || !h.a.offStore().Has(chID) {
		t.Fatalf("account A should recover its preserved offline copy: owner=%+v has=%v", h.a.offStore().Owner(), h.a.offStore().Has(chID))
	}
}

// Changing password invalidates sessions like sign-out: forget the previous user and keep offline locked until a resolved login enters main.
func TestPasswordChangedUnresolvedLoginKeepsOfflineLocked(t *testing.T) {
	s := shikitest.Start(t)
	aliceID, bobID := s.AddUser("alice", "alice-pass"), s.AddUser("bob", "bob-pass")
	aliceClient := s.Login("alice", "alice-pass")
	s.Import(aliceClient, shikiBook())
	manga, chapters := shikiChapters(t, aliceClient)

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin("alice", "alice-pass")

	alice := h.shikiAccount(s, aliceID)
	bob := h.shikiAccount(s, bobID)
	saveOfflineChapter(t, h.a.offStore(), manga, "星海", chapters[0])
	aliceDir := offline.Dir(h.a.offlineRoot, alice)

	act(func() { h.a.passwordChanged() })()
	cfgDir := filepath.Dir(h.a.cfg.path)
	saved := loadConfig(cfgDir)
	if !saved.OfflineLocked || saved.lastAccount().Resolved() || saved.lastAccount().Instance != alice.Instance {
		t.Fatalf("passwordChanged should lock offline and forget user while preserving instance: locked=%v last=%+v", saved.OfflineLocked, saved.lastAccount())
	}

	// Account B signs in while CurrentUser fails transiently.
	var failUser atomic.Bool
	failUser.Store(true)
	act(func() {
		h.a.conn = failingUserConn{Conn: h.a.conn, fail: &failUser}
		h.a.username = ""
	})()
	h.shikiLogin("bob", "bob-pass")
	saved = loadConfig(cfgDir)
	if !saved.OfflineLocked || saved.lastAccount().Resolved() {
		t.Fatalf("unresolved login after passwordChanged must keep offline locked and user unresolved: locked=%v last=%+v", saved.OfflineLocked, saved.lastAccount())
	}

	// Offline restart must not open A's offline copy and must keep A's files on disk.
	h.down.Store(true)
	h.a.cfg = loadConfig(cfgDir)
	h.a.connect()
	h.until("offline reconnect failure", func() bool { return !h.a.busy })
	if h.a.screen == screenOffline || h.a.offStore() != nil {
		t.Fatalf("offline reconnect after passwordChanged exposed previous account copy: screen=%v store=%+v", h.a.screen, h.a.offStore())
	}
	if _, err := os.Stat(aliceDir); err != nil {
		t.Fatalf("account A's offline copy should remain preserved on disk: %v", err)
	}

	// Recovery: once online and CurrentUser succeeds, B's account is saved and OfflineLocked is cleared.
	failUser.Store(false)
	h.down.Store(false)
	h.a.connect()
	h.until("account B resolved after recovery", func() bool {
		st := h.a.offStore()
		return h.a.screen == screenMain && st != nil && st.Owner() == bob
	})
	saved = loadConfig(cfgDir)
	if saved.OfflineLocked || saved.lastAccount() != bob {
		t.Fatalf("resolved login should unlock offline and remember B: locked=%v last=%+v", saved.OfflineLocked, saved.lastAccount())
	}
}

// When a session expires and another account logs in while CurrentUser fails, signIn must clear the remembered previous user so an offline reconnect cannot open it.
func TestExpiredUnresolvedLoginClearsRememberedAccount(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 4
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin && !h.a.busy })
	h.login(apitest.Password)
	h.until("account A main screen", func() bool { return h.a.screen == screenMain && h.a.offStore() != nil })

	alice := h.owner()
	saveOfflineChapter(t, h.a.offStore(), 2, "虚构作品 2", apitest.ChapterID(2, 1))
	aliceDir := offline.Dir(h.a.offlineRoot, alice)

	// Expire A's session to return to login without setting OfflineLocked.
	h.fake.RevokeRefresh()
	h.fake.ExpireAll()
	h.a.loadLibrary()
	h.until("return to sign-in after expiry", func() bool { return h.a.screen == screenLogin })

	// Account B logs in while CurrentUser fails.
	h.fake.SetUser(apitest.UserID + 1)
	h.fake.UserError = "服务端出错"
	act(func() { h.a.username = "" })()
	h.login(apitest.Password)
	h.until("account B unresolved main screen", func() bool { return h.a.screen == screenMain && !h.a.busy })

	cfgDir := filepath.Dir(h.a.cfg.path)
	saved := loadConfig(cfgDir)
	if saved.lastAccount().Resolved() {
		t.Fatalf("unresolved login after session expiry must clear remembered account: %+v", saved.lastAccount())
	}

	// Offline restart must not open A's offline copy and must preserve A's files on disk.
	h.down.Store(true)
	h.a.cfg = loadConfig(cfgDir)
	h.a.connect()
	h.until("offline reconnect failure", func() bool { return !h.a.busy })
	if h.a.screen == screenOffline || h.a.offStore() != nil {
		t.Fatalf("offline reconnect after expired unresolved login exposed previous account copy: screen=%v store=%+v", h.a.screen, h.a.offStore())
	}
	if _, err := os.Stat(aliceDir); err != nil {
		t.Fatalf("account A's offline copy should remain preserved on disk: %v", err)
	}

	// Recovery as B once CurrentUser succeeds.
	h.fake.UserError = ""
	h.down.Store(false)
	h.a.connect()
	bob := backend.AccountOf(backend.SuwayomiAt(h.url), apitest.UserID+1)
	h.until("account B resolved", func() bool {
		st := h.a.offStore()
		return h.a.screen == screenMain && st != nil && st.Owner() == bob
	})
	if got := loadConfig(cfgDir).lastAccount(); got != bob {
		t.Fatalf("resolved login should remember B: %+v", got)
	}
}

// Restoring a saved session for the same account while CurrentUser fails transiently must not erase the remembered account, so a subsequent offline launch can still open that account's shelf.
func TestRestoreTransientLookupFailureKeepsRememberedAccount(t *testing.T) {
	h := newHarness(t, "UI_LOGIN", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 4
	h.connect()
	h.until("sign-in screen", func() bool { return h.a.screen == screenLogin && !h.a.busy })
	h.login(apitest.Password)
	h.until("account A main screen", func() bool { return h.a.screen == screenMain && h.a.offStore() != nil })

	alice := h.owner()
	chID := apitest.ChapterID(2, 1)
	saveOfflineChapter(t, h.a.offStore(), 2, "虚构作品 2", chID)
	cfgDir := filepath.Dir(h.a.cfg.path)

	// Reconnect and restore A's saved token while CurrentUser fails transiently.
	h.fake.UserError = "服务端出错"
	h.a.cfg = loadConfig(cfgDir)
	h.a.connect()
	h.until("restored main screen with unresolved account", func() bool { return h.a.screen == screenMain && !h.a.busy })
	if h.a.offStore() != nil || h.a.account.Resolved() {
		t.Fatalf("transient lookup failure should keep session store closed: account=%+v store=%+v", h.a.account, h.a.offStore())
	}
	if got := loadConfig(cfgDir).lastAccount(); got != alice {
		t.Fatalf("restoring the same account should preserve remembered account on transient lookup failure: got=%+v want=%+v", got, alice)
	}

	// Next launch is offline without another successful lookup: A's own offline shelf still opens.
	h.down.Store(true)
	h.a.cfg = loadConfig(cfgDir)
	h.a.connect()
	h.until("account A offline shelf", func() bool { return h.a.screen == screenOffline && h.a.offStore() != nil })
	if h.a.offStore().Owner() != alice || !h.a.offStore().Has(chID) {
		t.Fatalf("account A should still open its offline shelf: owner=%+v has=%v", h.a.offStore().Owner(), h.a.offStore().Has(chID))
	}
}

func TestReconnectingToAnotherUserRetiresProbeWork(t *testing.T) {
	h := homeHarness(t)
	w := withWidgets(h)
	h.connect()
	h.until("initial account widget", func() bool {
		s, ok := w.read()
		return ok && s.Account == linkAccount(h.owner()) && !h.a.busy
	})
	old := h.a.account
	h.fake.SetUser(old.User + 1)
	release := h.fake.Hold("CurrentUser")
	defer release()
	act(h.a.connect)()
	h.until("account lookup", func() bool { n, _ := h.fake.Held("CurrentUser"); return n == 1 })
	// Home can start a queue refresh while the old connection is still visible.
	q := h.a.openDownloads()
	probe := h.a.sessionCtx
	h.a.cfg.NoticeSince = 1 << 60
	h.a.cfg.LeftAt = 123
	h.a.cfg.LeftUser = old.User
	release()
	h.until("replacement account", func() bool { return h.a.account.User == old.User+1 && h.a.screen == screenMain })
	if probe.Err() == nil || h.a.downloads == q {
		t.Error("probe work survived account takeover")
	}
	if h.a.cfg.NoticeSince == 1<<60 || h.a.cfg.LeftAt != 0 {
		t.Error("inherited old notification timestamps")
	}
	if s, ok := w.read(); ok && s.Account == linkAccount(old) {
		t.Error("old account widget still published")
	}
}

func TestSignOutDetachesAccountBeforeOfflineReopen(t *testing.T) {
	posts := make(chan func(), 1)
	const addr = "https://fictional.invalid"
	old := suwayomiAccount(addr)
	a := newApp(&config{Server: addr, Account: &old}, nil, func(fn func()) { posts <- fn })
	defer a.stopSession()
	a.account, a.info.Instance, a.offlineRoot = old, old.Instance, t.TempDir()
	a.conn = suwayomi.NewSession(addr, backend.AuthLogin, &backend.MemoryTokens{}, nil)
	a.reopenOffline(old, false)
	var apply func()
	select {
	case apply = <-posts:
	case <-time.After(5 * time.Second):
		t.Fatal("store not reopened")
	}
	act(a.signOut)()
	apply()
	if a.account.Resolved() || a.offStore() != nil {
		t.Fatal("signed-out account reattached")
	}
}
