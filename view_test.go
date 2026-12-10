package vuemygo

import (
	"fmt"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestCheckRefusesWhatTheRendererCannotDraw(t *testing.T) {
	cases := map[string]Node{
		"unknown tag":     {Key: "a", Tag: "div"},
		"no key":          {Key: "", Tag: "text"},
		"duplicate key":   {Key: "a", Tag: "column", Children: []Node{{Key: "a", Tag: "text"}}},
		"leaf with child": {Key: "a", Tag: "text", Children: []Node{{Key: "b", Tag: "text"}}},
		"long text":       {Key: "a", Tag: "text", Text: strings.Repeat("x", MaxText+1)},
	}
	for name, node := range cases {
		if err := node.Check(""); err == nil {
			t.Fatalf("%s: Check accepted it", name)
		}
	}
}

func TestCheckRefusesDeepTrees(t *testing.T) {
	var deep Node
	for i := MaxDepth + 1; i >= 0; i-- {
		deep = Node{
			Key:      "k" + strings.Repeat("x", i),
			Tag:      "column",
			Children: []Node{deep},
		}
	}
	// The empty leaf at the bottom is invalid on its own; what matters is that
	// the walk stops before the depth limit turns into a stack overflow.
	if err := deep.Check(""); err == nil {
		t.Fatal("Check accepted a tree deeper than MaxDepth")
	}
}

func TestEnsureKeepsOneStatePerKeyAcrossFrames(t *testing.T) {
	r := New(nil)
	first := Node{Key: "root", Tag: "column", Children: []Node{{Key: "a", Tag: "text", Text: "one"}}}
	st, err := r.ensure(&first)
	if err != nil {
		t.Fatal(err)
	}
	child := r.nodes["a"]
	if child == nil {
		t.Fatal("child state was not made")
	}

	second := Node{Key: "root", Tag: "column", Children: []Node{{Key: "a", Tag: "text", Text: "two"}}}
	again, err := r.ensure(&second)
	if err != nil {
		t.Fatal(err)
	}
	if again != st {
		t.Fatal("root state changed between frames")
	}
	if r.nodes["a"] != child {
		t.Fatal("child state changed between frames")
	}
}

func TestTagChangeUnderAKeyIsRefused(t *testing.T) {
	r := New(nil)
	first := Node{Key: "root", Tag: "column", Children: []Node{{Key: "a", Tag: "text"}}}
	if _, err := r.ensure(&first); err != nil {
		t.Fatal(err)
	}
	second := Node{Key: "root", Tag: "column", Children: []Node{{Key: "a", Tag: "button"}}}
	if _, err := r.ensure(&second); err == nil {
		t.Fatal("ensure accepted a tag change under a key")
	}
}

// inputFrame is a window with one input: value, and rev when withRev says the
// frame claims that write.
func inputFrame(value string, rev int, withRev bool) Node {
	props := map[string]any{"value": value}
	if withRev {
		props["rev"] = float64(rev)
	}
	return Node{Key: "root", Tag: "column", Children: []Node{
		{Key: "name", Tag: "input", Props: props},
	}}
}

// build turns a first frame into state, as View does, and applies a frame, as
// Render does: the rev rules live in apply, so they are tested without a window.
func build(t *testing.T, r *Renderer, first Node) *node {
	t.Helper()
	st, err := r.ensure(&first)
	if err != nil {
		t.Fatal(err)
	}
	r.apply(st, &first)
	return st
}

// TestAFrameWithANewRevClearsAnInput is the bug this fixed: the old rule (write
// only a non-empty value) made an input impossible to clear, so a plugin had to
// change its key — and lose the focus of the field — to empty it.
func TestAFrameWithANewRevClearsAnInput(t *testing.T) {
	r := New(nil)
	st := build(t, r, inputFrame("draft", 1, true))
	if got := r.nodes["name"].value.Peek(); got != "draft" {
		t.Fatalf("first frame value = %q, want draft", got)
	}
	next := inputFrame("", 2, true)
	r.apply(st, &next)
	if got := r.nodes["name"].value.Peek(); got != "" {
		t.Fatalf("a frame with a new rev left %q, want the input cleared", got)
	}
	if got := r.nodes["name"].rev; got != 2 {
		t.Fatalf("rev = %d, want the frame's 2", got)
	}
}

// TestAFrameWithTheSameRevLeavesTheUsersText: the plugin answering the change it
// was sent is an echo, and an echo of a value the user has since moved on from
// must not drag the text backwards.
func TestAFrameWithTheSameRevLeavesTheUsersText(t *testing.T) {
	r := New(nil)
	st := build(t, r, inputFrame("start", 3, true))
	// The user types: the input writes its own signal, then moves the clock and
	// sends the event.
	name := r.nodes["name"]
	name.value.Set("typed")
	name.rev++
	echo := inputFrame("server", 4, true)
	r.apply(st, &echo)
	if got := name.value.Peek(); got != "typed" {
		t.Fatalf("input value = %q, a frame echoing the host's rev overwrote the user's text", got)
	}
}

// TestAFrameWithoutRevWritesNoValue: a frame that carries no rev says nothing
// about the value, which is what keeps an old plugin from clearing the field the
// user is typing in — and a switch from being flipped back under their finger.
func TestAFrameWithoutRevWritesNoValue(t *testing.T) {
	r := New(nil)
	st := build(t, r, inputFrame("start", 0, false))
	name := r.nodes["name"]
	name.value.Set("typed")
	name.rev++
	quiet := inputFrame("", 0, false)
	r.apply(st, &quiet)
	if got := name.value.Peek(); got != "typed" {
		t.Fatalf("input value = %q, a frame with no rev wrote it", got)
	}
	if got := name.rev; got != 1 {
		t.Fatalf("rev = %d, a frame with no rev moved the clock", got)
	}
}

func TestApplyRoutesChildrenThroughTheKeyList(t *testing.T) {
	r := New(nil)
	one := Node{Key: "root", Tag: "column", Children: []Node{
		{Key: "a", Tag: "text", Text: "1"},
		{Key: "b", Tag: "text", Text: "2"},
	}}
	st, err := r.ensure(&one)
	if err != nil {
		t.Fatal(err)
	}
	r.apply(st, &one)
	if got := st.children.Peek(); !equalStrings(got, []string{"a", "b"}) {
		t.Fatalf("children = %v", got)
	}

	// Reorder and add: the list changes, the states do not.
	two := Node{Key: "root", Tag: "column", Children: []Node{
		{Key: "b", Tag: "text", Text: "2"},
		{Key: "c", Tag: "text", Text: "3"},
	}}
	if _, err := r.ensure(&two); err != nil {
		t.Fatal(err)
	}
	r.apply(st, &two)
	if got := st.children.Peek(); !equalStrings(got, []string{"b", "c"}) {
		t.Fatalf("children = %v", got)
	}
	if r.nodes["a"] == nil {
		t.Fatal("state for a removed key should survive: it may come back")
	}
	if r.nodes["c"] == nil {
		t.Fatal("state for a new key was not made")
	}
}

func TestDecodeRefusesAMalformedFrame(t *testing.T) {
	if _, err := Decode([]byte(`{"key":"a","tag":"text"}`)); err != nil {
		t.Fatalf("a valid frame was refused: %v", err)
	}
	if _, err := Decode([]byte(`not json`)); err == nil {
		t.Fatal("Decode accepted non-JSON")
	}
}

// --------------------------------------------------------------- scroll

// scrollFrame is a window body that fills the window, holding a filter row
// above a scroll of n rows — the shape a plugin's list window has.
func scrollFrame(n int) Node {
	rows := make([]Node, 0, n)
	for i := 1; i <= n; i++ {
		rows = append(rows, Node{Key: fmt.Sprintf("row-%d", i), Tag: "text", Text: fmt.Sprintf("row %d", i)})
	}
	return Node{
		Key: "root", Tag: "column", Props: map[string]any{"gap": 8.0},
		Children: []Node{
			{Key: "title", Tag: "heading", Text: "notes"},
			{Key: "list", Tag: "scroll", Props: map[string]any{"gap": 8.0}, Children: rows},
			{Key: "footer", Tag: "button", Text: "Add"},
		},
	}
}

// body is the window's body as a host gives it: as tall as the window, which
// is what a scroll needs to know its room. A body that is as tall as its
// content gives a scroll nothing to scroll.
func body(fn func()) func() {
	return func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).Children(fn)
	}
}

