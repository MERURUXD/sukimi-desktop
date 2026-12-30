package app

import (
	"fmt"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Hide this section when upscaleSupported is false: installing plugins cannot enable inference on this platform.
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
	settingsSection(m.SettingsUpscaleSection(), "", func() { a.upscaleRows(m) })
}

func (a *app) upscaleRows(m locales.Messages) {
	// Rebuild rows only when their structure changes; rebuilding the entire group would replace the cache limit input on each keystroke.
	// Download progress and disk usage labels update independently.
	// Keep engine rows separate from the trailing cache rows so an async cache scan
	// does not rebuild the engine rows (or close an open info tip on one of them).
	ui.DynamicOn(live(func() string {
		var key string
		for _, spec := range a.upscaleManager().Engines() {
			key += fmt.Sprintf("%s %t %t %t %t %q;", spec.ID, a.upscale.present[spec.ID], a.upscaleInstalled()[spec.ID], a.upscale.installing[spec.ID] != nil, a.upscale.removing[spec.ID], upscaleErrorMessage(m, a.upscale.err[spec.ID]))
		}
		return key
	}), func(_ string) {
		installed := a.upscaleInstalled()

		for _, spec := range a.upscaleManager().Engines() {
			if spec.ID == upscale.EngineDirectML {
				continue
			}
			title, roleHint := upscaleEngineLabel(m, spec.ID)
			job := a.upscale.installing[spec.ID]
			requiresMissing := spec.RequiresEngine != "" && !installed[spec.RequiresEngine]
			ready := installed[spec.ID] && !requiresMissing
			present := a.upscale.present[spec.ID]
			removing := a.upscale.removing[spec.ID]
			busy := len(a.upscale.installing) > 0 || len(a.upscale.removing) > 0
			hint := live(func() string {
				switch job := a.upscale.installing[spec.ID]; {
				case job != nil:
					if spec.ID == upscale.EngineCoreMLWaifu && job.total > 0 && job.done == job.total {
						return m.SettingsUpscaleCompiling()
					}
					pct := 0
					if job.total > 0 {
						pct = min(100, max(0, int(job.done*100/job.total)))
					}
					return m.SettingsUpscaleDownloading(pct)
				case requiresMissing:
					return m.SettingsUpscaleRuntime() + " · " + sizeText(m, a.upscaleDownloadSize(spec))
				case !ready:
					return sizeText(m, a.upscaleDownloadSize(spec))
				}
				return m.SettingsUpscaleInstalled(spec.Version, sizeText(m, a.upscale.sizes[spec.ID]))
			})
			settingRowLiveWith(title, hint, settingOpts{tip: staticTip("upscale-engine-"+string(spec.ID), roleHint)}, func() {
				ui.Row().Key("upscale-engine-"+string(spec.ID)).Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					switch {
					case removing:
						spinner().Style(s.Width(16), s.Height(16))
					case job != nil:
						spinner().Style(s.Width(16), s.Height(16))
						settingsQuietButton(m.SettingsUpscaleCancel()).
							Disabled(live(func() bool { return job.cancel == nil })).
							OnClick(act(func() { a.cancelEngineInstall(spec.ID) }))
					default:
						if !ready {
							size := sizeText(m, a.upscaleDownloadSize(spec))
							text, label := m.BrowseActionInstall(), m.SettingsUpscaleInstall(size)
							if present {
								text, label = m.BrowseActionUpdate(), m.SettingsUpscaleUpdate(size)
							}
							button := settingsTextButtonEnd
							if present { // Uninstall ends the row.
								button = settingsTextButton
							}
							button(text).Label(label).Disabled(busy).OnClick(act(func() { a.startEngineInstall(spec.ID) }))
						}
						if present {
							settingsTextButtonEnd(m.SettingsUpscaleUninstall()).Disabled(busy).OnClick(act(func() { a.uninstallEngine(spec.ID) }))
						}
					}
				})
			})
			if msg := upscaleErrorMessage(m, a.upscale.err[spec.ID]); msg != "" {
				settingsProblem(msg, nil)
			}
		}

		if opts := upscaleModelOptions(m, installed); len(opts) > 1 {
			hint := ""
			if _, hasUltra := a.upscaleManager().Lookup(upscale.EngineAnimeSharpV4); hasUltra {
				hint = m.SettingsUpscaleModelHint()
			}
			active := func() string {
				if model := a.cfg.upscaleModel(); upscale.ModelAvailable(model, installed) {
					return string(model)
				}
				if upscale.ModelAvailable(upscale.ModelWaifu2xV3Art, installed) {
					return string(upscale.ModelWaifu2xV3Art)
				}
				return opts[0].value
			}
			a.settingPickTip("settings-upscale-model", m.SettingsUpscaleModel(), staticTip("upscale-model", hint),
				func() [][2]string { return pairs(opts) }, live(active), nil, a.setUpscaleModel)
		}
	})

	type cacheShape struct {
		cacheRows  bool
		cacheProbe bool
	}
	ui.DynamicOn(live(func() cacheShape {
		if a.upscaleCache() == nil {
			return cacheShape{}
		}
		if !a.upscale.cacheKnown {
			a.refreshUpscaleCacheUsage()
		}
		installed := a.upscaleInstalled()
		rows := upscale.HasInstalled(installed) || a.upscale.cacheBytes > 0
		return cacheShape{cacheRows: rows, cacheProbe: !rows && !a.upscale.cacheMeasured}
	}), func(k cacheShape) {
		if k.cacheProbe {
			settingsLoading()
		}
		if k.cacheRows {
			a.upscaleStorageRows(m)
		}
	})
}

