package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shelves"
	"github.com/egoist/mygo/ui"
)

// previewAsk is a preview request held until the test answers it.
type previewAsk struct {
	ctx    context.Context
	id     int64
	rules  []backend.SmartShelfRule
	answer chan previewAnswer
}

type previewAnswer struct {
	matched []int
	without int
	err     error
}

func previewFixture(t *testing.T) (*shelfFixture, func() *previewAsk) {
	t.Helper()
	f, _, _ := smartFixture(t)
	asks := make(chan *previewAsk, 8)
	f.s.smartShelfFakeConn.mu.Lock()
	f.s.previewFn = func(ctx context.Context, id int64, _ string, rules []backend.SmartShelfRule) (backend.SmartShelfPreview, error) {
		ask := &previewAsk{ctx, id, rules, make(chan previewAnswer, 1)}
		asks <- ask
		got := <-ask.answer // Answers even when canceled, as one already on its way would.
		out := backend.SmartShelfPreview{Matched: got.matched}
		for range rules {
			out.Rules = append(out.Rules, backend.SmartShelfRulePreview{Matched: len(got.matched), Without: got.without})
		}
		return out, got.err
	}
	f.s.smartShelfFakeConn.mu.Unlock()
	f.a.smartShelves.previews = true
	return f, func() *previewAsk {
		t.Helper()
		select {
		case ask := <-asks:
			return ask
		case <-time.After(5 * time.Second):
			t.Fatal("no preview was asked for")
			return nil
		}
	}
}

func (f *shelfFixture) editSmart() *shelfEditor {
	f.Helper()
	b, ok := f.a.bookshelf(onSmart)
	if !ok {
		f.Fatal("no smart shelf")
	}
	f.a.editSmartShelf(b)
	if !f.a.shelfEditor.preview.known {
		f.Fatal("opened without the works read already")
	}
	f.a.sendShelfPreview(f.a.shelfEditor)
	return f.a.shelfEditor
}

func TestShelfPreviewKeepsLatestAnswer(t *testing.T) {
	f, next := previewFixture(t)
	e := f.editSmart()
	first := next()
	if first.id != onSmart.id || len(first.rules) != 1 {
		t.Fatalf("opened with %+v after asking %+v", e.preview, first)
	}
	e.addRule(defaultShelfRule(shelves.FieldUnread))
	f.a.sendShelfPreview(e)
	second := next()
	if len(second.rules) != 2 {
		t.Fatalf("asked about %+v", second.rules)
	}
	second.answer <- previewAnswer{matched: []int{2, 3}, without: 3}
	f.until("the second answer", func() bool { f.run(); return e.preview.count == 2 })
	first.answer <- previewAnswer{matched: []int{1}}
	f.idle()
	if first.ctx.Err() == nil {
		t.Error("the overtaken request goes on")
	}
	if e.preview.count != 2 || len(e.preview.covers) != 2 || e.shelfRuleCount(zh, e.rules[1]) != zh.ShelfPreviewWorks(2) {
		t.Fatalf("the late answer replaced the latest: %+v", e.preview)
	}
}

func TestShelfPreviewFailureAndClose(t *testing.T) {
	f, next := previewFixture(t)
	e := f.editSmart()
	next().answer <- previewAnswer{matched: []int{1}}
	f.idle()
	if !e.preview.known || e.preview.count != 1 {
		t.Fatalf("preview %+v", e.preview)
	}
	e.match = shelves.MatchAny
	f.a.sendShelfPreview(e)
	next().answer <- previewAnswer{err: backend.ErrServerBusy}
	f.idle()
	if e.preview.known || e.preview.rules != nil || f.editorProblem() != "" || f.a.shelfEditorOff() {
		t.Fatalf("after the failure: %+v, problem %q, off %v", e.preview, f.editorProblem(), f.a.shelfEditorOff())
	}

	f.a.sendShelfPreview(e)
	late := next()
	f.a.shelfEditor = nil
	late.answer <- previewAnswer{matched: []int{1, 2}}
	f.idle()
	if e.preview.known {
		t.Fatal("an answer reached a closed dialog")
	}
}

