package workch

import (
	"slices"
	"testing"
)

// 覆盖情况按主序列算：A 有 1–10 话、B 有 1–30 话时 A 缺 20 话、B 齐全。
func TestCoverageMissingAgainstMainSequence(t *testing.T) {
	a := source(1, "潮汐", numbered("第%d话", 1, 10)...)
	b := source(2, "潮汐 重制", numbered("第 %d 话", 1, 30)...)
	u := Unify(1, []Source{a, b}, nil)
	if len(u.Sequences) != 1 {
		t.Fatalf("Chapters should merge into one sequence: %v", renderAll(u, a, b))
	}
	ca, cb := u.CoverageOf(1), u.CoverageOf(2)
	if !ca.In || ca.Units != 30 || ca.Has != 10 || ca.Missing() != 20 || ca.Unsure {
		t.Errorf("Unexpected coverage for A: %+v", ca)
	}
	if !cb.In || cb.Units != 30 || cb.Missing() != 0 || cb.Unsure {
		t.Errorf("Unexpected coverage for B: %+v", cb)
	}
	if c := u.CoverageOf(9); c.In {
		t.Errorf("Unexpected coverage for a source outside the work: %+v", c)
	}
}

// 番外、小数话不是主序列数的单位，不算缺；中间缺的几话照常算。
func TestCoverageCountsUnitsOnly(t *testing.T) {
	a := source(1, "潮汐", concat(numbered("第%d话", 1, 5), []string{"番外 夏日祭", "第5.5话 温泉"})...)
	b := source(2, "潮汐 连载", concat(numbered("第%d话", 1, 3), numbered("第%d话", 6, 8))...)
	u := Unify(1, []Source{a, b}, nil)
	ca, cb := u.CoverageOf(1), u.CoverageOf(2)
	if ca.Units != 8 || ca.Has != 5 || ca.Missing() != 3 {
		t.Errorf("Coverage for A = %+v, want 5 of 8 chapters", ca)
	}
	if cb.Units != 8 || cb.Has != 6 || cb.Missing() != 2 {
		t.Errorf("Coverage for B = %+v, want 6 of 8 chapters", cb)
	}
}

// 冲突区里的话两边都不数，只让 Unsure 为真：界面据此不给「缺几话」。
func TestCoverageUnsureOnConflict(t *testing.T) {
	whole := numbered("第%d话", 1, 6)
	split := concat(numbered("第%d话", 1, 4), []string{"第5话上", "第5话下"}, numbered("第%d话", 6, 6))
	a, b := source(1, "潮汐", whole...), source(2, "潮汐 连载", split...)
	u := Unify(1, []Source{a, b}, nil)
	conflicted := slices.ContainsFunc(u.Sequences[0].Entries, func(e Entry) bool { return e.Conflict != 0 })
	if !conflicted {
		t.Fatalf("Chapter 5 should be in the conflicts section: %v", renderAll(u, a, b))
	}
	for _, manga := range []int{1, 2} {
		c := u.CoverageOf(manga)
		if !c.Unsure || c.Units != 5 || c.Has != 5 {
			t.Errorf("Source %d coverage %+v should not count conflicting chapter 5", manga, c)
		}
	}
}

// 结构不兼容的来源另成一列，不按主序列说它缺几话；单行本主序列数的是卷。
func TestCoverageSeparateSequenceAndVolumes(t *testing.T) {
	a := source(1, "潮汐", numbered("第%d话", 1, 12)...)
	b := source(2, "潮汐 单行本", numbered("第%d卷", 1, 6)...)
	u := Unify(1, []Source{a, b}, nil)
	if len(u.Sequences) != 2 {
		t.Fatalf("The volume-based source should be a separate sequence: %v", renderAll(u, a, b))
	}
	if c := u.CoverageOf(2); c.In {
		t.Errorf("Unexpected coverage for the source outside the main sequence: %+v", c)
	}
	v := Unify(2, []Source{a, b}, nil)
	if c := v.CoverageOf(2); !c.In || c.Scheme != Volumes || c.Units != 6 || c.Missing() != 0 {
		t.Errorf("Unexpected coverage when the collected volumes are preferred: %+v", c)
	}
}
