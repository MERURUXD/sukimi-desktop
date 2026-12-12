package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/internal/widgetsnap"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// 「随机推荐」的候选池与首页随机推荐同一范围（书库里没开始读、没搁置的），挑法同首页（home.Pick），
// 种子换成当天日期：每天换一批，同一天内稳定。隐藏敏感作品时不算它们（不认 Shift + H 临时显示，同「追更新」）。
// Bangumi 评分平时只在打开详情页时取，这里写快照前先替池里的作品取好（同一份 bangumi.json 缓存，7 天内不重取）。

const randomPoolSize = 20

type randomWrite struct {
	item  widgetsnap.RandomItem
	title string // 拿去 Bangumi 搜的书名
	bound int64  // 绑了 Bangumi 追踪的条目号
	src   coverSrc
	blur  bool
}

// randomPool 是这天的候选池，顺序即「换一部」的顺序。
func (a *app) randomPool(in widgetInputs) []*manga {
	works := a.libraryWorks(in.hide, func(m *manga) bool { return home.NotStarted(a.homeWork(nil, m)) })
	return home.Pick(works, randomPoolSize, "widget:"+in.day, func(m *manga) int { return m.id })
}

func (a *app) writeRandomWidget() {
	if a.widgets == nil || a.account.Key() == "" || !a.libraryLoaded {
		return
	}
	in := a.widgetInputs()
	if (in.hide || in.blur) && a.nsfwPending() {
		return
	}
	a.randomFor = in
	msgs := locales.In(in.lang)
	picked := a.randomPool(in)
	writes := make([]randomWrite, len(picked))
	for i, m := range picked {
		blur := in.blur && a.isNSFW(m)
		writes[i] = randomWrite{
			item: widgetsnap.RandomItem{
				Manga: m.id, Title: m.title, Author: m.author, Chapters: m.total, Source: m.sourceName,
				Status: homeMangaStatus(msgs, m.status), Genres: m.genre[:min(len(m.genre), 2)], Sensitive: blur,
			},
			title: m.title, bound: a.boundBangumi(m.id), src: m.coverSrc(), blur: blur,
		}
	}
	key := fmt.Sprint(linkAccount(a.account), in.lang, in.day, in.bgm, writes)
	if key == a.randomLast {
		return
	}
	a.randomLast = key
	a.randomGen++
	gen := a.randomGen
	store, err := a.publicBangumiStore()
	serverID, idErr := bangumiServerID(a.info.Instance)
	if err != nil || idErr != nil || len(writes) == 0 {
		a.writeRandom(writes, in)
		return
	}
	// 取评分到写下快照整段算一次在写的快照：退出时等它（quitWait 封顶），不然第一次退出后小组件还是旧池子。
	// 不经 later：会话换了它就不回调，计数减不回来
	s, ctx, session := a.conn, a.sessionCtx, a.gen
	a.widgetWrites++
	a.bangumiWork.Add(1)
	go func() {
		bgms := randomBangumi(ctx, s, store, serverID, writes, msgs)
		a.bangumiWork.Done()
		a.post(func() {
			if gen == a.randomGen && session == a.gen {
				for i := range writes {
					writes[i].item.Bgm = bgms[i]
				}
				a.writeRandom(writes, in)
			}
			a.widgetWrites--
			a.finishTrackingQuit()
		})
	}()
}

// randomBangumi 在后台按顺序取池里每部的评分：绑了追踪的取那个条目，其余按书名匹配（手动选定的照旧）。
// bgm.tv 限流就停下，剩下的按没取到写。
func randomBangumi(ctx context.Context, s backend.Conn, store *bangumi.Store, serverID string, writes []randomWrite, msgs locales.Messages) []*widgetsnap.RandomBgm {
	out := make([]*widgetsnap.RandomBgm, len(writes))
	user, err := s.CurrentUser(ctx)
	account := ""
	if err == nil && user > 0 {
		account = strconv.Itoa(user)
	}
	for i, w := range writes {
		var view bangumi.MatchView
		var err error
		switch {
		case w.bound > 0:
			view.SubjectView, err = store.GetSubject(ctx, w.bound, false)
		case account != "":
			view, err = store.Guess(ctx, bangumi.MatchKey{ServerID: serverID, AccountID: account, MangaID: int64(w.item.Manga)}, w.title, false)
		default:
			continue
		}
		out[i] = randomBgm(view, w.bound > 0, msgs)
		if errors.Is(err, bangumi.ErrRateLimited) || ctx.Err() != nil {
			break
		}
	}
	return out
}

func randomBgm(view bangumi.MatchView, bound bool, msgs locales.Messages) *widgetsnap.RandomBgm {
	if view.Subject == nil {
		if view.State == bangumi.StateMissing {
			return &widgetsnap.RandomBgm{State: widgetsnap.BgmMissing}
		}
		return nil
	}
	r := view.Subject.Rating
	b := &widgetsnap.RandomBgm{State: widgetsnap.BgmGuess, Rank: r.Rank, Votes: r.Total, Counts: r.Counts}
	if bound || view.Match != nil && view.Match.Sure {
		b.State = widgetsnap.BgmSure
	}
	if r.HasScore() {
		b.Score = r.Score
		if n := int(math.Round(r.Score)); n >= 1 && n <= 10 {
			b.Word = msgs.TrackingRatingWord(n)
		}
	}
	return b
}

func (a *app) writeRandom(writes []randomWrite, in widgetInputs) {
	data := widgetsnap.RandomData{Day: in.day, Items: make([]widgetsnap.RandomItem, 0, len(writes))}
	covers := make([]widgetCover, len(writes))
	for i, w := range writes {
		data.Items = append(data.Items, w.item)
		covers[i] = widgetCover{w.item.Manga, w.src, w.blur}
	}
	// 按序列化后的内容比：评分是指针，fmt 打出来的是地址，同样的评分每次都不一样
	raw, _ := json.Marshal(data)
	key := fmt.Sprint(linkAccount(a.account), in.lang, string(raw), covers)
	if key == a.randomData {
		return
	}
	a.randomData = key
	a.writeWidget(widgetsnap.Random, covers, func(got []coverGot) any {
		for i := range data.Items {
			it := &data.Items[i]
			it.Cover = got[i].name
			it.Sensitive = it.Sensitive && it.Cover != ""
		}
		return data
	})
}
