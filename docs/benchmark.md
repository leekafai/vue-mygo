# Benchmark：vue-mygo vs webview

> 2026-12-11，Windows 11，i3-13100（4P+8T）/ 15.68 GB，node v26.7.0，WebView2 158.0.4370.61，mygo `v1.0.0-beta.10`。
> 对照组是同一个插件用两种界面写：`frames`（本库，原生控件）vs `webview`（Vue 页面）。
> 所有数字都是现跑的；原始命令与输出见 vala 仓库 `research/perf/REPORT.md`（该分支已归档）。

## 0. 一张表

| 项 | frames（本库） | webview | 能直接比吗 |
| --- | --- | --- | --- |
| 冷启动到「有内容」 | **583 ms**（n=5，563–591） | **871 ms**（n=5，835–905，到 `shows`） | **不能**，见 §1 |
| 交互往返 p50 / p95 / max | **7.54 / 11.01 / 12.85 ms**（n=50） | 页内更新 0.04–0.06 ms | **不能**，见 §2 |
| 内存（进程树 RSS） | **552 MB** | **626 MB** | 能 |
| └ msedgewebview2 组 | 373.8 MB（6 进程） | 456.3 MB（7 进程） | 能 |
| └ node 插件宿主 | 68.3 MB | 62.6 MB | 能 |
| 一次交互传输量 | 1.4 KB（1 条）→ 22.8 KB（50 条） | 0 B（页面已加载） | 不同口径 |
| 一次性加载量 | `main.js` 1.44 MB | 页面 139 KB | 不同口径 |
| Go 侧 `Decode` | **40.2 µs/帧**（23,050 B/op，313 allocs） | — | frames 独有 |

## 1. 冷启动：583 vs 871 不是「快 1.5 倍」

拆开看 frames 的 590 ms：

| 阶段 | 时间 |
| --- | --- |
| 进程启动 → 找到 valadash 插件 | 141 ms |
| → 帧窗口建起来 | 275 ms（+134） |
| → 订阅上帧（这段里 daemon 把插件宿主拉起来：node 冷启动 + `better-sqlite3` 的 `.node`） | 551 ms（**+276**） |
| → 第一帧画进窗口 | **590 ms**（+39） |

webview 的 905 ms：

| 阶段 | 时间 |
| --- | --- |
| 进程启动 → 决定「起插件、开它的窗口」 | 477 ms |
| → 插件宿主 ready（node 冷启动） | 744 ms（**+267**） |
| → `shows <url>`（容器把 URL 交给 WebView2） | **905 ms**（+161） |

**三条一起读**：

1. 两边的 node 宿主冷启动几乎一样贵（+276 vs +267）。差别在容器侧。
2. `shows` **不是「页面画完」**。WebView2 没有「加载完成并已绘制」的回调，容器只能知道它把 URL 递过去了。页面的 HTML/JS/CSS 下载、`new Vue().mount()`、首屏布局都发生在 `shows` 之后（静态服务器日志里，`shows` 之后才出现 `GET /`、`GET /assets/index-*.js`）。**905 是下界。**
3. frames 的 590 ms 是**真的画进了窗口**：日志就在 `Renderer.Render` 成功之后，而且命令最后落了 PNG（5 次字节数完全一致）。

## 2. 交互往返：7.54 vs 0.06 不能当「慢 100 倍」

### 2.1 frames：POST `/ui/event` → 新帧到达

```text
subscribed /ui/frames?window=frames-sqlite&since=0
frame bytes: 1 条=1376 2 条=1807 5 条=3100 20 条=9643 50 条=22783
input(填 draft) → 帧到达: n=50 min=2.83 p50=6.35 p95=9.49 max=12.70 mean=6.26 ms
click(Add) → 第一帧到达: n=50 min=3.42 p50=7.54 p95=11.01 max=12.85 mean=7.43 ms
POST /ui/event 自身响应: n=100 min=2.47 p50=5.55 p95=8.97 max=11.59 mean=5.64 ms
```

这条链路是：本机 HTTP → daemon 路由到插件的 `/_vala/rpc` → 插件里 Vue 刷一轮 + 把整棵树序列化 → 插件 `ui/frame` 通知回 daemon → daemon `Publish` → SSE 写出去 → 客户端读到。**不含绘制。**

「POST 自身响应」p50 5.55 ms 说明大头在「插件处理 + 答 RPC」，帧只再晚约 2 ms 到客户端。

独立复核（另一套脚本，n=30，DB 已热）：**p50 4.40 ms、p95 7.15 ms、max 7.88 ms**。同量级。

### 2.2 webview：页内一次 Vue 更新

页面自身的渲染耗时只能从页内量。做法：把构建好的 `ui/dist` 原样拷一份，只在 `index.html` 的 `</body>` 前加一个 `<script src="/harness.js">`（**应用代码一个字节没改**），量的是页面上真有的那一下——`<Input v-model="body">` 与旁边 `:disabled="add.busy || body.trim() === ''"` 的按钮。

