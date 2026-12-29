package workch

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// world is the unified result of fictional sources. References use "source letter:chapter name", plus "|group" when a scanlator is named.
type world struct {
	t     *testing.T
	u     Unified
	refs  map[string]Ref
	names map[Ref]string
}

func newWorld(t *testing.T, primary int, srcs ...Source) *world {
	w := &world{t: t, refs: map[string]Ref{}, names: map[Ref]string{}}
	w.update(primary, nil, srcs...)
	return w
}

// update re-unifies after a chapter refresh or when a member is unavailable. Keep old names addressable to test earlier route references.
func (w *world) update(primary int, missing []int, srcs ...Source) {
	w.u = Unify(primary, srcs, missing)
	for _, s := range srcs {
		for _, c := range s.Chapters {
			name := string(rune('A'+s.Manga-1)) + ":" + c.Name
			if c.Scanlator != "" {
				name += "|" + c.Scanlator
			}
			r := Ref{Manga: s.Manga, Chapter: c.ID}
			w.refs[name], w.names[r] = r, name
		}
	}
}

func (w *world) ref(name string) Ref {
	w.t.Helper()
	r, ok := w.refs[name]
	if !ok {
		w.t.Fatalf("Chapter %q is missing", name)
	}
	return r
}

func (w *world) start(name string) Path { return Start(w.u, w.ref(name)) }

func (w *world) step(s Step) string {
	return w.names[s.Ref] + [...]string{User: "（选）", Continue: "", Fill: "（补）", Switch: "（换）", Preferred: "（优先）"}[s.Via]
}

func (w *world) steps(ss []Step) string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = w.step(s)
	}
	return strings.Join(out, " / ")
}

// show renders Go as a chapter, GoNotice with "→", Ask with reason and choices, and End as "完"; "＋" marks an extra offered to the reader.
func (w *world) show(n Next) string {
	var s string
	switch n.Kind {
	case End:
		s = "完"
	case Go:
		s = w.step(n.Step)
	case GoNotice:
		s = "→" + w.step(n.Step)
		if n.From == n.Step.Ref.Manga {
			s += "（From 没变）"
		}
	case Ask:
		s = "问" + [...]string{Conflict: "冲突", Boundary: "边界", Choice: "多选"}[n.Why] + "：" + w.steps(n.Candidates)
	}
	if len(n.Extras) > 0 {
		s += " ＋" + w.steps(n.Extras)
	}
	return s
}

// walk follows Go and GoNotice from the last route step, recording results until Ask or End.
func (w *world) walk(p Path) ([]string, Path, Next) {
	w.t.Helper()
	var out []string
	for range 500 {
		ss := p.Steps()
		n := PlanNext(w.u, p, ss[len(ss)-1].Ref)
		out = append(out, w.show(n))
		if n.Kind != Go && n.Kind != GoNotice {
			return out, p, n
		}
		p = p.Enter(w.u, n.Step)
	}
	w.t.Fatal("Walk did not stop after 500 steps")
	return nil, p, Next{}
}

func (w *world) path(p Path) []string {
	var out []string
	for _, s := range p.Steps() {
		out = append(out, w.step(s))
	}
	return out
}

func (w *world) pick(p Path, n Next, name string) Path {
	w.t.Helper()
	i := slices.IndexFunc(n.Candidates, func(s Step) bool { return w.names[s.Ref] == name })
	if i < 0 {
		w.t.Fatalf("Candidates %s do not include %s", w.steps(n.Candidates), name)
	}
	return p.Enter(w.u, n.Candidates[i])
}

