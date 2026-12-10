# frames vs webview：性能与体验实测

> 对照组：`examples/frames-sqlite`（界面是帧，原生控件画）vs `examples/native-sqlite`（界面是 webview 页面）。
> worktree `E:/code/vala/.worktrees/frame-channel`，分支 `feat/frame-channel`，commit `6bd230a`，2026-12-11 00:26–01:00。
> 全部数字都是这台机器上现跑出来的，原始命令与输出在下面每一节里；脚本在 `research/perf/`，原始日志在 `research/perf/out/`。
> 私有 `VALA_HOME=C:/tmp/vala-perf-home`，没碰用户真实数据目录。

## 环境

| 项 | 值 |
| --- | --- |
| CPU | 13th Gen Intel(R) Core(TM) i3-13100（4P+0E，8 线程） |
| 内存 | 15.68 GB |
| OS | Windows（Git Bash 5.2 作为 shell；测量脚本里 PowerShell 只用来采样进程） |
| node | v26.7.0 |
| Go | 本地 `go1.26.4`，构建实际用 toolchain `go1.27.3`（bench 栈里可见） |
| WebView2 运行时 | 158.0.4370.61（实际跑起来那份的路径；机器上还装有 157.0.4341.46 一份。页面 UA：`Chrome/158.0.0.0 ... Edg/158.0.0.0`） |
| daemon | `bin/valad.exe`，`--plugins-dir C:/tmp/vala-perf-home/plugins`，pid 13696，port 53062 |
| 两个插件 | 都是 `vala-cli build --no-compile` 打的 `output/`，再 `install --force` |

`frames-sqlite` 的 manifest 是 `keepAlive: always`（resident），`native-sqlite` 是 `keepAlive: never`。
**每一次冷启动测量前都先 `vala-cli plugins stop <id> --force`**，所以两个插件的 node 宿主都是冷的（含 `better-sqlite3` 的 `.node` 加载）；下面第 1 节的时间都含这段宿主启动。

---

## 0. 一张表

| 项 | frames-sqlite | native-sqlite（webview） | 口径（能不能直接比） |
| --- | --- | --- | --- |
| 冷启动到「有内容」 | **583 ms**（5 次中位，范围 563–591） | **871 ms**（5 次中位，范围 835–905） | **不可直接比**：frames 是「第一帧画进窗口」，webview 只是「把 URL 交给 WebView2」（不是画完）。两者都含 node 宿主冷启动 |
| 冷启动整条命令 | 766 ms（5 次中位，716–809，含 PNG 编码 + 退出） | —（窗口不自己退，读到 `shows` 就 kill） | frames 独有 |
| 交互往返 p50 / p95 / max | **7.54 / 11.01 / 12.85 ms**（n=50，click → 新帧到达） | **0.06 ms 每次更新**（n=200 批测）/ p50 0.1 ms、p95 0.2–0.4 ms（n=50×4） | **不同口径**：frames 含 HTTP→daemon→插件→daemon→SSE；webview 只含页内 Vue 更新，不含 HTTP、不含绘制 |
| 内存（窗口打开 3 s 后，进程树 RSS） | **552 MB**（中位，546.7–556.9，n=4 次） | **626 MB**（中位，624.9–635.2，n=4 次） | 同一口径（都是 daemon + 容器窗口 + 插件宿主 + 全部 WebView2 子进程） |
| └ 其中 msedgewebview2 进程组 | **373.8 MB**（中位，369.6–379，n=4，6 个进程：容器首页那一页） | **456.3 MB**（中位，455.1–465.1，n=4，7 个进程：首页 + 插件页） | 同一口径 |
| └ 其中 vala.exe | 90.8 MB（中位，90.3–91） | 88.4 MB（中位，88.2–88.5） | 同一口径 |
| └ 其中 node 插件宿主 | 68.3 MB（中位，68.1–68.5） | 62.6 MB（中位，62.4–62.8） | 同一口径 |
| └ 其中 valad.exe | 18.6 MB（单独量：18.5 MB） | 18.8 MB | 同一口径 |
| 一次交互的传输量 | 帧 1373 B（列表 1 条）/ 3089 B（5 条）；列表 50 条时约 22.8 KB（另一组同法抓的） | 0 B（页面已加载；交互只走一次 XHR/JSON） | 不同口径：帧是「每次重画整棵树」，页面是「一次性加载」 |
| 一次性加载量 | 插件 `main.js` 1,440,086 B（+ `output/` 28.6 MB，几乎全是 better-sqlite3 的 8 份 prebuild） | 页面 3 个文件 138,742 B（JS 114,846 / CSS 23,309 / HTML 587） | 不同口径：一个是 node 侧代码，一个是浏览器侧代码 |
| Go 侧解码一帧 | **40.2 µs/帧**（`Decode`，200 次，23,050 B/op，313 allocs/op） | 不适用 | frames 独有 |
| Go 侧 Render 一帧 | **测不到**（需要真实 mygo view，见 §5） | 不适用 | frames 独有 |

