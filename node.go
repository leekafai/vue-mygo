// Package vueframe draws a Vue frame: the tree a Vue renderer produced for one
// window, bound to retained mygo controls by key.
//
// The rule that makes it work (measured in research/nested-keyed, 2026-12-10):
// a window is built ONCE, and every changing value is a signal bound to a
// control. A frame never rebuilds anything it can also update:
//
//	text / options / visible / disabled → signal Set
//	value / checked / selected → signal Set, only when the frame carries rev
//	a key that appeared                                                → build its control
//	a key that went                                                    → remove from its parent's list
//	a tag that changed under a key                                     → refused (structure changed)
//
// A scroll holds content taller than the room it was given, so its height has to
// come from outside: the window's body is as tall as the window, and a scroll
// fills the room the body's other controls leave. A host that wraps the tree in
// a column as tall as its content (an auto-height box around the frame) leaves
// the scroll as tall as its content too, and nothing scrolls; give that column a
// definite height instead.
//
// That is why ui.For is used for every parent's children: For keeps the rows
// whose keys stayed, so input focus, cursor and scroll survive a frame. It is
// also why nothing here wraps the tree in ui.Dynamic: a parent that re-runs
// recreates its whole subtree, keyed children included (the same experiment
// showed it), and input focus dies with them.
package vuemygo

import (
	"encoding/json"
	"fmt"
)

// Node is one control in a window frame.
//
// Key is what survives frames: the Vue vnode's key when it has one, otherwise
// the renderer's path. Tag is a semantic control name, never an HTML tag. Props
// are typed data (variant, placeholder, gap, options), not CSS. Text is the
// label of a leaf. Children are the controls below this one.
//
// Props holding a control's value (value, checked, selected) may also carry
// rev, the logical clock described in view.go: without it a frame does not own
// that value and the renderer leaves what the user did alone.
type Node struct {
	Key   string         `json:"key"`
	Tag   string         `json:"tag"`
	Text  string         `json:"text,omitempty"`
	Props map[string]any `json:"props,omitempty"`
	// Events names what this control reports ("click", "input"). It is metadata
	// for whoever reads a frame — a log line, a probe dump — not a permission:
	// the renderer wires the events a control's tag has, and Check refuses a
	// name that no control reports, so a frame cannot claim a handler it will
	// never get.
	Events   []string `json:"events,omitempty"`
	Children []Node   `json:"children,omitempty"`
	// Window is the window this frame belongs to. Only read at the root.
	Window string `json:"window,omitempty"`
}

// Limits keep a plugin from turning a frame into a denial of service: a tree
// is a few dozen controls, so anything past these is a bug, not a layout.
const (
	MaxDepth = 64
	MaxNodes = 2000
	MaxText  = 4096
)

// Tags is the control vocabulary. A tag not here is refused at parse time with
// the tag's name, rather than drawn as an empty box that looks like a layout
// bug. Growth is deliberate: every entry is a control with a state story.
var Tags = map[string]bool{
	"column": true, "row": true, "card": true, "scroll": true,
	"divider": true, "spacer": true,
	"text": true, "heading": true, "caption": true, "badge": true,
	"button": true,
	"input":  true, "switch": true, "select": true,
}

// Decode parses one frame and checks it against the limits. It reports the
// first problem with the node's path, so a plugin author can find the node that
// caused it instead of guessing.
func Decode(raw []byte) (Node, error) {
	var n Node
	if err := json.Unmarshal(raw, &n); err != nil {
		return Node{}, fmt.Errorf("frame is not a tree: %w", err)
	}
	if err := n.Check(""); err != nil {
		return Node{}, err
	}
	return n, nil
}

// Check validates a tree and its keys.
func (n Node) Check(path string) error {
	seen := map[string]bool{}
	err := n.walk(path, 0, seen)
	return err
}

func (n *Node) walk(path string, depth int, seen map[string]bool) error {
	if depth > MaxDepth {
		return fmt.Errorf("%s: deeper than %d", path, MaxDepth)
	}
	if len(seen) >= MaxNodes {
		return fmt.Errorf("%s: more than %d nodes", path, MaxNodes)
	}
	at := path + "/" + n.Tag
	if n.Tag == "" {
		return fmt.Errorf("%s: node has no tag", at)
	}
	if !Tags[n.Tag] {
		return fmt.Errorf("%s: unknown control %q", at, n.Tag)
	}
	if n.Key == "" {
		return fmt.Errorf("%s: node has no key", at)
	}
	if seen[n.Key] {
		return fmt.Errorf("%s: key %q is used twice", at, n.Key)
	}
	seen[n.Key] = true
	if len(n.Text) > MaxText {
		return fmt.Errorf("%s: text is %d bytes, over %d", at, len(n.Text), MaxText)
	}
	if n.IsLeaf() && len(n.Children) > 0 {
		return fmt.Errorf("%s: a %s has no children", at, n.Tag)
	}
	for _, name := range n.Events {
		if !EventNames[name] {
			return fmt.Errorf("%s: %q is not an event a control reports (want click, input or change)", at, name)
		}
		if !n.reports(name) {
			return fmt.Errorf("%s: a %s does not report %q; events are what the control's tag wires, not a claim", at, n.Tag, name)
		}
	}
	for i := range n.Children {
		if err := n.Children[i].walk(fmt.Sprintf("%s/%d", at, i), depth+1, seen); err != nil {
			return err
		}
	}
	return nil
}

// EventNames is every event a control in the vocabulary can report. A frame that
// names another one is refused rather than drawn as a control that looks
// pressable and is not.
var EventNames = map[string]bool{"click": true, "input": true, "change": true}

// reports says whether this control's tag wires the named event. It is the same
// table control() switches on: button → click, input → input, switch and select
// → change. Everything else reports nothing, and a frame that says otherwise is
// describing a handler the renderer will not install.
func (n Node) reports(event string) bool {
	switch n.Tag {
	case "button":
		return event == "click"
	case "input":
		return event == "input"
	case "switch", "select":
		return event == "change"
	}
	return false
}

// IsLeaf reports whether the control holds text instead of children.
func (n Node) IsLeaf() bool {
	switch n.Tag {
	case "text", "heading", "caption", "badge", "button", "divider", "spacer":
		return true
	}
	return false
}

// Str reads a string prop, with a default.
func (n Node) Str(name, def string) string {
	if v, ok := n.Props[name].(string); ok && v != "" {
		return v
	}
	return def
}

// Bool reads a boolean prop, with a default.
func (n Node) Bool(name string, def bool) bool {
	if v, ok := n.Props[name].(bool); ok {
		return v
	}
	return def
}

// Strings reads a string list prop (select options), with a default.
func (n Node) Strings(name string, def []string) []string {
	raw, ok := n.Props[name].([]any)
	if !ok {
		return def
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if str, ok := v.(string); ok {
			out = append(out, str)
		}
	}
	if len(out) == 0 {
		return def
	}
	return out
}
