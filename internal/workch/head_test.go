package workch

import "testing"

func TestHead(t *testing.T) {
	cases := []struct {
		title, name string
		want        Heading
	}{
		{"", "第12话 潮汐", Heading{Regular, 12 * whole, 0, "潮汐"}},
		{"", "第029話", Heading{Regular, 29 * whole, 0, ""}},
		{"", "Chapter 29", Heading{Regular, 29 * whole, 0, ""}},
		{"", "Ch.10 - The End", Heading{Regular, 10 * whole, 0, "The End"}},
		{"", "Ｃｈａｐｔｅｒ　１２：Ｔｉｔｌｅ", Heading{Regular, 12 * whole, 0, "Ｔｉｔｌｅ"}},
		{"", "28.5 小插曲", Heading{Decimal, 28500, 0, "小插曲"}},
		{"", "第27话（上）告别", Heading{Part, 27 * whole, 1, "告别"}},
		{"", "第27话 下 告别", Heading{Part, 27 * whole, loneLast, "告别"}},
		{"", "第10-2话", Heading{Part, 10 * whole, 2, ""}},
		{"", "番外 夏日祭", Heading{Special, 0, 0, "夏日祭"}},
		{"", "第10话 番外", Heading{Special, 0, 0, "第10话"}},
		{"", "序章 起点", Heading{Prologue, 0, 0, "起点"}},
		{"", "第3卷", Heading{Volume, 3 * whole, 0, ""}},
		{"", "第3卷 第10话 标题", Heading{Regular, 10 * whole, 0, "第3卷 标题"}},
		{"星海", "星海 第3话 再会", Heading{Regular, 3 * whole, 0, "再会"}},
		{"", "【第10话】标题", Heading{Regular, 10 * whole, 0, "标题"}},
		{"", "单行本附录 · 角色设定集", Heading{Special, 0, 0, "单行本 · 角色设定集"}},
		{"", "公式书 · 角色设定集", Heading{Unknown, 0, 0, "公式书 · 角色设定集"}},
		{"", "最终话", Heading{Unknown, 0, 0, "最终话"}},
	}
	for _, c := range cases {
		if got := Head(c.title, c.name); got != c.want {
			t.Errorf("Head(%q, %q) = %+v, want %+v", c.title, c.name, got, c.want)
		}
	}
}

// Head and unification agree on chapter numbers so the number column cannot diverge from the matching logic.
func TestHeadAgreesWithParse(t *testing.T) {
	for _, name := range []string{"第12话 潮汐", "Vol.2 Ch.3", "10.5", "第4话(上)", "番外", "第3卷", "Chapter 7 Part 2: x"} {
		l := parse("", name)
		h := Head("", name)
		if h.Kind != l.kind || h.Num != l.num {
			t.Errorf("%q：Head %+v，parse %+v", name, h, l)
		}
	}
}

// Parse the full sequence: "下" follows the named parts of its chapter and still means final part when it appears alone.
func TestHeadsResolveLastPart(t *testing.T) {
	check := func(s Source, want []int8) {
		t.Helper()
		for i, h := range Heads(s) {
			if h.Part != want[i] {
				t.Errorf("%q part number = %d, want %d", s.Chapters[i].Name, h.Part, want[i])
			}
		}
	}
	check(source(1, "灯塔之歌", "第9话", "第10话上", "第10话下", "第11话 下", "第12话 上", "第12话 中", "第12话 下"),
		[]int8{0, 1, 2, loneLast, 1, 2, 3})
	// Only Season 1's explicit parts determine its Chapter 10 "下"; Season 2 splitting Chapter 10 into three parts cannot make it part 3.
	check(source(1, "灯塔之歌", "第1季 第9话", "第1季 第10话 上", "第1季 第10话 下",
		"第2季 第9话", "第2季 第10话 上", "第2季 第10话 中", "第2季 第10话 下"),
		[]int8{0, 1, 2, 0, 1, 2, 3})
}
