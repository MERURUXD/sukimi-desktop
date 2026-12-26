package app

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/home"
	"github.com/MERURUXD/sukimi-desktop/locales"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestHomeResidualErrorsFollowLocale(t *testing.T) {
	var a app
	var p homePage
	tt := newTester(func() {
		c := ui.Current()
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			// The app rebuilds these lines with their card. When rendering them separately here, keep them in sync with state explicitly.
			ui.Dynamic(func() {
				epoch.Get()
				a.weekError(&p, locales.In(c.Locale()).HomeRetryWeek())
				a.statsError(&p)
			})
		})
	})
	for _, test := range []struct {
		locale              string
		incomplete, noToken [2]string
	}{
		{
			"en",
			[2]string{"This week's updates are incomplete. Try again.", "Reading stats are incomplete. Try again."},
			[2]string{"Could not load updates: No saved sign-in token. Sign in again.", "Could not load reading stats: No saved sign-in token. Sign in again."},
		},
		{
			"zh-Hans",
			[2]string{"本周更新不完整，请重试", "阅读统计不完整，请重试"},
			[2]string{"更新载入失败：未保存登录令牌，请重新登录", "阅读统计载入失败：未保存登录令牌，请重新登录"},
		},
	} {
		act(func() {
			p.week.err = fmt.Errorf("pagination: %w", errWeekIncomplete)
			p.stats.err = fmt.Errorf("pagination: %w", errStatsIncomplete)
		})()
		tt.SetLocale(test.locale)
		assertHomeResidualLabels(t, tt, test.incomplete[:]...)

		act(func() { p.week.err, p.stats.err = backend.ErrNoToken, backend.ErrNoToken })()
		assertHomeResidualLabels(t, tt, test.noToken[:]...)
	}

	m := locales.In("zh-Hans")
	if got := homeWeekErrorMessage(m, errors.New(errWeekIncomplete.Error())); got != "更新载入失败：this week's updates are incomplete" {
		t.Errorf("Update error detail = %q", got)
	}
	if got := homeStatsErrorMessage(m, errors.New(errStatsIncomplete.Error())); got != "阅读统计载入失败：reading stats are incomplete" {
		t.Errorf("Stats error detail = %q", got)
	}
}

func TestHomeResidualAlsoReadingProgress(t *testing.T) {
	a := newApp(loadConfig(t.TempDir()), nil, func(func()) {})
	t.Cleanup(a.stop)
	a.now = time.Date(2026, time.November, 18, 12, 0, 0, 0, time.UTC)
	p := homePage{reads: []homeRead{
		{Reading: home.Reading{Read: home.Read{Manga: 1}}, title: "Current"},
		{
			Reading: home.Reading{Read: home.Read{Manga: 2}, Target: home.Target{Chapter: home.Chapter{Name: "Rain", Number: 12.5}}},
			title:   "Fiction A", at: a.now.Add(-time.Minute).Unix(),
		},
		{
			Reading: home.Reading{Read: home.Read{Manga: 3}, Target: home.Target{Chapter: home.Chapter{Name: "Extra"}, Next: true}},
			title:   "Fiction B", at: a.now.Add(-2 * time.Hour).Unix(),
		},
	}}
	for _, style := range []string{"regular", "ticket"} {
		t.Run(style, func(t *testing.T) {
			tt := newTester(func() {
				if style == "ticket" {
					a.ticketAlso(&p, ticketGeoFor(1120, contThree))
				} else {
					ui.Box().Style(mygostyle.Width(1164), mygostyle.Height(home.CardH)).Children(func() {
						a.contCard(&p, 1164)
					})
				}
			})
			tt.SetLocale("en")
			if style == "ticket" {
				assertHomeResidualLabels(t, tt, "Reading Rain · 1 minute ago", "Next chapter: Extra · 2 hours ago", "No.012.5", "No.EX")
			} else {
				assertHomeResidualLabels(t, tt, "Also reading", locales.In("en").HomeSwitchManga("Fiction A"), "Rain", "Extra")
			}
			tt.SetLocale("zh-Hans")
			if style == "ticket" {
				assertHomeResidualLabels(t, tt, "读到Rain · 1 分钟前", "下一话 Extra · 2 小时前", "No.012.5", "No.EX")
			} else {
				assertHomeResidualLabels(t, tt, "也在读", locales.In("zh-Hans").HomeSwitchManga("Fiction A"), "Rain", "Extra")
			}
		})
	}
}

func TestHomeResidualStatFigureLabels(t *testing.T) {
	var a app
	s := home.Stats{First: time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC), Month: time.November}
	s.WeekDone, s.WeekWorks, s.Streak, s.YearDone = 1, []int{1, 2}, 1, 1234
	tt := newTester(func() {
		c := ui.Current()
		a.statsFigureRow(s, func() float32 { return 1 }, statsColors(c.Theme()), func(int) float32 { return 1 })
	})
	tt.SetLocale("en")
	assertHomeResidualLabels(t, tt,
		"Finished this week 1 chapter", "Read this week 2 titles", "Current streak 1 day",
		"Longest streak 0 days", "Finished this year 1234 chapters")
	tt.SetLocale("zh-Hans")
	assertHomeResidualLabels(t, tt,
		"本周读完 1 话", "本周读过 2 部", "连续在读 1 天",
		"最长连续 0 天", "今年读完 1234 话")
}

func assertHomeResidualLabels(t *testing.T, tt *ui.Tester, labels ...string) {
	t.Helper()
	tt.Frame()
	for _, label := range labels {
		if _, ok := tt.Find(label); !ok {
			t.Errorf("Missing %q; UI text: %q", label, tt.Texts())
		}
	}
}
