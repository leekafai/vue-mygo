package vuemygo

import (
	"fmt"
	"reflect"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Host is what the renderer needs from its window. SendEvent leaves the window
// thread and reaches whoever owns the node (a plugin), which answers with the
// next frame.
type Host interface {
	SendEvent(node, kind string, payload any)
}

// Renderer owns one window's control state, by key.
//
// It is not safe for concurrent use: build and apply on the window thread (the
// window's Update callback).
//
// A control's value is written by two parties: the user (typing, flipping a
// switch, choosing an option) and the frame (the plugin answering). Neither can
// tell the other's write from its own, so the frame says which write it is:
// input, switch and select props carry an optional rev, a logical clock the host
// keeps per control.
//
//   - no rev in the frame: the plugin has no opinion about this value, so
//     nothing is written. That is what lets a value the user typed survive a
//     frame; it also means such a frame cannot clear an input, which is honest
//     — a frame that cannot say "this is my answer" cannot claim the value.
//   - rev equal to the host's: the frame is echoing the change the host just
//     sent, so it is not news; writing it would fight the user's caret and turn
//     a switch into a ping-pong.
//   - any other rev: the plugin decided a new value. It is written and becomes
//     the host's rev, so the next frame is compared against it.
//
// A control's rev starts at the frame's own on the frame that built it, which is
// why the first frame needs no exception: the control was built with that value.
type Renderer struct {
	host  Host
	nodes map[string]*node
	root  *node
	// scrolls holds the scroll element built for each scroll key, so a host can
	// put one back where it was (ScrollTo). A control is rebuilt only when its
	// visibility flips, and that build replaces the entry.
	scrolls map[string]ui.Element
	// absent counts, per key, the frames in a row that did not carry it. A key
	// missing for absentFrames is forgotten (see reclaim).
	absent map[string]int
}

// absentFrames is how many frames a key has to be missing in a row before its
// state is dropped. A frame is a whole window, so a key that is gone is gone for
// good; the count is there because a key that comes back within a frame or two
// is a control that was hidden and shown, and keeping it costs a map entry while
// dropping it costs an input's focus and a scroll's position.
//
// A key dropped here and later brought back is built from scratch, as a new
// control: that is deliberate, not a bug. The alternative — holding the state of
// every key a window ever had — is the leak this replaces.
const absentFrames = 120

// New builds a renderer for one window.
func New(host Host) *Renderer {
	return &Renderer{
		host:    host,
		nodes:   map[string]*node{},
		scrolls: map[string]ui.Element{},
		absent:  map[string]int{},
	}
}

// View builds the window content for the first frame. Call it once, inside
// ui.View: everything after that goes through Render.
//
// A bad first frame is drawn as one line of text instead of a blank window:
// a window that says why is easier to fix than a window that shows nothing.
func (r *Renderer) View(first Node) error {
	if err := first.Check(""); err != nil {
		ui.Text("vuemygo: " + err.Error())
		return err
	}
	st, err := r.ensure(&first)
	if err != nil {
		ui.Text("vuemygo: " + err.Error())
		return err
	}
	r.root = st
	// No apply here: ensure already built every state with this frame's values
	// and its child key list, so the first frame writes no signal at all. A
	// body that writes nothing cannot be told it wrote at the wrong time.
	r.build(st)
	return nil
}

// Render applies one frame. It writes signals and updates key lists; it never
// rebuilds a control whose key stayed.
func (r *Renderer) Render(frame Node) error {
	if r.root == nil {
		return fmt.Errorf("vuemygo: Render before View")
	}
	if err := frame.Check(""); err != nil {
		return err
	}
	st, err := r.ensure(&frame)
	if err != nil {
		return err
	}
	if st != r.root {
		return fmt.Errorf("vuemygo: the window's root key changed from %q to %q; that is a new window, not a frame", r.root.key, st.key)
	}
	// Shape first, and whole: a frame that changes how a control looks is
	// refused before any value is written, so a refusal leaves the window as it
	// was instead of half-way into a frame it cannot draw.
	if err := r.checkShape(st, &frame); err != nil {
		return err
	}
	// A frame is data from outside this window: applied untracked, because
	// this call is not a component body and must not be read as one.
	_ = ui.Untrack(func() bool { r.apply(st, &frame); return true })
	r.reclaim(&frame)
	return nil
}

// RootKey is the key the window was built with.
func (r *Renderer) RootKey() string {
	if r.root == nil {
		return ""
	}
	return r.root.key
}

// ---------------------------------------------------------------- state

type node struct {
	key string
	tag string
	// props is the first frame's props, read once for the looks that have no
	// signal of their own (gap, placeholder, label). A frame that changes one
	// of those is refused (see shapes): those are the control's shape, and
	// changing a shape is a new control, i.e. a new key.
	props map[string]any

	text    *ui.Signal[string]
	value   *ui.Signal[string]
	checked *ui.Signal[bool]
	// selected is a select's value; options is its option list.
	selected *ui.Signal[string]
	options  *ui.Signal[[]string]
	visible  *ui.Signal[bool]
	disabled *ui.Signal[bool]

	// rev is the host's logical clock for a value-shaped control (see the rev
	// note on Renderer): the rev of the last write this control accepted,
	// whether it came from the user or from a frame.
	rev int
	// children is the key list ui.For reads; kids is how a key finds its state
	// when For asks for a row.
	children *ui.Signal[[]string]
	kids     map[string]*node
}

func newState(n *Node, keys []string) *node {
	return &node{
		key:      n.Key,
		tag:      n.Tag,
		props:    n.Props,
		text:     ui.NewSignal(n.Text),
		value:    ui.NewSignal(n.Str("value", "")),
		checked:  ui.NewSignal(n.Bool("checked", false)),
		selected: ui.NewSignal(n.Str("selected", "")),
		options:  ui.NewSignalFunc(n.Strings("options", nil), equalStrings),
		visible:  ui.NewSignal(n.Bool("visible", true)),
		disabled: ui.NewSignal(n.Bool("disabled", false)),
		// The control was built with this frame's values, so the frame's rev
		// is the one they belong to: the first frame writes no signal, and the
		// next frame is compared against the rev that built it.
		rev:      frameRev(n),
		children: ui.NewSignalFunc(keys, equalStrings),
		kids:     map[string]*node{},
	}
}

// ensure creates state for every key in the tree and refuses a tag that changed
// under a key: that is a different control, and pretending it is the same one
// would keep the old control's state under a new meaning.
func (r *Renderer) ensure(src *Node) (*node, error) {
	if st, ok := r.nodes[src.Key]; ok {
		if st.tag != src.Tag {
			return nil, fmt.Errorf("vuemygo: key %q changed from %s to %s", src.Key, st.tag, src.Tag)
		}
		for i := range src.Children {
			if _, err := r.ensure(&src.Children[i]); err != nil {
				return nil, err
			}
		}
		return st, nil
	}
	// Bottom-up: a parent's children list is known when its own state is made,
	// so the first frame needs no signal write to show them.
	kids := make(map[string]*node, len(src.Children))
	keys := make([]string, 0, len(src.Children))
	for i := range src.Children {
		child, err := r.ensure(&src.Children[i])
		if err != nil {
			return nil, err
		}
		kids[child.key] = child
		keys = append(keys, child.key)
	}
	st := newState(src, keys)
	st.kids = kids
	r.nodes[src.Key] = st
	return st, nil
}

// apply writes one frame into the state: values by signal, structure by key
// list. Nothing here builds a control.
//
// Value-shaped state (an input's text, a switch's state, a select's choice) is
// written only when the frame carries a rev that says the write is the plugin's
// and is not the one the host already sent: see the note on Renderer.
func (r *Renderer) apply(st *node, src *Node) {
	setIf(st.text, src.Text)
	if src.isInput() {
		r.applyValue(st, src, func() { st.value.Set(src.Str("value", "")) })
	}
	if src.isSwitch() {
		r.applyValue(st, src, func() { setIfBool(st.checked, src.Bool("checked", false)) })
	}
	if src.isSelect() {
		r.applyValue(st, src, func() { setIf(st.selected, src.Str("selected", "")) })
		// options are not a value the user holds: they are the list to choose
		// from, and a frame is free to change it without a rev.
		setIfSlice(st.options, src.Strings("options", nil))
	}
	setIfBool(st.visible, src.Bool("visible", true))
	setIfBool(st.disabled, src.Bool("disabled", false))

	keys := make([]string, 0, len(src.Children))
	kids := make(map[string]*node, len(src.Children))
	for i := range src.Children {
		child := &src.Children[i]
		kids[child.Key] = r.nodes[child.Key]
		keys = append(keys, child.Key)
	}
	// Values first, the key list last: setting the list wakes ui.For, which
	// builds the rows that are new. Writing a child's value after that would be
	// "writing while an effect runs", so the order is not cosmetic.
	for i := range src.Children {
		r.apply(r.nodes[src.Children[i].Key], &src.Children[i])
	}
	st.kids = kids
	setIfSlice(st.children, keys)
}

// applyValue runs write when the frame's rev says the write is the plugin's and
// has not been seen. A frame with no rev has no opinion (the user's value
// stays); a frame whose rev is the host's is the echo of the change the host
// just sent (writing it would be the window arguing with itself).
func (r *Renderer) applyValue(st *node, src *Node, write func()) {
	frameRev, ok := revOf(src)
	if !ok || frameRev == st.rev {
		return
	}
	write()
	st.rev = frameRev
}

// ---------------------------------------------------------------- shapes

// shape is one prop a control reads once, with the value the control uses where
// the frame gives none. The two live together because both sides read this
// table: control() draws with the default, and checkShape compares a frame's
// prop against the value the control actually took — a frame that spells out the
// default is not changing a shape.
type shape struct {
	name string
	def  any // float64 or string
}

// shapes is what each control reads once, when it is built: props that decide
// how it looks rather than what it shows. The control that was built cannot take
// a new one — a gap is a style on a box, a placeholder is bound at the input's
// creation, a switch's label is a child element — so a frame that changes one is
// refused with the key's name instead of being drawn silently as the shape it is
// not.
//
// A shape change is a new control, i.e. a new key. That is the same rule as a tag
// change under a key, and for the same reason.
//
// A tag missing here has no shape it reads: a card's padding is its own, and a
// caption's size is not a prop.
var shapes = map[string][]shape{
	"column":  {{"gap", 8.0}, {"padding", 0.0}},
	"row":     {{"gap", 8.0}, {"padding", 0.0}},
	"scroll":  {{"gap", 8.0}, {"padding", 0.0}},
	"text":    {{"fontSize", 14.0}},
	"heading": {{"fontSize", 20.0}},
	"button":  {{"variant", "default"}},
	"input":   {{"placeholder", ""}},
	"switch":  {{"label", ""}},
}

// shapeNum and shapeStr read a shape prop the way the control reads it: the
// frame's value, or the default the table declares for that tag.
func shapeNum(st *node, name string) float32 {
	def, _ := shapeOf(st.tag, name)
	d, _ := def.(float64)
	switch v := st.props[name].(type) {
	case float64:
		return float32(v)
	case int:
		return float32(v)
	}
	return float32(d)
}

func shapeStr(st *node, name string) string {
	def, _ := shapeOf(st.tag, name)
	d, _ := def.(string)
	if v, ok := st.props[name].(string); ok && v != "" {
		return v
	}
	return d
}

func shapeOf(tag, name string) (any, bool) {
	for _, sh := range shapes[tag] {
		if sh.name == name {
			return sh.def, true
		}
	}
	return nil, false
}

// shapeValue is one frame's prop of a shape, as the control would take it: the
// prop, or the default where the prop is missing or empty. Two frames that say
// the same thing in different words ("no gap" and "gap 8") compare equal.
func shapeValue(props map[string]any, name string, def any) any {
	if d, ok := def.(float64); ok {
		switch v := props[name].(type) {
		case float64:
			return v
		case int:
			return float64(v)
		}
		return d
	}
	if d, ok := def.(string); ok {
		if v, ok := props[name].(string); ok && v != "" {
			return v
		}
		return d
	}
	return def
}

// checkShape reports the first control whose shape this frame changed. It walks
// the whole tree before anything is written, so a refused frame leaves the window
// exactly as it was.
func (r *Renderer) checkShape(st *node, src *Node) error {
	for _, sh := range shapes[src.Tag] {
		was := shapeValue(st.props, sh.name, sh.def)
		now := shapeValue(src.Props, sh.name, sh.def)
		if !sameProp(was, now) {
			return fmt.Errorf("vuemygo: key %q changed its %s from %s to %s; a shape is read when the control is built, so a new shape needs a new key",
				src.Key, sh.name, propText(was), propText(now))
		}
	}
	for i := range src.Children {
		child := r.nodes[src.Children[i].Key]
		if child == nil {
			// ensure made every key of this frame, so this is a bug rather than
			// a bad frame; a window that says so beats a nil dereference.
			return fmt.Errorf("vuemygo: key %q is not part of this window", src.Children[i].Key)
		}
		if err := r.checkShape(child, &src.Children[i]); err != nil {
			return err
		}
	}
	return nil
}

// sameProp compares two canonical shape values: a float64, a string, or nil for
// a prop neither the table nor the control knows about.
func sameProp(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return reflect.DeepEqual(a, b)
}

func propText(v any) string {
	if v == nil {
		return "no value"
	}
	return fmt.Sprint(v)
}

// ------------------------------------------------------------------ reclaim

// reclaim forgets the state of keys that this many frames in a row did not
// carry. Without it nodes and scrolls only ever grow: every row a list ever
// showed would stay a signal tree, and a window that pages through ten thousand
// rows would hold ten thousand of them.
//
// A key forgotten here and brought back is built again as a new control: a new
// input, at the end of the focus order, with no scroll position. That is the
// trade, and it is why the threshold is large enough (two seconds of frames) that
// a control hidden and shown again keeps its identity.
func (r *Renderer) reclaim(frame *Node) {
	seen := make(map[string]bool, len(r.nodes))
	markPresent(frame, seen)
	for k := range r.nodes {
		if seen[k] {
			delete(r.absent, k)
			continue
		}
		if r.absent[k]++; r.absent[k] > absentFrames {
			delete(r.nodes, k)
			delete(r.scrolls, k)
			delete(r.absent, k)
		}
	}
}

func markPresent(n *Node, seen map[string]bool) {
	seen[n.Key] = true
	for i := range n.Children {
		markPresent(&n.Children[i], seen)
	}
}

// ----------------------------------------------------------------- controls

// build makes one control. It runs once per key, and every value that can
// change later is bound to a signal here — never read as a constant.
//
// Visibility is the one exception: it decides whether a control exists at all,
// so it is a Show around the control. Hiding and showing rebuilds that subtree,
// which is the price of "not there" meaning "not there" (a hidden input must
// not keep focus).
func (r *Renderer) build(st *node) ui.Element {
	var el ui.Element
	ui.Show(st.visible, func() { el = r.control(st) }, func() { el = ui.Box() })
	return el
}

func (r *Renderer) control(st *node) ui.Element {
	gap := shapeNum(st, "gap")
	padding := shapeNum(st, "padding")
	// body is []s.Attr{s.Height(s.Fill), s.MinHeight(0)} for the root and
	// nothing for anything else: the root is the window's body, so it is as
	// tall as the window. Without that, a scroll only knows the height of
	// what it holds, and content taller than the window is clipped instead
	// of scrolling. Every other container is as tall as its children.
	var body []s.Attr
	if st == r.root {
		body = append(body, s.Height(s.Fill), s.MinHeight(0))
	}

	var el ui.Element
	switch st.tag {
	case "column":
		el = ui.Column().Style(append(body, s.Width(s.Fill), s.Gap(gap), s.Padding(padding))...).Children(func() {
			r.children(st)
		})
	case "row":
		el = ui.Row().Style(append(body, s.Width(s.Fill), s.Gap(gap), s.Align(s.Center), s.Padding(padding))...).Children(func() {
			r.children(st)
		})
	case "card":
		el = ui.Column().Style(append(body, s.Width(s.Fill), s.Padding(16), s.Gap(6), s.Radius(12),
			s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))...).Children(func() {
			r.children(st)
		})
	case "scroll":
		// A ScrollView is a box that clips and scrolls what it holds, so it is
		// only as useful as the height it was given: Grow takes the room a body
		// column leaves, and MinHeight(0) lets it be shorter than its content,
		// which is what makes the content scroll instead of pushing the window
		// open. The height itself still comes from the host: every layer between
		// the window and a frame root has to have a definite height, or the
		// scroll is as tall as its content and clips nothing.
		//
		// The content is a column of its own so that gap and padding are the
		// scroll's, and so that the rows measure against a definite width: a
		// filled column inside a scroll is as wide as the scroll, which is as
		// wide as the window.
		el = ui.ScrollView().Style(append(body, s.Width(s.Fill), s.Grow(1), s.MinHeight(0))...)
		el.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(gap), s.Padding(padding)).Children(func() {
				r.children(st)
			})
		})
		r.scrolls[st.key] = el
	case "divider":
		el = ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(s.Palette.Border))
	case "spacer":
		el = ui.Spacer()
	case "text":
		el = ui.Text(st.text).Style(s.FontSize(shapeNum(st, "fontSize")), s.TextColor(s.Palette.Text))
	case "heading":
		el = ui.Text(st.text).Style(s.FontSize(shapeNum(st, "fontSize")), s.FontWeight(500), s.TextColor(s.Palette.Text))
	case "caption":
		el = ui.Text(st.text).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	case "badge":
		el = ui.Badge(st.text)
	case "button":
		// One control, chosen before it is made. PrimaryButton and Button both
		// append to the parent, so "make the primary one, then replace it" would
		// leave the first one in the tree: a button with a variant was drawn
		// twice, once in each style.
		if shapeStr(st, "variant") == "default" {
			el = ui.PrimaryButton(st.text)
		} else {
			el = ui.Button(st.text)
		}
		el = el.OnClick(func() { r.send(st.key, "click", nil) })
	case "input":
		// Typed text belongs to the user, so the clock moves first and the event
		// carries it: a frame that comes back with the same rev is the echo of
		// this change, and one with a rev of its own is the plugin deciding.
		in := ui.TextInput(st.value).Placeholder(shapeStr(st, "placeholder"))
		in.OnChange(func() {
			st.rev++
			r.send(st.key, "input", map[string]any{"value": st.value.Peek(), "rev": st.rev})
		})
		el = in.Element
	case "switch":
		// The switch writes its own signal on a click and takes no callback, but
		// mygo reports the user's edits of it through OnChange — which does not
		// run when a frame sets the signal, so the plugin's own write cannot
		// come back as an event here.
		el = ui.Switch(st.checked, shapeStr(st, "label")).OnChange(func() {
			st.rev++
			r.send(st.key, "switch", map[string]any{"checked": st.checked.Peek(), "rev": st.rev})
		})
	case "select":
		// As the switch: the choice is written into the signal, and only the
		// user's choice runs OnChange.
		el = ui.Select(st.selected, st.options).OnChange(func() {
			st.rev++
			r.send(st.key, "select", map[string]any{"selected": st.selected.Peek(), "rev": st.rev})
		})
	default:
		// Check refused unknown tags before this ran; an empty box is the honest
		// answer if one slips through anyway.
		el = ui.Box()
	}
	// Disabled is bound, not read: a frame may turn a control off without
	// rebuilding it, and a disabled container takes its children with it.
	return el.Disabled(st.disabled)
}