func want(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// For one source, continue in source order through extras, prologues, fractional and unrecognized names, and same-group duplicates without prompting.
func TestPlanSingleSourceIsSourceOrder(t *testing.T) {
	names := []string{"序章", "第1话", "第2话", "第2话", "番外 夏日祭", "第2.5话", "第3话上", "第3话下", "雨夜", "第4话", "最终话"}
	w := newWorld(t, 1, source(1, "白饭喵喵", names...))
	got, _, _ := w.walk(w.start("A:序章"))
	want(t, got, "A:第1话", "A:第2话", "A:第2话", "A:番外 夏日祭", "A:第2.5话", "A:第3话上", "A:第3话下", "A:雨夜", "A:第4话", "A:最终话", "完")

	// Compare by source chapter ID to distinguish entries both named "第2话". Going backward also follows source order.
	for i := range names {
		at := Ref{Manga: 1, Chapter: 1001 + i}
		p := Start(w.u, at)
		n := PlanNext(w.u, p, at)
		if i+1 < len(names) && (n.Kind != Go || n.Step.Ref != Ref{Manga: 1, Chapter: 1002 + i}) || i+1 == len(names) && n.Kind != End {
			t.Errorf("Unexpected result after entry %d: %s", i, w.show(n))
		}
		prev, ok := PlanPrev(w.u, p, at)
		if i > 0 && (!ok || prev.Ref != Ref{Manga: 1, Chapter: 1000 + i}) || i == 0 && ok {
			t.Errorf("Unexpected result before entry %d: %v %v", i, prev, ok)
		}
	}
}

// Reliable versions from different scanlators within a source (as on MangaDex) represent one chapter. Read it only once.
func TestPlanSameVersionsVisitedOnce(t *testing.T) {
	w := newWorld(t, 1,
		source(1, "白饭喵喵", "Ch.1|甲组", "Ch.1|乙组", "Ch.2|甲组", "Ch.2|乙组", "Ch.3|乙组", "Ch.3|甲组"),
		source(2, "白饭喵喵", "第1话", "第2话", "第3话", "第4话"))
	got, _, _ := w.walk(w.start("A:Ch.1|甲组"))
	want(t, got, "A:Ch.2|甲组", "A:Ch.3|乙组", "→B:第4话（换）", "完")
}

// Fill a missing chapter from another source only when both boundaries match reliably, then return to the original source.
func TestPlanFillsMidGapThenReturns(t *testing.T) {
	w := newWorld(t, 1,
		source(1, "白饭喵喵", concat(numbered("第%d话", 13, 14), numbered("第%d话", 17, 18))...),
		source(2, "白饭喵喵", numbered("第%d話", 13, 18)...))
	got, p, _ := w.walk(w.start("A:第13话"))
	want(t, got, "A:第14话", "→B:第15話（补）", "B:第16話（补）", "→A:第17话", "A:第18话", "完")
	if p.Stable() != 1 {
		t.Errorf("Stable source after filling the gap = %d, want 1", p.Stable())
	}

	// Even if B is preferred, A is the stable source because it is the one being read.
	w.update(2, nil, source(1, "白饭喵喵", concat(numbered("第%d话", 13, 14), numbered("第%d话", 17, 18))...),
		source(2, "白饭喵喵", numbered("第%d話", 13, 18)...))
	got, _, _ = w.walk(w.start("A:第13话"))
	want(t, got, "A:第14话", "→B:第15話（补）", "B:第16話（补）", "→A:第17话", "A:第18话", "完")
}

// A ends at Chapter 10. Continue at B's Chapter 11 and stay with B even if A later updates.
func TestPlanSwitchesWhenSourceEnds(t *testing.T) {
	a := source(1, "白饭喵喵", numbered("第%d话", 1, 10)...)
	b := source(2, "白饭喵喵", numbered("Ch.%d", 1, 14)...)
	w := newWorld(t, 1, a, b)
	got, p, _ := w.walk(w.start("A:第9话"))
	want(t, got, "A:第10话", "→B:Ch.11（换）", "B:Ch.12", "B:Ch.13", "B:Ch.14", "完")
	if p.Stable() != 2 {
		t.Errorf("Stable source after switching sources = %d, want 2", p.Stable())
	}

	p = w.start("A:第9话")
	for _, name := range []string{"A:第10话", "B:Ch.11", "B:Ch.12"} {
		p = p.Enter(w.u, PlanNext(w.u, p, p.Steps()[len(p.Steps())-1].Ref).Step)
		if got := w.names[p.Steps()[len(p.Steps())-1].Ref]; got != name {
			t.Fatalf("Reached %s, want %s", got, name)
		}
	}
	w.update(1, nil, source(1, "白饭喵喵", numbered("第%d话", 1, 14)...), b)
	if n := PlanNext(w.u, p, w.ref("B:Ch.12")); w.show(n) != "B:Ch.13" {
		t.Errorf("After updating A, advancing from B:Ch.12 gives %s, want B:Ch.13", w.show(n))
	}
}

// A restarts Season 2 at Chapter 1 while B continues beyond 101. Reading B never repeats the equivalent chapter in A; reading A continues in B at the end.
func TestPlanFollowsWholeSeriesOffset(t *testing.T) {
	subtitles := []string{"归来", "旧灯塔", "雾中信号", "潮汐表", "最后的守夜人"}
	var as, bs []string
	for i, s := range subtitles {
		as = append(as, fmt.Sprintf("第%d话 %s", i+1, s))
		bs = append(bs, fmt.Sprintf("第%d话 %s", 101+i, s))
	}
	w := newWorld(t, 1,
		source(1, "灯塔之歌 第二季", as...),
		source(2, "灯塔之歌", concat([]string{"第99话 告别", "第100话 第一季完"}, bs, []string{"第106话 新航线"})...))
	if len(w.u.Sequences) != 1 {
		t.Fatalf("Offset not recognized: %d sequences", len(w.u.Sequences))
	}
	got, _, _ := w.walk(w.start("B:第100话 第一季完"))
	want(t, got, "B:第101话 归来", "B:第102话 旧灯塔", "B:第103话 雾中信号", "B:第104话 潮汐表", "B:第105话 最后的守夜人", "B:第106话 新航线", "完")
	got, _, _ = w.walk(w.start("A:第4话 潮汐表"))
	want(t, got, "A:第5话 最后的守夜人", "→B:第106话 新航线（换）", "完")
}

// When the whole chapter comes first, read it on entry and ask before advancing past the conflicting 上 / 下 parts. Once chosen, follow that split to the end of the chapter.
func TestPlanSplitConflictAsks(t *testing.T) {
	whole := source(1, "灯塔之歌", "第9话", "第10话", "第11话")
	halves := source(2, "灯塔之歌", "第9话", "第10话上", "第10话下", "第11话")
	w := newWorld(t, 1, whole, halves)
	got, p, n := w.walk(w.start("A:第9话"))
	want(t, got, "A:第10话", "问冲突：B:第10话上（补） / B:第10话下（补） / A:第11话")
	got, _, _ = w.walk(w.pick(p, n, "B:第10话上"))
	want(t, got, "B:第10话下（补）", "→A:第11话", "完")

	// With split B preferred, its rows come first: ask immediately, and do not enter A's whole chapter automatically after reading both parts.
	w.update(2, nil, whole, halves)
	got, p, n = w.walk(w.start("A:第9话"))
	want(t, got, "问冲突：B:第10话上（补） / B:第10话下（补） / A:第10话 / A:第11话")
	got, _, _ = w.walk(w.pick(p, n, "B:第10话上"))
	want(t, got, "B:第10话下（补）", "问冲突：A:第10话 / A:第11话")
	// After choosing A's whole chapter, do not prompt again about the earlier split rows.
	got, _, _ = w.walk(w.pick(p, n, "A:第10话"))
	want(t, got, "A:第11话", "完")
	// Starting from B directly also asks before passing A's whole chapter.
	got, _, _ = w.walk(w.start("B:第9话"))
	want(t, got, "B:第10话上", "B:第10话下", "问冲突：A:第10话（补） / B:第11话")

	// Follow ambiguous duplicates in the same source (reuploads or revisions) in source order. Ask at the matching number in another source.
	w = newWorld(t, 1,
		source(1, "白饭喵喵", "第1话|灯塔汉化", "第2话 初版|灯塔汉化", "第2话 修正版|灯塔汉化", "第3话|灯塔汉化"),
		source(2, "白饭喵喵", "第1话", "第2话", "第3话"))
	got, _, _ = w.walk(w.start("A:第1话|灯塔汉化"))
	want(t, got, "A:第2话 初版|灯塔汉化", "A:第2话 修正版|灯塔汉化", "问冲突：B:第2话（补） / A:第3话|灯塔汉化")
}

// Once a chapter has a row of its own, offer entries that only share its number instead of asking. They never stand in for a missing chapter.
func TestPlanSameNumberElsewhereIsOnlyAHint(t *testing.T) {
	w := newWorld(t, 2,
		source(1, "白饭喵喵", "第1话", "第2话", "第3话", "第5话"),
		source(2, "白饭喵喵", "第1话", "第2话", "第2话机翻", "第3话", "第4话", "推图04", "第5话"),
		source(3, "白饭喵喵", "第1话", "第2话", "第3话", "第4话", "推图04", "第5话"))
	got, _, _ := w.walk(w.start("A:第1话"))
	want(t, got, "A:第2话", "A:第3话 ＋B:第2话机翻（补）", "→B:第4话（补）", "→A:第5话 ＋B:推图04（补）", "完")
}

// Offer extras unique to another source but never enter them automatically. If chosen, return to the original source after the extra.
func TestPlanSpecialElsewhereIsOnlyAHint(t *testing.T) {
	w := newWorld(t, 1,
		source(1, "白饭喵喵", "第1话", "第2话", "第3话"),
		source(2, "白饭喵喵", "第1话", "第2话", "番外 夏日祭", "第3话", "番外 新年"))
	got, _, _ := w.walk(w.start("A:第1话"))
	want(t, got, "A:第2话", "A:第3话 ＋B:番外 夏日祭（补）", "完 ＋B:番外 新年（换）")

	p := w.start("A:第2话")
	n := PlanNext(w.u, p, w.ref("A:第2话"))
	got, _, _ = w.walk(p.Enter(w.u, n.Extras[0]))
	want(t, got, "→A:第3话", "完 ＋B:番外 新年（换）")

	// Extras in the stable source are read normally.
	got, _, _ = w.walk(w.start("B:第1话"))
	want(t, got, "B:第2话", "B:番外 夏日祭", "B:第3话", "B:番外 新年", "完")
}

// Ask when fill boundaries are unreliable: an extra intervenes, the missing entry is fractional or unrecognized, or an unrecognized stable-source entry might already fill the gap.
func TestPlanUnreliableBoundaryAsks(t *testing.T) {
	for _, c := range []struct {
		name   string
		a, b   []string
		from   string
		expect []string
	}{
		{"番外夹在缺话前", []string{"第9话", "第11话"}, []string{"第9话", "番外", "第10话", "第11话"}, "A:第9话",
			[]string{"问边界：B:番外（补） / B:第10话（补） / A:第11话"}},
		{"小数话", []string{"第10话", "第11话"}, []string{"第10话", "第10.5话", "第11话"}, "A:第10话",
			[]string{"问边界：B:第10.5话（补） / A:第11话"}},
		{"认不出的", []string{"第1话", "第2话", "第3话"}, []string{"第1话", "第2话", "雨夜", "第3话"}, "A:第2话",
			[]string{"问边界：B:雨夜（补） / A:第3话"}},
		{"稳定来源有认不出的", []string{"第9话", "雨夜", "第11话"}, []string{"第9话", "第10话", "第11话"}, "A:第9话",
			[]string{"A:雨夜", "问边界：B:第10话（补） / A:第11话"}},
		{"稳定来源的番外不算", []string{"第9话", "后记", "第11话"}, []string{"第9话", "第10话", "第11话"}, "A:第9话",
			[]string{"A:后记", "→B:第10话（补）", "→A:第11话", "完"}},
		{"换源前夹着番外", []string{"第9话", "第10话"}, []string{"第9话", "第10话", "番外", "第11话"}, "A:第10话",
			[]string{"问边界：B:番外（换） / B:第11话（换）"}},
		{"缺的是拆开的上下", []string{"第1话", "第2话", "第4话", "第5话"}, []string{"第1话", "第2话", "第3话上", "第3话下", "第4话", "第5话"}, "A:第2话",
			[]string{"问边界：B:第3话上（补） / B:第3话下（补） / A:第4话"}},
		{"缺的只有上半", []string{"第1话", "第2话", "第4话"}, []string{"第1话", "第2话", "第3话上", "第4话"}, "A:第2话",
			[]string{"问边界：B:第3话上（补） / A:第4话"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, 1, source(1, "白饭喵喵", c.a...), source(2, "白饭喵喵", c.b...))
			got, _, _ := w.walk(w.start(c.from))
			want(t, got, c.expect...)
		})
	}
}