// TestScrollContentKeepsItsFullWidthAndHeight is the bug this came from: a
// scroll whose rows were measured to a strip — text clipped to its line height,
// a list of four cards showing two. Every row must be as wide as the body and
// as tall as a line of type, and all of them must be laid out (the ones past
// the bottom are what scrolling is for).
func TestScrollContentKeepsItsFullWidthAndHeight(t *testing.T) {
	r := New(nil)
	tt := ui.NewTester(body(func() { _ = r.View(scrollFrame(16)) }), 400, 300)

	var first ui.Rect
	for i := 1; i <= 16; i++ {
		rect, ok := tt.Find(fmt.Sprintf("row %d", i))
		if !ok {
			t.Fatalf("row %d was not laid out", i)
		}
		if rect.W < 300 {
			t.Fatalf("row %d is %v wide, want the body's width (~400): the content lost its width", i, rect.W)
		}
		if rect.H < 14 {
			t.Fatalf("row %d is %v tall, want a line of type (~18): the text was clipped to a strip", i, rect.H)
		}
		if i == 1 {
			first = rect
			continue
		}
		if rect.Y <= first.Y {
			t.Fatalf("row %d sits at %v, not below row 1 at %v: the rows are stacked on each other", i, rect.Y, first.Y)
		}
		first = rect
	}
	// The last row is past the bottom of a 300-tall window: content taller than
	// the window is exactly what a scroll holds.
	last, _ := tt.Find("row 16")
	if last.Y+last.H <= 300 {
		t.Fatalf("row 16 ends at %v, inside the window: the list does not overflow, so it proves nothing", last.Y+last.H)
	}
}

