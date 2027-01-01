package app

import (
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/anilist"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// similarPane previews the selected work beside the covers.
func (a *app) similarPane(p *similarPage, step *similarStep, it similarItem) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	pane := ui.Column().Key("similar-pane").Role(ui.RoleComplementary).Label(m.SimilarPreview()).Style(
		style.Position(style.Absolute), style.Right(similarPaneRight), style.Top(similarPaneTop), style.Bottom(similarPaneEnd), style.Width(similarPaneW),
		style.Radius(radiusLG), style.Overflow(style.Clip), kitSolidSurface())
	pane.Children(func() {
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), fadeEnter(similarSwap)).Children(func() {
			ui.Column().Style(style.Padding(20, 20, 16, 20), style.Gap(16)).Children(func() {
				a.similarCover(it.media, 132, 176, coverR)
				ui.Column().Style(style.Gap(4)).Children(func() { a.similarFacts(it.media, 3) })
				a.similarHuntView(p, it)
				a.similarTagList(m, step, it.media)
				a.similarSummary(m, it.media, 0)
			})
		})
		ui.Box().Style(style.Height(1), style.Background(kitTokens().Hairline), style.NoShrink(true))
		ui.Column().Style(style.Padding(12, 16, 16, 16), style.Gap(8), style.NoShrink(true)).Children(func() {
			hop := kitButton(m.SimilarHop(), kitButtonOpts{Variant: btnSecondary, TrailIcon: iconChevronRight})
			hop.Style(style.Justify(style.Center)).OnClick(act(func() { a.hopSimilar(p, *it.media) }))
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() { a.similarActions(p, step, it, true) })
		})
	})
	return pane
}

// similarDock is the preview along the bottom of a window too narrow for the pane.
func (a *app) similarDock(p *similarPage, step *similarStep, it similarItem, hunting bool) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	h := float32(similarDockH)
	if hunting {
		h = similarDockHuntH
	}
	a.raiseFloor(h + similarPaneEnd)
	dock := ui.Row().Key("similar-dock").Role(ui.RoleComplementary).Label(m.SimilarPreview()).Style(
		style.Position(style.Absolute), style.Left(a.pageLeft), style.Right(similarPaneRight), style.Bottom(similarPaneEnd), style.Height(h),
		style.Radius(radiusLG), style.Padding(16), style.Gap(16), style.Align(style.Start))
	panelGlass(dock).Children(func() {
		a.similarCover(it.media, 111, 148, radiusMD)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Gap(8)).Children(func() {
			ui.Column().Style(style.Gap(2), style.NoShrink(true)).Children(func() { a.similarFacts(it.media, 1) })
			if hunting {
				ui.ScrollView().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
					ui.Column().Style(style.Padding(0, rowPadX)).Children(func() { a.similarHuntView(p, it) })
				})
			} else {
				a.similarSummary(m, it.media, 2)
				ui.Spacer()
			}
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				a.similarActions(p, step, it, false)
			})
		})
	})
	return dock
}

func (a *app) similarFacts(media *anilist.Media, lines int) {
	c := ui.Current()
	m := locales.In(c.Locale())
	muted := panelMuted()
	ui.Text(func() string {
		contentEpoch.Get()
		if a.similarInfo == nil {
			return ""
		}
		return a.similarTitle(c.Locale(), media)
	}).ContentTransition(similarRename).Role(ui.RoleHeading).Level(2).TooltipTruncated().
		Style(style.FontSize(fontTitle), style.FontWeight(600), style.LineHeight(1.35), style.Wrap(true), style.MaxLines(lines))
	line := func(s string) {
		if s != "" {
			ui.Text(s).TooltipTruncated().Style(style.FontSize(fontSmall), style.TextColor(muted), style.SingleLine(true), style.FontFeatures("tnum"))
		}
	}
	line(strings.Join(media.Authors, " / "))
	chapters, score := "", ""
	if media.Chapters > 0 {
		chapters = m.SimilarChapters(media.Chapters)
	}
	if media.Score > 0 {
		score = m.SimilarScore(media.Score)
	}
	line(joinNonEmpty(" · ", similarStatus(m, media.Status), chapters, score))
}

func (a *app) similarTagList(m locales.Messages, step *similarStep, media *anilist.Media) {
	shared, other := similarTags(m, &step.seed, media)
	row := func(label string, tags []string) {
		if len(tags) == 0 {
			return
		}
		ui.Row().Style(style.Gap(12), style.Align(style.Start)).Children(func() {
			ui.Text(label).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.TextColor(panelMuted()), style.MinWidth(28), style.NoShrink(true))
			ui.Text(strings.Join(tags, m.BrowseListSeparator())).Style(style.FontSize(fontSmall), style.LineHeight(1.5), style.Wrap(true), style.MinWidth(0), style.Shrink(1))
		})
	}
	if len(shared)+len(other) == 0 {
		return
	}
	ui.Column().Style(style.Gap(6)).Children(func() {
		row(m.SimilarShared(), shared)
		row(m.SimilarOther(), other)
	})
}