// If several sources can fill the gap, favor the previous fill source, then the preferred source. Ask when multiple choices still tie.
func TestPlanAsksBetweenEqualSources(t *testing.T) {
	a := source(1, "灯塔之歌", concat(numbered("第%d话", 1, 5), numbered("第%d话", 7, 8), []string{"第10话"})...)
	b := source(2, "灯塔之歌", numbered("Ch.%d", 1, 12)...)
	c := source(3, "灯塔之歌", numbered("第%d話", 1, 12)...)
	w := newWorld(t, 1, a, b, c)
	got, p, n := w.walk(w.start("A:第5话"))
	want(t, got, "问多选：B:Ch.6（补） / C:第6話（补）")
	got, _, _ = w.walk(w.pick(p, n, "C:第6話"))
	want(t, got, "→A:第7话", "A:第8话", "→C:第9話（补）", "→A:第10话", "→C:第11話（换）", "C:第12話", "完")
	// With no prior fill source at the end of A, B and C are equally suitable.
	got, _, _ = w.walk(w.start("A:第10话"))
	want(t, got, "问多选：B:Ch.11（换） / C:第11話（换）")

	// If the preferred source can fill it, use that source.
	w.update(2, nil, a, b, c)
	got, _, _ = w.walk(w.start("A:第5话"))
	want(t, got, "→B:Ch.6（补）", "→A:第7话", "A:第8话", "→B:Ch.9（补）", "→A:第10话", "→B:Ch.11（换）", "B:Ch.12", "完")
}

// Never enter a structurally incompatible sequence automatically, such as collected volumes from a serial.
func TestPlanNeverEntersIncompatibleSequence(t *testing.T) {
	w := newWorld(t, 1, source(1, "白饭喵喵", numbered("第%d话", 1, 3)...), source(2, "白饭喵喵", numbered("第%d卷", 1, 4)...))
	if len(w.u.Sequences) != 2 {
		t.Fatalf("Got %d sequences, want 2", len(w.u.Sequences))
	}
	got, _, _ := w.walk(w.start("A:第1话"))
	want(t, got, "A:第2话", "A:第3话", "完")
	got, _, _ = w.walk(w.start("B:第3卷"))
	want(t, got, "B:第4卷", "完")
}

// Do not fill from an unloaded member. If the current source is unloaded, ask rather than switch without knowing what it contains next.
func TestPlanPartialUnify(t *testing.T) {
	a := source(1, "白饭喵喵", numbered("第%d话", 1, 12)...)
	b := source(2, "白饭喵喵", numbered("Ch.%d", 1, 20)...)
	w := newWorld(t, 1, a, b)
	w.update(1, []int{2}, a)
	got, _, _ := w.walk(w.start("A:第11话"))
	want(t, got, "A:第12话", "完")

	w.update(1, nil, a, b)
	p := w.start("B:Ch.10")
	w.update(1, []int{2}, a)
	if n := PlanNext(w.u, p, w.ref("B:Ch.10")); w.show(n) != "问边界：A:第11话（换）" {
		t.Errorf("With B not loaded: %s", w.show(n))
	}
	w.update(1, nil, a, b)
	if n := PlanNext(w.u, p, w.ref("B:Ch.10")); w.show(n) != "B:Ch.11" {
		t.Errorf("After loading B again: %s", w.show(n))
	}
}

// Re-unifying must not revisit entries already passed, even after chapter IDs change, extras move, or a filled chapter appears in the stable source.
func TestPlanNoReentryAfterReunify(t *testing.T) {
	t.Run("番外挪了位置", func(t *testing.T) {
		a := source(1, "白饭喵喵", numbered("第%d话", 1, 6)...)
		b := source(2, "白饭喵喵", concat(numbered("第%d话", 1, 5), []string{"番外"}, []string{"第6话"})...)
		w := newWorld(t, 1, a, b)
		p := w.start("A:第1话")
		for range 4 {
			p = p.Enter(w.u, PlanNext(w.u, p, p.Steps()[len(p.Steps())-1].Ref).Step)
		}
		p = p.Enter(w.u, PlanNext(w.u, p, w.ref("A:第5话")).Extras[0])
		// The source moves its extra after Chapter 2 without changing the extra's ID.
		moved := slices.Concat(b.Chapters[:2], b.Chapters[5:6], b.Chapters[2:5], b.Chapters[6:])
		w.update(1, nil, a, Source{Manga: 2, Title: b.Title, Chapters: moved})
		if n := PlanNext(w.u, p, w.ref("B:番外")); w.show(n) != "→A:第6话" {
			t.Errorf("Advancing from the moved extra: %s, want forward to Chapter 6 on A", w.show(n))
		}
	})
	t.Run("当前这话换了 ID", func(t *testing.T) {
		a := source(1, "白饭喵喵", numbered("第%d话", 1, 5)...)
		w := newWorld(t, 1, a)
		p := w.start("A:第3话")
		a.Chapters = slices.Clone(a.Chapters)
		a.Chapters[2].ID = 1099
		w.update(1, nil, a)
		if n := PlanNext(w.u, p, Ref{Manga: 1, Chapter: 1003}); w.show(n) != "A:第4话" {
			t.Errorf("After Chapter 3's ID changed: %s, want Chapter 4 on A", w.show(n))
		}
	})
	t.Run("补过的那话稳定来源后来有了", func(t *testing.T) {
		b := source(2, "白饭喵喵", numbered("Ch.%d", 9, 12)...)
		w := newWorld(t, 1, source(1, "白饭喵喵", "第9话", "第11话", "第12话"), b)
		p := w.start("A:第9话")
		p = p.Enter(w.u, PlanNext(w.u, p, w.ref("A:第9话")).Step)
		// Existing chapter IDs stay the same; Chapter 10 is inserted into source order.
		w.update(1, nil, Source{Manga: 1, Title: "白饭喵喵", Chapters: []Chapter{{ID: 1001, Name: "第9话"}, {ID: 1099, Name: "第10话"}, {ID: 1002, Name: "第11话"}, {ID: 1003, Name: "第12话"}}}, b)
		if n := PlanNext(w.u, p, w.ref("B:Ch.10")); w.show(n) != "→A:第11话" {
			t.Errorf("After A adds Chapter 10, advancing from B:Ch.10 gives %s, want forward to Chapter 11 on A", w.show(n))
		}
	})
}

