package app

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
			t.Errorf("Legacy setting %q resolved to material %v with unexpected ambient reflection or tuning", tc.saved, glassStyleNow)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != raw {
			t.Fatal("Loading should not rewrite the config")
		}
		if err := cfg.save(); err != nil {
			t.Fatal(err)
		}
		again := loadConfig(dir)
		if again.GlassStyle != tc.canonical || again.glassStyle() != tc.want || again.glassReflect() || again.GlassLight == nil || again.GlassLight.Blur != 19 || again.GlassDark == nil || again.GlassDark.Blur != 17 {
			t.Errorf("Legacy setting %q was saved again as %q with the wrong material or compatibility fields", tc.saved, again.GlassStyle)
		}
	}
}

func TestGlassStyleOptions(t *testing.T) {
	for _, tag := range []string{"zh-Hans", "en"} {
		m := locales.In(tag)
		opts := glassStyleOptions(m)
		names := []string{m.SettingsGlassStyleLiquid(), m.SettingsGlassStyleFrost(), m.SettingsGlassStyleSolid()}
		if len(opts) != 3 || len(glassStyles) != 3 || len(labMatLabels(m)) != 3 {
			t.Fatal("Appearance and the lab should offer only three glass materials")
		}
		for i, key := range []string{"regular", "frost", "solid"} {
			if opts[i].value != key || opts[i].label != names[i] || int((&config{GlassStyle: key}).glassStyle()) != i {
				t.Errorf("%s material option %d does not match %v", tag, i, opts[i])
			}
		}
	}
}