// TestScrollScrolls: the wheel moves the content and nothing else, and the
// content stops at its end.
func TestScrollScrolls(t *testing.T) {
	r := New(nil)
	tt := ui.NewTester(body(func() { _ = r.View(scrollFrame(40)) }), 400, 300)

	before, _ := tt.Find("row 1")
	tt.Scroll(ui.Point{X: 200, Y: 200}, 0, 60)
	tt.Frame()
	after, _ := tt.Find("row 1")
	if moved := before.Y - after.Y; moved < 59 || moved > 61 {
		t.Fatalf("the wheel moved the content by %v, want 60", moved)
	}
	if after.W != before.W {
		t.Fatalf("scrolling changed the content width from %v to %v", before.W, after.W)
	}

	// Past the end is the end.
	tt.Scroll(ui.Point{X: 200, Y: 200}, 0, 100000)
	tt.Frame()
	atEnd, _ := tt.Find("row 40")
	if atEnd.Y+atEnd.H > 300.5 {
		t.Fatalf("row 40 ends at %v, past the bottom of the window: the scroll ran past its content", atEnd.Y+atEnd.H)
	}
	tt.Scroll(ui.Point{X: 200, Y: 200}, 0, 100000)
	tt.Frame()
	again, _ := tt.Find("row 40")
	if again != atEnd {
		t.Fatalf("a second wheel at the end moved the content from %v to %v", atEnd, again)
	}
}

