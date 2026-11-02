package main

import "testing"

func TestNextToRead(t *testing.T) {
	ch := func(id int, read bool, lastPage int, at int64) chapter {
		return chapter{id: id, read: read, lastPage: lastPage, lastReadAt: at}
	}
	cases := []struct {
		name     string
		chapters []chapter
		lastRead int
		want     int
		verb     string
	}{
		{"没有章节", nil, 0, -1, ""},
		{"从没读过", []chapter{ch(1, false, 0, 0), ch(2, false, 0, 0)}, 1, 0, "开始阅读"},
		{"服务端给了最近阅读但没读过", []chapter{ch(1, false, 0, 0), ch(2, false, 0, 0)}, 2, 0, "开始阅读"},
		{"读到一半", []chapter{ch(1, true, 0, 5), ch(2, false, 3, 9)}, 2, 1, "继续阅读"},
		{"读完一话接下一话", []chapter{ch(1, true, 0, 5), ch(2, false, 0, 0), ch(3, false, 0, 0)}, 1, 1, "继续阅读"},
		{"上次读的后面都读完了，回到第一话未读", []chapter{ch(1, false, 0, 0), ch(2, true, 0, 5)}, 2, 0, "继续阅读"},
		{"手动标过已读", []chapter{ch(1, true, 0, 0), ch(2, false, 0, 0)}, 0, 1, "继续阅读"},
		{"全读完", []chapter{ch(1, true, 0, 5), ch(2, true, 0, 6)}, 2, 0, "重新阅读"},
	}
	for _, c := range cases {
		if i, verb := nextToRead(c.chapters, c.lastRead); i != c.want || verb != c.verb {
			t.Errorf("%s：得到 %d %q，应为 %d %q", c.name, i, verb, c.want, c.verb)
		}
	}
}
