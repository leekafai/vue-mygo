package vuemygo

// Typed text arrives one keystroke at a time, and an input method turns one
// word into a dozen of them: every intermediate value ("n", "ni", "nih",
// "niha"…) is a value nobody chose. Sending each one is a round trip that makes
// the plugin compute and push a frame the window then redraws, so a person
// typing a word pays for every keystroke twice.
//
// So the window folds typed values: at most one send per node per
// InputWindow, carrying the last value. A press is not folded — a click is
// the person's whole decision, and holding it back would only make the window
// feel slow.
//
// The folding is a plain structure on purpose — no window, no daemon, no
// knowledge of who receives the event — so what it does with five quick
// keystrokes is a unit test rather than something to watch in a window.

import (
	"sync"
	"time"
)

// InputWindow is how long a typed value is given to be finished: one frame
// at 60 Hz. Short enough that a value is never visibly late, long enough that a
// composing input method collapses into the word it typed.
//
// The window opens with the first value and does not slide: text typed
// continuously is sent every InputWindow instead of waiting for a pause,
// which is what keeps a long IME session at a steady one send per frame rather
// than none until the person stops (a debounce, and a window that looks frozen).
const InputWindow = 16 * time.Millisecond

// EventInput is the kind of event that is folded. Everything else — a
// click, and whatever a tree sends next — goes at once.
const EventInput = "input"

// Coalescer folds input events by node: one send per node per window, the last
// value. Safe for use from the window thread and from its own timers, which is
// why the state is behind a mutex: the window folds from its thread, and a
// flush can arrive from the subscription's goroutine.
type Coalescer struct {
	window  time.Duration
	mu      sync.Mutex
	pending map[string]*foldedInput
}

// foldedInput is one node's wait: the newest value, who to send it to, and the
// timer that ends the wait.
type foldedInput struct {
	payload any
	post    func(node string, payload any)
	timer   *time.Timer
}

// NewCoalescer makes a folder whose window is window wide.
func NewCoalescer(window time.Duration) *Coalescer {
	return &Coalescer{window: window, pending: map[string]*foldedInput{}}
}

// Event takes one event from the window. An input waits out its node's window
// and replaces whatever that node was already going to send; anything else is
// sent at once.
//
// post is captured per value, not per Coalescer: the caller binds who receives
// it (which daemon, which window) when the event happens, so a value typed
// before a daemon restart goes where the events around it went.
func (c *Coalescer) Event(node, kind string, payload any, post func(node string, payload any)) {
	if kind != EventInput {
		post(node, payload)
		return
	}
	c.mu.Lock()
	if f := c.pending[node]; f != nil {
		// Tail coalescing: the batch keeps its deadline and takes the newest
		// value, so five keystrokes inside one window are one send.
		f.payload, f.post = payload, post
		c.mu.Unlock()
		return
	}
	f := &foldedInput{payload: payload, post: post}
	c.pending[node] = f
	f.timer = time.AfterFunc(c.window, func() { c.Fold(node) })
	c.mu.Unlock()
}

// fold ends one node's window and sends what it holds.
func (c *Coalescer) Fold(node string) {
	c.mu.Lock()
	f := c.pending[node]
	delete(c.pending, node)
	c.mu.Unlock()
	if f == nil {
		return // flushed while this timer was on its way
	}
	f.post(node, f.payload)
}

// Flush sends everything waiting now, and stops folding: a window that is
// closing, or a subscription that has ended, must not take the last value
// typed into it.
func (c *Coalescer) Flush() {
	c.mu.Lock()
	waiting := c.pending
	c.pending = map[string]*foldedInput{}
	c.mu.Unlock()
	for node, f := range waiting {
		f.timer.Stop() // false when it already fired, and then fold sent it
		f.post(node, f.payload)
	}
}

// waiting counts the nodes still being folded. A probe asks it; nothing in the
// window decides by it.
func (c *Coalescer) waiting() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending)
}
