# 设计：为什么是「整树快照 + key 复用」

> 2026-12-10/11，从 vala 的探索里提炼。所有结论都是实测出来的，不是设计出来的；被推翻的判断也留着。

## 0. 一句话

**Vue 负责「树是什么」，mygo 负责「谁还在、谁走了」。**

Vue 每次算出整棵树；Go 侧按 key 判断哪些控件能留、哪些要建、哪些要走。这样「每帧发整棵树」是安全的——树是数据，不是重建指令。

## 1. 先否掉三条路

### 1.1 A2UI 文档当中间层（不做）

vala 已有的 A2UI 用 `dataModel` + `{"path": "/a/b"}` 绑定。那是为「宿主里没有 JS」设计的：状态在文档里，求值靠宿主。

Vue 已经有响应式。再过一层 path 绑定等于把状态搬两次，`v-if`/`v-for` 还要另造求值器。**表达力退化，不是提升。**

### 1.2 op 流直通（create/patch/insert/remove，不做）

mygo 没有游离节点：元素在构造时就挂到当前父节点，没有「先创建、后插入」的宿主模型。要让 op 流成立，得先给 mygo 加 detach/attach，成本远超收益。

### 1.3 快照 = 整树重建（不做）

每次重建会丢输入框光标、滚动位置、焦点。这是 Flutter 早期和 RN 老版本的坑。

**采用：整树快照 + key 复用。**

## 2. 三次实验

### 2.1 `ui.For` 是键控的（成立）

```text
make row 1
make row 2
--- add row 3 ---
make row 3                      ← 只新增，row 1/2 没有重建
row 1 text still: typed by the user
```

`ui.For(items, key, row)` 的文档写明：key 留下的行**保留并移动**，同 key 的 item 变了才重建。这就是 Vue keyed diff 的 Go 对应物。

### 2.2 `Dynamic` 包住父节点会重建整棵子树（不成立，必须避开）

本意是「父刷新、子键控保留」：

```go
ui.Dynamic(func() {
    ui.Text(...)
    ui.DynamicOn(func() string { return "input-1" }, func(string) {
        ui.TextInput(typed)      // 期望：父重跑时它被保留
    })
})
```

实测 `build input` 打印了 **4 次**（首帧 + 3 次 tick）——父节点一重建，键控子节点跟着重建，输入框焦点就没了。

**所以窗口不能「每帧重建」，也不能用 `Dynamic` 包住整棵树。** 这条如果不试出来，渲染器写到最后会发现输入框永远留不住。

### 2.3 构建一次 + `For` + signal（成立，这是结论）

```text
build row a
build row b
--- update label a (no rebuild expected) ---     ← 文本变了，0 次 build row
--- add row c ---
build row c                                     ← 只建新行
row a typed: typed by the user                  ← 输入值保留
```

三条不变量：

1. **控件只建一次**，除非它的 key 是新出现的。
2. **值永远走 signal**：文本、输入值、开关、选中项、可见性、禁用、loading。
3. **结构变化只发生在 key 列表上**，`ui.For` 保证其它行不动。

## 3. 一帧到来时到底做什么

```text
Render(tree):
  for each node by key:
     if key is new        → 建它的 state（signals），加进父层的 key 列表
     if key is gone       → 从父层 key 列表移除
     if key stays         → Set 文本 / 值 / 选中 / 可见 / 禁用（不重建）
     if tag changed       → 拒绝（结构变了）
     if shape changed     → 拒绝（形状是控件的身份）
  parent key list changed → ui.For 增删行（其它行不动）
```

## 4. 值谁说了算：`rev`

### 4.1 问题

一个输入框的值有两方会写：用户打字，和插件推的下一帧。宿主分不清「这一帧的值是插件改的」还是「插件把我刚发出去的值原样送回来」。

最初的启发式是「只有非空且不同才替换」。它的副作用是：**帧永远清空不了输入框**。插件只好换 key 来假装清空，而换 key 会让输入框失去焦点——为了清空一个框，付掉焦点。

### 4.2 解法

给控件一个逻辑时钟 `rev`：