// Correcting the route (switch version, skip a duplicate, undo a source switch, or choose a chapter) must not change read status or history.
func TestPlanCorrections(t *testing.T) {
	a := source(1, "白饭喵喵", "第9话", "第11话", "第12话", "第13话")
	b := source(2, "白饭喵喵", numbered("Ch.%d", 9, 13)...)
	w := newWorld(t, 1, a, b)

	t.Run("换版本", func(t *testing.T) {
		p := w.start("A:第11话")
		p, ok := p.SwitchVersion(w.u, w.ref("A:第11话"), w.ref("B:Ch.11"))
		if !ok || p.Stable() != 2 {
			t.Fatalf("Switching versions gave %v, stable source %d", ok, p.Stable())
		}
		got, _, _ := w.walk(p)
		want(t, got, "B:Ch.12", "B:Ch.13", "完")
		if _, ok := p.SwitchVersion(w.u, w.ref("B:Ch.11"), w.ref("A:第12话")); ok {
			t.Error("Switched to a different chapter")
		}
	})
	t.Run("冲突区里换回先读的那一版", func(t *testing.T) {
		whole := source(1, "白饭喵喵", "第9话", "第10话", "第11话")
		halves := source(2, "白饭喵喵", "第9话", "第10话上", "第10话下", "第11话")
		w := newWorld(t, 1, whole, halves)
		_, p, n := w.walk(w.start("A:第10话"))
		p = w.pick(p, n, "B:第10话上")
		_, p, _ = w.walk(p)
		p, ok := p.SwitchVersion(w.u, w.ref("B:第10话下"), w.ref("A:第10话"))
		if !ok {
			t.Fatal("Version did not switch")
		}
		want(t, w.path(p), "A:第10话（选）")
		got, _, _ := w.walk(p)
		want(t, got, "A:第11话", "完")
	})
	t.Run("内容重复时跳过", func(t *testing.T) {
		p := w.start("A:第9话")
		if n := PlanNext(w.u, p, w.ref("A:第9话")); w.show(n) != "→B:Ch.10（补）" {
			t.Fatalf("Unexpected route before skipping: %s", w.show(n))
		}
		skipped := p.Skip(w.u, w.ref("B:Ch.10"))
		if !slices.Equal(skipped.Steps(), p.Steps()) {
			t.Errorf("Skipping altered earlier route steps: %v", w.path(skipped))
		}
		got, _, _ := w.walk(skipped)
		want(t, got, "A:第11话", "A:第12话", "A:第13话", "完")
		// Skipped entries still count as passed after selecting another chapter.
		got, _, _ = w.walk(skipped.Restart(w.u, w.ref("A:第9话")))
		want(t, got, "A:第11话", "A:第12话", "A:第13话", "完")
	})
	t.Run("回到切源前", func(t *testing.T) {
		_, p, _ := w.walk(w.start("A:第9话"))
		back, s, ok := p.BeforeSwitch(w.u, w.ref("A:第13话"))
		if !ok || w.names[s.Ref] != "A:第9话" || back.Stable() != 1 {
			t.Fatalf("Returned to %s (%v), stable source %d", w.names[s.Ref], ok, back.Stable())
		}
		want(t, w.path(back), "A:第9话（选）")
		if _, _, ok := w.start("A:第11话").BeforeSwitch(w.u, w.ref("A:第11话")); ok {
			t.Error("Returned to the previous source despite never switching sources")
		}

		w := newWorld(t, 1, source(1, "白饭喵喵", numbered("第%d话", 1, 10)...), source(2, "白饭喵喵", numbered("Ch.%d", 1, 14)...))
		_, p, _ = w.walk(w.start("A:第9话"))
		back, s, _ = p.BeforeSwitch(w.u, w.ref("B:Ch.13"))
		if w.names[s.Ref] != "A:第10话" || back.Stable() != 1 {
			t.Errorf("Returned to %s after switching sources, stable source %d", w.names[s.Ref], back.Stable())
		}
	})
	t.Run("选其他章节重读", func(t *testing.T) {
		_, p, _ := w.walk(w.start("A:第9话"))
		got, _, _ := w.walk(p.Restart(w.u, w.ref("A:第11话")))
		want(t, got, "A:第12话", "A:第13话", "完")
	})
	t.Run("纠错后照常往下", func(t *testing.T) {
		p := w.start("A:第9话")
		p, _ = p.SwitchVersion(w.u, w.ref("A:第9话"), w.ref("B:Ch.9"))
		got, _, _ := w.walk(p)
		want(t, got, "B:Ch.10", "B:Ch.11", "B:Ch.12", "B:Ch.13", "完")
	})
}

// Walk back through the recorded route, including fills. Before the first step, follow that step's own source without backfilling from other sources.
func TestPlanPrev(t *testing.T) {
	w := newWorld(t, 1,
		source(1, "白饭喵喵", concat(numbered("第%d话", 1, 5), numbered("第%d话", 7, 9))...),
		source(2, "白饭喵喵", numbered("Ch.%d", 1, 9)...))
	_, p, _ := w.walk(w.start("A:第5话"))
	var back []string
	for at := w.ref("A:第9话"); ; {
		s, ok := PlanPrev(w.u, p, at)
		if !ok {
			break
		}
		back = append(back, w.step(s))
		p, at = p.Enter(w.u, s), s.Ref
		if len(back) == 8 {
			break
		}
	}
	want(t, back, "A:第8话", "A:第7话", "B:Ch.6（补）", "A:第5话（选）", "A:第4话", "A:第3话", "A:第2话", "A:第1话")
	if _, ok := PlanPrev(w.u, p, w.ref("A:第1话")); ok {
		t.Error("There is a previous step before Chapter 1")
	}
	// Continue forward along the recorded steps after going back; do not plan them again.
	if n := PlanNext(w.u, p, w.ref("A:第4话")); w.show(n) != "A:第5话（选）" {
		t.Errorf("Advancing from the prepended Chapter 4: %s", w.show(n))
	}
	// Starting just after a gap, go back to the source's own previous chapter.
	if s, _ := PlanPrev(w.u, w.start("A:第7话"), w.ref("A:第7话")); w.names[s.Ref] != "A:第5话" {
		t.Errorf("Going back from Chapter 7: %s", w.names[s.Ref])
	}
}