---

## 1. 冷启动：进程起来 → 窗口有内容

脚本：`research/perf/coldstart.sh`。手法：`mkfifo` 给子进程的 stdout/stderr 当管道，主 shell 边读边打 `EPOCHREALTIME`（微秒）时间戳，所以每一行日志都有「进程启动 → 这一行到达」的毫秒数。

```bash
bash research/perf/coldstart.sh 5
```

```
frames #1: 第一帧=590 ms  整条命令=733 ms
frames #2: 第一帧=583 ms  整条命令=809 ms
frames #3: 第一帧=572 ms  整条命令=766 ms
frames #4: 第一帧=591 ms  整条命令=794 ms
frames #5: 第一帧=563 ms  整条命令=716 ms
web #1: shows 那一行=905 ms  读到即 kill（kill 在 1189 ms）
web #2: shows 那一行=894 ms  读到即 kill（kill 在 1160 ms）
web #3: shows 那一行=869 ms  读到即 kill（kill 在 1131 ms）
web #4: shows 那一行=871 ms  读到即 kill（kill 在 1127 ms）
web #5: shows 那一行=835 ms  读到即 kill（kill 在 1121 ms）
```

### frames 一侧的完整日志（第 1 次）

```
   141 ms | vala: the valadash plugin is valadash@local from C:\tmp\vala-perf-home\plugins\valadash
   185 ms | vala: drawing 3 fixture plugin(s), no daemon asked
   219 ms | vala: drawing 3 fixture plugin(s), no daemon asked
   275 ms | vala: frames-sqlite: its frame window is open
   551 ms | vala: frames-sqlite: subscribed to its frames after seq 0
   590 ms | vala: frames-sqlite: frame 203 became its window
   632 ms | CAPTURE C:/tmp/vala-perf-home/cold-1.png 720×640
   664 ms | vala: the valadash window is closing; 0 plugin window(s) are not its children and stay open
   694 ms | CAPTURE C:/tmp/vala-perf-home/cold-1.png
```

拆开看这 590 ms：

| 阶段 | 时间 |
| --- | --- |
| 进程启动 → 找到 valadash 插件 | 141 ms |
| → 帧窗口建起来（`its frame window is open`） | 275 ms（+134） |
| → 订阅上帧（这一段里 daemon 把停掉的插件宿主拉起来：node 冷启动 + better-sqlite3 的 .node） | 551 ms（**+276**） |
| → 第一帧画进窗口（`became its window`） | **590 ms**（+39） |
| → PNG 出来 / 退出 | 694 ms |

### webview 一侧的完整日志（第 1 次）

```
   109 ms | vala: no --daemon-bin; using the valad.exe next to this binary
   154 ms | vala: the valadash plugin is valadash@local from C:\tmp\vala-perf-home\plugins\valadash
   209 ms | vala: tray icon installed
   260 ms | vala: asking the daemon for plugins/list
   348 ms | vala: tray shows "daemon 运行中（pid 13696）"
   392 ms | vala: plugins/list answered 3 plugin(s) from daemon pid 13696; ...
   477 ms | vala: starting native-sqlite to open its page
   744 ms | vala: native-sqlite is ready on port 53657
   770 ms | vala: asking the daemon for plugins/list
   815 ms | vala: plugins/list answered 3 plugin(s) ... native-sqlite idle → ready :53657
   849 ms | mygo: ThrottlingOff of a page shown after the first one: ...
   905 ms | vala: native-sqlite shows http://127.0.0.1:53657/
```

| 阶段 | 时间 |
| --- | --- |
| 进程启动 → 决定「起插件、开它的窗口」 | 477 ms |
| → 插件宿主 ready（node 冷启动 + better-sqlite3） | 744 ms（**+267**） |
| → `shows <url>`（容器把 URL 交给 WebView2，窗口条画好） | **905 ms**（+161） |

**必须是三条一起读：**

