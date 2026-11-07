package migration

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
)

func TestMetadataKeys(t *testing.T) {
	want := []string{
		"sukimi.later.0.11", "sukimi.favorite.0.11", "sukimi.tags.0.11", "sukimi.nsfw.0.m.11",
		"sukimi.later.0.22", "sukimi.favorite.0.22", "sukimi.tags.0.22", "sukimi.nsfw.0.m.22",
	}
	got := MetadataKeys(0, 11, 22)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("元数据键 = %v，预期 %v", got, want)
	}
}

func TestPlanMetadata(t *testing.T) {
	for _, tt := range []struct {
		name  string
		user  int
		metas map[string]string
		opts  MetadataOptions
		want  MetadataPlan
	}{
		{
			name: "匿名账号保留目标标记，入库前复制手动放行，迁移后清理旧清单",
			metas: map[string]string{
				"sukimi.nsfw.0.m.11": "0", "sukimi.nsfw.0.m.22": "1", "sukimi.nsfw.0.c.11": "1",
				"sukimi.later.0.11": "00123", "sukimi.favorite.0.11": "111", "sukimi.favorite.0.22": "222",
				"sukimi.later.8.11": "333", "sukimi.tags.8.11": `{"add":["别的账号"]}`,
			},
			opts: MetadataOptions{Later: true, Favorite: true},
			want: MetadataPlan{
				BeforeLibrary: map[string]string{"sukimi.nsfw.0.m.22": "0"},
				Set:           map[string]string{"sukimi.later.0.22": "00123"},
				Remove:        []string{"sukimi.later.0.11", "sukimi.favorite.0.11"},
			},
		},
		{
			name: "保留旧漫画时不清理旧键，标签与手动标记不受清单开关影响",
			user: 7,
			metas: map[string]string{
				"sukimi.nsfw.7.m.11": "1", "sukimi.favorite.7.11": "123", "sukimi.later.7.11": "456",
				"sukimi.tags.7.11": `{"hide":["旧隐藏"]}`,
			},
			opts: MetadataOptions{Favorite: true, KeepOld: true},
			want: MetadataPlan{
				BeforeLibrary: map[string]string{"sukimi.nsfw.7.m.22": "1"},
				Set: map[string]string{
					"sukimi.favorite.7.22": "123", "sukimi.tags.7.22": `{"add":[],"hide":["旧隐藏"]}`,
				},
			},
		},
		{
			name: "关闭的清单不清理，忽略无效 NSFW 和相似的账号、分类及漫画键",
			user: 7,
			metas: map[string]string{
				"sukimi.nsfw.7.m.11": "true", "sukimi.nsfw.7.c.11": "1", "sukimi.nsfw.7.m.111": "1",
				"sukimi.nsfw.70.m.11": "1", "sukimi.favorite.7.11": "123", "sukimi.later.70.11": "456",
				"sukimi.later.7.011": "789", "sukimi.tags.7.11.extra": `{"add":["非精确键"]}`,
			},
			opts: MetadataOptions{Later: true},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := maps.Clone(tt.metas)
			got := PlanMetadata(tt.user, 11, 22, tt.metas, tt.opts)
			assertMetadataPlan(t, got, tt.want)
			if !maps.Equal(tt.metas, original) {
				t.Fatal("规划改动了输入元数据")
			}
		})
	}
}

func TestPlanMetadataMergesTags(t *testing.T) {
	metas := map[string]string{
		"sukimi.tags.7.11": `{"add":["  romance  ","旧\t\n 标签","",42," AbCdEfGhIjKlMnOpQrStUvWxYz123456789 ","😀😀😀😀😀😀😀😀😀😀😀😀😀😀😀😀"],"hide":["spoiler","旧隐藏"]}`,
		"sukimi.tags.7.22": `{"add":[" Romance ","ROMANCE","目标\u00a0标签","Spoiler"],"hide":[" Spoiler ","目标隐藏"]}`,
	}
	got := PlanMetadata(7, 11, 22, metas, MetadataOptions{})
	var edit struct{ Add, Hide []string }
	if err := json.Unmarshal([]byte(got.Set["sukimi.tags.7.22"]), &edit); err != nil {
		t.Fatalf("目标标签 JSON 无效：%v", err)
	}
	wantAdd := []string{"Romance", "目标 标签", "Spoiler", "旧 标签", "AbCdEfGhIjKlMnOpQrStUvWxYz1234", "😀😀😀😀😀😀😀😀😀😀😀😀😀😀😀"}
	wantHide := []string{"Spoiler", "目标隐藏", "旧隐藏"}
	if !slices.Equal(edit.Add, wantAdd) || !slices.Equal(edit.Hide, wantHide) {
		t.Fatalf("合并标签 = %+v，预期 add=%v，hide=%v", edit, wantAdd, wantHide)
	}
	if len(got.Set) != 1 || !slices.Equal(got.Remove, []string{"sukimi.tags.7.11"}) || len(got.Warnings) != 0 {
		t.Fatalf("标签迁移计划不符合预期：%+v", got)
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
				"sukimi.tags.7.11": tt.old, "sukimi.tags.7.22": tt.target,
				"sukimi.later.7.11": "123", "sukimi.nsfw.7.m.11": "1",
			}
			got := PlanMetadata(7, 11, 22, metas, MetadataOptions{Later: true})
			if len(got.Warnings) != tt.warnings {
				t.Fatalf("警告 = %v，预期 %d 条", got.Warnings, tt.warnings)
			}
			assertMetadataPlan(t, got, MetadataPlan{
				BeforeLibrary: map[string]string{"sukimi.nsfw.7.m.22": "1"},
				Set:           map[string]string{"sukimi.later.7.22": "123"},
				Remove:        []string{"sukimi.later.7.11"},
				Warnings:      got.Warnings,
			})
		})
	}
}

func TestMetadataInvalidScope(t *testing.T) {
	for _, ids := range [][3]int{{-1, 11, 22}, {7, 0, 22}, {7, 11, -1}, {7, 11, 11}} {
		user, from, to := ids[0], ids[1], ids[2]
		if keys := MetadataKeys(user, from, to); len(keys) != 0 {
			t.Errorf("无效迁移 %v 返回了元数据键：%v", ids, keys)
		}
		assertMetadataPlan(t, PlanMetadata(user, from, to, map[string]string{
			"sukimi.later.7.11": "123", "sukimi.nsfw.7.m.11": "1", "sukimi.tags.7.11": `{"add":["标签"]}`,
		}, MetadataOptions{Later: true}), MetadataPlan{})
	}
}

func assertMetadataPlan(t *testing.T, got, want MetadataPlan) {
	t.Helper()
	if !maps.Equal(got.BeforeLibrary, want.BeforeLibrary) || !maps.Equal(got.Set, want.Set) ||
		!slices.Equal(got.Remove, want.Remove) || !slices.Equal(got.Warnings, want.Warnings) {
		t.Fatalf("元数据迁移计划 = %+v，预期 %+v", got, want)
	}
}