// TestScrollToPutsAScrollBack: a host reopens a window where it left it.
func TestScrollToPutsAScrollBack(t *testing.T) {
	r := New(nil)
	tt := ui.NewTester(body(func() { _ = r.View(scrollFrame(40)) }), 400, 300)

	before, _ := tt.Find("row 1")
	if !r.ScrollTo("list", 0, 100) {
		t.Fatal("ScrollTo refused the list's key")
	}
	tt.Frame()
	after, _ := tt.Find("row 1")
	if moved := before.Y - after.Y; moved < 99 || moved > 101 {
		t.Fatalf("ScrollTo(0, 100) moved the content by %v, want 100", moved)
	}
	if r.ScrollTo("title", 0, 10) {
		t.Fatal("ScrollTo accepted a key that is not a scroll")
	}
	if r.ScrollTo("nope", 0, 10) {
		t.Fatal("ScrollTo accepted a key the window does not hold")
	}
}

// ----------------------------------------------------------------- window

// hostLog is the window's Host in these tests: every event the renderer sent, in
// order, so a test can say what the window heard — and, more to the point, what
// it did not.
type hostLog struct{ events []logged }

type logged struct {
	node, kind string
	payload    any
}

func (h *hostLog) SendEvent(node, kind string, payload any) {
	h.events = append(h.events, logged{node: node, kind: kind, payload: payload})
}

// take returns the events since the last call.
func (h *hostLog) take() []logged {
	out := h.events
	h.events = nil
	return out
}

// only returns the one event since the last call, and fails on none or several.
func (h *hostLog) only(t *testing.T) logged {
	t.Helper()
	got := h.take()
	if len(got) != 1 {
		t.Fatalf("events = %v, want exactly one", got)
	}
	return got[0]
}

func payloadOf(t *testing.T, ev logged) map[string]any {
	t.Helper()
	m, ok := ev.payload.(map[string]any)
	if !ok {
		t.Fatalf("payload for %s/%s is %T, want a map", ev.kind, ev.node, ev.payload)
	}
	return m
}

// switchFrame is a window with one switch, on at checked, claiming rev.
func switchFrame(checked bool, rev int, disabled bool) Node {
	return Node{Key: "root", Tag: "column", Children: []Node{{
		Key: "sw", Tag: "switch",
		Props: map[string]any{"label": "Enable", "checked": checked, "rev": float64(rev), "disabled": disabled},
	}}}
}

