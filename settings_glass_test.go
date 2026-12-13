package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

func TestGlassStyleMigration(t *testing.T) {
	t.Cleanup(func() { applyGlassConfig(&config{}) })
	for _, tc := range []struct {
		saved, canonical string
		want             glassStyle
	}{
		{"", "", glassRegular}, {"liquid", "regular", glassRegular}, {"mygo", "regular", glassRegular},
		{"regular", "regular", glassRegular}, {"frost", "frost", glassFrost}, {"solid", "solid", glassSolid}, {"future", "future", glassRegular},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "config.json")
		raw := `{"glassStyle":"` + tc.saved + `","glassReflect":"off","glassLight":{"blur":19},"glassDark":{"blur":17}}`
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		cfg := loadConfig(dir)
		applyGlassConfig(cfg)
		if glassStyleNow != tc.want || glassEnvReflectNow || glassLookFor(false, glassRegular).Blur != glassDefaults(false).Blur || glassLookFor(true, glassRegular).Blur != glassDefaults(true).Blur {
			t.Errorf("旧值 %q 解析到材质 %v，环境反射或调参异常", tc.saved, glassStyleNow)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != raw {
			t.Fatal("加载时不应改写配置")
		}
		if err := cfg.save(); err != nil {
			t.Fatal(err)
		}
		again := loadConfig(dir)
		if again.GlassStyle != tc.canonical || again.glassStyle() != tc.want || again.glassReflect() || again.GlassLight == nil || again.GlassLight.Blur != 19 || again.GlassDark == nil || again.GlassDark.Blur != 17 {
			t.Errorf("旧值 %q 再次保存为 %q，材质或兼容字段不符", tc.saved, again.GlassStyle)
		}
	}
}

func TestGlassStyleOptions(t *testing.T) {
	for _, tag := range []string{"zh-Hans", "en"} {
		m := locales.In(tag)
		opts := glassStyleOptions(m)
		names := []string{m.SettingsGlassStyleLiquid(), m.SettingsGlassStyleFrost(), m.SettingsGlassStyleSolid()}
		if len(opts) != 3 || len(glassStyles) != 3 || len(labMatLabels(m)) != 3 {
			t.Fatal("外观和实验室应只保留三种材质")
		}
		for i, key := range []string{"regular", "frost", "solid"} {
			if opts[i].value != key || opts[i].label != names[i] || int((&config{GlassStyle: key}).glassStyle()) != i {
				t.Errorf("%s 材质选项 %d 不符 %v", tag, i, opts[i])
			}
		}
	}
}