func TestShelfPreviewAskWaitsAndSkips(t *testing.T) {
	f, next := previewFixture(t)
	f.a.openNewSmartShelf()
	e := f.a.shelfEditor
	type timer struct {
		d    time.Duration
		fn   func()
		gone bool
	}
	var timers []*timer
	after := func(d time.Duration, fn func()) func() {
		x := &timer{d: d, fn: fn}
		timers = append(timers, x)
		return func() { x.gone = true }
	}
	e.addRule(defaultShelfRule(shelves.FieldAuthor)) // Nothing chosen yet.
	f.a.askShelfPreview(e, after)
	if len(timers) != 0 {
		t.Fatal("asked about an unfinished condition")
	}
	row := e.addRule(defaultShelfRule(shelves.FieldUnread))
	for _, num := range []string{"1", "12"} {
		row.num = num
		f.a.askShelfPreview(e, after)
	}
	for _, x := range timers {
		if x.d == shelfPreviewWait && !x.gone {
			x.fn()
		}
	}
	ask := next()
	if len(ask.rules) != 1 || ask.rules[0].Number != 12 || !timers[0].gone {
		t.Fatalf("asked about %+v", ask.rules)
	}
	ask.answer <- previewAnswer{matched: []int{1}, without: -1}
	f.idle()
	if !e.preview.known || e.shelfRuleCount(zh, e.rules[0]) != "" {
		t.Fatalf("preview %+v", e.preview)
	}

	n := len(timers)
	f.a.askShelfPreview(e, after) // Nothing changed.
	row.num = "13"
	f.a.askShelfPreview(e, after)
	row.num = "12"
	f.a.askShelfPreview(e, after) // Changed back.
	if len(timers) != n+2 || !timers[n].gone || !timers[n+1].gone || !e.preview.known {
		t.Fatalf("%d timers for one change taken back, preview %+v", len(timers)-n, e.preview)
	}
	rules := e.rules
	e.rules = nil
	f.a.askShelfPreview(e, after)
	e.rules = rules
	f.a.askShelfPreview(e, after)
	if e.preview.known || len(timers) != n+4 {
		t.Fatal("conditions that came back were not asked about")
	}

	f.a.smartShelves.previews = false // An older server.
	n = len(timers)
	f.a.askShelfPreview(e, after)
	if len(timers) != n || e.preview.known {
		t.Fatalf("asked a server without previews: %+v", e.preview)
	}
}

func TestShelfPreviewFollowsConditions(t *testing.T) {
	w := manageShelves(t)
	shows := func(what, text string) {
		t.Helper()
		w.until(what+" shows "+text, func() bool { return w.tt.HasText(text) })
	}
	stored, _ := w.a.storedSmartShelf(w.shelf("快追平").key.id)
	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	e := w.a.shelfEditor
	if len(stored.Matched) == 0 {
		t.Fatal("the fixture matches nothing")
	}
	shows("the stored shelf", zh.ShelfPreviewTotal(len(stored.Matched)))
	if len(e.preview.covers) != len(stored.Matched) {
		t.Fatalf("%d covers for %v", len(e.preview.covers), stored.Matched)
	}

	act(func() { e.addRule(backend.SmartShelfRule{Field: shelves.FieldUnread, Op: shelves.OpGte, Number: 5000}) })()
	shows("a dead end", zh.ShelfPreviewNone())
	drop := zh.ShelfPreviewDrop(w.a.shelfRuleText(zh, *e.rules[1]), len(stored.Matched))
	shows("the way out", drop)
	w.settle()
	w.click(drop)
	shows("without the condition", zh.ShelfPreviewTotal(len(stored.Matched)))
	if e.dirty() || !w.tt.HasText(zh.SettingsActionUndo()) {
		t.Fatalf("left %d conditions: %q", len(e.rules), w.tt.Texts())
	}

	// Rebuilding the dialog while a request waits must not lose it.
	act(func() { e.rules[0].num = "0"; e.edited() })()
	w.tt.Frame()
	w.tt.SetDark(true)
	w.until("the answer after a rebuild", func() bool { return e.preview.key == w.a.shelfPreviewKey(e) })
	if got, _ := e.previewed(); len(got) != 1 || slices.Equal(e.preview.covers, nil) != (e.preview.count == 0) {
		t.Fatalf("preview %+v", e.preview)
	}
}

