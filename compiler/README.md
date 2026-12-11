# vuemygo：模板编译成 Go

`node compiler/vuemygo.mjs App.vue --out app_gen.go`

一个 `.vue` 文件的两半从不同的地方来，这是整个想法：

| 块 | 去处 | 为什么 |
| --- | --- | --- |
| `<template>` | 编译成 Go 语句（这个编译器） | 模板是声明式的，和 mygo 的响应式正好对上 |
| `<script lang="go">` | **原样粘贴** | 逻辑本来就是 Go，不需要翻译 |

于是产物里没有 JS 运行时、没有帧通道、没有事件协议：**模板里的表达式就是 mygo 的订阅，点击就是一次 Go 函数调用。**

## 生成出来的样子

```vue
<column gap="12" padding="20">
  <text>{{ status() }}</text>
  <input value="draft" placeholder="要做什么" />
  <button @click="add()">Add</button>
  <text v-if="len(items.Get()) == 0">还没有待办。</text>
  <card v-for="t in items.Get()" item-type="Todo" :key="t.ID">
    <switch checked="t.Done" label="" />
    <text>{{ t.Title }}</text>
  </card>
</column>
```

```go
ui.Column().Style(s.Width(s.Fill), s.Gap(12), s.Padding(20), ...).Children(func() {
	ui.Text(func() string { return fmt.Sprint(status()) }).Style(...)
	ui.TextInput(draft).Placeholder("要做什么")
	ui.PrimaryButton("Add").OnClick(func() { add() })
	ui.Show(func() bool { return len(items.Get()) == 0 }, func() { ... })
	ui.For(func() []Todo { return items.Get() }, func(t Todo) string { return fmt.Sprint(t.ID) }, func(t Todo) {
		ui.Switch(t.Done, "")
		ui.Text(func() string { return fmt.Sprint(t.Title) }).Style(...)
	})
})
```

跑一下：

```bash
node compiler/vuemygo.mjs examples/todo/App.vue --out examples/todo/app_gen.go
go run ./examples/todo
```

![todo](todo.png)

三件事在同一张图里成立，而且都不是「桥接」出来的：

- **输入框**：`value="draft"` 命名一个 `*ui.Signal[string]`，`ui.TextInput` 自己就是双向绑定——没有 `v-model` 的代码生成，也没有 `input` 事件；
- **每行的开关**：`checked="t.Done"` 绑到那一行自己的 signal，勾一下就改了那一行的状态；
- **计数**：`{{ remaining() }}` 读的是每一行的 `Done`，所以勾掉一项，`未完成 2` 立刻变成 `1`——没有事件、没有重画整棵树。

## 映射

| Vue | Go |
| --- | --- |
| `column` `row` `card` `scroll` `divider` `spacer` | 同名控件，`gap`/`padding` 变成样式属性 |
| `text` `heading` `caption` `badge` `button` | `ui.Text` / `ui.Badge` / `ui.PrimaryButton`…，`variant="outline"` 换普通按钮 |
| `input` `switch` `select` | `ui.TextInput(sig)` / `ui.Switch(sig, label)` / `ui.Select(sig, opts)`——**信号名即绑定** |
| `{{ expr }}` | `func() string { return fmt.Sprint(expr) }`（闭包 = 订阅） |
| `v-if="expr"` | `ui.Show(func() bool { return expr }, …)` |
| `v-for="x in list" item-type="T" :key="expr"` | `ui.For(func() []T { return list }, func(x T) string { … }, func(x T) { … })` |
| `@click="stmt"` | `.OnClick(func() { stmt })` |

## 两个必须知道的规则

**1. `Get()` 是订阅，`Peek()` 是只读。** 模板里的表达式会被放进闭包，闭包里读 signal 才会让控件在变化时更新。`v-if="len(items.Peek()) == 0"` 只会求值一次——它永远不会变回 false。

**2. 列表要写成闭包传进 `For`。** 编译器把 `v-for="x in items.Get()"` 变成 `ui.For(func() []Todo { return items.Get() }, …)`，不是 `ui.For(items.Get(), …)`。后者在构建时就把列表读掉了，加一行不会重新排。编译器已经这么做了，但如果你手写生成物，记住这条。

## 现在还不支持的

- `v-else` / `v-else-if`、`:class`、`v-model`（不需要：绑定直接写 `value="sig"`）、组件拆分（`<MyCard/>`）、slot。
- 表达式就是 Go：`{{ }}` 里写 `t.Title`、`strings.ToUpper(x)` 都行，因为它是原样粘贴进生成的 Go 里。
- 模板里的属性只有 `gap`/`padding`/`fontSize`/`variant`/`placeholder`/`label`/`value`/`checked`/`options`；别的会被忽略（下一步该报错）。

## 为什么这条路比帧通道小

| | 帧通道（`Renderer`） | 模板编译 |
| --- | --- | --- |
| 运行时 | 插件进程 + 帧协议 + 每帧整树 | 无 |
| 状态归属 | 两方会写一个值 → 需要 `rev` 协议 | 单写者，无需协议 |
| 校验 | 帧是不可信输入 → 白名单 + 限额 | 生成的是可信代码，编译期就检查 |
| 跨进程 | 订阅 / 重连 / 合并 | 没有进程边界 |
| 代价 | 半套基础设施 | 一个模板编译器（本文件 300 行） |

代价从「运行时协议」换成了「编译期翻译」，而后者小得多。它放弃的前提只有一个：**作者要会 Go**。