// send is SendEvent with the one guard the renderer needs: a window built with
// no host (a test, a probe) hears nothing instead of crashing on a nil.
func (r *Renderer) send(key, kind string, payload any) {
	if r.host == nil {
		return
	}
	r.host.SendEvent(key, kind, payload)
}

// children draws the rows of a container through ui.For, which keeps the rows
// whose keys stayed. That is the whole reason a frame can arrive sixty times a
// second without the input losing focus.
func (r *Renderer) children(st *node) {
	ui.For(st.children.Get, func(k string) string { return k }, func(k string) {
		if child, ok := st.kids[k]; ok {
			r.build(child)
		}
	})
}

// ------------------------------------------------------------------ helpers

func setIf(sig *ui.Signal[string], v string) {
	if sig.Peek() != v {
		sig.Set(v)
	}
}

func setIfBool(sig *ui.Signal[bool], v bool) {
	if sig.Peek() != v {
		sig.Set(v)
	}
}

func setIfSlice(sig *ui.Signal[[]string], v []string) {
	if !equalStrings(sig.Peek(), v) {
		sig.Set(v)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// isInput, isSwitch and isSelect keep the tag checks in one place: the frame
// format says what a control is, and these are the three tags whose state the
// user holds.
func (n *Node) isInput() bool  { return n.Tag == "input" }
func (n *Node) isSwitch() bool { return n.Tag == "switch" }
func (n *Node) isSelect() bool { return n.Tag == "select" }

// revOf reads a control's rev. It reports false when the frame does not carry
// one: a frame with no rev has no opinion about the value, and the renderer
// leaves the user's.
func revOf(n *Node) (int, bool) {
	switch v := n.Props["rev"].(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	}
	return 0, false
}

// frameRev is a frame's rev, or 0 for a frame that carries none: a control
// built by such a frame starts its clock at 0, which is what an answer to it
// has to beat to be news.
func frameRev(n *Node) int {
	rev, _ := revOf(n)
	return rev
}

// ---------------------------------------------------------------- for runs

// Text is the text one key's control was last given. A capture or a probe has
// no way to read a drawn control, and "did the second frame land?" is the
// question this renderer exists to answer, so the answer is readable by key.
// ok is false for a key the window does not hold.
func (r *Renderer) Text(key string) (string, bool) {
	st, ok := r.nodes[key]
	if !ok {
		return "", false
	}
	return st.text.Peek(), true
}

// Nodes is how many keys the window holds: the whole tree's controls, kept
// across frames by key.
func (r *Renderer) Nodes() int { return len(r.nodes) }

// ScrollTo moves one scroll node's content to (x, y): it is how a host that
// knows where a frame's list should be — a window reopened on the row it showed
// — gets there, since a frame carries no scroll position of its own. The user's
// scroll belongs to the user; only the host puts a scroll back.
//
// It reports false for a key the window does not hold as a scroll. Call it on the
// window thread, as Render is: it moves a control, not a signal.
func (r *Renderer) ScrollTo(key string, x, y float32) bool {
	el, ok := r.scrolls[key]
	if !ok {
		return false
	}
	el.ScrollTo(x, y)
	return true
}

// Children is the key list one container was last given: the rows it draws. A
// run reads it to see that a frame took a control away without rebuilding the
// ones that stayed.
func (r *Renderer) Children(key string) []string {
	st, ok := r.nodes[key]
	if !ok {
		return nil
	}
	return st.children.Peek()
}
