# UI and Settings: design overview

This overview is an English entry point to the
[design foundations](foundations.md) and [Settings guidelines](settings.md).
Those documents contain the detailed rules and component references.

Pages can depart from the defaults for a specific scenario; explain why in the
PR. When a task explicitly asks for a redesign or new directions, treat the
layout, visual style, and control choices as reference only. Readability,
keyboard and screen reader support, state feedback, and terminology still
apply. Update the guidelines and related checks once a design is settled.

## UI basics

- **Start with the user's task.** Show covers and titles clearly when browsing;
  give the page image priority in the reader; keep names, values, and actions
  aligned in management views. Keep Home modules usable when a neighboring
  module fails.
- **Use the existing visual language.** Reuse the [design tokens](../internal/app/kit_tokens.go)
  and [controls](../internal/app/controls.go). Use solid surfaces for content,
  shadowless `navGlass` for navigation, and `panelGlass` for text-heavy
  overlays. Use spacing and alignment before adding containers or borders.
  Make controls readable over covers and glass, including when transparency
  is reduced. Ink on glass follows the theme alone and never the backdrop;
  the glass limits its own tone to keep that ink readable. Small glass
  controls carry a soft lit edge, never a drawn border. Buttons on the opaque
  Settings cards are filled or plain text, not glass. Settings that shape one
  page share one live preview, built from the page's own parts and the user's
  own works, under the same hide and blur settings. Only the work info strip
  there shows sample data. Leave room for native window controls. Draw the top-edge fade
  and optional blur above page content and below the sidebar, window buttons,
  and floating bars. The sidebar folds to a rail of icons that keep their
  order and spacing, and each group heading shrinks to a short line. Take page
  margins from `a.pageLeft()` and `a.sideRoom()`, which follow it. The reader
  keeps its controls in one bottom dock and only Back, window buttons, and
  notices at the top; the pointer reveals the edge it approaches.
  Pointing at the progress previews that page from images already on the
  device; it never downloads one.
- **Keep copy useful.** Use action labels that say what happens. Add help text
  for input format, scope, exceptions, or consequences rather than repeating
  the label. Give icon-only controls accessible names and tooltips. Keep
  Source, Extension, and Shiki Plugin distinct; use Download for server
  downloads and Offline reading for local copies. Localize whole messages,
  including punctuation and counts, at display time; leave library titles,
  chapter names, and user-created labels unchanged.
- **Make states distinct.** Reserve space while loading, show an empty state
  only once absence is confirmed, and offer a safe recovery for failures.
  Keep usable content after refresh failures. Give feedback in one place,
  preferably inline; if a write may have applied, reread before offering a retry.
- **Keep keyboard and motion in sync.** Tab order follows visual order. Make
  hover actions discoverable from the keyboard and restore focus when overlays
  close. Key overlay roots and preserve state underneath them. Motion should
  explain where something came from or went. Reduced motion still commits the
  state and gives essential feedback.
- **Keep popups usable.** They fit the smallest window (860×480): title and
  actions stay, the body scrolls. Confirm in place: the item or button changes
  its wording, its menu stays open, and a repeated click as it appears does not
  count. Confirm what cannot be undone or touches many items; where an action
  can reliably be undone, run it and offer Undo.
- **Filter reader pages only at rest.** Lanczos sampling, sharpening, and
  cached layers stop while a page moves or scales, and return about 80 ms after
  it settles, judged from [where it shows](../internal/app/pagerest.go) rather
  than from the gesture. Add new reader gestures, animations, and layouts to
  the table in [TestMovingPagesAreNotFiltered](../internal/app/pagerest_test.go).

## Settings

- Group by user task, not by where a value is stored. Make local, current
  account, and shared settings distinguishable. Reuse
  [row and group primitives](../internal/app/settings_kit.go) and
  [settings controls](../internal/app/settings_controls.go).
- Expand short row forms and confirmations inline. Use a registered
  second-level page for long lists and advanced settings, and a sheet for a
  standalone flow. Do not add a third level. Esc should back out one level
  at a time.
- Hide settings for unsupported features. Show temporarily unavailable
  dependent controls under their parent setting and explain why they are
  disabled. Apply switches, pickers, and sliders directly; give drafts Save
  and Undo, keep edits on validation failure, and do not replace an edited
  value with a background refresh.
- Show busy and error feedback where the save applies. Report a shared save
  once even when it spans groups. Reconcile uncertain writes against server
  state and keep unsaved drafts. Confirm shared changes that are hard to undo.

## Verify what changed

Check narrow and wide windows, light and dark themes, long English text, and
the relevant empty, loading, and error states. Wrap or reflow instead of
shrinking text or hiding important values behind hover. Test keyboard order,
focus restoration, and text scaling separately from simple window resizing.
Use [Settings layout checks and screenshots](settings.md#布局与验收) for
offscreen evidence, and report separately what you verified in a native window.

When layout, visuals, interaction, or shared controls change, attach
**Before / After** screenshots of the base and latest revision or link to
accessible images outside Git. For copy-only changes, list the old and new
text, and add screenshots if it could wrap, truncate, or shift the layout.
Match fictional data, window size, scale, theme, language and steps. Label
revisions and capture environment.
For new screens, show the previous entry point or workflow. Include the affected
state and typical layout. Check other uses of shared controls. Identify existing
components and tokens, explain design exceptions and document interaction or
screen reader results separately.

For changes to visible animation, include a preview video using fictional
data. Show the trigger, transition, and settled state at normal speed, in
both directions for reversible transitions. State whether it is offscreen
or native, inspect it before sharing, and keep it outside the repository.
See the [animation delivery rules](foundations.md#验收与交付).