func TestShelfPreviewUnfoldsCovers(t *testing.T) {
	p := &shelfPreview{known: true, count: 60}
	for i := range p.count {
		p.covers = append(p.covers, &manga{id: i + 1})
	}
	for _, all := range []bool{false, true} {
		p.all = all
		want := map[bool]int{false: shelfPreviewRow - 1, true: shelfPreviewMax - 1}[all]
		if list, more := p.shown(); len(list) != want || more != p.count-want {
			t.Fatalf("all %v: %d covers and %d more", all, len(list), more)
		}
	}
	p.count, p.covers, p.all = shelfPreviewRow, p.covers[:shelfPreviewRow], false
	if list, more := p.shown(); len(list) != shelfPreviewRow || more != 0 {
		t.Fatalf("a full row: %d covers and %d more", len(list), more)
	}
}

func TestShelfPreviewOpensBesideConditions(t *testing.T) {
	w := manageShelves(t)
	w.click(zh.ShelfEdit("快追平"))
	w.settle()
	p := &w.a.shelfEditor.preview
	covers := func() (out []ui.Rect) {
		for _, n := range w.tt.AccessAll() {
			if n.Role == ui.RoleListItem && slices.ContainsFunc(p.covers, func(m *manga) bool { return m.title == n.Name }) {
				out = append(out, n.Bounds)
			}
		}
		return out
	}
	name := func() ui.Rect {
		t.Helper()
		n, ok := w.tt.AccessNamed(zh.ShelfName())
		if !ok {
			t.Fatalf("no name field: %q", w.tt.Texts())
		}
		return n.Bounds
	}
	before := name()
	if len(p.covers) == 0 || len(covers()) != 0 {
		t.Fatalf("%d covers shown of %d before asking", len(covers()), len(p.covers))
	}
	w.click(zh.ShelfPreviewShow())
	w.settle()
	field := name()
	if d := field.W - before.W; d < -1 || d > 1 {
		t.Errorf("the conditions went from %v to %v wide", before.W, field.W)
	}
	shown := covers()
	if len(shown) != len(p.covers) {
		t.Fatalf("%d covers shown of %d", len(shown), len(p.covers))
	}
	if n, ok := w.tt.AccessNamed(zh.ShelfPreviewShow()); !ok || n.Bounds.H < 300 {
		t.Errorf("the pane is %+v", n.Bounds)
	}
	for _, r := range shown {
		if r.X < field.X+field.W {
			t.Errorf("cover %+v is not beside the conditions, which end at %v", r, field.X+field.W)
		}
	}

	// Nothing left to show keeps the pane, and its button.
	e := w.a.shelfEditor
	num := e.rules[0].num
	act(func() { e.rules[0].rule.Op, e.rules[0].num = shelves.OpGte, "5000"; e.edited() })()
	w.until("no works", func() bool { return p.known && p.count == 0 })
	w.settle()
	if len(covers()) != 0 || !w.tt.HasText(zh.ShelfPreviewHide()) {
		t.Errorf("an empty preview: %q", w.tt.Texts())
	}
	act(func() { e.rules[0].rule.Op, e.rules[0].num = shelves.OpLte, num; e.edited() })()
	w.until("the works again", func() bool { return p.count > 0 })
	w.settle()

	// Without room beside them the covers go below.
	w.tt.Resize(900, 1000)
	w.settle()
	field = name()
	for _, r := range covers() {
		if r.Y < field.Y+field.H || r.X+r.W > field.X+field.W+1 {
			t.Errorf("cover %+v is not below %+v", r, field)
		}
	}
	if len(covers()) != len(p.covers) {
		t.Errorf("%d covers shown of %d in a narrow window", len(covers()), len(p.covers))
	}
	w.click(zh.ShelfPreviewHide())
	w.settle()
	if len(covers()) != 0 {
		t.Error("the covers stay after hiding them")
	}
}
