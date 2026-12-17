package readsession

import (
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

var t0 = time.Date(2026, 12, 14, 20, 0, 0, 0, time.UTC)

func at(d time.Duration) time.Time { return t0.Add(d) }

// 在前台一直有操作时全算；切到后台的那段不算；回来接着算。
func TestActiveTimeSkipsBackground(t *testing.T) {
	v := Start("a", 1, 10, at(0), true)
	v.See(0, at(time.Minute))
	v.See(1, at(2*time.Minute))
	v.Pause(at(3 * time.Minute))
	v.Resume(at(13 * time.Minute))
	v.See(2, at(14*time.Minute))
	if got := v.Report(at(14*time.Minute), false).Active; got != 4*time.Minute {
		t.Fatalf("Duration was %v, want 4 minutes excluding 10 minutes in the background", got)
	}
}

// 没有操作时表最多再走 Idle；再有操作才接着走。
func TestActiveTimeStopsWhenIdle(t *testing.T) {
	v := Start("a", 1, 10, at(0), true)
	v.See(0, at(time.Minute))
	if got := v.Report(at(20*time.Minute), false).Active; got != time.Minute+Idle {
		t.Fatalf("After 19 minutes away, duration was %v, want 1 minute plus %v", got, Idle)
	}
	v.See(1, at(21*time.Minute))
	if got := v.Report(at(22*time.Minute), false).Active; got != time.Minute+Idle+time.Minute {
		t.Fatalf("Unexpected duration after returning and reading for 1 more minute: %v", got)
	}
}

// 停表超过 Split 再回来算新的一次；没到 Split 不算。前台停表和后台都一样。
func TestStaleAfterLongBreak(t *testing.T) {
	v := Start("a", 1, 10, at(0), true)
	v.See(0, at(time.Minute))
	if v.Stale(at(time.Minute + Idle + Split - time.Second)) {
		t.Fatal("The session ended before the timer reached Split")
	}
	if !v.Stale(at(time.Minute + Idle + Split + time.Second)) {
		t.Fatal("The session did not end after reaching Split while in the foreground")
	}

	w := Start("b", 1, 10, at(0), true)
	w.Pause(at(2 * time.Minute))
	if w.Stale(at(2*time.Minute + Split)) {
		t.Fatal("The session ended as soon as the background interval reached Split")
	}
	if !w.Stale(at(2*time.Minute + Split + time.Second)) {
		t.Fatal("The session did not end after the background interval exceeded Split")
	}
	// 读着的时候不会过期
	x := Start("c", 1, 10, at(0), true)
	for m := range 120 {
		x.Touch(at(time.Duration(m) * time.Minute))
	}
	if x.Stale(at(120 * time.Minute)) {
		t.Fatal("The session ended despite continuous reading")
	}
}

// 进过画面的页按段合并：顺读一段，跳着看分几段，重看不重复；超出页数的不记。
func TestPagesMerge(t *testing.T) {
	v := Start("a", 1, 20, at(0), true)
	for _, p := range []int{0, 1, 2, 2, 5, 4, 7, 3, 9, 8, 25, -1} {
		v.See(p, at(time.Second))
	}
	got := v.Report(at(time.Minute), false).Pages
	want := []backend.PageRange{{Start: 0, End: 6}, {Start: 7, End: 10}}
	if !slices.Equal(got, want) {
		t.Fatalf("page ranges: got %v, want %v", got, want)
	}
	if empty := Start("b", 1, 0, at(0), true).Report(at(0), false).Pages; empty == nil || len(empty) != 0 {
		t.Fatalf("No page ever entered the viewport, so the set should be known and empty; got %#v", empty)
	}
}

// 页数不在服务端的范围里当不知道；页段多于上限时只报前面的。
func TestReportLimits(t *testing.T) {
	if n := Start("a", 1, MaxPages+1, at(0), true).PageCount(); n != 0 {
		t.Fatalf("Page count %d exceeds the limit and should be treated as unknown", n)
	}
	v := Start("a", 1, 0, at(0), true)
	for p := 0; p < 2*(MaxRanges+10); p += 2 {
		v.See(p, at(time.Second))
	}
	if got := len(v.Report(at(time.Minute), false).Pages); got != MaxRanges {
		t.Fatalf("Unexpected number of reported ranges: %d", got)
	}
	long := Start("b", 1, 10, at(0), true)
	for h := range 30 {
		long.Touch(at(time.Duration(h) * time.Hour))
		long.Touch(at(time.Duration(h)*time.Hour + Idle))
	}
	if got := long.Report(at(30*time.Hour), false).Active; got > MaxActive {
		t.Fatalf("Duration %v exceeds the limit", got)
	}
}

// 读完只记最早的一回；结束时刻不早于开始加时长，读完在开始与结束之间。
func TestCompleteAndEnd(t *testing.T) {
	v := Start("a", 1, 3, at(0), true)
	v.See(2, at(time.Minute))
	v.Complete(at(time.Minute))
	v.See(1, at(2*time.Minute))
	v.Complete(at(3 * time.Minute))
	s := v.Report(at(4*time.Minute), true)
	if !s.Completed.Equal(at(time.Minute)) || !s.Ended.Equal(at(4*time.Minute)) || s.Active != 4*time.Minute {
		t.Fatalf("Tracking record: %+v", s)
	}
	if open := v.Report(at(5*time.Minute), false); !open.Ended.IsZero() {
		t.Fatal("An unfinished session should not have an end time")
	}
}

func TestNewIDFitsServer(t *testing.T) {
	ok := regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	a, b := NewID(), NewID()
	if !ok.MatchString(a) || a == b {
		t.Fatalf("Unexpected IDs: %q %q", a, b)
	}
}

// 时刻带毫秒以下的零头时，按毫秒算的结束减开始也不比时长短。
func TestReportFitsMilliseconds(t *testing.T) {
	t0 := time.Unix(1000, 999_999)
	v := Start("v", 1, 3, t0, true)
	v.See(0, t0)
	now := t0.Add(1500*time.Microsecond + 900)
	s := v.Report(now, true)
	if s.Ended.UnixMilli()-s.Started.UnixMilli() < s.Active.Milliseconds() {
		t.Fatalf("Unexpected timestamps or duration: start %v, end %v, duration %v", s.Started, s.Ended, s.Active)
	}
}

// 图载完这类不是人动的变化只补记页和读完，不把停手后的空闲往后推。
func TestShowDoesNotExtendIdle(t *testing.T) {
	v := Start("v", 1, 3, at(0), true)
	v.See(0, at(time.Minute))
	v.Show(1, at(4*time.Minute))
	v.ReachEnd(at(5 * time.Minute))
	v.Show(2, at(9*time.Minute))
	if !v.Idle(at(9 * time.Minute)) {
		t.Fatal("Without input, the reader should no longer count as actively reading")
	}
	s := v.Report(at(10*time.Minute), true)
	if s.Active != time.Minute+Idle {
		t.Errorf("Duration was %v; it should stop counting five minutes after the last input", s.Active)
	}
	if want := []backend.PageRange{{Start: 0, End: 3}}; !slices.Equal(s.Pages, want) || !s.Completed.Equal(at(5*time.Minute)) {
		t.Errorf("Unexpected page or completion state: page %v, finished %v", s.Pages, s.Completed)
	}
}

// 没人动时换到下一话接着记，最后一次操作沿用上一次的。
func TestContinueKeepsLastInput(t *testing.T) {
	prev := Start("a", 1, 3, at(0), true)
	prev.See(2, at(2*time.Minute))
	next := Start("b", 2, 3, at(3*time.Minute), true)
	next.Continue(prev)
	next.Show(0, at(3*time.Minute))
	if s := next.Report(at(20*time.Minute), true); s.Active != 4*time.Minute {
		t.Errorf("Duration was %v; it should count up to five minutes after the previous session's last input", s.Active)
	}
}