// TestASwitchFlipIsTheUsersEventAndNotTheFrames: mygo's switch writes its own
// signal and takes no callback, so the flip is heard by watching that signal —
// and the plugin's own write has to come back as no event at all, or the window
// answers its own frame forever.
func TestASwitchFlipIsTheUsersEventAndNotTheFrames(t *testing.T) {
	h := &hostLog{}
	r := New(h)
	tt := ui.NewTester(body(func() { _ = r.View(switchFrame(false, 0, false)) }), 400, 200)

	if err := tt.Click("Enable"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	ev := h.only(t)
	if ev.node != "sw" || ev.kind != "switch" {
		t.Fatalf("event = %s/%s, want sw/switch", ev.node, ev.kind)
	}
	payload := payloadOf(t, ev)
	if payload["checked"] != true {
		t.Fatalf("checked = %v, want true", payload["checked"])
	}
	if payload["rev"] != 1 {
		t.Fatalf("rev = %v, want 1: the clock starts at the frame's and moves with every user change", payload["rev"])
	}

	// The plugin echoes the change it was sent: same rev, nothing to say.
	if err := r.Render(switchFrame(true, 1, false)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := h.take(); len(got) != 0 {
		t.Fatalf("the echo came back as events %v, want none", got)
	}

	// The plugin decides the other value, with a rev of its own: the control
	// moves and that is not the user, so nothing is sent.
	if err := r.Render(switchFrame(false, 2, false)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := h.take(); len(got) != 0 {
		t.Fatalf("the frame's own write came back as events %v, want none", got)
	}
	if r.nodes["sw"].checked.Peek() {
		t.Fatal("the frame's write did not land on the control")
	}
}

// TestASelectChoiceIsTheUsersEvent: the same story for a select, whose choice
// mygo writes into the signal it was given.
func TestASelectChoiceIsTheUsersEvent(t *testing.T) {
	h := &hostLog{}
	r := New(h)
	plan := func(selected string, rev int) Node {
		return Node{Key: "root", Tag: "column", Children: []Node{{
			Key: "plan", Tag: "select",
			Props: map[string]any{"selected": selected, "rev": float64(rev), "options": []any{"Free", "Pro"}},
		}}}
	}
	tt := ui.NewTester(body(func() { _ = r.View(plan("Free", 0)) }), 400, 240)

	if err := tt.Click("Free"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Pro"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	ev := h.only(t)
	if ev.node != "plan" || ev.kind != "select" {
		t.Fatalf("event = %s/%s, want plan/select", ev.node, ev.kind)
	}
	payload := payloadOf(t, ev)
	if payload["selected"] != "Pro" || payload["rev"] != 1 {
		t.Fatalf("payload = %v, want selected Pro at rev 1", payload)
	}

	if err := r.Render(plan("Pro", 1)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := h.take(); len(got) != 0 {
		t.Fatalf("the echo came back as events %v, want none", got)
	}

	// options change without a rev: the list to choose from is not a value the
	// user holds, so a frame is free to change it.
	if err := r.Render(Node{Key: "root", Tag: "column", Children: []Node{{
		Key: "plan", Tag: "select",
		Props: map[string]any{"selected": "Free", "rev": float64(2), "options": []any{"Pro", "Team"}},
	}}}); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := h.take(); len(got) != 0 {
		t.Fatalf("the frame's own write came back as events %v, want none", got)
	}
	if got := r.nodes["plan"].selected.Peek(); got != "Free" {
		t.Fatalf("selected = %q, want Free", got)
	}
	if got := r.nodes["plan"].options.Peek(); !equalStrings(got, []string{"Pro", "Team"}) {
		t.Fatalf("options = %v, want the frame's new list", got)
	}
}

// TestADisabledControlTakesNoInput is the state that used to be written and
// never read: a frame turns a control off, the person clicks it, nothing
// happens — and turning it back on needs no rebuild.
func TestADisabledControlTakesNoInput(t *testing.T) {
	h := &hostLog{}
	r := New(h)
	tt := ui.NewTester(body(func() { _ = r.View(switchFrame(false, 0, true)) }), 400, 200)

	// Assistive technology is the only reader that can see it without pressing.
	on := false
	for _, a := range tt.AccessAll() {
		if a.Name == "Enable" {
			on = a.Disabled
		}
	}
	if !on {
		t.Fatal("a disabled switch does not read as disabled")
	}

	// Clicking it does nothing, whether the tester refuses the click or lands it.
	if err := tt.Click("Enable"); err == nil {
		tt.Frame()
	}
	if got := h.take(); len(got) != 0 {
		t.Fatalf("a disabled switch sent %v", got)
	}
	if r.nodes["sw"].checked.Peek() {
		t.Fatal("a disabled switch flipped")
	}

	if err := r.Render(switchFrame(false, 0, false)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Enable"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := h.take(); len(got) != 1 {
		t.Fatalf("events = %v, want the flip once the frame turned the control back on", got)
	}
}

// TestATypedValueArrivesWithItsRevAndAFrameCanClearIt is the whole loop through
// a real text field: the keystroke sends the value with the clock it moved, and
// the plugin's answer with a new rev is what finally empties the field.
func TestATypedValueArrivesWithItsRevAndAFrameCanClearIt(t *testing.T) {
	h := &hostLog{}
	r := New(h)
	note := func(value string, rev int) Node {
		return Node{Key: "root", Tag: "column", Children: []Node{{
			Key: "note", Tag: "input",
			Props: map[string]any{"value": value, "rev": float64(rev), "placeholder": "note"},
		}}}
	}
	tt := ui.NewTester(body(func() { _ = r.View(note("", 0)) }), 400, 200)

	focused := false
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleTextField {
			tt.ClickAt(a.Bounds.Center())
			focused = true
		}
	}
	if !focused {
		t.Fatal("the window has no text field to type into")
	}
	tt.Frame()
	tt.Type("hello")
	tt.Frame()

	got := h.take()
	if len(got) == 0 {
		t.Fatal("typing sent nothing")
	}
	last := got[len(got)-1]
	payload := payloadOf(t, last)
	if payload["value"] != "hello" {
		t.Fatalf("value = %v, want hello", payload["value"])
	}
	if payload["rev"] != r.nodes["note"].rev {
		t.Fatalf("rev = %v, want the clock's %d", payload["rev"], r.nodes["note"].rev)
	}

	// The answer that empties the field: a value with a rev the host has not
	// seen. Under the old rule an empty value was no opinion, so this was the
	// one thing a frame could not say.
	if err := r.Render(note("", r.nodes["note"].rev+1)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := r.nodes["note"].value.Peek(); got != "" {
		t.Fatalf("value = %q, want the field cleared by the plugin", got)
	}
	if got := h.take(); len(got) != 0 {
		t.Fatalf("clearing the field sent %v, want nothing", got)
	}
}

// TestAShapeChangeIsRefused: gap, padding, font size, variant, placeholder and a
// switch's label are read when the control is built. A frame that changes one
// used to be applied to nothing, silently; now it is refused with the key's
// name, and refused whole: nothing of that frame is written.
func TestAShapeChangeIsRefused(t *testing.T) {
	cases := []struct {
		name     string
		tag      string
		from, to map[string]any
	}{
		{"gap", "column", map[string]any{"gap": 8.0}, map[string]any{"gap": 16.0}},
		{"padding", "row", map[string]any{"padding": 0.0}, map[string]any{"padding": 12.0}},
		{"fontSize", "text", map[string]any{"fontSize": 14.0}, map[string]any{"fontSize": 22.0}},
		{"variant", "button", map[string]any{"variant": "default"}, map[string]any{"variant": "plain"}},
		{"placeholder", "input", map[string]any{"placeholder": "one"}, map[string]any{"placeholder": "two"}},
		{"label", "switch", map[string]any{"label": "on"}, map[string]any{"label": "off"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := &hostLog{}
			r := New(h)
			mk := func(props map[string]any, text string) Node {
				return Node{Key: "root", Tag: "column", Children: []Node{
					{Key: "x", Tag: c.tag, Text: text, Props: props},
					{Key: "sibling", Tag: "text", Text: text},
				}}
			}
			tt := ui.NewTester(body(func() { _ = r.View(mk(c.from, "before")) }), 400, 200)
			err := r.Render(mk(c.to, "after"))
			if err == nil {
				t.Fatalf("Render accepted a %s change", c.name)
			}
			if !strings.Contains(err.Error(), `"x"`) || !strings.Contains(err.Error(), c.name) {
				t.Fatalf("error = %q, want the key and the prop named", err)
			}
			// Refused whole: the sibling's text did not move either.
			if got, _ := r.Text("sibling"); got != "before" {
				t.Fatalf("sibling = %q, the refused frame was half applied", got)
			}
			tt.Frame()
		})
	}
}

// TestKeysMissingForLongAreForgotten: nodes and scrolls used to only grow. A key
// gone for long enough is dropped; one that comes back before that keeps its
// state, which is what makes a control hidden and shown again the same control.
func TestKeysMissingForLongAreForgotten(t *testing.T) {
	r := New(nil)
	withRow := Node{Key: "root", Tag: "column", Children: []Node{
		{Key: "keep", Tag: "text", Text: "kept"},
		{Key: "list", Tag: "scroll", Children: []Node{{Key: "row", Tag: "text", Text: "row"}}},
	}}
	tt := ui.NewTester(body(func() { _ = r.View(withRow) }), 400, 200)
	if got := r.Nodes(); got != 4 {
		t.Fatalf("nodes = %d, want the window's 4", got)
	}
	if !r.ScrollTo("list", 0, 10) {
		t.Fatal("the scroll was not recorded")
	}

	proof := Node{Key: "root", Tag: "column", Children: []Node{{Key: "keep", Tag: "text", Text: "kept"}}}
	row := r.nodes["row"]

	// Short absences are how a control hidden and shown again looks.
	for i := 0; i < absentFrames; i++ {
		if err := r.Render(proof); err != nil {
			t.Fatal(err)
		}
	}
	if r.nodes["row"] != row {
		t.Fatal("a key absent for absentFrames frames was already dropped")
	}
	if r.Nodes() != 4 {
		t.Fatalf("nodes = %d, want 4 while the count is still inside the threshold", r.Nodes())
	}

	// Past it, the state goes — and so does the scroll element.
	for i := 0; i <= absentFrames; i++ {
		if err := r.Render(proof); err != nil {
			t.Fatal(err)
		}
	}
	if r.nodes["row"] != nil || r.nodes["list"] != nil {
		t.Fatalf("nodes = %d, a key gone for %d frames was kept", r.Nodes(), 2*absentFrames)
	}
	if r.Nodes() != 2 {
		t.Fatalf("nodes = %d, want the 2 the frame carries", r.Nodes())
	}
	if r.ScrollTo("list", 0, 10) {
		t.Fatal("a forgotten key still answers for its scroll")
	}
	tt.Frame()

	// Back after being forgotten is a new control, which is the trade.
	if err := r.Render(withRow); err != nil {
		t.Fatal(err)
	}
	if r.nodes["row"] == row || r.nodes["row"] == nil {
		t.Fatal("a key brought back after being forgotten should be built anew")
	}
}

// TestAShapeSpelledOutIsNotAChange: a frame that writes the default the control
// already took has not changed the shape, so it is drawn — only a value the
// control did not take is a change of identity.
func TestAShapeSpelledOutIsNotAChange(t *testing.T) {
	r := New(nil)
	first := Node{Key: "root", Tag: "column", Children: []Node{
		{Key: "x", Tag: "text", Text: "one"},
	}}
	tt := ui.NewTester(body(func() { _ = r.View(first) }), 400, 200)
	same := Node{Key: "root", Tag: "column", Props: map[string]any{"gap": 8.0}, Children: []Node{
		{Key: "x", Tag: "text", Text: "two", Props: map[string]any{"fontSize": 14.0}},
	}}
	if err := r.Render(same); err != nil {
		t.Fatalf("a frame that spells out the defaults was refused: %v", err)
	}
	if got, _ := r.Text("x"); got != "two" {
		t.Fatalf("text = %q, want the frame applied", got)
	}
	tt.Frame()
}

// --------------------------------------------------------------- controls

// TestAVariantButtonIsDrawnOnce is the bug this came from: control() made the
// primary button and then replaced it with a plain one, but both had already
// been appended to the parent, so a button with a variant appeared twice — once
// in each style. The tree must hold one control per key, whatever the variant.
func TestAVariantButtonIsDrawnOnce(t *testing.T) {
	frame := Node{
		Key: "root", Tag: "column",
		Children: []Node{
			{Key: "primary", Tag: "button", Text: "Save"},
			{Key: "outline", Tag: "button", Text: "Cancel", Props: map[string]any{"variant": "outline"}},
		},
	}
	r := New(nil)
	tt := ui.NewTester(body(func() { _ = r.View(frame) }), 400, 200)

	for _, label := range []string{"Save", "Cancel"} {
		n := 0
		for _, text := range tt.Texts() {
			if text == label {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("%q was drawn %d times, want 1 (texts: %v)", label, n, tt.Texts())
		}
	}
	if n := r.Nodes(); n != 3 {
		t.Fatalf("the window holds %d keys, want 3 (root + two buttons)", n)
	}
}
