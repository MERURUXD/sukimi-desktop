package migration

import (
	"math"
	"slices"
	"testing"
)

func TestPlanChapters(t *testing.T) {
	tests := []struct {
		name     string
		from, to []Chapter
		want     Plan
	}{
		{
			name: "三位小数精确匹配，重复话数合并状态，目标已有状态不重写",
			from: []Chapter{
				{Number: 2.1231, Read: true}, {Number: 2.1234, Bookmarked: true}, {Number: 2.1232},
				{Number: 3},
			},
			to: []Chapter{
				{ID: 20, Number: 2.12349}, {ID: 21, Number: 2.123, Read: true},
				{ID: 22, Number: 2.123, Bookmarked: true}, {ID: 23, Number: 2.123, Read: true, Bookmarked: true},
				{ID: 24, Number: 3, Read: true, Bookmarked: true}, {ID: 25, Number: 2.12351},
			},
			want: Plan{Read: []int{20, 22}, Bookmarked: []int{20, 21}, Matched: 5},
		},
		{
			name: "只用前后相邻的已读话推断，距离十话可补，精确未读与末尾保留",
			from: []Chapter{
				{Number: 31.002, Read: true}, {Number: 1.001, Read: true, Bookmarked: true},
				{Number: 12}, {Number: 21.001, Read: true}, {Number: 11.001, Read: true},
			},
			to: []Chapter{
				{ID: 40, Number: 0}, {ID: 41, Number: 6}, {ID: 42, Number: 12},
				{ID: 43, Number: 11.5}, {ID: 44, Number: 17}, {ID: 45, Number: 26}, {ID: 46, Number: 32},
			},
			want: Plan{Read: []int{40, 41}, Matched: 1},
		},
		{
			name: "零话可匹配，无效话数不参与匹配或推断",
			from: []Chapter{
				{Number: -0.0001, Read: true}, {Number: math.NaN(), Read: true},
				{Number: math.Inf(1), Read: true}, {Number: math.Inf(-1), Read: true},
				{Number: 0, Bookmarked: true}, {Number: 1, Read: true},
			},
			to: []Chapter{
				{ID: 50, Number: 0}, {ID: 51, Number: -0.0001}, {ID: 52, Number: math.NaN()},
				{ID: 53, Number: math.Inf(1)}, {ID: 54, Number: math.Inf(-1)}, {ID: 55, Number: 2},
			},
			want: Plan{Bookmarked: []int{50}, Matched: 1},
		},
		{
			name: "旧首话未读时不补更早的章节",
			from: []Chapter{{Number: 2, Bookmarked: true}, {Number: 3, Read: true}},
			to:   []Chapter{{ID: 60, Number: 1}},
		},
		{
			name: "极大有限话数不会因为缩放而合并",
			from: []Chapter{{Number: math.MaxFloat64, Read: true, Bookmarked: true}},
			to:   []Chapter{{ID: 70, Number: math.MaxFloat64 / 2}, {ID: 71, Number: math.MaxFloat64}},
			want: Plan{Read: []int{70, 71}, Bookmarked: []int{71}, Matched: 1},
		},
		{
			name: "没有旧章节时不推断",
			to:   []Chapter{{ID: 80, Number: 1}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := PlanChapters(tt.from, tt.to)
			if !slices.Equal(got.Read, tt.want.Read) || !slices.Equal(got.Bookmarked, tt.want.Bookmarked) || got.Matched != tt.want.Matched {
				t.Fatalf("migration plan: got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestUnmatched(t *testing.T) {
	from := []Chapter{
		{Number: 2.1231, Read: true}, // Normalizes to 2.123, just like 2.12349.
		{Number: 3, Bookmarked: true},
		{Number: 4},              // An unmatched chapter with neither a read flag nor a bookmark does not count.
		{Number: -1, Read: true}, // A read chapter without a number is always unmatched.
		{Number: 5, Read: true},
	}
	to := []Chapter{{Number: 2.12349}, {Number: 3}, {Number: math.NaN()}}
	if got := Unmatched(from, to); got != 2 {
		t.Fatalf("Unmatched = %d, want 2", got)
	}
}
