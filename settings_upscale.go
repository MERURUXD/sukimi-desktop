package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// upscaleSupported 为假时整节不显示：没有推理实现，插件下了也用不上。
var upscaleSupported = upscale.Supported

func (a *app) upscaleSettings() {
	c := ui.Current()
	if !upscaleSupported {
		return
	}
	m := locales.In(c.Locale())
	if !a.upscalePluginAvailable() {
		settingsSection(m.SettingsUpscaleSection(), "", func() { settingsNote(m.SettingsUpscaleNoDirectory()) })
		return
	}
	settingsSection(m.SettingsUpscaleSection(), m.SettingsUpscaleExplanation(), func() { a.upscaleRows(m) })
}

func (a *app) upscaleRows(m locales.Messages) {
	installed := a.upscaleInstalled()

	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, spec := range a.upscaleManager().Engines() {
		spec := spec
		title, roleHint := upscaleEngineLabel(m, spec.ID)
		job := a.upscale.installing[spec.ID]
		isInstalled := installed[spec.ID]
		requiresMissing := spec.RequiresEngine != "" && !installed[spec.RequiresEngine]
		hint := roleHint
		if job != nil {
			pct := 0
			if job.total > 0 {
				pct = min(100, max(0, int(job.done*100/job.total)))
			}
			hint = m.SettingsUpscaleDownloading(pct)
		} else if isInstalled {
			if requiresMissing {
				hint = m.SettingsUpscaleRequiresBase()
			} else {
				hint = m.SettingsUpscaleInstalled(spec.Version, sizeText(m, a.upscale.sizes[spec.ID]))
			}
		}
		settingRow(title, hint, func() {
			ui.Row().Key("upscale-engine-"+string(spec.ID)).Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				switch {
				case job != nil:
					spinner().Size(16, 16)
					// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
					softButton(m.SettingsUpscaleCancel()).OnClick(func() {
						a.cancelEngineInstall(spec.ID)
					})
				case isInstalled:
					// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
					softButton(m.SettingsUpscaleUninstall()).OnClick(func() {
						a.uninstallEngine(spec.ID)
					})
				default:
					// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
					softButton(m.SettingsUpscaleInstall(sizeText(m, spec.ArchiveBytes))).
						Disabled(requiresMissing).
						OnClick(func() {
							a.startEngineInstall(spec.ID)
						})
				}
			})
		})
		if msg := a.upscale.err[spec.ID]; msg != "" {
			settingsProblem(msg, nil)
		}
	}

	hasAI := upscale.HasInstalled(installed)
	cf := a.cfg
	if hasAI {
		activeModel := cf.upscaleModel()
		if !upscale.ModelAvailable(activeModel, installed) {
			activeModel = upscale.ModelWaifu2xV3Art
		}
		a.settingPick("settings-upscale-model", m.SettingsUpscaleModel(), m.SettingsUpscaleModelHint(),
			pairs(upscaleModelOptions(m, installed)), string(activeModel), false, a.setUpscaleModel)
	}

	if a.upscaleCache() != nil {
		if !a.upscale.cacheKnown {
			a.refreshUpscaleCacheUsage()
		}
		if hasAI || a.upscale.cacheBytes > 0 {
			limitMB := cf.UpscaleCacheLimitMB
			if limitMB <= 0 {
				limitMB = upscaleCacheLimitDefaultMB
			}
			a.settingText("upscale-cache-limit", m.SettingsUpscaleCacheLimit(), m.SettingsUpscaleCacheLimitHint(), strconv.Itoa(limitMB),
				textOpts{number: true, unit: "MB"}, func(v string) error {
					n, err := strconv.Atoi(v)
					if err != nil || n < 1 {
						return localizedSettingError(m.SettingsUpscaleCacheLimitError())
					}
					a.cfg.UpscaleCacheLimitMB = n
					a.saveConfig()
					if root := a.upscaleCacheRoot(); root != "" {
						upscale.Trim(root, a.cfg.upscaleCacheLimit())
						a.refreshUpscaleCacheUsage()
					}
					return nil
				})
			settingRow(m.SettingsUpscaleCacheUsage(), sizeText(m, a.upscale.cacheBytes), func() {
				// TODO(mygo 1.0): softButton no longer takes a context: give the key to the element it makes with .Key
				softButton(m.SettingsUpscaleClearCache()).
					Disabled(a.upscale.cacheBytes == 0).
					OnClick(a.clearUpscaleCache)
			})
		}
	}
}

