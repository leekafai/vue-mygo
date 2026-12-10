// A window drawn from frames: two trees arrive, one window stays — and a scroll
// that scrolls.
//
// Run it with `go run ./cmd/demo`. It writes a PNG of the window to the
// temporary directory and prints where.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	vf "github.com/leekafai/vue-mygo"
)

type events struct{}

func (events) SendEvent(node, kind string, payload any) {
	fmt.Printf("event node=%s kind=%s payload=%v\n", node, kind, payload)
}

// rows is the list a frame carries: as many rows as n, keyed so that a later
// frame keeps the controls (and with them the scroll position) it already has.
func rows(n int) []vf.Node {
	out := make([]vf.Node, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, vf.Node{
			Key:  fmt.Sprintf("item-%d", i),
			Tag:  "text",
			Text: fmt.Sprintf("row %d — a line of type that has to keep its height", i),
		})
	}
	return out
}

// frame builds the tree a Vue renderer would send for tick n. Only n matters:
// keys are stable, so the list grows by one and nothing else is rebuilt.
func frame(n int) vf.Node {
	return vf.Node{
		Key:   "root",
		Tag:   "column",
		Props: map[string]any{"gap": 10.0, "padding": 16.0},
		Children: []vf.Node{
			{Key: "title", Tag: "heading", Text: "vue-mygo"},
			{Key: "sub", Tag: "caption", Text: fmt.Sprintf("frame %d — values by signal, structure by key", n)},
			{Key: "actions", Tag: "row", Props: map[string]any{"gap": 8.0}, Children: []vf.Node{
				{Key: "count", Tag: "text", Text: fmt.Sprintf("rows: %d", n)},
				{Key: "add", Tag: "button", Text: "ADD-ONE", Events: []string{"click"}},
				{Key: "reset", Tag: "button", Text: "RESET-TWO", Props: map[string]any{"variant": "outline"}, Events: []string{"click"}},
			}},
			{Key: "name", Tag: "input", Props: map[string]any{"placeholder": "type here", "value": "", "rev": 0.0}, Events: []string{"input"}},
			{Key: "list", Tag: "scroll", Props: map[string]any{"gap": 6.0}, Children: rows(n)},
		},
	}
}

func main() {
	r := vf.New(events{})
	content := ui.View(func() {
		if err := r.View(frame(1)); err != nil {
			fmt.Println("view:", err)
		}
	})
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:   "vue-mygo",
			Width:   560,
			Height:  420,
			Content: content,
		})
		go func() {
			time.Sleep(700 * time.Millisecond)
			// A frame is data: write the signals on the main thread's ordinary
			// callback, then ask for a repaint. Writing inside win.Update's
			// callback would be "writing while a body runs", which mygo refuses
			// to treat as a state change.
			mygo.RunOnMain(func() {
				if err := r.Render(frame(6)); err != nil {
					fmt.Println("render:", err)
				}
				win.Invalidate()
			})
			time.Sleep(400 * time.Millisecond)
			// The scroll position belongs to the user, so a frame does not carry
			// it: the host puts it back.
			mygo.RunOnMain(func() { r.ScrollTo("list", 0, 40) })
			time.Sleep(200 * time.Millisecond)
			img, err := win.CapturePage()
			if err == nil {
				path := filepath.Join(os.TempDir(), "vue-mygo.png")
				_ = os.WriteFile(path, img, 0o644)
				fmt.Println("screenshot:", path)
			}
			win.Update(func() { win.Close() })
		}()
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Println("run:", err)
	}
}
