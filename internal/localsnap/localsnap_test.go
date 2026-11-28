package localsnap

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

type payload struct{ N int }

func TestLoadChecksServerAndVersion(t *testing.T) {
	s := Open(t.TempDir())
	if err := s.Save(s.Ticket(), "home", "http://a.test", "v1", payload{7}); err != nil {
		t.Fatal(err)
	}
	var got payload
	if !s.Load("home", "http://a.test", "v1", &got) || got.N != 7 {
		t.Fatalf("同一台服务端、同一版本读不到：%+v", got)
	}
	if s.Load("home", "http://b.test", "v1", &got) {
		t.Fatal("另一台服务端读到了这台的快照")
	}
	if s.Load("home", "http://a.test", "v2", &got) {
		t.Fatal("换了数据格式还读到了旧快照")
	}
}

func TestTicketsOrderWrites(t *testing.T) {
	s := Open(t.TempDir())
	early, late := s.Ticket(), s.Ticket()
	s.Save(late, "detail/1", "srv", "v", payload{2})
	s.Save(early, "detail/1", "srv", "v", payload{1})
	var got payload
	if !s.Load("detail/1", "srv", "v", &got) || got.N != 2 {
		t.Fatalf("早领票的存盖掉了晚领票的：%+v", got)
	}
	// 别的快照不受这份的序号影响
	s.Save(early, "detail/2", "srv", "v", payload{1})
	if !s.Load("detail/2", "srv", "v", &got) || got.N != 1 {
		t.Fatal("另一份快照被挡下了")
	}
	s.Remove(early, "detail/1")
	if !s.Load("detail/1", "srv", "v", &got) {
		t.Fatal("早领票的删除删掉了晚领票存的")
	}
}

func TestDropDiscardsQueuedWrites(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "snap"))
	before := s.Ticket()
	s.Save(s.Ticket(), "library", "srv", "v", payload{1})
	if err := s.Drop(); err != nil {
		t.Fatal(err)
	}
	var got payload
	if s.Load("library", "srv", "v", &got) {
		t.Fatal("删掉以后还读得到")
	}
	s.Save(before, "library", "srv", "v", payload{2})
	if s.Load("library", "srv", "v", &got) {
		t.Fatal("删之前排队的存把删掉的写了回去")
	}
	s.Save(s.Ticket(), "library", "srv", "v", payload{3})
	if !s.Load("library", "srv", "v", &got) || got.N != 3 {
		t.Fatal("删掉以后新领的票存不进去")
	}
}

func TestGoRunsInOrder(t *testing.T) {
	s := Open(t.TempDir())
	done := make(chan struct{})
	var got []int
	for i := range 50 {
		s.Go(func() { got = append(got, i) })
	}
	s.Go(func() { close(done) })
	<-done
	for i, v := range got {
		if v != i {
			t.Fatalf("第 %d 件做的是 %d", i, v)
		}
	}
}

func TestNilStore(t *testing.T) {
	if Open("") != nil {
		t.Fatal("没有目录时应不落盘")
	}
	var s *Store
	s.Save(s.Ticket(), "x", "srv", "v", payload{1})
	s.Remove(s.Ticket(), "x")
	s.Trim("x", 0, func(string) bool { return true })
	if s.Load("x", "srv", "v", &payload{}) || s.Drop() != nil {
		t.Fatal("nil 的 Store 有了内容")
	}
}

func TestTrimKeepsRecentWithinLimit(t *testing.T) {
	s := Open(t.TempDir())
	big := make([]int, 4000)
	for i := range big {
		big[i] = i * 7919
	}
	for _, name := range []string{"d/1", "d/2", "d/3", "d/4"} {
		s.Save(s.Ticket(), name, "srv", "v", big)
	}
	old := time.Now().Add(-time.Hour)
	for i, name := range []string{"d/1", "d/2", "d/3"} {
		at := old.Add(time.Duration(i) * time.Minute)
		os.Chtimes(s.path(name), at, at)
	}
	info, _ := os.Stat(s.path("d/1"))
	size := info.Size()
	// d/4 不在书库里了；余下三份超出上限，删最久没用的
	s.Trim("d", size*2, func(name string) bool { return name != "4" })
	var got []int
	for name, want := range map[string]bool{"d/1": false, "d/2": false, "d/3": true, "d/4": false} {
		if kept := s.Load(name, "srv", "v", &got); kept != want {
			t.Errorf("%s 留下=%t，应为 %t", name, kept, want)
		}
	}
}