func (a *app) upscalePluginAvailable() bool {
	return a.upscalePluginRoot() != "" || (a.upscale.manager != nil && !a.upscale.autoManager)
}

func upscaleEngineLabel(m locales.Messages, id upscale.EngineID) (name, hint string) {
	switch id {
	case upscale.EngineDirectML:
		return m.SettingsUpscaleEngineDirectML(), m.SettingsUpscaleEngineDirectMLHint()
	case upscale.EngineAnimeSharpV4:
		return m.SettingsUpscaleEngineAnimeSharpV4(), m.SettingsUpscaleEngineAnimeSharpV4Hint()
	default:
		return string(id), ""
	}
}

func upscaleModelLabel(m locales.Messages, id upscale.ModelID) string {
	switch id {
	case upscale.ModelIJaNaiV3SPAN:
		return m.SettingsUpscaleModelIJaNaiV3SPAN()
	case upscale.ModelWaifu2xV3Art:
		return m.SettingsUpscaleModelWaifu2xV3Art()
	case upscale.ModelAnimeSharpV4:
		return m.SettingsUpscaleModelAnimeSharpV4()
	default:
		return string(id)
	}
}

func upscaleModelPickerLabel(m locales.Messages, id upscale.ModelID) string {
	if id == upscale.ModelWaifu2xV3Art {
		return m.SettingsUpscaleModelWaifu2xV3ArtDefault()
	}
	return upscaleModelLabel(m, id)
}

func upscaleModelOptions(m locales.Messages, installed map[upscale.EngineID]bool) []option {
	var opts []option
	for _, spec := range upscale.Models() {
		if upscale.ModelAvailable(spec.ID, installed) {
			opts = append(opts, option{value: string(spec.ID), label: upscaleModelPickerLabel(m, spec.ID)})
		}
	}
	return opts
}

func (a *app) readerUpscaleStatus(m locales.Messages) string {
	r := a.reader
	if r == nil || len(r.pages) == 0 {
		return ""
	}
	installed := a.upscaleInstalled()
	if !upscale.HasInstalled(installed) {
		return m.ReaderUpscaleStatusNoEngine()
	}
	sp := r.spread()
	if len(sp) == 0 {
		sp = []int{r.index}
	}
	for _, idx := range sp {
		if p := r.pages[idx]; p.upscaleErr != nil {
			return m.ReaderUpscaleStatusError(p.upscaleErr(m))
		}
	}
	for _, idx := range sp {
		if p := r.pages[idx]; p.upscalePending {
			return m.ReaderUpscaleStatusProcessing()
		}
	}
	for _, idx := range sp {
		p := r.pages[idx]
		if p.upscaleDone && p.upscaleDecision.Kind == upscale.DecisionAI && p.upscaled != nil {
			return m.ReaderUpscaleStatusDone(upscaleModelLabel(m, p.upscaleDecision.Model))
		}
	}
	for _, idx := range sp {
		p := r.pages[idx]
		if p.upscaleDone && p.upscaleDecision.Kind == upscale.DecisionShader {
			switch p.upscaleDecision.Reason {
			case upscale.ReasonHighRes:
				return m.ReaderUpscaleStatusHighRes()
			case upscale.ReasonTooLarge:
				return m.ReaderUpscaleStatusTooLarge()
			case upscale.ReasonNoEngine:
				return m.ReaderUpscaleStatusNoEngine()
			default:
				return m.ReaderUpscaleStatusShaderFallback()
			}
		}
	}
	return ""
}
