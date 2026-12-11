<template>
  <column gap="12" padding="20">
    <heading>待办</heading>
    <caption>{{ status() }}</caption>

    <row gap="8">
      <input value="draft" placeholder="要做什么" />
      <button @click="add()">Add</button>
      <button variant="outline" @click="clear()">清空</button>
    </row>

    <row gap="8">
      <badge>{{ remaining() }}</badge>
      <badge>{{ total() }}</badge>
    </row>

    <divider />

    <scroll gap="8">
      <text v-if="len(items.Get()) == 0">还没有待办。</text>

      <card v-for="t in items.Get()" item-type="Todo" :key="t.ID">
        <row gap="10">
          <switch checked="t.Done" label="" />
          <text>{{ t.Title }}</text>
          <spacer />
          <button variant="ghost" @click="remove(t.ID)">删</button>
        </row>
      </card>
    </scroll>
  </column>
</template>

<script lang="go">
// The logic half of the component, and it is plain Go: the template above only
// names these values. There is no JS in a build of this, so nothing here has to
// be a serialisable subset of anything.

// Todo holds a signal per row: a switch bound to t.Done is two-way without an
// event, a protocol or a revision number.
type Todo struct {
	ID    int
	Title string
	Done  *ui.Signal[bool]
}

var (
	items = ui.NewSignalFunc([]Todo{}, sameTodos)
	draft = ui.NewSignal("")
	next  int
)

// sameTodos tells the signal when the list is unchanged: two slices with the
// same rows in the same order are the same list. Everything else (a signal per
// row) is what actually changes, so the rows never need rebuilding.
func sameTodos(a, b []Todo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Title != b[i].Title {
			return false
		}
	}
	return true
}

func add() {
	title := draft.Peek()
	if title == "" {
		return
	}
	next++
	items.Update(func(v []Todo) []Todo {
		return append(append([]Todo{}, v...), Todo{ID: next, Title: title, Done: ui.NewSignal(false)})
	})
	draft.Set("")
}

func remove(id int) {
	items.Update(func(v []Todo) []Todo {
		out := make([]Todo, 0, len(v))
		for _, t := range v {
			if t.ID != id {
				out = append(out, t)
			}
		}
		return out
	})
}

func clear() { items.Update(func([]Todo) []Todo { return nil }) }

// status, remaining and total read signals, so the controls showing them follow
// a change — including a switch flipped in one row, because remaining reads
// every row's Done.
func status() string { return "模板在构建期编成 Go：没有 JS 运行时，也没有帧。" }

func remaining() string {
	n := 0
	// Get, not Peek: these reads are the subscription. A control calling this
	// follows every row's Done, so flipping one switch updates the count.
	for _, t := range items.Get() {
		if !t.Done.Get() {
			n++
		}
	}
	return fmt.Sprintf("未完成 %d", n)
}

func total() string { return fmt.Sprintf("共 %d 项", len(items.Get())) }
</script>