1. 两边的 node 宿主冷启动几乎一样贵：frames 是 **+276 ms**（`frame window is open` → `subscribed`），webview 是 **+267 ms**（`starting` → `ready on port`）。所以「谁先有界面」的差别不在插件进程，而在容器那一侧。
2. `shows <url>` **不是「页面画完」**。WebView2 没有「加载完成并已绘制」的回调，容器只能知道它把 URL 递过去了。页面的 HTML/JS/CSS 下载、`new Vue().mount()`、首屏布局都发生在 `shows` 之后（`page-server.mjs` 的访问日志里，`shows` 之后才出现 `GET /`、`GET /assets/index-*.js`）。所以 905 ms 是一个**下界**：真实「看到内容」比它晚，晚多少本次没测到（见 §9）。
3. frames 一侧的 590 ms 是**真的画进了窗口**：`frame N became its window` 这行就在 `Renderer.Render` 成功之后（`ui/internal/browser/frameswin.go:327`），而且那条命令最后确实落了 PNG（`cold-1.png` 37,131 B，720×640，5 次跑出来的字节数完全一致）。

---

## 2. 交互往返：点一下 → 界面更新

### 2.1 frames：POST /ui/event → 新帧到达

脚本 `research/perf/frames-roundtrip.mjs`：一条长连接订阅 `GET /ui/frames?window=frames-sqlite&since=0`，另一条 `POST /ui/event`（每次新 socket）。每轮先发 `input` 填 draft，再发 `click` 点 `add`，量「POST 发出 → 那一帧的 `data:` 行读完」。

```bash
export VALA_HOME=C:/tmp/vala-perf-home
./bin/vala-cli.exe plugins stop frames-sqlite --force
rm -rf C:/tmp/vala-perf-home/workspaces/frames-sqlite@vala.dev   # 干净的库，列表从 0 条开始
./bin/vala-cli.exe plugins start frames-sqlite
node research/perf/frames-roundtrip.mjs 50
```

```
subscribed 53062 /ui/frames?window=frames-sqlite&since=0
first frame seq=99 kind=frame bytes=989
frame bytes: 1 条=1376 2 条=1807 5 条=3100 20 条=9643 50 条=22783
input(填 draft) → 帧到达: n=50 min=2.83 p50=6.35 p95=9.49 max=12.70 mean=6.26 ms
click(Add) → 第一帧到达: n=50 min=3.42 p50=7.54 p95=11.01 max=12.85 mean=7.43 ms
click(Add) → 新笔记出现在帧里: n=50 min=3.42 p50=7.54 p95=11.01 max=12.85 mean=7.43 ms
POST /ui/event 自身响应: n=100 min=2.47 p50=5.55 p95=8.97 max=11.59 mean=5.64 ms
```

读法：

- **p50 7.54 ms、p95 11.01 ms、max 12.85 ms**（n=50）。这一条链路是：本机 HTTP → daemon 路由到插件的 `/_vala/rpc` → 插件里 Vue 刷一轮 + 把整棵树序列化 → 插件 `ui/frame` 通知回 daemon → daemon `Publish` → SSE 写出去 → 客户端读到。**不含绘制**（没有窗口在画这一帧）。
- 「POST 自身响应」p50 5.55 ms 说明大头在「插件处理 + 答 RPC」，帧只再晚约 2 ms 到客户端。
- 这一次跑 100 条事件、约 150 帧、跨度约 15 s ≈ **10 帧/秒**，离 daemon 的限流（`FrameRate = 240/s`、`FrameBurst = 60`，`daemon/internal/frames/frames.go:41-47`）很远，**没有触发限流**，50 次样本也不用间隔；脚本里 `GAP_MS=60` 只是让每次的帧归属清楚。是否丢过帧没逐帧核对（按上面的速率不该发生）。

### 2.2 webview：页内一次 Vue 更新

页面自身的渲染耗时只能从页内量。做法：把构建好的 `ui/dist` 原样拷一份，只在 `index.html` 的 `</body>` 前加一个 `<script src="/harness.js">`（**应用代码一个字节没改**），`harness.js` 量的是页面上真有的那一下——`<Input id="body" v-model="body">` 与旁边 `:disabled="add.busy || body.trim() === ''"` 的按钮：

每次：改输入框的值 → 派发 `input` → 等 Vue 刷完 → 读按钮的 `disabled` 确认真的翻了（`flips: true` 是这条的校验）。

```bash
node research/perf/page-server.mjs 7401 C:/tmp/vala-perf-home/page &
export WEBVIEW2_USER_DATA_FOLDER=C:/tmp/vala-perf-home/WebView2-h1   # 每轮一个干净目录
./bin/vala.exe --url http://127.0.0.1:7401/ --eval "window.__perf"
```

