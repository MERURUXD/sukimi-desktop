package main

import (
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
)

func init() { downloadsPoll = 20 * time.Millisecond }

func TestDownloadsGroupedAndRefreshed(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click("下载")
	h.until("队列", func() bool { return h.a.downloads != nil && h.a.downloads.loaded })
	var got []string
	for _, r := range h.a.downloads.rows() {
		if r.label != "" {
			got = append(got, r.label+itoa(r.count))
		}
	}
	if want := "失败1 正在下载1 排队4"; joinWords(got) != want {
		t.Errorf("分组 %q，应为 %q", joinWords(got), want)
	}
	if !h.tt.HasText("1 话下载中 · 4 话排队 · 1 话失败") {
		t.Errorf("状态行不对；界面文字 %q", h.tt.Texts())
	}
	if !h.tt.HasText("5 话没下完") {
		t.Error("侧栏「下载」后面没有话数")
	}
	// 停在下载页时会接着重取：服务端那边排队的下完了一话
	q := apitest.FakeQueue(3)
	q[2].State = "FINISHED"
	h.fake.SetQueue(q)
	h.until("重取", func() bool { return h.a.downloads.counts()["FINISHED"] == 1 })
}

func joinWords(s []string) string {
	out := ""
	for i, w := range s {
		if i > 0 {
			out += " "
		}
		out += w
	}
	return out
}
