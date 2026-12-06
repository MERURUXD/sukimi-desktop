package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestReaderShortcutTextFollowsLocale(t *testing.T) {
	a := &app{cfg: &config{Reading: "rtl"}}
	tt := newTester(func(c *ui.Context) { a.readerKeysPage(c) })

	tests := []struct {
		locale string
		wants  []string
	}{
		{
			locale: "en",
			wants: []string{
				"Turn pages in paged mode",
				"Turn in webtoon mode",
				"Go back",
				"Previous / next chapter",
				"Switch between paged and webtoon",
				"Change fit mode",
				"Change reading direction",
				"Full screen",
				"Bookmark this page (lower page in two-page mode)",
				"Bookmark the higher page in two-page mode",
				"Zoom (resets when the page turns)",
				"Adjust webtoon width",
				"Move a zoomed page",
				"Exit reader",
				"← →",
				"↑ ↓",
				"Page Up / Page Down",
				"Space",
				"Mouse wheel",
				"Tap zones",
				"Shift + Space",
				"[ ]",
				"M",
				"Z",
				"D",
				"F",
				"B",
				"Shift + B",
				"Ctrl + Mouse wheel",
				"Pinch",
				"Drag",
				"Compare with original (when enhancement is on)",
				"Hold O",
				"Esc",
			},
		},
		{
			locale: "zh-Hans",
			wants: []string{
				"分页模式翻页",
				"长条模式翻页",
				"往回翻",
				"上一话 / 下一话",
				"分页、长条互换",
				"切换缩放适配",
				"切换翻页方向",
				"全屏",
				"本页书签（双页时页码小的一页）",
				"双页时页码大的一页书签",
				"缩放（翻页后恢复整页）",
				"调整长条宽度",
				"放大后移动",
				"退出阅读器",
				"← →",
				"↑ ↓",
				"Page Up / Page Down",
				"空格",
				"滚轮",
				"点击分区",
				"Shift + 空格",
				"[ ]",
				"M",
				"Z",
				"D",
				"F",
				"B",
				"Shift + B",
				"Ctrl + 滚轮",
				"双指捏合",
				"拖动",
				"对比原图（开启画面增强时）",
				"按住 O",
				"Esc",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.locale, func(t *testing.T) {
			tt.SetLocale(test.locale)
			texts := tt.Texts()
			if test.locale == "en" {
				if got := regexp.MustCompile(`\p{Han}`).FindString(strings.Join(texts, " ")); got != "" {
					t.Fatalf("English reading settings contains Chinese text %q: %q", got, texts)
				}
			}
			for _, want := range test.wants {
				if !tt.HasText(want) {
					t.Errorf("reading settings does not contain %q; texts: %q", want, texts)
				}
			}
		})
	}
}