```text
EVAL {"micro":{"n":50,"min":0,"p50":0.1,"p95":0.2,"max":0.2,"mean":0.088},"batchPerUpdate":0.061,"flips":true,"visibility":"hidden"}
EVAL {"micro":{"n":50,"min":0,"p50":0.1,"p95":0.3,"max":0.8,"mean":0.116},"batchPerUpdate":0.0485,"flips":true,"visibility":"hidden"}
EVAL {"micro":{"n":50,"min":0,"p50":0.1,"p95":0.2,"max":0.4,"mean":0.078},"batchPerUpdate":0.0415,"flips":true,"visibility":"hidden"}
EVAL {"micro":{"n":50,"min":0,"p50":0.1,"p95":0.2,"max":0.3,"mean":0.076},"batchPerUpdate":0.0515,"flips":true,"visibility":"hidden"}
```

- 单次样本落在 `performance.now()` 的分辨率地板上（Chromium 100 µs）：p50 0.1 ms。
- 另做 200 次连发批测取平均：**每次 0.0415–0.061 ms（≈40–60 µs）**。这个数不在地板上。

**口径**：这是「页内 Vue 状态更新 + DOM patch」，**不含任何 HTTP 往返**。frames 的 7.54 ms 是「POST 发出 → 帧到达」，含 HTTP→daemon→插件→daemon→SSE，也不含绘制。**两者不是同一个东西。**

webview 那条链路的 HTTP + 数据往返本次**没测到**（页面由插件自己的 HTTP 服务器发，注入 harness 要改产品代码或上 CDP）。

## 3. 内存

`Start-Process` 起 `vala.exe`，等 3000 ms，从 `Win32_Process` 的 `ParentProcessId` 往下走整棵树求和（`WorkingSetSize`）。插件宿主是 daemon 的子进程，另外按命令行里的 `VALA_HOME` 找出来加进去。

| 场景 | 总计 | vala.exe | msedgewebview2 | node 宿主 | valad.exe |
| --- | --- | --- | --- | --- | --- |
| 只有 daemon | **18.5** | — | — | — | 18.5 |
| daemon + frames 窗口 | **552**（546.7–556.9，n=4） | 90.8 | 373.8（6 进程） | 68.3 | 18.6 |
| daemon + webview 窗口 | **626**（624.9–635.2，n=4） | 88.4 | 456.3（7 进程） | 62.6 | 18.8 |

**省 74 MB（12%）。** 但 552 MB 里有 373.8 MB 是容器自己的首页 webview——**WebView2 这个依赖一条路都躲不掉**。用 frames 换来的不是「没有 webview」，是「多一套渲染栈」。

## 4. 两个假数字（值得记）

### 4.1 测量工具本身可以是被测对象

一开始用同一个 node 进程的 `fetch` 同时做 SSE 订阅和 POST，undici 的连接池把 POST 排到那条永不结束的流后面，**凭空造出 300–500 ms 假延迟**（`POST=224..410ms`）。同一时刻用 curl 订阅、POST 只要 1.9–4.1 ms。

最终版：SSE 用长连接，POST 用 `agent: false` 的新 socket。

### 4.2 WebView2 的用户数据目录是「每台机器一个」

默认配置下，新窗口会并进用户已运行的浏览器进程组——第一次量出 `msedgewebview2 n=0`，数字是假的。改用私有 `WEBVIEW2_USER_DATA_FOLDER` 才有那 373/456 MB。

## 5. 三条硬空白

1. **webview「页面画完」的真实时间**：`shows` 之后才下载页面，WebView2 无加载完成回调，容器无从得知首屏可见——871 ms 是下界。
2. **webview 的 HTTP 往返**：页内渲染 0.04–0.06 ms 不含 HTTP；要测得改产品代码或上 CDP。所以 **7.54 vs 0.06 不能当「慢 100 倍」用**。
3. **Go 侧 `Render` 一帧的耗时**：`Renderer.View` 需要真实 mygo view，隔离跑会 `panic: ui.Show made outside a view`；没为测量给库加注入点。

## 6. 结论

- **frames 值得选**：交互 7.5 ms 含完整往返；窗口里没有 Chromium 渲染进程；界面代码与数据同进程。瓶颈**不是速度**，是词汇表。
- **webview 值得选**：想画什么就画什么、139 KB 一次性加载、组件库直接用。代价是每窗口一个渲染进程、WebView2 是系统级依赖、**冷启动没有「画完」这个信号**。
- **两者都不是零成本**：容器首页那 ~370 MB 谁也躲不掉。

绘制（paint）在两列里都不含，web 场景的 `visibilityState` 一直是 `hidden`（页面其实没合成）——所以这些数字**不能用来判断「看起来卡不卡」**，只能判断链路开销。
