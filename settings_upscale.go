package main

import (
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

func (a *app) upscaleSettings(c *ui.Context) {
	m := locales.In(c.Locale())
	sectionHead(c, m.SettingsUpscaleSection(), "", nil).Margin(30, 0, 6, 0)
	if !a.upscalePluginAvailable() {
		settingHint(c, m.SettingsUpscaleNoDirectory())
		return
	}
	settingHint(c, m.SettingsUpscaleExplanation())
	installed := a.upscaleInstalled()

	for _, spec := range a.upscaleManager().Engines() {
		spec := spec
		title, roleHint := upscaleEngineLabel(m, spec.ID)
		job := a.upscale.installing[spec.ID]
		isInstalled := installed[spec.ID]
		hint := roleHint
		if job != nil {
			pct := 0
			if job.total > 0 {
				pct = min(100, max(0, int(job.done*100/job.total)))
			}
			hint = m.SettingsUpscaleDownloading(pct)
		} else if isInstalled {
			hint = m.SettingsUpscaleInstalled(spec.Version, sizeText(m, a.upscale.sizes[spec.ID]))
		}
		settingRow(c, title, hint, func() {
			ui.Row(c.Key("upscale-engine-" + string(spec.ID))).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				switch {
				case job != nil:
					ui.Spinner(c).Size(16, 16)
					settingsSoftButton(c, "settings-upscale-cancel-"+string(spec.ID), m.SettingsUpscaleCancel()).OnClick(func() {
						a.cancelEngineInstall(spec.ID)
					})
				case isInstalled:
					settingsSoftButton(c, "settings-upscale-uninstall-"+string(spec.ID), m.SettingsUpscaleUninstall()).OnClick(func() {
						a.uninstallEngine(spec.ID)
					})
				default:
					settingsSoftButton(c, "settings-upscale-install-"+string(spec.ID), m.SettingsUpscaleInstall(sizeText(m, spec.ArchiveBytes))).OnClick(func() {
						a.startEngineInstall(spec.ID)
					})
				}
			})
		})
		if msg := a.upscale.err[spec.ID]; msg != "" {
			problemLine(c, msg, nil)
		}
	}

	hasAI := upscale.HasInstalled(installed)
	cf := a.cfg
	if hasAI {
		bwModel := cf.upscaleModelBW()
		colorModel := cf.upscaleModelColor()
		a.settingPick(c, "settings-upscale-model-bw", m.SettingsUpscaleModelBW(), m.SettingsUpscaleModelBWHint(),
			pairs(upscaleModelOptions(m, installed, bwModel, true)), string(bwModel), false, a.setUpscaleModelBW)
		a.settingPick(c, "settings-upscale-model-color", m.SettingsUpscaleModelColor(), m.SettingsUpscaleModelColorHint(),
			pairs(upscaleModelOptions(m, installed, colorModel, false)), string(colorModel), false, a.setUpscaleModelColor)
		settingRow(c, m.SettingsUpscaleResetModelsTitle(), m.SettingsUpscaleResetModelsHint(), func() {
			settingsSoftButton(c, "settings-upscale-model-reset", m.SettingsUpscaleResetModels()).
				Disabled(cf.UpscaleModelBW == "" && cf.UpscaleModelColor == "").
				OnClick(a.resetUpscaleModels)
		})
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
			a.settingText(c, "upscale-cache-limit", m.SettingsUpscaleCacheLimit(), m.SettingsUpscaleCacheLimitHint(), strconv.Itoa(limitMB),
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
			settingRow(c, m.SettingsUpscaleCacheUsage(), sizeText(m, a.upscale.cacheBytes), func() {
				settingsSoftButton(c, "settings-upscale-cache-clear", m.SettingsUpscaleClearCache()).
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
	case upscale.EngineWaifu2xV3:
		return m.SettingsUpscaleEngineWaifu2xV3(), m.SettingsUpscaleEngineWaifu2xV3Hint()
	case upscale.EngineWaifu2x:
		return m.SettingsUpscaleEngineWaifu2x(), m.SettingsUpscaleEngineWaifu2xHint()
	case upscale.EngineRealCUGAN:
		return m.SettingsUpscaleEngineRealCUGAN(), m.SettingsUpscaleEngineRealCUGANHint()
	default:
		return string(id), ""
	}
}

func upscaleModelLabel(m locales.Messages, id upscale.ModelID) string {
	switch id {
	case upscale.ModelWaifu2xV3Art:
		return m.SettingsUpscaleModelWaifu2xV3Art()
	case upscale.ModelWaifu2xCunet:
		return m.SettingsUpscaleModelWaifu2xCunet()
	case upscale.ModelRealCUGANConservative:
		return m.SettingsUpscaleModelRealCUGANConservative()
	case upscale.ModelRealCUGANDenoise2x:
		return m.SettingsUpscaleModelRealCUGANDenoise2x()
	case upscale.ModelRealCUGANPro:
		return m.SettingsUpscaleModelRealCUGANPro()
	default:
		return string(id)
	}
}

func defaultUpscaleModel(bw bool, installed map[upscale.EngineID]bool) upscale.ModelID {
	mode := upscale.ModeColor
	if bw {
		mode = upscale.ModeBW
	}
	dec := upscale.Route(upscale.RouteRequest{
		Mode:      mode,
		Profile:   upscale.ImageProfile{Width: 100, Height: 100},
		Installed: installed,
	})
	if dec.Kind == upscale.DecisionAI {
		return dec.Model
	}
	return ""
}

func upscaleModelOptions(m locales.Messages, installed map[upscale.EngineID]bool, current upscale.ModelID, bw bool) []option {
	defaultLabel := m.SettingsUpscaleModelAutoDefault()
	if def := defaultUpscaleModel(bw, installed); def != "" {
		defaultLabel = m.SettingsUpscaleModelDefaultWith(upscaleModelLabel(m, def))
	}
	opts := []option{{value: "", label: defaultLabel}}
	seen := false
	for _, spec := range upscale.Models() {
		if installed[spec.Engine] || spec.ID == current {
			opts = append(opts, option{value: string(spec.ID), label: upscaleModelLabel(m, spec.ID)})
			if spec.ID == current {
				seen = true
			}
		}
	}
	if current != "" && !seen {
		opts = append(opts, option{value: string(current), label: upscaleModelLabel(m, current)})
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
		if p := r.pages[idx]; p.upscaleErr != "" {
			return m.ReaderUpscaleStatusError(p.upscaleErr)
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
			model := upscaleModelLabel(m, p.upscaleDecision.Model)
			switch p.upscaleDecision.Reason {
			case upscale.ReasonAutoBW:
				return m.ReaderUpscaleStatusAutoDone(m.ReaderEnhanceAIBW(), model)
			case upscale.ReasonAutoColor:
				return m.ReaderUpscaleStatusAutoDone(m.ReaderEnhanceAIColor(), model)
			default:
				return m.ReaderUpscaleStatusDone(model)
			}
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
