package app

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// workSources 按名字建几个来源：第 k 个来源的章节 ID 是 (k+1)*100 + 序号。
func workSources(names ...[]string) ([]workch.Source, map[workch.Ref]backend.Chapter) {
	var srcs []workch.Source
	chs := map[workch.Ref]backend.Chapter{}
	for k, list := range names {
		src := workch.Source{Manga: k + 1, Title: "潮汐"}
		for i, name := range list {
			id := (k+1)*100 + i
			src.Chapters = append(src.Chapters, workch.Chapter{ID: id, Name: name})
			chs[workch.Ref{Manga: k + 1, Chapter: id}] = backend.Chapter{ID: id, Name: name}
		}
		srcs = append(srcs, src)
	}
	return srcs, chs
}

func TestUnreadVersionsOnePerChapter(t *testing.T) {
	srcs, chs := workSources(numbered("第%d话", 1, 3), numbered("第%d话", 1, 5))
	u := workch.Unify(1, srcs, nil)
	if got := unreadVersions(u, chs, 1); !slices.Equal(got, []int{100, 101, 102, 203, 204}) {
		t.Fatalf("在读来源 1：%v，应下它的 1～3 话，4、5 话从来源 2 补", got)
	}
	if got := unreadVersions(u, chs, 2); !slices.Equal(got, []int{200, 201, 202, 203, 204}) {
		t.Fatalf("在读来源 2：%v", got)
	}

	// 任一版本读过或已下载的话不下，源上没有了的版本换别的来源
	mark := func(r workch.Ref, f func(*backend.Chapter)) {
		c := chs[r]
		f(&c)
		chs[r] = c
	}
	mark(workch.Ref{Manga: 2, Chapter: 200}, func(c *backend.Chapter) { c.Read = true })
	mark(workch.Ref{Manga: 1, Chapter: 101}, func(c *backend.Chapter) { c.Downloaded = true })
	mark(workch.Ref{Manga: 1, Chapter: 102}, func(c *backend.Chapter) { c.Missing = true })
	if got := unreadVersions(u, chs, 1); !slices.Equal(got, []int{202, 203, 204}) {
		t.Fatalf("读过、下过、源上没了：%v", got)
	}
}

func TestUnreadVersionsStableWithoutChapters(t *testing.T) {
	srcs, chs := workSources(nil, numbered("第%d话", 1, 2))
	u := workch.Unify(1, srcs, nil)
	if got := unreadVersions(u, chs, 1); !slices.Equal(got, []int{200, 201}) {
		t.Fatalf("首选没有章节时应按有章节的来源：%v", got)
	}
}

func TestUnreadVersionsSkipsOtherSequences(t *testing.T) {
	srcs, chs := workSources(numbered("第%d话", 1, 3), numbered("第%d卷", 1, 2))
	u := workch.Unify(1, srcs, nil)
	if len(u.Sequences) < 2 {
		t.Skipf("按卷的来源并进了主序列，测不到另成一列：%+v", u.Sequences)
	}
	if got := unreadVersions(u, chs, 1); !slices.Equal(got, []int{100, 101, 102}) {
		t.Fatalf("另成一列的来源不该下：%v", got)
	}
	if got := unreadVersions(u, chs, 2); !slices.Equal(got, []int{200, 201}) {
		t.Fatalf("在读按卷的来源时只下它那一列：%v", got)
	}
}

// 下载跟的来源按全作品的阅读记录定：最近读的是没收藏的成员也算，都没读过为首选。
func TestRecentMemberUsesAllMembers(t *testing.T) {
	srcs, chs := workSources(numbered("第%d话", 1, 3), numbered("第%d话", 1, 3))
	if got := recentMember(chs, 1); got != 1 {
		t.Fatalf("都没读过应为首选：%d", got)
	}
	set := func(r workch.Ref, at int64) {
		c := chs[r]
		c.LastReadAt = at
		chs[r] = c
	}
	set(workch.Ref{Manga: 1, Chapter: 100}, 100)
	set(workch.Ref{Manga: 2, Chapter: 201}, 200)
	if got := recentMember(chs, 1); got != 2 {
		t.Fatalf("最近读的是来源 2：%d", got)
	}
	u := workch.Unify(1, srcs, nil)
	if got := unreadVersions(u, chs, recentMember(chs, 1)); !slices.Equal(got, []int{200, 201, 202}) {
		t.Fatalf("应按来源 2 下：%v", got)
	}
}

// 旧服务端多选时书库按来源分行，选中的那个来源不扩成整部作品；从作品卡操作时才动全部成员。
func TestWholeWorkRespectsSourceRows(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	act(func() {
		card := &manga{id: 1, work: &shelfWork{Work: backend.Work{ID: 8, PrimaryMangaID: 1, MangaIDs: []int{1, 2, 3}}}}
		h.a.mangas = []*manga{{id: 1}, {id: 2}}
		h.a.shelfWorks = map[int]*manga{1: card, 2: card, 3: card}
	})()
	cases := []struct {
		name    string
		picking bool
		editor  backend.WorkLibraryEditor
		want    []int
	}{
		{"旧服务端多选", true, nil, []int{2}},
		{"旧服务端作品卡", false, nil, []int{2, 1, 3}},
		{"按作品改书库时多选", true, nopWorkEditor{}, []int{1, 2, 3}},
	}
	for _, tc := range cases {
		var got []int
		act(func() {
			h.a.picking, h.a.workEditor = tc.picking, tc.editor
			got = h.a.markTargets([]int{2})
		})()
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s：标已读动 %v，应为 %v", tc.name, got, tc.want)
		}
	}
}