4 次独立运行（每次 n=50，另加 200 次批测）：

```
EVAL {"micro":{"n":50,"min":0,"p50":0.1,"p95":0.2,"max":0.2,"mean":0.088},"batchPerUpdate":0.061,...,"flips":true,"visibility":"hidden"}
EVAL {"micro":{"n":50,"min":0,"p50":0.1,"p95":0.3,"max":0.8,"mean":0.116},"batchPerUpdate":0.0485,...,"flips":true,"visibility":"hidden"}
EVAL {"micro":{"n":50,"min":0,"p50":0.1,"p95":0.2,"max":0.4,"mean":0.078},"batchPerUpdate":0.0415,...,"flips":true,"visibility":"hidden"}
EVAL {"micro":{"n":50,"min":0,"p50":0.1,"p95":0.2,"max":0.3,"mean":0.076},"batchPerUpdate":0.0515,...,"flips":true,"visibility":"hidden"}
```

- 单次样本落在 `performance.now()` 的分辨率地板上（Chromium 100 µs）：p50 = **0.1 ms**、p95 = 0.2–0.4 ms、max 0.3–0.8 ms。
- 所以另做了 200 次连发的批测取平均：**每次 0.0415–0.061 ms（≈40–60 µs）**。这个数不在地板上，是可信量级。
- `visibility: "hidden"` 是容器窗口对 WebView2 的常态（`--url` 可见启动也报 hidden）。这意味着**这一页其实没有被合成/绘制**，所以这个数字里一定不含 paint —— 和 frames 那边「不含绘制」是同一件事，但原因不同。

**口径必须说清**：0.04–0.06 ms 是「页内 Vue 状态更新 + DOM patch」，**不含任何 HTTP 往返**。frames 的 7.54 ms 是「POST 发出 → 帧到达」，含 HTTP→daemon→插件→daemon→SSE，也不含绘制。两者不是同一个东西，**不能拿 7.54 和 0.06 说「frames 慢 100 倍」**：webview 那条链路的 HTTP + 数据往返这一段，本次**没测到**（页面由插件自己的 HTTP 服务器发，我没法往那里注入 harness；要测就得改产品代码或上 CDP）。

`research/perf/split-click.mjs` 留了一份当时的过程记录：一开始用同一个 node 进程的 `fetch` 同时做 SSE 订阅和 POST，undici 的连接池会把 POST 排到那条永不结束的流后面，凭空造出 300–500 ms 的假延迟（`POST=224..410ms`、而 curl 订阅时同样的 POST 只要 1.9–4.1 ms）。结论：**测量工具本身可以是被测对象**，最终版改成 SSE 用长连接、POST 用 `agent:false` 的新 socket。

---

## 3. 内存：窗口打开时的进程树 RSS

