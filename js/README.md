# JS 侧参考实现

这一半跑在**插件进程**（node）里，不是本库的一部分——它依赖 Vue 的 `createRenderer`，而本库只认「帧」这个数据形状。放在这里是因为没有它，Go 侧就没有输入。

| 文件 | 内容 |
| --- | --- |
| `renderer.ts` | `createRenderer` 的 12 个 host op：维护一棵影子树（纯 JS 对象），每轮 flush 后序列化成帧 |
| `frame.js` | 帧词汇 + `checkFrame`：与 Go 侧 `Node.Check` 一条一条对齐（深度 / 节点数 / tag 白名单 / key 唯一 / 文本长度 / 叶子无 children / 事件名与 tag 匹配） |
| `frame.d.ts` | 类型 |

## 为什么是「影子树」而不是直接建控件

Go 的控件在宿主进程里，JS 建不了。所以 host op 建的是纯 JS 对象，Go 每帧读一次快照。这不是权宜之计——它让「Vue 的 diff」和「mygo 的保留式控件」各自待在自己擅长的层：

```text
Vue 的 vdom diff  →  影子树（JS 对象）  →  帧（JSON）  →  Go 侧按 key 更新控件
```

## 用法

```ts
import { createRenderer, h, ref } from "vue";
import { createFrameHost } from "./renderer";

const host = createFrameHost({
  onFrame: (tree) => pushFrame("my-window", tree),  // 你的传输：HTTP / IPC / 随便
  onError: (message) => console.error(message),      // 画不出来的树在这里被拦下
});

const App = {
  setup() {
    const name = ref("");
    return () => h("column", { gap: 8 }, [
      h("input", { key: "name", value: name.value, rev: 0, placeholder: "name" }),
      h("button", { key: "go", onClick: () => {} }, "Go"),
    ]);
  },
};

host.mount(App);
```

事件的 `payload` 里带 `rev`（见根目录 README 的「值谁说了算」），插件收到后存下、下一帧带回。
