// The window this component becomes. Everything in view comes from App.vue
// through `vuemygo`: no JS runtime, no frame channel, no event protocol — the
// template became Go and this file only opens a window over it.
//
// Regenerate after editing the template:
//
//	node ../../compiler/vuemygo.mjs App.vue --out app_gen.go
//	go run .
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:   "todo — Vue template, Go build",
			Width:   520,
			Height:  460,
			Content: ui.View(func() { View() }),
		})
		go func() {
			// Drive it the way a person would, through the same signals the
			// template bound: typing is a signal write, a click is a function
			// call, a switch is a signal write.
			time.Sleep(700 * time.Millisecond)
			mygo.RunOnMain(func() { draft.Set("写一个模板编译器") })
			mygo.RunOnMain(func() { add(); win.Invalidate() })
			mygo.RunOnMain(func() { draft.Set("然后把它删掉") })
			mygo.RunOnMain(func() { add(); win.Invalidate() })
			mygo.RunOnMain(func() { draft.Set("勾掉一项") })
			mygo.RunOnMain(func() { add(); win.Invalidate() })
			time.Sleep(150 * time.Millisecond)
			mygo.RunOnMain(func() {
				if list := items.Peek(); len(list) > 0 {
					list[0].Done.Set(true)
				}
				win.Invalidate()
			})
			time.Sleep(400 * time.Millisecond)
			img, err := win.CapturePage()
			if err == nil {
				path := filepath.Join(os.TempDir(), "vue-mygo-todo.png")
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