// With several versions from one source, both directions stay with the longest label run.
func TestPlanStaysInLabelRun(t *testing.T) {
	w := newWorld(t, 1,
		source(1, "灯塔之歌", "第2话|甲组", "第3话|甲组", "第1话|乙组", "第2话|乙组", "第3话|乙组", "第4话|乙组"),
		source(2, "灯塔之歌", numbered("Ch.%d", 1, 4)...))
	got, _, _ := w.walk(w.start("A:第1话|乙组"))
	want(t, got, "A:第2话|乙组", "A:第3话|乙组", "A:第4话|乙组", "完")
	if s, _ := PlanPrev(w.u, w.start("A:第4话|乙组"), w.ref("A:第4话|乙组")); w.names[s.Ref] != "A:第3话|乙组" {
		t.Errorf("Going back from Chapter 4: %s", w.names[s.Ref])
	}
}

// Chapters that are not on the route have no previous or next step.
func TestPlanOffPath(t *testing.T) {
	w := newWorld(t, 1, source(1, "白饭喵喵", numbered("第%d话", 1, 3)...))
	p := w.start("A:第1话")
	if n := PlanNext(w.u, p, w.ref("A:第2话")); n.Kind != End {
		t.Errorf("Chapter is not on the route: %s", w.show(n))
	}
	if _, ok := PlanPrev(w.u, Path{}, w.ref("A:第2话")); ok {
		t.Error("Empty route has a previous chapter")
	}
}

// In random walks, Go and GoNotice never skip a row in the current sequence except for offered extras, prologues, or entries that only share a chapter's number, from other sources.
// Never enter a row twice. GoNotice is exactly a source switch, and only stable-source conflict rows are entered automatically. Ask starts at the next row.
// While walking, mark some upcoming rows as duplicate skips, then refresh with another source removed so row positions can change.
// Do not re-enter any version of a visited or skipped row.
func TestRandomWalksNeverSkipOrRepeat(t *testing.T) {
	// Odd runs also prefer random versions, which may change the source but never the row.
	for run := range uint64(400) {
		seed := run / 2
		r := rand.New(rand.NewPCG(seed, 1))
		var prefer Prefer
		if run%2 == 1 {
			prefer = func(vs []Ref) []Ref {
				return slices.DeleteFunc(slices.Clone(vs), func(v Ref) bool { return (uint64(v.Chapter)*7+uint64(v.Manga)+seed)%3 != 0 })
			}
		}
		srcs := make([]Source, 1+r.IntN(4))
		for i := range srcs {
			srcs[i] = randomSource(r, i+1)
		}
		primary := 1 + r.IntN(len(srcs))
		full := Unify(primary, srcs, nil)
		for _, first := range full.Sequences {
			starts := []int{0}
			for range 4 {
				starts = append(starts, r.IntN(len(first.Entries)))
			}
			for _, start := range starts {
				u, s := full, &first
				vs := s.Entries[start].Versions
				cur := vs[r.IntN(len(vs))]
				p := Start(u, cur)
				seen := map[Ref]bool{} // Record every version in the row at the time it was entered.
				enter := func(at Ref) {
					for _, v := range s.Entries[s.IndexOf(at)].Versions {
						seen[v] = true
					}
				}
				enter(cur)
				update := r.IntN(30)
				for step := 0; ; step++ {
					if drop := 1 + r.IntN(len(srcs)); step == update && drop != cur.Manga {
						u = Unify(primary, slices.DeleteFunc(slices.Clone(srcs), func(x Source) bool { return x.Manga == drop }), []int{drop})
						s, _ = lookup(u, cur)
					}
					last := s.IndexOf(cur)
					if ahead := last + 1 + r.IntN(3); r.IntN(6) == 0 && ahead < len(s.Entries) {
						vs := s.Entries[ahead].Versions
						p = p.Skip(u, vs[r.IntN(len(vs))])
						for _, v := range vs {
							seen[v] = true
						}
					}
					fail := func(format string, args ...any) {
						t.Helper()
						t.Fatalf("Seed %d, start row %d, step %d, current row %d: %s\n%s", seed, start, step, last, fmt.Sprintf(format, args...), show(renderAll(u, srcs...)))
					}
					n := PlanNextPreferring(u, p, cur, prefer)
					if plain := PlanNext(u, p, cur); prefer != nil && plain.Kind != Ask && plain.Kind != End && s.IndexOf(plain.Step.Ref) != s.IndexOf(n.Step.Ref) {
						fail("preference moved the next row from %d to %d", s.IndexOf(plain.Step.Ref), s.IndexOf(n.Step.Ref))
					}
					skipped := map[int]bool{}
					for _, x := range n.Extras {
						j := s.IndexOf(x.Ref)
						k := s.Entries[j].Key
						own := Key{Kind: k.Kind, Season: k.Season, Volume: k.Volume, Num: k.Num, Part: k.Part}
						// An entry sharing a chapter's number may be passed only if that chapter has a row of its own.
						beside := k.Ref != (Ref{}) && slices.ContainsFunc(s.Entries, func(e Entry) bool { return e.Key == own })
						if j <= last || k.Kind != Special && k.Kind != Prologue && !beside || x.Ref.Manga == p.Stable() {
							fail("prompted for row %d (%d, source %d)", j, k.Kind, x.Ref.Manga)
						}
						skipped[j] = true
					}
					next := len(s.Entries)
					switch n.Kind {
					case Go, GoNotice:
						next = s.IndexOf(n.Step.Ref)
						switch {
						case next <= last || seen[n.Step.Ref]:
							fail("entered row %d again", next)
						case (n.Kind == GoNotice) != (n.Step.Ref.Manga != cur.Manga):
							fail("moving from source %d to %d gave %d", cur.Manga, n.Step.Ref.Manga, n.Kind)
						case s.Entries[next].Match == Ambiguous && n.Step.Ref.Manga != p.Stable():
							fail("automatically entered conflicting row %d from another source", next)
						}
					case Ask:
						if len(n.Candidates) == 0 {
							fail("prompted without any candidates")
						}
						next = s.IndexOf(n.Candidates[0].Ref)
						for _, c := range n.Candidates {
							if j := s.IndexOf(c.Ref); j < next || seen[c.Ref] {
								fail("candidate row %d", j)
							}
						}
					}
					for j := last + 1; j < next; j++ {
						if !skipped[j] && !slices.ContainsFunc(s.Entries[j].Versions, func(v Ref) bool { return seen[v] }) {
							fail("skipped row %d", j)
						}
					}
					if n.Kind != Go && n.Kind != GoNotice {
						break
					}
					p, cur = p.Enter(u, n.Step), n.Step.Ref
					enter(cur)
					if !uniqueSteps(p) {
						fail("Two route steps are the same chapter: %v", p.Steps())
					}
				}
			}
		}
	}
}

