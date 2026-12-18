package app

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

// Use the Home recommendations pool (unstarted, unshelved library titles) and the same home.Pick method.
// Seed from the date for a stable daily pool. Honor persistent NSFW hiding, not the temporary Shift+H reveal, as for Followed Updates.
// Before saving this snapshot, prefetch the pool's Bangumi ratings instead of waiting for detail views. Reuse bangumi.json with its seven-day freshness window.

const randomPoolSize = 20

type randomWrite struct {
	item  widgetsnap.RandomItem
	title string // Title submitted to Bangumi search.
	bound int64  // Bangumi subject ID from an existing tracking binding.
	src   coverSrc
	blur  bool
}

// randomPool holds the day's candidates in the same order used by the Next recommendation action.
func (a *app) randomPool(in widgetInputs) []*manga {
	works := a.libraryWorks(in.hide, func(_ *manga, w home.Work) bool { return home.NotStarted(w) })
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
	// Count ratings fetch plus snapshot writing as one pending snapshot operation. Quit can wait up to quitWait so the old pool is not shown after the first exit.
	// Do not use later: it drops completion callbacks after session changes, which would leave the pending count unreleased.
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

// randomBangumi fetches ratings sequentially. Use a bound subject when available, otherwise resolve by title while retaining manual matches.
// Stop on Bangumi rate limiting and record the remaining ratings as unavailable.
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
	// Compare serialized contents. Rating pointers have different addresses even when their values are identical.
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
