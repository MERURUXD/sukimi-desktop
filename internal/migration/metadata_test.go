package migration

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
)

func TestMetadataKeys(t *testing.T) {
	want := []string{
		"sukimi.later.11", "sukimi.favorite.11", "sukimi.tags.11", "sukimi.nsfw.m.11",
		"sukimi.later.22", "sukimi.favorite.22", "sukimi.tags.22", "sukimi.nsfw.m.22",
	}
	got := MetadataKeys(11, 22)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("metadata keys: got %v, want %v", got, want)
	}
}

func TestPlanMetadata(t *testing.T) {
	for _, tt := range []struct {
		name  string
		metas map[string]string
		opts  MetadataOptions
		want  MetadataPlan
	}{
		{
			name: "保留目标标记，旧放行不清除目标的敏感标记，迁移后清理旧清单",
			metas: map[string]string{
				"sukimi.nsfw.m.11": "0", "sukimi.nsfw.m.22": "1", "sukimi.nsfw.c.11": "1",
				"sukimi.later.11": "00123", "sukimi.favorite.11": "111", "sukimi.favorite.22": "222",
			},
			opts: MetadataOptions{Later: true, Favorite: true},
			want: MetadataPlan{
				Set:    map[string]string{"sukimi.later.22": "00123"},
				Remove: []string{"sukimi.later.11", "sukimi.favorite.11"},
			},
		},
		{
			name:  "目标没有标记时，入库前复制手动放行",
			metas: map[string]string{"sukimi.nsfw.m.11": "0"},
			want:  MetadataPlan{BeforeLibrary: map[string]string{"sukimi.nsfw.m.22": "0"}},
		},
		{
			name:  "旧作品敏感时覆盖目标的放行",
			metas: map[string]string{"sukimi.nsfw.m.11": "1", "sukimi.nsfw.m.22": "0"},
			want:  MetadataPlan{BeforeLibrary: map[string]string{"sukimi.nsfw.m.22": "1"}},
		},
		{
			name: "保留旧漫画时不清理旧键，标签与手动标记不受清单开关影响",
			metas: map[string]string{
				"sukimi.nsfw.m.11": "1", "sukimi.favorite.11": "123", "sukimi.later.11": "456",
				"sukimi.tags.11": `{"hide":["旧隐藏"]}`,
			},
			opts: MetadataOptions{Favorite: true, KeepOld: true},
			want: MetadataPlan{
				BeforeLibrary: map[string]string{"sukimi.nsfw.m.22": "1"},
				Set: map[string]string{
					"sukimi.favorite.22": "123", "sukimi.tags.22": `{"add":[],"hide":["旧隐藏"]}`,
				},
			},
		},
		{
			name: "单部迁移不搬迁或清理图源偏好",
			metas: map[string]string{
				"sukimi.nsfw.s.11": "1", "sukimi.nsfw.s.22": "0",
			},
		},
		{
			name: "关闭的清单不清理，忽略无效 NSFW 和相似的分类及漫画键",
			metas: map[string]string{
				"sukimi.nsfw.m.11": "true", "sukimi.nsfw.c.11": "1", "sukimi.nsfw.m.111": "1",
				"sukimi.favorite.11": "123",
				"sukimi.later.011":   "789", "sukimi.tags.11.extra": `{"add":["非精确键"]}`,
			},
			opts: MetadataOptions{Later: true},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := maps.Clone(tt.metas)
			got := PlanMetadata(11, 22, tt.metas, tt.opts)
			assertMetadataPlan(t, got, tt.want)
			if !maps.Equal(tt.metas, original) {
				t.Fatal("Planning mutated the input metadata")
			}
		})
	}
}