func (a *app) upscaleStorageRows(m locales.Messages) {
	limit := func() string {
		if mb := a.cfg.UpscaleCacheLimitMB; mb > 0 {
			return strconv.Itoa(mb)
		}
		return strconv.Itoa(upscaleCacheLimitDefaultMB)
	}
	a.settingTextLive("upscale-cache-limit", m.SettingsUpscaleCacheLimit(), "", limit,
		textOpts{number: true, unit: "MB", tip: staticTip("upscale-cache-limit", m.SettingsUpscaleCacheLimitHint())}, func(v string) error {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 1<<30 {
				return catalogError(locales.Messages.SettingsUpscaleCacheLimitError)
			}
			a.setUpscaleCacheLimit(n)
			return nil
		})
	// Zero before the first scan is not a measurement. Show loading in the usage row until the scan finishes.
	settingsShow(live(func() bool { return !a.upscale.cacheMeasured }), settingsLoading)
	settingsShow(live(func() bool { return a.upscale.cacheMeasured }), func() {
		settingRowLive(m.SettingsUpscaleCacheUsage(), live(func() string { return sizeText(m, a.upscale.cacheBytes) }), func() {
			settingsQuietButton(m.SettingsUpscaleClearCache()).
				Disabled(live(func() bool { return a.upscale.cacheBytes == 0 || a.upscale.cacheClearing })).
				OnClick(act(a.clearUpscaleCache))
		})
	})
}

func (a *app) upscalePluginAvailable() bool {
	return a.upscalePluginRoot() != "" || (a.upscale.manager != nil && !a.upscale.autoManager)
}

func (a *app) readerEnhanceHint(m locales.Messages) string {
	if upscaleSupported && a.upscalePluginAvailable() && !upscale.HasInstalled(a.upscaleInstalled()) {
		return m.SettingsReaderEnhanceHintInstall()
	}
	return ""
}

func upscaleEngineLabel(m locales.Messages, id upscale.EngineID) (name, hint string) {
	switch id {
	case upscale.EngineCoreML:
		return m.SettingsUpscaleModelIJaNaiV3SPAN(), m.SettingsUpscaleEngineCoreMLHint()
	case upscale.EngineCoreMLWaifu:
		return m.SettingsUpscaleModelWaifu2xV3Art(), m.SettingsUpscaleEngineCoreMLWaifuHint()
	case upscale.EngineSpan:
		return m.SettingsUpscaleModelIJaNaiV3SPAN(), ""
	case upscale.EngineWaifu:
		return m.SettingsUpscaleModelWaifu2xV3Art(), ""
	case upscale.EngineAnimeSharpV4:
		return m.SettingsUpscaleModelAnimeSharpV4(), m.SettingsUpscaleEngineAnimeSharpV4Hint()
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
	if e := r.stitchedEntryFor(sp); e != nil {
		switch {
		case e.upscaleErr != nil:
			return m.ReaderUpscaleStatusError(e.upscaleErr(m))
		case e.upscalePending:
			return m.ReaderUpscaleStatusProcessing()
		case e.upscaleDone && e.upscaleDecision.Kind == upscale.DecisionAI && e.upscaled != nil:
			return m.ReaderUpscaleStatusDone(upscaleModelLabel(m, e.upscaleDecision.Model))
		case e.upscaleDone && e.upscaleDecision.Kind == upscale.DecisionShader:
			switch e.upscaleDecision.Reason {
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