func (a *app) similarSummary(m locales.Messages, media *anilist.Media, lines int) {
	text := media.Summary
	if text == "" {
		text = m.SimilarNoSummary()
	}
	t := ui.Text(text).Style(style.FontSize(fontSmall), style.LineHeight(1.55), style.TextColor(panelMuted()), style.Wrap(true))
	if lines > 0 {
		t.Style(style.MaxLines(lines))
	}
}

// similarAct is the state behind the main button.
type similarAct struct {
	lib     *manga
	hunt    *similarHunt
	running bool
	best    *manga
}

func (a *app) similarActions(p *similarPage, step *similarStep, it similarItem, grow bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	primary := func(label string, icon *ui.SVG, do func()) {
		b := kitButton(label, kitButtonOpts{Variant: btnPrimary, Icon: icon, Shrink: true}).Style(fadeEnter(similarSwap)).Key("similar-primary").OnClick(act(do))
		if grow {
			b.Style(style.Grow(1), style.Justify(style.Center))
		}
	}
	lib := a.similarLib(it.media)
	ui.DynamicOn(func() similarAct {
		contentEpoch.Get()
		if m := lib(); m != nil {
			return similarAct{lib: m}
		}
		h := p.hunts[it.media.ID]
		if h == nil {
			return similarAct{}
		}
		s := similarAct{hunt: h, running: !h.stopped && (h.srcState.loading || h.count().waiting > 0)}
		if same, _ := h.found(); len(same) > 0 {
			s.best = same[0].m
		}
		return s
	}, func(s similarAct) {
		switch h := s.hunt; {
		case s.lib != nil:
			resume := a.resumeItem(s.lib, func() *detail {
				a.openDetailFrom(s.lib, sectionSimilar)
				return a.shownDetail()
			})
			primary(resume.label, resume.icon, resume.do)
			quietButton(m.SimilarDetails(), sizeMD).Style(fadeEnter(similarSwap)).OnClick(act(func() { a.openDetailFrom(s.lib, sectionSimilar) }))
		case h == nil:
			primary(m.SimilarHunt(), iconSearch, func() { a.startSimilarHunt(p, it.media, "", false) })
		case s.best != nil:
			primary(m.SimilarOpenIn(workSourceName(s.best.sourceName, s.best.source)), iconBookOpen, func() { a.openSimilarFound(h, s.best) })
		case s.running:
			b := quietButton(m.SimilarStop(), sizeMD).OnClick(act(h.stop))
			if grow {
				b.Style(style.Grow(1), style.Justify(style.Center))
			}
		case h.stopped:
			primary(m.SimilarContinue(), iconSearch, func() { a.resumeSimilarHunt(p, h, it.media) })
		default:
			b := quietButton(m.SimilarRename(), sizeMD).OnClick(act(func() {
				h.renaming = true
				h.input = a.similarTitle(c.Locale(), it.media)
			}))
			if grow {
				b.Style(style.Grow(1), style.Justify(style.Center))
			}
		}
	})
	if !grow {
		quietButton(m.SimilarHopShort(), sizeMD).Label(m.SimilarHop()).OnClick(act(func() { a.hopSimilar(p, *it.media) }))
	}
	if it.media.URL != "" {
		kitIconButton(m.SimilarOpenAniList(), iconExternal, kitButtonOpts{Variant: btnGhost}).OnClick(func() { c.OpenURL(it.media.URL) })
	}
	kitIconButton(m.SimilarHide(), iconEyeOff, kitButtonOpts{Variant: btnGhost}).OnClick(act(func() {
		a.hideSimilar(step, it.media, a.similarTitle(c.Locale(), it.media))
	}))
}

func (a *app) openSimilarFound(h *similarHunt, m *manga) {
	h.opened = m.id
	a.openDetailFrom(m, sectionSimilar)
}