脚本 `research/perf/mem.ps1`：`Start-Process` 起 `bin/vala.exe`，等 3000 ms，再从 `Win32_Process` 的 `ParentProcessId` 往下走整棵树求和（`WorkingSetSize`）。插件宿主是 **daemon** 的子进程，不在 `vala.exe` 那棵树里，所以另外按命令行里的 `vala-perf-home` 找出来加进去。

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File research/perf/mem.ps1 -Mode daemon-only
powershell -NoProfile -ExecutionPolicy Bypass -File research/perf/mem.ps1 -Mode frames    # = --select frames-sqlite
powershell -NoProfile -ExecutionPolicy Bypass -File research/perf/mem.ps1 -Mode web       # = --select native-sqlite
```

### 三个场景（每场景 3–4 次，单位 MB）

| 场景 | 总计 | vala.exe | msedgewebview2 | node 宿主 | valad.exe |
| --- | --- | --- | --- | --- | --- |
| 只有 daemon | **18.5**（3 次一致） | — | — | — | 18.5（n=1 进程） |
| daemon + frames 窗口 | 546.7 / 547.6 / 555.5 / 556.9 → **中位 552** | 90.3 / 90.7 / 90.8 / 91 → **中位 90.8** | 369.6 / 369.8 / 377.7 / 379 → **中位 373.8**（6 进程） | 68.1 / 68.3 / 68.3 / 68.5 → **68.3** | 18.5–18.7 |
| daemon + webview 窗口 | 624.9 / 625.1 / 627.0 / 635.2 → **中位 626** | 88.2 / 88.3 / 88.5 / 88.5 → **中位 88.4** | 455.1 / 455.2 / 457.3 / 465.1 → **中位 456.3**（7 进程） | 62.4 / 62.4 / 62.7 / 62.8 → **62.6** | 18.8–19.1 |

### 明细（web 场景一次，含整棵树）

```
Name               ProcessId ParentProcessId RSS_MB
----               --------- --------------- ------
conhost.exe            46904           17104   10.6
msedgewebview2.exe     32908            9460   41.7     ← GPU / 合成
msedgewebview2.exe     37800            9460   21.7     ← utility
msedgewebview2.exe     17292            9460   69.8     ← 渲染进程之一
msedgewebview2.exe     38744            9460   69.9     ← 渲染进程之一
msedgewebview2.exe     22796            9460  114.3     ← 渲染进程之一
msedgewebview2.exe      9460           17104  126.8     ← 浏览器主进程（父是 vala.exe）
msedgewebview2.exe     32724            9460   10.8     ← crashpad
vala.exe               17104           14972   88.3
```

**怎么找的 WebView2，以及为什么差点量错：**

- `msedgewebview2.exe` 有 6–7 个，父进程是**浏览器主进程**（9460），主进程的父才是 `vala.exe`。只量 `vala.exe` 会把 370–460 MB 全漏掉。
- 更要紧的一条：WebView2 的用户数据目录默认是**每台机器一个**（`%LOCALAPPDATA%\vala\WebView2`，见 `ui/internal/uitest/probealign.go:41-42`）。这台机器上用户自己的 vala 正在跑，我起的新 `vala.exe` 会**并进那个已经存在的浏览器进程组**——第一次量出来 `msedgewebview2.exe n=0`，数字是假的。
- 所以采样前把 `WEBVIEW2_USER_DATA_FOLDER` 指到私有目录（mygo 和微软的加载器都认这个环境变量），这样这棵树才真的是这次测的那个窗口的。代价：那是一个空 profile，首启会比稳态略胖；**两个场景用的是同一套条件，所以列间比较是公平的，绝对值不要当稳态**：

### 增量怎么读

| 从「只有 daemon」到… | 总计增量 | 增量花在哪 |
| --- | --- | --- |
| + frames 窗口 | **+533 MB**（552 − 18.5） | 容器自己的首页是一个 webview（374 MB，容器首页那一页，与插件无关）、vala.exe 91 MB、node 宿主 68 MB |
| + webview 窗口 | **+608 MB**（626 − 18.5） | 首页那一页 374 MB **+ 插件页再多约 83 MB**、vala.exe 88 MB、node 宿主 63 MB |

两个真结论：

1. **frames 窗口本身不掏 WebView2 的钱，但也没省掉它**：容器首页是一页 webview，开任何窗口都带着那 370 MB。frames 省下的是「插件页那一个渲染进程」（约 +86 MB）。
2. **frames 把界面代码搬进了 node 进程**：frames 的宿主 68.3 MB，webview 的宿主 62.6 MB，而 webview 多出来的是约 83 MB 的 Chromium 渲染进程。净额还是 webview 贵 **+74 MB**（626 − 552），只是差价不像「一个浏览器 vs 没有浏览器」那么夸张。

---

## 4. 帧体积（frames 独有）

脚本 `research/perf/capture-frame.mjs`：从 `/ui/frames` 流里按列表条数抓帧，报「`data:` 负载字节」与「整条 SSE 事件字节」。

```bash
./bin/vala-cli.exe plugins stop frames-sqlite --force
rm -rf C:/tmp/vala-perf-home/workspaces/frames-sqlite@vala.dev
./bin/vala-cli.exe plugins start frames-sqlite
node research/perf/capture-frame.mjs 5
```

```
wrote frame-5.json (3089 bytes)
列表条数 → data: 负载字节 / 整条 SSE 事件字节
  1 条: 1373 / 1387
  2 条: 1802 / 1816
  3 条: 2231 / 2245
  4 条: 2660 / 2674
  5 条: 3089 / 3103