// A random single-source walk visits the first version of each row in order and ends. Unambiguous single-version rows follow source order.
// The shared alignment package checks grouping order for ambiguous versions.
func TestRandomSingleSourceIsSourceOrder(t *testing.T) {
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 2))
		src := randomSource(r, 1)
		if len(src.Chapters) == 0 {
			continue
		}
		u := Unify(1, []Source{src}, nil)
		s := u.Sequences[0]
		var want, got []Ref
		for _, e := range s.Entries {
			want = append(want, e.Versions[0])
		}
		p := Start(u, want[0])
		got = append(got, want[0])
		for {
			n := PlanNext(u, p, got[len(got)-1])
			if len(n.Extras) > 0 || n.Kind != Go && n.Kind != End {
				t.Fatalf("Seed %d: step %d returned %d, with %d notices", seed, len(got), n.Kind, len(n.Extras))
			}
			if n.Kind == End {
				break
			}
			p = p.Enter(u, n.Step)
			got = append(got, n.Step.Ref)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("Seed %d: walked %v\nWant: %v", seed, got, want)
		}
		if single := !slices.ContainsFunc(s.Entries, func(e Entry) bool { return len(e.Versions) > 1 || e.Match == Ambiguous }); single {
			var order []Ref
			for _, c := range src.Chapters {
				order = append(order, Ref{Manga: src.Manga, Chapter: c.ID})
			}
			if !slices.Equal(got, order) {
				t.Fatalf("Seed %d: one version per row, but walk order differs from source order", seed)
			}
		}
	}
}

func uniqueSteps(p Path) bool {
	seen := map[Ref]bool{}
	for _, s := range p.Steps() {
		if seen[s.Ref] {
			return false
		}
		seen[s.Ref] = true
	}
	return true
}

// After a refresh changes a routed chapter's ID, replay both ways with the new ID and still recognize queries using the old one.
func TestPlanReplayFollowsNewIDs(t *testing.T) {
	a := source(1, "白饭喵喵", "第1话", "第2话", "第3话")
	w := newWorld(t, 1, a)
	_, p, _ := w.walk(w.start("A:第1话"))
	old := w.ref("A:第2话")
	a.Chapters[1].ID = 1999
	w.update(1, nil, a)
	fresh := w.ref("A:第2话")
	if s, ok := PlanPrev(w.u, p, w.ref("A:第3话")); !ok || s.Ref != fresh {
		t.Errorf("Going back gave %v, want %v", s.Ref, fresh)
	}
	if n := PlanNext(w.u, p, w.ref("A:第1话")); n.Step.Ref != fresh {
		t.Errorf("Forward replay gave %v, want %v", n.Step.Ref, fresh)
	}
	if n := PlanNext(w.u, p, old); n.Step.Ref != w.ref("A:第3话") {
		t.Errorf("Unexpected result with the old ID: %s", w.show(n))
	}
}

// Offer another source's preceding extra even when several continuation choices tie. Choosing a candidate must not silently skip that extra.
func TestPlanChoiceKeepsExtras(t *testing.T) {
	a := source(1, "白饭喵喵", "第1话", "第2话", "第3话", "第6话")
	b := source(2, "白饭喵喵", "第1话", "第2话", "番外 雨夜", "第3话", "第4话", "第5话", "第6话")
	c := source(3, "白饭喵喵", numbered("第%d话", 1, 6)...)
	w := newWorld(t, 1, a, b, c)
	p := w.start("A:第2话").Skip(w.u, w.ref("A:第3话"))
	n := PlanNext(w.u, p, w.ref("A:第2话"))
	if got := w.show(n); got != "问多选：B:第4话（补） / C:第4话（补） ＋B:番外 雨夜（补）" {
		t.Errorf("got %s", got)
	}
}

// If the stable source is still unloaded during a temporary conflict fill, do not keep reading from the fill source and promote it to stable.
func TestPlanConflictAsksWhenStableMissing(t *testing.T) {
	a := source(1, "白饭喵喵", "第1话", "第2话", "第4话", "第5话")
	b := source(2, "白饭喵喵", "第1话", "第2话", "第3话上", "第3话下", "第4话", "第5话")
	c := source(3, "白饭喵喵", numbered("第%d话", 1, 5)...)
	w := newWorld(t, 1, a, b, c)
	_, p, n := w.walk(w.start("A:第2话"))
	p = w.pick(p, n, "B:第3话上")
	w.update(1, []int{1}, b, c)
	if n := PlanNext(w.u, p, w.ref("B:第3话上")); n.Kind != Ask || n.Why != Boundary {
		t.Errorf("With the stable source not loaded: %s", w.show(n))
	}
}

// After switching to an earlier version in a conflict, walking back from the route start must reach the previous chapter, not the version already on the route.
func TestPlanPrevSkipsStepsOnPath(t *testing.T) {
	a := source(1, "白饭喵喵", "第1话", "第2话", "第2话", "第2话", "第3话")
	w := newWorld(t, 1, a)
	v1, v2, v3 := Ref{Manga: 1, Chapter: 1002}, Ref{Manga: 1, Chapter: 1003}, Ref{Manga: 1, Chapter: 1004}
	p := Start(w.u, v2)
	n := PlanNext(w.u, p, v2)
	if n.Step.Ref != v3 {
		t.Fatalf("After v2: %v", n.Step.Ref)
	}
	p = p.Enter(w.u, n.Step)
	p, ok := p.SwitchVersion(w.u, v3, v1)
	if !ok {
		t.Fatal("Version did not switch")
	}
	seen := map[Ref]bool{v1: true}
	for at := v1; ; {
		s, ok := PlanPrev(w.u, p, at)
		if !ok {
			break
		}
		if seen[s.Ref] {
			t.Fatalf("Going back repeated %v: %v", s.Ref, p.Steps())
		}
		seen[s.Ref] = true
		p, at = p.Enter(w.u, s), s.Ref
	}
	if !seen[w.ref("A:第1话")] {
		t.Errorf("Did not return to Chapter 1: %v", seen)
	}
}

// When a refresh changes the current chapter's ID, both the old and the new ID can be used to switch versions.
func TestPlanSwitchVersionAfterNewID(t *testing.T) {
	a := source(1, "白饭喵喵", "第1话", "第2话", "第3话")
	b := source(2, "白饭喵喵", "第1话", "第2话", "第3话")
	w := newWorld(t, 1, a, b)
	p := w.start("A:第2话")
	old := w.ref("A:第2话")
	a.Chapters[1].ID = 1999
	w.update(1, nil, a, b)
	for _, at := range []Ref{old, w.ref("A:第2话")} {
		if _, ok := p.SwitchVersion(w.u, at, w.ref("B:第2话")); !ok {
			t.Errorf("Could not switch versions using %v", at)
		}
	}
}

