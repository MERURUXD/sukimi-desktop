package shiki_test

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	sk "github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

type forgedBackup struct{ backend.ValidatedBackup }
type forgedConfirmation struct{ backend.RestoreConfirmation }
type forgedJob struct{}

func (forgedJob) ID() string { return "forged" }

// 从一台 Shiki 导出的备份恢复到另一台：校验报出没装的图源，恢复后书库与原来一样；
// 同一份确认只能用一次，校验后改过的文件、别处造的值都不认，再恢复一次不添东西。
func TestBackupRoundTripBetweenServers(t *testing.T) {
	_, from := seeded(t)
	var file bytes.Buffer
	left, err := from.CreateBackup(ctx, &file)
	if err != nil || left != 0 || file.Len() == 0 {
		t.Fatalf("导出 %d 字节，漏下 %d，%v", file.Len(), left, err)
	}
	backup := file.Bytes()
	to := login(t, shikitest.Start(t), &backend.MemoryTokens{}, nil)

	if _, err := to.ValidateBackup(ctx, bytes.NewReader(nil), "empty.tachibk"); !errors.Is(err, backend.ErrBackupEmpty) {
		t.Fatalf("空文件：%v", err)
	}
	v, err := to.ValidateBackup(ctx, bytes.NewReader(backup), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	if v.Name() != "demo.tachibk" || v.Size() != int64(len(backup)) ||
		!slices.Equal(v.MissingSources(), []backend.MissingBackupSource{{ID: "4242", Name: "虚构图源"}}) {
		t.Fatalf("校验结果 %q %d %+v", v.Name(), v.Size(), v.MissingSources())
	}

	changed := append(slices.Clone(backup), 0)
	if _, err := to.RestoreBackup(ctx, v, bytes.NewReader(changed), to.ConfirmRestore(v, backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupChanged) {
		t.Fatalf("校验后改过的文件：%v", err)
	}
	if _, err := to.RestoreBackup(ctx, forgedBackup{v}, bytes.NewReader(backup), to.ConfirmRestore(v, backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("伪造的校验结果：%v", err)
	}
	if _, err := to.RestoreBackup(ctx, v, bytes.NewReader(backup), forgedConfirmation{}); !errors.Is(err, backend.ErrBackupConfirmation) {
		t.Fatalf("伪造的确认：%v", err)
	}
	if _, err := from.RestoreBackup(ctx, v, bytes.NewReader(backup), from.ConfirmRestore(v, backend.RestoreOptions{})); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("另一个会话的校验结果：%v", err)
	}
	if _, err := to.RestoreStatus(ctx, forgedJob{}); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("伪造的恢复任务：%v", err)
	}
	if lib, err := to.Library(ctx); err != nil || len(lib.Manga) != 0 {
		t.Fatalf("被拒的恢复动了书库：%d 部，%v", len(lib.Manga), err)
	}

	restore := func(v backend.ValidatedBackup) {
		t.Helper()
		c := to.ConfirmRestore(v, backend.RestoreOptions{})
		job, err := to.RestoreBackup(ctx, v, bytes.NewReader(backup), c)
		if err != nil {
			t.Fatalf("恢复：%v", err)
		}
		if _, err := to.RestoreBackup(ctx, v, bytes.NewReader(backup), c); !errors.Is(err, backend.ErrBackupConfirmation) {
			t.Fatalf("同一确认用了两次：%v", err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			st, err := to.RestoreStatus(ctx, job)
			if err != nil {
				t.Fatal(err)
			}
			if st.Terminal() {
				if !st.Succeeded() || st.Failed != 0 {
					t.Fatalf("恢复结束于 %+v", st)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("恢复一直没完：%+v", st)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	want, err := from.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	same := func(when string) {
		t.Helper()
		got, err := to.Library(ctx)
		if err != nil || len(got.Manga) != len(want.Manga) {
			t.Fatalf("%s书库 %d 部，原来 %d 部，%v", when, len(got.Manga), len(want.Manga), err)
		}
		for _, title := range []string{"星海", "雾港"} {
			g, w := byTitle(t, got, title), byTitle(t, want, title)
			if g.Unread != w.Unread || len(g.Categories) != len(w.Categories) {
				t.Fatalf("%s「%s」未读 %d、分类 %+v，原来 %d、%+v", when, title, g.Unread, g.Categories, w.Unread, w.Categories)
			}
		}
	}
	restore(v)
	same("恢复后")
	again, err := to.ValidateBackup(ctx, bytes.NewReader(backup), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	restore(again)
	same("再恢复一次后")
}

// hugeFile 报的大小超过上限，读它就算失败：超限的文件不该先读进内存。
type hugeFile struct{ t *testing.T }

func (f hugeFile) Read([]byte) (int, error) {
	f.t.Fatal("超过上限的备份被读了")
	return 0, nil
}

func (hugeFile) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekEnd {
		return 300<<20 + offset, nil
	}
	return offset, nil
}

func TestOversizedBackupIsRejectedBeforeReading(t *testing.T) {
	_, se := seeded(t)
	if _, err := se.ValidateBackup(ctx, hugeFile{t}, "huge.tachibk"); !errors.Is(err, backend.ErrBackupTooLarge) {
		t.Fatalf("err = %v", err)
	}
}

// 选错了文件（不是备份）：报本地化的「不是能读的备份」，不夹服务端的英文解析细节。
func TestNonBackupFileIsUnreadable(t *testing.T) {
	_, se := seeded(t)
	if _, err := se.ValidateBackup(ctx, bytes.NewReader([]byte("not a backup")), "notes.txt"); !errors.Is(err, backend.ErrBackupUnreadable) {
		t.Fatalf("err = %v", err)
	}
}

// Mihon 本地图源的编号是 0：这样的作品导出时照样写进备份，不算漏下。
func TestBackupKeepsMihonLocalSource(t *testing.T) {
	se := seededWith(t, shikitest.Backup{
		Sources: []shikitest.Source{{Name: "Local source", SourceID: 0}},
		Manga:   []shikitest.Manga{{Source: 0, URL: "/local/a", Title: "本地漫画", Favorite: true}},
	})
	var file bytes.Buffer
	left, err := se.CreateBackup(ctx, &file)
	if err != nil || left != 0 {
		t.Fatalf("漏下 %d，%v", left, err)
	}
	to := login(t, shikitest.Start(t), &backend.MemoryTokens{}, nil)
	v, err := to.ValidateBackup(ctx, bytes.NewReader(file.Bytes()), "local.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(v.MissingSources(), func(m backend.MissingBackupSource) bool { return m.ID == "0" }) {
		t.Fatalf("备份里没有本地图源的作品：%+v", v.MissingSources())
	}
}

// 一份备份里有好几个 Suwayomi 账号的页书签：校验时报出这些账号，恢复时不选就原样留着、
// 结果里说没认领；选了哪个就是哪个的书签；选的账号在备份里没有书签也报出来。
func TestRestoreClaimsChosenSuwayomiAccountBookmarks(t *testing.T) {
	src := shikitest.Start(t)
	src.Import(src.Admin(), shikitest.Backup{
		Sources: []shikitest.Source{{Name: "虚构源", SourceID: 42}},
		Manga: []shikitest.Manga{{Source: 42, URL: "/comic/甲", Title: "甲", Favorite: true, Chapters: []shikitest.Chapter{
			{URL: "/comic/甲/1", Name: "第1话", ChapterNumber: 1, Meta: map[string]string{"sukimi.pageBookmarks.0": "2", "sukimi.pageBookmarks.7": "5,9"}},
		}}},
	})
	var file bytes.Buffer
	if _, err := login(t, src, &backend.MemoryTokens{}, nil).CreateBackup(ctx, &file); err != nil {
		t.Fatal(err)
	}
	backup := file.Bytes()

	restore := func(to *sk.Session, account *int) (backend.ValidatedBackup, backend.RestoreStatus) {
		t.Helper()
		v, err := to.ValidateBackup(ctx, bytes.NewReader(backup), "accounts.tachibk")
		if err != nil {
			t.Fatal(err)
		}
		job, err := to.RestoreBackup(ctx, v, bytes.NewReader(backup), to.ConfirmRestore(v, backend.RestoreOptions{SuwayomiAccount: account}))
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			st, err := to.RestoreStatus(ctx, job)
			if err != nil {
				t.Fatal(err)
			}
			if st.Terminal() {
				if !st.Succeeded() {
					t.Fatalf("恢复结束于 %+v", st)
				}
				return v, st
			}
			if time.Now().After(deadline) {
				t.Fatalf("恢复一直没完：%+v", st)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	bookmarks := func(to *sk.Session) []int {
		t.Helper()
		lib, err := to.Library(ctx)
		if err != nil {
			t.Fatal(err)
		}
		d, err := to.MangaDetail(ctx, byTitle(t, lib, "甲").ID, false)
		if err != nil || len(d.Chapters) != 1 {
			t.Fatalf("详情 %+v，%v", d.Chapters, err)
		}
		return d.Chapters[0].PageBookmarks
	}
	account := func(n int) *int { return &n }

	to := login(t, shikitest.Start(t), &backend.MemoryTokens{}, nil)
	v, st := restore(to, nil)
	if !slices.Equal(v.MetaAccounts(), []int{0, 7}) {
		t.Fatalf("校验报出的账号 %v", v.MetaAccounts())
	}
	if !slices.Equal(st.UnclaimedMetaAccounts, []int{0, 7}) || st.MetaAccountMissing {
		t.Fatalf("不选账号的恢复结果 %+v", st)
	}
	if got := bookmarks(to); len(got) != 0 {
		t.Fatalf("没选账号却认领了页书签 %v", got)
	}

	to = login(t, shikitest.Start(t), &backend.MemoryTokens{}, nil)
	if _, st := restore(to, account(7)); len(st.UnclaimedMetaAccounts) != 0 || st.MetaAccountMissing {
		t.Fatalf("选了账号 7 的恢复结果 %+v", st)
	}
	if got := bookmarks(to); !slices.Equal(got, []int{5, 9}) {
		t.Fatalf("选了账号 7，页书签 %v", got)
	}

	to = login(t, shikitest.Start(t), &backend.MemoryTokens{}, nil)
	if _, st := restore(to, account(3)); !st.MetaAccountMissing || len(st.UnclaimedMetaAccounts) != 0 {
		t.Fatalf("选了备份里没有的账号 3，恢复结果 %+v", st)
	}
	if got := bookmarks(to); len(got) != 0 {
		t.Fatalf("选了备份里没有的账号却认领了页书签 %v", got)
	}
}