```

另一组（同样是真抓的，列表长到 50 条，笔记正文是 ASCII）：

```
frame bytes: 1 条=1376 2 条=1807 5 条=3100 20 条=9643 50 条=22783
```

- **一帧 ≈ 1.3 KB（1 条）+ 0.43 KB/条**：5 条 3.1 KB，20 条 9.6 KB，50 条 22.8 KB。每次交互都重传整棵树（没有 diff，`daemon/internal/frames/frames.go` 的注释说明了为什么：差分需要插件不拥有的稳定 id）。
- `data:` 负载里 3005 B 是 `tree`，其余约 84 B 是 `seq`/`at`/`kind`/`plugin` 外壳（`frame-5.json` 是 tree，`frame-5-envelope.json` 是整条负载）。
- 这些是**未压缩字节**：`daemon/internal/server/frames.go` 就是 `fmt.Fprintf(w, "data: %s\n\n", body)` 直接写明文，没有压缩层，所以这就是 socket 上真实走的量。

## 5. Go 侧渲染耗时（frames 独有）

`Decode`（json → Node 树 → `Check`：tag 白名单、key 唯一、深度、文本长度…）**测到了**；`Render` **测不到**，原因在下面。

临时加了一个 `_test.go`（**跑完已删**，源码留在 `research/perf/vueframe-bench_test.go.txt`；复现时拷成 `ui/internal/vueframe/zz_perf_test.go` 再删掉）：

```bash
cd ui && go test -run '^$' -bench . -benchtime 200x ./internal/vueframe -benchmem
```

```
goos: windows
goarch: amd64
pkg: github.com/leekafai/vala/ui/internal/vueframe
cpu: 13th Gen Intel(R) Core(TM) i3-13100
BenchmarkDecode-8   	     200	     40186 ns/op	  80.08 MB/s	   23050 B/op	     313 allocs/op
PASS
ok  	github.com/leekafai/vala/ui/internal/vueframe	0.234s
```

- **40.2 µs/帧**（3089 B 的帧，200 次），23 KB/op、313 allocs/op。相对 7.54 ms 的端到端往返，解码占 **0.5%** 左右——帧小，解码不是瓶颈。
- `Render` 单独测不了：`Renderer.View` 会 `ui.Show(...)`，在没有 view 上下文时直接 panic：

  ```
  panic: ui.Show made outside a view: make elements in a view, Show, For or Dynamic
  ```

  也就是说「Go 侧渲染」的控件构造部分只能在真窗口里发生，隔离测量需要改产品代码（`vueframe` 现在没有给 `Host` 之外的注入点），按要求没有动。**这条记为未验证**。

## 6. 页面体积（webview 独有）

```bash
find examples/native-sqlite/ui/dist -type f -printf '%s\t%p\n' | sort -rn
find examples/native-sqlite/ui/dist -type f | wc -l
find examples/native-sqlite/ui/dist -type f -printf '%s\n' | awk '{s+=$1} END {print s" bytes"}'
```

```
114846	examples/native-sqlite/ui/dist/assets/index-B35iaUTc.js
23309	examples/native-sqlite/ui/dist/assets/index-BiWrMu5b.css
587	examples/native-sqlite/ui/dist/index.html
3
138742 bytes
```

| | 字节 | 什么时候付 |
| --- | --- | --- |
| 页面 JS | 114,846 | 一次性（打开窗口时） |
| 页面 CSS | 23,309 | 一次性 |
| HTML | 587 | 一次性 |
| **页面合计** | **138,742（3 个文件，未压缩）** | 一次性 |
| frames 一帧（5 条） | **3,089** | **每一次交互** |
| frames 插件 `main.js` | 1,440,086 | 一次性（node 侧，插件进程启动时读） |

对照起来看：webview 一次加载 139 KB，之后每次交互只有一次 JSON（几十字节到几 KB）；frames 每次交互 1.3–22.8 KB 全树重传。按 50 条笔记算，敲 40 个字符就是 40 × 22.8 KB ≈ 900 KB 的帧流量 —— 这还是在本机 127.0.0.1 上，所以耗时上看不出来（p50 7.5 ms），但它不是零成本。

---

## 7. 哪些数字是同一口径，哪些不是

| 对比 | 能不能直接比 | 为什么 |
| --- | --- | --- |
| 内存（§3） | **能** | 三个场景都是「daemon + 容器窗口 + 插件宿主 + 全部 WebView2 子进程」的 RSS 之和，同一台机器、同一个 3 s 稳定窗口、同一套 `WEBVIEW2_USER_DATA_FOLDER` 条件 |
| 冷启动（§1） | **不能** | frames 的终点是「第一帧画进窗口」；webview 的终点是「URL 交给了 WebView2」，页面还没下载、没 mount、没画。webview 的 871 ms 是下界 |
| 交互往返（§2） | **不能** | frames 含 HTTP→daemon→插件→daemon→SSE 的完整往返；webview 只有页内 Vue 更新（不含 HTTP）。唯一能说的是：**页内渲染本身在几十微秒量级**，所以 webview 的交互延迟如果慢，慢在网络/数据那一半，不在渲染 |
| 帧体积 vs 页面体积（§4/§6） | **不能** | 一个是「每次重画的量」，一个是「一次加载的量」 |
| Go 解码 40 µs vs 端到端 7.5 ms | 能（同一侧） | 都是 frames 链路里的时间，且说明解码只占 0.5% |

---

## 8. 结论：什么场景选哪条

**选 frames 的理由（实测支撑）：**

- **界面更新快且可预测**：click → 新帧 p50 7.54 ms、p95 11.01 ms，且这是**含完整往返**（客户端 → daemon → 插件 → daemon → 客户端）的数字；页内渲染那一段只有几十微秒。
- **没有第二套运行时**：窗口里没有 Chromium 渲染进程。开 frames 插件窗口，多付的是 node 宿主 68 MB；开 webview 插件窗口，多付的是一个渲染进程约 83 MB（且这 83 MB 在共享 WebView2 目录的机器上不一定归你，但一定有人付）。
- **界面代码与数据同进程**：`callLocal` 同进程调用，event → sqlite → 新帧都在一个进程里，没有 CORS/token/端口那一层。
- **没有 webview 的启动税**：frames 的 590 ms 里，275 ms 是容器自己的（进程启动 + 首页 + 帧窗口），剩下的 315 ms 是插件宿主冷启动（276 ms）+ 第一帧（39 ms）——和 webview 那条一样要付 node 宿主那 267 ms，不同的是 frames 付完之后立刻就有内容。

**选 frames 要接受的代价：**

- **词汇表受限**。`tag` 只认几十个语义控件（`column`/`row`/`card`/`button`/`input`/`badge`/`scroll`…），`class`/`style` 在 `renderer.ts` 里就被丢掉，`props` 是类型化数据不是 CSS。想画一个表格、一个 SVG、一个 markdown 渲染、一个图表，要么加控件（改 Go 侧 + 插件侧两份），要么做不到。这个例子的 README 自己就记着一条现实：**列表只画出前两行**（4 条却只看得见两条卡片），`ui/internal/vueframe` 的 `For` 子控件那块有 bug。
- **整棵树重传**：1.3 KB（1 条）→ 22.8 KB（50 条），每次交互。本机看不出来，但它是 O(列表长度) 的每键成本。
- **两套交互语义要自己守**：`rev` 逻辑时钟（谁写了这个值）和「key 变了就是新控件」两条硬规则，踩一次就知道疼（README 里写得很细，说明它确实疼过）。
- **Go 侧渲染的耗时没测到**（§5），所以「每帧在窗口里画一遍」的成本是这次数据的空白。7.5 ms 的往返**不含**它。

**选 webview 的理由：**

- **想画什么就画什么**：这份页面是 shadcn-vue + tailwind，卡片、边框、间距、hover、动画都是现成的；`class` 就是 CSS，不用为每个视觉细节去扩控件词汇表。
- **页面代码小**：139 KB 的一次性加载 vs 1.44 MB 的 `main.js`；界面逻辑跑在渲染进程里，插件进程只留数据。
- **生态**：任何 Vue/React 组件库、任何图表库、markdown 渲染器，装上就能用。

**选 webview 要接受的代价：**

- **多一个运行时**：+83 MB 的 Chromium 渲染进程、6–7 个 `msedgewebview2.exe`、WebView2 运行时是系统级依赖（版本随机器变，本次是 158）。
- **冷启动没有「画完」这个信号**：`shows` 只是「递了 URL」，容器没有任何办法知道首屏什么时候可见。这也是为什么这次 webview 的「到有内容」只能给下界。
- **上行只有一条路**：untrusted 页面 → Go 只有同源 HTTP（`docs/mvp.md §0`），没有 bridge，token 要经 `/_vala/session.js` 发。
- **窗口不可见时页面不合成/不绘制**（本次实测 `visibility: "hidden"` 一直成立），隐藏窗口里的 rAF 不跑、定时器被节流到秒级——做页内异步测量或依赖 rAF 的动画时要当心。

**一句话选法：**

- **界面是「表单 + 列表 + 按钮」这种有限词汇，且要贴着桌面观感、不想为每个插件拖一个 Chromium** → frames。它现在的问题是词汇表和 `For` 那个渲染 bug，不是速度。
- **界面要富（图表、富文本、复杂布局、现成组件库），或者你本来就在写 web** → webview。代价是每个窗口一个渲染进程和一头一尾的启动税。
- **两者都不是零成本**：容器自己的首页就是一个 webview，370 MB 的基线谁也躲不掉（除非首页也改成原生）。

---

## 9. 未验证项与坑

1. **webview「页面画完」的真实时间：测不到。** `shows <url>` 之后才是 `GET /`、`GET /assets/index-*.js`（静态服务器日志为证），WebView2 没有加载完成回调，容器也无从得知首屏何时可见。要测就得给页面加「画完就上报」的钩子（改产品代码/改示例）或用 CDP。**§0 表里 webview 的 871 ms 是下界，不是「到有内容」。**
2. **webview 的 HTTP 往返没测到。** 页内渲染 0.04–0.06 ms 不含 HTTP；页面由插件自己的 HTTP 服务器发（`http://127.0.0.1:<port>/`），我无法往那份页面里注入 harness。所以「webview 一次完整点击（含 better-sqlite3 读库 + 重渲染）要多久」是空白。**用 §2 的 7.54 ms 去比 0.06 ms 是错的。**
3. **Go 侧 `Render` 耗时没测到。** `Renderer.View` 需要真实 mygo view（`panic: ui.Show made outside a view`），隔离测量要改产品代码。所以「帧到了之后，窗口把它画成控件」的成本本次没有数字。
4. **绘制（paint）在两列里都不含。** frames 那边测量点在 SSE 收到帧；webview 那边 `visibilityState` 一直是 `hidden`（页面根本没合成）。所以这两组数字都不能用来判断「看起来卡不卡」。
5. **内存绝对值受私有 WebView2 profile 影响。** 用了空的 `WEBVIEW2_USER_DATA_FOLDER`（否则新窗口会并进用户已运行的浏览器进程组，量出来是 0）。空 profile 首启偏胖；两个场景同条件，**看差价，不看绝对值**。
6. **`--select` 会同时开容器首页**，所以两个内存场景都含首页那一页 webview。只看「插件窗口本身」的边际成本要再减掉约 370 MB。另外 `frames` 场景的 `--capture-frames-live` 是隐藏窗口，`--select` 是可见窗口，两者不是同一个入口（§1 用的是 `--capture-frames-live`，§3 用的是 `--select`）。
7. **这台机器上还有用户的 vala/valad 实例在跑**（`E:\code\vala\bin\vala.exe` 若干、`valad.exe` pid 32324）。所有采样都按 pid/父链/命令行 `vala-perf-home` 过滤，没有动它们；但也意味着**机器的内存带宽/CPU 不是空的**，冷启动那几个数是「带着背景负载」的。
8. **`conhost.exe`（10.6 MB）在 vala.exe 子树里**，来源是从 PowerShell 启动 + 重定向输出时的控制台宿主，不是产品行为；它没有算进「总计」（总计只加 daemon + vala.exe + msedgewebview2 + node 宿主）。