| 帧的 `rev` | 行为 |
| --- | --- |
| 不存在 | 插件对这个值没意见，不写——用户打的字活过每一帧 |
| 等于宿主 `rev` | 回声，不写——窗口不和自己拔河 |
| 不同 | 写值，宿主 `rev = frameRev` |

**清空 = `value: ""` + `rev + 1`。** 插件的责任只有一条：收到事件把 payload 里的 `rev` 存下、下一帧带回。

### 4.3 为什么不用 `ui.Watch` 做交互控件的回调

mygo 的 `Element.OnChange` 就是「用户改的」语义——它在控件自己的 handler 里触发，App/帧 `Set` signal 时**不**触发。

Watch 路线是在信号值上重新推断「这是不是用户改的」，会出现「用户拨回帧上次写过的值 → 被当成回声吞掉」的洞；`OnChange` 没有这个洞。

## 5. 踩过的坑（都写进了代码注释）

### 5.1 `ScrollView` 的高度必须由宿主给

`ui.ScrollView()` 的滚动范围来自 `Grow` 拿到的剩余高度。**祖先高度 auto 时它退化成内容高度**——列表被压成一条，文字被裁成行高。

第一次的「修复」是把它换成 Fill 高度的 `Column`（不滚了），那是错的。真正的修法：帧根与外层之间**每一层都给确定高度**（`Height(Fill) + MinHeight(0)`）。

### 5.2 写 signal 不能在 `win.Update` 的构建回调里

mygo 会报 `writes a signal while a component's body, a memo or an effect runs`。正确写法：主线程普通回调里 `Render`，再 `Invalidate`。

### 5.3 一个 variant 按钮被画了两次

`control()` 里原本是「先建 primary，再按 variant 换成普通」：

```go
el = ui.PrimaryButton(st.text)
if variant != "default" { el = ui.Button(st.text) }   // 第一个已经挂上去了
```

两个都 append 到了父节点，于是带 variant 的按钮出现两次（一次主色、一次描边）。修法：**先决定，再建**。这个 bug 是在把库从 vala 里抽出来、用 demo 截图时发现的——`go test` 通过不代表画对了。

### 5.4 测量工具本身可以是被测对象

做 benchmark 时，用同一个 node 进程的 `fetch` 同时做 SSE 订阅和 POST，undici 的连接池会把 POST 排到那条永不结束的流后面，**凭空造出 300–500 ms 假延迟**（同一时刻 curl 订阅下 POST 只要 1.9–4.1 ms）。

## 6. 边界：什么做不到

| 做不到 | 为什么 |
| --- | --- |
| `class` / `style` / CSS 级联 | 原生没有 CSS。给了兼容层就等于承诺一个实现不了的样式系统 |
| `v-html` | 原生没有富文本渲染约定 |
| `<Transition>` 的 1:1 | 用控件级动画（motion token），不做布局补间 |
| `<Teleport>` | 映射成「新窗口或 overlay」，不是 DOM 移动 |
| 任意自定义指令 | 特定能力（focus、shortcut）做成 prop |
| 表格 / 图表 / SVG | 要么加控件，要么做不到。这是词表问题，不是渲染器问题 |

**保留的 Vue 能力**：组件、props/emit/slots、provide/inject、组合式函数、`computed`/`watch`、async setup、`v-if`/`v-for`(keyed)/`v-model`、生命周期。一句话：**JS 侧的一切保留，渲染侧的一切重新设计。**

## 7. 什么时候值得用（诚实版）

**值得**：

- 需要一个**不依赖 WebView2** 的构建（企业内网锁死、Linux 上没有 webkit2gtk、绿色包）。
- 界面是「表单 + 列表 + 设置」这类**声明式**窗口，逻辑本来就该在 Go 或插件进程里。
- 在意**无障碍**：原生控件的焦点/读屏支持是真的，webview 里要靠 ARIA 补。

**不值得**：

- 只是想「比 webview 快一点」。实测交互 7.5 ms 对 webview 的 10–20 ms，人眼分不出来。
- 想「省内存」。如果容器自己的首页就是 webview，那 370 MB 躲不掉，省下的只有 12%。
- 需要画表格、图表、富文本、复杂动效。词表的税是永久的。

**一句话**：工程做对了，赌注要看路线图。没有「零 WebView2」这个目标，它就是为不存在的需求造基础设施。