func TestPlanMetadataMergesTags(t *testing.T) {
	metas := map[string]string{
		"sukimi.tags.11": `{"add":["  romance  ","旧\t\n 标签","",42," AbCdEfGhIjKlMnOpQrStUvWxYz123456789 ","😀😀😀😀😀😀😀😀😀😀😀😀😀😀😀😀"],"hide":["spoiler","旧隐藏"]}`,
		"sukimi.tags.22": `{"add":[" Romance ","ROMANCE","目标\u00a0标签","Spoiler"],"hide":[" Spoiler ","目标隐藏"]}`,
	}
	got := PlanMetadata(11, 22, metas, MetadataOptions{})
	var edit struct{ Add, Hide []string }
	if err := json.Unmarshal([]byte(got.Set["sukimi.tags.22"]), &edit); err != nil {
		t.Fatalf("Invalid destination tag JSON: %v", err)
	}
	wantAdd := []string{"Romance", "目标 标签", "Spoiler", "旧 标签", "AbCdEfGhIjKlMnOpQrStUvWxYz1234", "😀😀😀😀😀😀😀😀😀😀😀😀😀😀😀"}
	wantHide := []string{"Spoiler", "目标隐藏", "旧隐藏"}
	if !slices.Equal(edit.Add, wantAdd) || !slices.Equal(edit.Hide, wantHide) {
		t.Fatalf("merged tags: got %+v, want add=%v and hide=%v", edit, wantAdd, wantHide)
	}
	if len(got.Set) != 1 || !slices.Equal(got.Remove, []string{"sukimi.tags.11"}) || len(got.Warnings) != 0 {
		t.Fatalf("Unexpected tag migration plan: %+v", got)
	}
}

func TestPlanMetadataPreservesDamagedTags(t *testing.T) {
	const valid = `{"add":["标签"],"hide":[]}`
	for _, tt := range []struct {
		name, old, target string
		warnings          int
	}{
		{"旧标签 JSON 截断", `{"add":[`, valid, 1},
		{"目标标签 JSON 截断", valid, `{"hide":[`, 1},
		{"旧标签为空字符串也算已存在且损坏", "", valid, 1},
		{"两边标签结构都损坏", `[]`, `{"hide":"标签"}`, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			metas := map[string]string{
				"sukimi.tags.11": tt.old, "sukimi.tags.22": tt.target,
				"sukimi.later.11": "123", "sukimi.nsfw.m.11": "1",
			}
			got := PlanMetadata(11, 22, metas, MetadataOptions{Later: true})
			if len(got.Warnings) != tt.warnings {
				t.Fatalf("Warnings: got %v, want %d entries", got.Warnings, tt.warnings)
			}
			assertMetadataPlan(t, got, MetadataPlan{
				BeforeLibrary: map[string]string{"sukimi.nsfw.m.22": "1"},
				Set:           map[string]string{"sukimi.later.22": "123"},
				Remove:        []string{"sukimi.later.11"},
				Warnings:      got.Warnings,
			})
		})
	}
}

func TestMetadataInvalidScope(t *testing.T) {
	for _, ids := range [][2]int{{0, 22}, {11, -1}, {11, 11}} {
		from, to := ids[0], ids[1]
		if keys := MetadataKeys(from, to); len(keys) != 0 {
			t.Errorf("Invalid migration %v returned metadata keys: %v", ids, keys)
		}
		assertMetadataPlan(t, PlanMetadata(from, to, map[string]string{
			"sukimi.later.11": "123", "sukimi.nsfw.m.11": "1", "sukimi.tags.11": `{"add":["标签"]}`,
		}, MetadataOptions{Later: true}), MetadataPlan{})
	}
}

func assertMetadataPlan(t *testing.T, got, want MetadataPlan) {
	t.Helper()
	if !maps.Equal(got.BeforeLibrary, want.BeforeLibrary) || !maps.Equal(got.Set, want.Set) ||
		!slices.Equal(got.Remove, want.Remove) || !slices.Equal(got.Warnings, want.Warnings) {
		t.Fatalf("metadata migration plan: got %+v, want %+v", got, want)
	}
}