// similarHuntView lists what the sources have so far. Results stay while the user looks at other works.
func (a *app) similarHuntView(p *similarPage, it similarItem) {
	lib := a.similarLib(it.media)
	c := ui.Current()
	m := locales.In(c.Locale())
	type face struct {
		h                              *similarHunt
		count                          similarHuntCount
		loading, stopped, near, rename bool
		failure                        string
		same, others                   int
	}
	muted := func(s string) ui.Element {
		return ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.Wrap(true), style.MinWidth(0), style.Shrink(1))
	}
	ui.DynamicOn(func() face {
		contentEpoch.Get()
		h := p.hunts[it.media.ID]
		if h == nil || lib() != nil {
			return face{}
		}
		same, near := h.found()
		f := face{h: h, count: h.count(), loading: h.srcState.loading, stopped: h.stopped, near: h.near, rename: h.renaming, same: len(same), others: len(near)}
		if h.srcState.err != nil {
			f.failure = h.srcState.err(m)
		}
		return f
	}, func(f face) {
		h := f.h
		if h == nil {
			return
		}
		again := act(func() { a.resumeSimilarHunt(p, h, it.media) })
		ui.Column().Key("similar-hunt").Style(style.Gap(4), style.Margin(0, -rowPadX), style.NoShrink(true)).Children(func() {
			same, near := h.found()
			for _, row := range same {
				a.similarFoundRow(h, row, m)
			}
			ui.Column().Style(style.Gap(6), style.Padding(0, rowPadX)).Children(func() {
				switch n := f.count; {
				case f.failure != "":
					problemLine(f.failure, again)
				case f.stopped:
					muted(m.SimilarStopped(n.waiting))
				case f.loading || n.waiting > 0:
					ui.Row().Role(ui.RoleStatus).Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						spinner().Style(style.Width(13), style.Height(13))
						if f.loading {
							muted(m.SimilarHuntStarting())
						} else {
							muted(m.SimilarHuntWaiting(n.waiting))
						}
					})
				case n.total == 0:
					muted(m.SimilarNoSources())
				case f.same == 0 && n.failed == 0 && h.lang != "":
					muted(m.SimilarAbsentIn(n.total, languageName(m, h.lang))).Role(ui.RoleStatus)
				case f.same == 0 && n.failed == 0:
					muted(m.SimilarAbsent(n.total)).Role(ui.RoleStatus)
				}
				if f.failure == "" && !f.stopped && f.count.failed > 0 {
					problemLine(m.SimilarSourcesFailed(f.count.failed), again)
				}
				if f.rename {
					find := act(func() {
						if strings.TrimSpace(h.input) != "" {
							a.startSimilarHunt(p, it.media, h.input, h.all)
						}
					})
					cancel := act(func() { h.renaming = false })
					ui.Row().Ref(&h.renameForm).Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						row, input := kitTextInput(&h.input, kitInputOpts{Size: sizeSM, Search: true, Placeholder: m.SimilarRenameLabel(), Label: m.SimilarRenameLabel()})
						row.Style(style.Grow(1), style.MinWidth(0))
						input.OnSubmit(find)
						input.OnKey(func(e ui.KeyEvent) bool {
							if e.Mods != 0 || e.Key != ui.KeyEscape {
								return false
							}
							if input.Composing() {
								return true
							}
							if h.renameForm.Shown().Empty() {
								act(a.similarBack)()
								return true
							}
							cancel()
							return true
						})
						input.AutoFocus()
						textButton(m.CommonCancel(), kitButtonOpts{}).OnClick(cancel)
					})
				}
			})
			if f.count.waiting == 0 && !f.loading && f.failure == "" && f.same == 0 && h.lang != "" {
				ui.Row().Children(func() {
					textButton(m.SimilarOtherLanguages(), kitButtonOpts{}).OnClick(act(func() { a.startSimilarHunt(p, it.media, h.custom, true) }))
				})
			}
			if f.others > 0 {
				icon := iconChevronDown
				if f.near {
					icon = iconUp
				}
				ui.Row().Children(func() {
					textButton(m.SimilarNear(f.others), kitButtonOpts{TrailIcon: icon}).Expanded(f.near).OnClick(act(func() { h.near = !h.near }))
				})
				if f.near {
					for _, row := range near {
						a.similarFoundRow(h, row, m)
					}
				}
			}
		})
	})
}

func (a *app) similarFoundRow(h *similarHunt, row workLinkRow, m locales.Messages) {
	source := workSourceName(row.m.sourceName, row.m.source)
	if row.inLib || a.inLibrary(row.m) {
		source = joinNonEmpty(" · ", source, m.BrowseInLibrary())
	}
	b := ui.ButtonBase().Key("found-"+strconv.Itoa(row.m.id)).Label(joinNonEmpty(" · ", row.m.title, source)).Style(
		style.Gap(12), style.Align(style.Center), style.Padding(6, rowPadX), style.Radius(rowR), style.Hover(style.Background(rowHover)))
	a.registerFocusTarget(detailFocusKey(sectionSimilar, strconv.Itoa(row.m.id)), detailFocusGroup(sectionSimilar), b)
	b.OnClick(act(func() { a.openSimilarFound(h, row.m) }))
	b.Children(func() {
		a.workMiniCover(row.m, 33, 44)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(row.m.title).TooltipTruncated().Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
			ui.Text(source).Style(style.FontSize(fontSmall), style.TextColor(panelMuted()), style.SingleLine(true))
		})
		ui.Icon(iconChevronRight).Style(style.Width(12), style.Height(12), style.TextColor(panelMuted()), style.NoShrink(true))
	})
}