// After two refreshes with a read of the changed chapter between them, queries with the intermediate ID still resolve.
func TestPlanKeepsEveryOldID(t *testing.T) {
	a := source(1, "白饭喵喵", "第1话", "第2话", "第3话")
	w := newWorld(t, 1, a)
	_, p, _ := w.walk(w.start("A:第1话"))
	a.Chapters[1].ID = 1099
	w.update(1, nil, a)
	s, ok := PlanPrev(w.u, p, w.ref("A:第3话"))
	if !ok || s.Ref != (Ref{Manga: 1, Chapter: 1099}) {
		t.Fatalf("Unexpected backward step: %v", s.Ref)
	}
	p = p.Enter(w.u, s)
	a.Chapters[1].ID = 1199
	w.update(1, nil, a)
	mid := Ref{Manga: 1, Chapter: 1099}
	if n := PlanNext(w.u, p, mid); n.Step.Ref != w.ref("A:第3话") {
		t.Errorf("Unexpected forward step: %s", w.show(n))
	}
	if s, ok := PlanPrev(w.u, p, mid); !ok || s.Ref != w.ref("A:第1话") {
		t.Errorf("Unexpected backward step: %v", s.Ref)
	}
}

// When the preferred source later becomes unavailable and the sequence gets a new first source, continue using the updated chapter ID.
func TestPlanNewIDSurvivesPrimaryLoss(t *testing.T) {
	a := source(1, "白饭喵喵", "第1话", "第2话", "第3话")
	b := source(2, "白饭喵喵", "第1话", "第2话", "第3话")
	w := newWorld(t, 1, a, b)
	p := w.start("B:第2话")
	b.Chapters[1].ID = 2999
	w.update(1, nil, a, b)
	p = p.Enter(w.u, Step{Ref: w.ref("B:第2话"), Via: User})
	w.update(1, []int{1}, b)
	if n := PlanNext(w.u, p, w.ref("B:第2话")); n.Step.Ref != w.ref("B:第3话") {
		t.Errorf("After losing the preferred source: %s", w.show(n))
	}
}

// Randomly change IDs and scanlators during refreshes to make rows split or merge. A route must never contain two steps for one chapter.
// The ID held by the reader must keep resolving, and walking back must terminate without cycling.
func TestRandomRefreshKeepsPathConsistent(t *testing.T) {
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 3))
		var srcs []Source
		for i := range 1 + r.IntN(4) {
			if s := randomSource(r, i+1); len(s.Chapters) > 0 {
				srcs = append(srcs, s)
			}
		}
		if len(srcs) == 0 {
			continue
		}
		primary := srcs[0].Manga
		u := Unify(primary, srcs, nil)
		seq := u.Sequences[r.IntN(len(u.Sequences))]
		cur := seq.Entries[r.IntN(len(seq.Entries))].Versions[0]
		p := Start(u, cur)
		fail := func(format string, args ...any) {
			t.Helper()
			t.Fatalf("Seed %d: %s", seed, fmt.Sprintf(format, args...))
		}
		check := func(when string) {
			t.Helper()
			q := p.current(u)
			if !uniqueSteps(q) {
				fail("%s: path contains two steps for the same chapter %v", when, q.Steps())
			}
			if q.index(cur) < 0 {
				fail("%s: could not find the reader's current chapter %v", when, cur)
			}
		}
		id := 100000
	walk:
		for range 40 {
			if r.IntN(4) == 0 {
				for i := range srcs {
					srcs[i].Chapters = slices.Clone(srcs[i].Chapters)
					for j := range srcs[i].Chapters {
						c := &srcs[i].Chapters[j]
						if r.IntN(3) == 0 {
							c.ID, id = id, id+1
						}
						if r.IntN(3) == 0 {
							c.Scanlator = []string{"", "甲组", "乙组"}[r.IntN(3)]
						}
						if r.IntN(8) == 0 && j > 0 {
							c.Name = srcs[i].Chapters[j-1].Name // Use the preceding chapter's name so the refreshed rows may coalesce.
						}
					}
				}
				u = Unify(primary, srcs, nil)
				check("after refetching chapters")
			}
			n := PlanNext(u, p, cur)
			var to Step
			switch n.Kind {
			case Go, GoNotice:
				to = n.Step
			case Ask:
				to = n.Candidates[0]
			default:
				break walk
			}
			p, cur = p.Enter(u, to), to.Ref
			check("after entering")
		}
		seen := map[Ref]bool{cur: true}
		for at := cur; ; {
			s, ok := PlanPrev(u, p, at)
			if !ok {
				break
			}
			if seen[s.Ref] {
				fail("going back reached %v again", s.Ref)
			}
			seen[s.Ref] = true
			p, at = p.Enter(u, s), s.Ref
		}
	}
}

// After refresh B's Chapter 3 becomes group 乙组's Chapter 2 with the same ID; A's Chapter 2 gets a new ID and its Chapter 3 disappears.
// Both previous route steps then resolve to one row. Coalesce them and continue to B's Chapter 4 without getting stuck on Chapter 2.
func TestPlanRefreshMergesSteps(t *testing.T) {
	a := source(1, "白饭喵喵", "第1话", "第2话", "第3话")
	b := source(2, "白饭喵喵", "第1话|甲组", "第2话|甲组", "第3话|甲组", "第4话|甲组")
	w := newWorld(t, 1, a, b)
	_, p, _ := w.walk(w.start("A:第1话"))
	cur := w.ref("A:第3话")
	a.Chapters = a.Chapters[:2]
	a.Chapters[1].ID = 1901
	b.Chapters[2].Name, b.Chapters[2].Scanlator = "第2话", "乙组"
	w.update(1, nil, a, b)
	if q := p.current(w.u); !uniqueSteps(q) {
		t.Errorf("Two route steps are the same chapter: %v", q.Steps())
	}
	if n := PlanNext(w.u, p, cur); n.Step.Ref != w.ref("B:第4话|甲组") {
		t.Errorf("Unexpected next step: %s", w.show(n))
	}
}

// If A's Chapter 3 offers a preceding extra from B, a backward detour replaces Chapter 3 until the extra is read and then resumes at Chapter 3.
// A stays stable. An extra ahead of the route's end behaves like Enter.
func TestPlanDetourToEarlierExtra(t *testing.T) {
	a := source(1, "白饭喵喵", "第1话", "第2话", "第3话", "第4话")
	b := source(2, "白饭喵喵", "第1话", "第2话", "番外 夏日祭", "第3话")
	w := newWorld(t, 1, a, b)
	p := w.start("A:第2话")
	n := PlanNext(w.u, p, w.ref("A:第2话"))
	if n.Step.Ref != w.ref("A:第3话") || len(n.Extras) != 1 {
		t.Fatalf("Advancing from Chapter 2: %s", w.show(n))
	}
	p = p.Enter(w.u, n.Step)
	q, back := p.Detour(w.u, w.ref("A:第3话"), n.Extras[0])
	if !back || w.steps(q.Steps()) != "A:第2话（选） / B:番外 夏日祭（补）" || q.Stable() != 1 {
		t.Fatalf("Going back to read the extra: %v, route %s, stable source %d", back, w.steps(q.Steps()), q.Stable())
	}
	if n := PlanNext(w.u, q, w.ref("B:番外 夏日祭")); n.Step.Ref != w.ref("A:第3话") {
		t.Errorf("After reading the extra: %s", w.show(n))
	}
	if r, back := q.Detour(w.u, w.ref("B:番外 夏日祭"), Step{Ref: w.ref("A:第4话"), Via: Continue}); back || len(r.Steps()) != 3 {
		t.Errorf("Forward extra was not classified as a backward detour: %v, %s", back, w.steps(r.Steps()))
	}
}