---

## 附录：脚本与原始输出

| 文件 | 干什么 |
| --- | --- |
| `research/perf/coldstart.sh` | §1：mkfifo + `EPOCHREALTIME` 给每行日志打时间戳，5 次冷启动 |
| `research/perf/frames-roundtrip.mjs` | §2：SSE 订阅 + `POST /ui/event`，50 次 click 往返 |
| `research/perf/split-click.mjs` | 过程记录：undici 连接池造成的 300–500 ms 假延迟（测量伪影的证据） |
| `research/perf/mem.ps1` | §3：`Win32_Process` 父链求进程树 RSS，三个场景 |
| `research/perf/capture-frame.mjs` | §4：按列表条数抓帧并存 `frame-5.json` |
| `research/perf/frame-5.json` / `frame-5-envelope.json` | §5 的 bench 输入（tree / 整条 `data:` 负载） |
| `research/perf/vueframe-bench_test.go.txt` | §5 的 bench 源码（跑完已从 `ui/internal/vueframe/` 删除） |
| `research/perf/page-server.mjs` | §2.2/§6：静态服务页面 + 接收页面上报的测量结果 |
| `research/perf/page-harness.js` | §2.2：注入页面的测量脚本（只加一个 script 标签） |
| `research/perf/page-render.sh` | §2.2 的跑法（每轮一个干净的 WebView2 目录） |
| `research/perf/out/` | 每次运行的原始日志与 JSON |

`research/` 是临时测量目录，已加进 `.gitignore`（本次唯一改动的仓库文件）；产品代码、`ui/internal/vueframe` 的 API 都没动。
