package home

import (
	"reflect"
	"testing"
)

func TestLayoutEdits(t *testing.T) {
	ids := []string{"a", "b", "c", "d"}
	cases := []struct {
		name string
		got  Layout
		want Layout
	}{
		{"往后挪", Move(Layout{}, Layout{Order: ids}, "a", 1), Layout{Order: []string{"b", "a", "c", "d"}}},
		{"往前挪", Move(Layout{}, Layout{Order: ids}, "c", -1), Layout{Order: []string{"a", "c", "b", "d"}}},
		{"头一个不能往前", Move(Layout{}, Layout{Order: ids}, "a", -1), Layout{Order: []string{"a", "b", "c", "d"}}},
		{"最后一个不能往后", Move(Layout{}, Layout{Order: ids}, "d", 1), Layout{Order: []string{"a", "b", "c", "d"}}},
		// 只设了藏起、没存过顺序的：藏着的 b 不占位，a 和 c 对调，存回去 b 排到最后
		{"跳过藏着的", Move(Layout{Hidden: []string{"b"}}, Layout{Order: ids}, "a", 1),
			Layout{Order: []string{"c", "a", "d", "b"}, Hidden: []string{"b"}}},
		{"藏着的不动", Move(Layout{Hidden: []string{"b"}}, Layout{Order: ids}, "b", 1),
			Layout{Order: []string{"a", "c", "d", "b"}, Hidden: []string{"b"}}},
		{"藏起排到最后", Hide(Layout{Hidden: []string{"d"}}, Layout{Order: ids}, "a"),
			Layout{Order: []string{"b", "c", "d", "a"}, Hidden: []string{"d", "a"}}},
		{"不认识的不藏", Hide(Layout{}, Layout{Order: ids}, "x"), Layout{Order: []string{"a", "b", "c", "d"}}},
		{"加回接在没藏的最后", Restore(Layout{Hidden: []string{"a", "c"}}, Layout{Order: ids}, "a"),
			Layout{Order: []string{"b", "d", "a", "c"}, Hidden: []string{"c"}}},
		{"没藏的不用加回", Restore(Layout{Order: []string{"b", "a", "c", "d"}}, Layout{Order: ids}, "a"),
			Layout{Order: []string{"b", "a", "c", "d"}}},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s：%+v，想要 %+v", c.name, c.got, c.want)
		}
	}
}