// preferring prefers the named versions wherever they appear.
func (w *world) preferring(names ...string) Prefer {
	want := map[Ref]bool{}
	for _, n := range names {
		want[w.ref(n)] = true
	}
	return func(vs []Ref) []Ref {
		return slices.DeleteFunc(slices.Clone(vs), func(v Ref) bool { return !want[v] })
	}
}

// A preferred version is taken from any source, and the stable source is kept for rows without one.
func TestPlanPreferredVersionKeepsStableSource(t *testing.T) {
	w := newWorld(t, 1, source(1, "甲", numbered("第%d话", 1, 5)...), source(2, "乙", numbered("第%d话", 1, 5)...))
	prefer := w.preferring("B:第2话", "B:第3话", "A:第5话", "B:第5话")
	p, at := w.start("A:第1话"), w.ref("A:第1话")
	var got []string
	for {
		n := PlanNextPreferring(w.u, p, at, prefer)
		got = append(got, w.show(n))
		if n.Kind != Go && n.Kind != GoNotice {
			break
		}
		if n.Kind == GoNotice && !n.SameRow {
			t.Errorf("%s should count as another version of the same row", w.show(n))
		}
		p, at = p.Enter(w.u, n.Step), n.Step.Ref
		if p.Stable() != 1 {
			t.Fatalf("stable source became %d", p.Stable())
		}
	}
	want(t, got, "→B:第2话（优先）", "B:第3话（优先）", "→A:第4话", "A:第5话", "完")
}

// Going back and forward again over a preferred version is as certain as the first time.
func TestPlanPreferredVersionReplay(t *testing.T) {
	w := newWorld(t, 1, source(1, "甲", numbered("第%d话", 1, 3)...), source(2, "乙", numbered("第%d话", 1, 3)...))
	prefer := w.preferring("B:第2话")
	p := w.start("A:第1话")
	for _, name := range []string{"A:第1话", "B:第2话"} {
		p = p.Enter(w.u, PlanNextPreferring(w.u, p, w.ref(name), prefer).Step)
	}
	for _, name := range []string{"A:第1话", "B:第2话"} {
		if n := PlanNextPreferring(w.u, p, w.ref(name), prefer); n.Kind != GoNotice || !n.SameRow {
			t.Errorf("replay from %s: %s, same row %v", name, w.show(n), n.SameRow)
		}
	}
}

// When the stable source lacks the row, a preferred version settles a choice that would otherwise be asked.
func TestPlanPreferredVersionFillsGap(t *testing.T) {
	gap := append(numbered("第%d话", 1, 2), "第4话")
	w := newWorld(t, 1, source(1, "甲", gap...), source(2, "乙", gap...), source(3, "丙", numbered("第%d话", 1, 4)...), source(4, "丁", numbered("第%d话", 1, 4)...))
	p := w.start("B:第2话")
	at := w.ref("B:第2话")
	if n := PlanNext(w.u, p, at); n.Kind != Ask {
		t.Fatalf("without a preference: %s", w.show(n))
	}
	n := PlanNextPreferring(w.u, p, at, w.preferring("D:第3话"))
	if w.show(n) != "→D:第3话（补）" || n.SameRow {
		t.Fatalf("%s, same row %v", w.show(n), n.SameRow)
	}
}

// Starting on a preferred version from another source keeps the stable source when walking backward, then replays forward coherently.
func TestPlanPrevAfterStartPreferred(t *testing.T) {
	t.Run("回到稳定来源上一话并连贯顺读", func(t *testing.T) {
		w := newWorld(t, 1,
			source(1, "潮汐", numbered("第%d话", 1, 3)...),
			source(2, "潮汐", numbered("第%d话", 2, 3)...))
		if len(w.u.Sequences) != 1 {
			t.Fatalf("Got %d sequences, want 1", len(w.u.Sequences))
		}
		p := StartPreferred(w.u, w.ref("B:第2话"), 1)

		prev, ok := PlanPrev(w.u, p, w.ref("B:第2话"))
		if !ok || prev.Ref != w.ref("A:第1话") {
			t.Fatalf("PlanPrev from B:第2话 = %v (%v), want A:第1话", prev, ok)
		}
		p = p.Enter(w.u, prev)
		if p.Stable() != 1 {
			t.Fatalf("Stable source after prepending = %d, want 1", p.Stable())
		}
		if _, ok := PlanPrev(w.u, p, w.ref("A:第1话")); ok {
			t.Error("There is a previous step before A:第1话")
		}
		if n := PlanNext(w.u, p, w.ref("A:第1话")); w.show(n) != "→B:第2话（优先）" || !n.SameRow {
			t.Errorf("Replay forward from A:第1话 = %s (same row %v), want →B:第2话（优先）", w.show(n), n.SameRow)
		}
		if n := PlanNext(w.u, p, w.ref("B:第2话")); w.show(n) != "→A:第3话" || !n.SameRow {
			t.Errorf("Advance forward from B:第2话 = %s (same row %v), want →A:第3话", w.show(n), n.SameRow)
		}
	})

	t.Run("稳定来源紧邻前一行缺话时继续向前找", func(t *testing.T) {
		w := newWorld(t, 1,
			source(1, "潮汐", "第1话", "第2话", "第4话", "第5话"),
			source(2, "潮汐", "第2话", "第3话", "第4话", "第5话"))
		if len(w.u.Sequences) != 1 {
			t.Fatalf("Got %d sequences, want 1", len(w.u.Sequences))
		}
		p := StartPreferred(w.u, w.ref("B:第4话"), 1)

		prev, ok := PlanPrev(w.u, p, w.ref("B:第4话"))
		if !ok || prev.Ref != w.ref("A:第2话") {
			t.Fatalf("PlanPrev from B:第4话 = %v (%v), want A:第2话", prev, ok)
		}
		p = p.Enter(w.u, prev)
		prev, ok = PlanPrev(w.u, p, w.ref("A:第2话"))
		if !ok || prev.Ref != w.ref("A:第1话") {
			t.Fatalf("PlanPrev from A:第2话 = %v (%v), want A:第1话", prev, ok)
		}
		p = p.Enter(w.u, prev)
		if p.Stable() != 1 {
			t.Fatalf("Stable source after prepending twice = %d, want 1", p.Stable())
		}
		if _, ok := PlanPrev(w.u, p, w.ref("A:第1话")); ok {
			t.Error("There is a previous step before A:第1话")
		}
	})

	t.Run("稳定来源无更早话次返回 false", func(t *testing.T) {
		w := newWorld(t, 1,
			source(1, "潮汐", "第2话", "第3话"),
			source(2, "潮汐", "第1话", "第2话", "第3话"))
		if len(w.u.Sequences) != 1 {
			t.Fatalf("Got %d sequences, want 1", len(w.u.Sequences))
		}
		p := StartPreferred(w.u, w.ref("B:第2话"), 1)

		if prev, ok := PlanPrev(w.u, p, w.ref("B:第2话")); ok {
			t.Fatalf("PlanPrev from B:第2话 = %v, want false", prev)
		}
	})
}
