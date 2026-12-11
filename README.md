# vue-mygo

把 **Vue 的组件树**画成 **mygo 原生控件**。Vue 跑在插件进程里，只把「一棵带 key 的树」过河；Go 侧按 key 保留式地更新控件，不重建。

```text
插件进程（node / V8）                     宿主进程（Go）
┌──────────────────────────┐             ┌──────────────────────────────┐
│ Vue runtime-core         │   帧（树）   │ Renderer.View  → 建一次      │
│  ref / computed / watch  │ ──────────▶ │ Renderer.Render → 只 Set 值  │
│  createRenderer(hostOps) │             │ 每层 ui.For → 按 key 保留    │
│   → 影子树 → 帧           │ ◀────────── │ 事件（click/input/…）        │
└──────────────────────────┘             └──────────────────────────────┘
```

> 这是从 [vala](https://github.com/leekafai/vala) 的一次探索里提炼出来的独立库。
> 它**不是**「在 Go 里跑 Vue 应用」，而是「Vue 模板/组件是原生界面的一种写法」。
> 为什么值得做、什么时候不值得，见 [docs/design.md](docs/design.md)；数字见 [docs/benchmark.md](docs/benchmark.md)（原始命令与输出在 [docs/benchmark-raw.md](docs/benchmark-raw.md)）。

## 它解决什么

原生控件的状态是**保留式**的（输入框有光标、列表有滚动位置、开关有动画），而 Vue 的渲染是**声明式**的（每次算出整棵树）。直接「每帧重建」会丢焦点、丢滚动、丢输入法组合。

这个库的全部设计就是让这两件事共存：

| 变化 | 怎么做 |
| --- | --- |
| 文本、输入值、开关、选中项、可见性、禁用 | 写 signal（`Set`），控件不动 |
| 列表增删（`v-for`） | 更新父容器的 key 列表，`ui.For` 只建/删变动的行 |
| 控件换了类型（同 key 换 tag） | 拒绝，带路径报错 |
| 形状（`gap`/`padding`/`fontSize`/`variant`/`placeholder`/`label`） | 变了就拒绝——形状是控件的身份，换形状 = 换 key |

于是「每帧发整棵树」是安全的：**树是数据，不是重建指令**。

## 快速开始

```bash
go get github.com/leekafai/vue-mygo
```

```go
package main

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	vf "github.com/leekafai/vue-mygo"
)

type events struct{}

func (events) SendEvent(node, kind string, payload any) {
	fmt.Printf("event %s %s %v\n", node, kind, payload)
}

func main() {
	r := vf.New(events{})
	content := ui.View(func() {
		_ = r.View(vf.Node{
			Key: "root", Tag: "column", Props: map[string]any{"gap": 10.0, "padding": 16.0},
			Children: []vf.Node{
				{Key: "title", Tag: "heading", Text: "hello"},
				{Key: "name", Tag: "input", Props: map[string]any{"placeholder": "your name", "rev": 0.0}, Events: []string{"input"}},
				{Key: "go", Tag: "button", Text: "Greet", Events: []string{"click"}},
			},
		})
	})
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{Title: "hello", Width: 420, Height: 260, Content: content})
		// 之后每一帧：主线程写 signal，然后 Invalidate。
		_ = win
	})
	_ = mygo.App.Run()
}
```

跑示例（会写一张 PNG 到临时目录）：

```bash
go run ./cmd/demo
```

![demo](docs/demo.png)

## 两种产物，一个仓库

| | 输入 | 运行时 | 逻辑写在哪 | 适合 |
| --- | --- | --- | --- | --- |
| **帧通道**（`Renderer`、`node.go`、`view.go`） | 一棵带 key 的树（JSON） | 插件进程里的 Vue | Vue / JS | 插件自己画窗口 |
| **模板编译**（`compiler/`） | 一个 `.vue` 文件 | **没有** | **Go** | 宿主窗口（配置、权限、设置） |

帧通道把「Vue 的树」搬到 Go 里画；模板编译干脆不要在运行时搬——**构建期就把模板变成 Go**，让 mygo 自己的响应式当运行时。

```bash
node compiler/vuemygo.mjs examples/todo/App.vue --out examples/todo/app_gen.go
go run ./examples/todo
```

![todo](docs/todo.png)

两者解决的是同一个问题的两端：一个是「作者只会 JS」，一个是「逻辑本来就在 Go」。见 [compiler/README.md](compiler/README.md)。

## 两半

**Go 侧（本仓库）**：`Node`、`Renderer`、`Decode`、`Coalescer`。

| 文件 | 内容 |
| --- | --- |
| `node.go` | `Node{key,tag,text,props,events,children}`、`Check`（tag 白名单 / 重复 key / 深度 64 / 2000 节点 / 文本 4096 / 事件名与 tag 匹配）、`Decode` |
| `view.go` | `Renderer.View`（首帧建一次）、`Renderer.Render`（只写值与 key 列表）、`ScrollTo`、`Text`/`Children`/`Nodes`（给探针读） |
| `coalesce.go` | 输入事件按 16 ms 合并（同 node 只发最后一个值，click 立即发，关闭时 Flush） |

**JS 侧（`js/`，参考实现）**：`renderer.ts` 是 `createRenderer` 的 12 个 host op，把 Vue 的 vnode 树变成影子树再序列化成帧；`frame.js` 是 `Check` 的镜像（插件构建期与自检脚本共用一份规则）。

## 控件词表（14 个）

| 类 | `tag` |
| --- | --- |
| 容器 | `column` `row` `card` `scroll` |
| 占位 | `divider` `spacer` |
| 文本 | `text` `heading` `caption` `badge` |
| 交互 | `button` `input` `switch` `select` |

不在表里的 tag 会被拒绝并点名（`unknown control "table"`），而不是画成一个空盒子。

## 值谁说了算：`rev`

一个控件的值有两方会写：用户（打字、拨开关）和插件（下一帧）。宿主分不清，所以帧把「这是我的意见」写成 `rev`：

| 帧的 `rev` | 行为 |
| --- | --- |
| 不存在 | 插件对这个值没意见，不写——用户打的字活过每一帧 |
| 等于宿主 `rev` | 回声，不写——窗口不和自己拔河 |
| 不同 | 写值，宿主 `rev = frameRev` |

**清空输入框 = `value: ""` + `rev + 1`**，不需要换 key，输入框因此不丢焦点。插件的责任只有一条：收到事件把 payload 里的 `rev` 存下、下一帧带回。

## 三条硬约束

1. **窗口只建一次。** 不要用 `ui.Dynamic` 包住树——父节点一重跑，键控子树跟着重建，输入框焦点就没了（实测过，见 `docs/design.md`）。
2. **写 signal 要在普通主线程回调里**，不能在 `win.Update` 的构建回调里。mygo 会报 `writes a signal while a body runs`。
3. **`scroll` 的高度必须由宿主给确定高度。** `ScrollView` 的滚动范围来自 `Grow` 拿到的剩余高度；祖先高度 auto 时它退化成内容高度，列表就被压成一条。

## 状态

- 14 个控件、rev 协议、输入合并、滚动、回收（缺席 120 帧的 key）都有测试。
- 未做：`tabs`/`table`/`dialog` 等容器控件、`class`/`style`（刻意不做）、真实 IME 组合输入的端到端验证、`-race`（本机没 gcc）。
- 这是**技术储备**，不是产品：为什么、什么情况下值得用，见 [docs/design.md](docs/design.md)。

## 许可

MIT
