/**
 * 把 Vue 的组件树画成一棵「带 key 的树」，也就是一帧。
 *
 * 这里没有 DOM：`createRenderer` 要的是十来个宿主操作，我们把它们落在自己的
 * 影子树上，每次 Vue 刷完一帧就序列化成 `FrameNode` 交出去（`onFrame`）。
 *
 * 为什么不用 `@vue/runtime-dom` 再读 DOM：那样得到的是 HTML，而帧的词汇是
 * `column` / `card` / `button` 这类语义控件（见 `node.go`）。
 * 从 VNode 直接落到控件，没有中间一层「先变成 HTML 再猜它是什么」。
 */
import { createRenderer } from "vue";

import { checkFrame, type FrameNode } from "./frame.js";

/** 影子树里的一个宿主节点：Vue 的宿主操作就画在它上面。 */
interface HostNode {
  /** 只是让调试时能把一个节点和另一个节点区分开，不参与帧。 */
  id: number;
  /** 控件的 tag，或者 `#text` / `#comment` 这样的宿主伪节点。 */
  tag: string;
  /** vnode.key。没有就用渲染器按路径生成的 key。 */
  key?: string;
  props: Record<string, unknown>;
  /** 这个节点声明了哪些事件（`onClick` → `click`）。 */
  eventNames: Set<string>;
  /** `setElementText` / 文本节点的内容。 */
  text: string;
  children: HostNode[];
  parent: HostNode | null;
}

/** 一个窗口的帧宿主。`mount` 一次，之后由 Vue 的响应式自己刷新。 */
export interface FrameHost {
  /** 挂上组件并推出第一帧。 */
  mount(component: unknown): void;
  /** 强制重画一次（比如数据是自己改的，Vue 不知道）。 */
  repaint(): void;
}

let nextId = 0;

function hostNode(tag: string, text = ""): HostNode {
  nextId += 1;
  return { id: nextId, tag, props: {}, eventNames: new Set(), text, children: [], parent: null };
}

/**
 * 建立帧宿主。
 *
 * `onFrame` 每渲染一轮被调用一次（一轮里所有操作合并成一次），拿到的是整棵树：
 * 帧没有 diff，daemon 也只保留最新的一帧。
 */
export function createFrameHost(options: {
  onFrame: (tree: FrameNode) => void;
  /** 一棵画不出来的树（比如叶子有 children）在这里被拦下，而不是推给窗口。 */
  onError: (message: string) => void;
}): FrameHost {
  // 挂载点：Vue 把组件的根节点插进来，所以它自己不在帧里。
  const container = hostNode("#root");

  let scheduled = false;
  let dirty = false;

  /** 一批宿主操作 → 一次推帧。Vue 一轮更新里的操作是同步的，微任务正好合并它们。 */
  function mark(): void {
    dirty = true;
    if (scheduled) return;
    scheduled = true;
    queueMicrotask(run);
  }

  function run(): void {
    scheduled = false;
    if (!dirty) return;
    dirty = false;
    repaint();
  }

  function repaint(): void {
    const root = container.children.find((child) => !isHostOnly(child));
    if (root === undefined) {
      options.onError("frame has no root element: the component rendered nothing");
      return;
    }
    // 根节点的 key 固定是 `root`：窗口是按它认领的，换 key 就是换窗口。
    const tree = toFrame(root, "root", new Set<string>(), "root");
    if (tree === null) return;
    const problem = checkFrame(tree);
    if (problem !== null) {
      options.onError(`frame refused: ${problem}`);
      return;
    }
    options.onFrame(tree);
  }

  function toFrame(
    src: HostNode,
    autoKey: string,
    seen: Set<string>,
    forceKey?: string,
  ): FrameNode | null {
    // 文本与注释是宿主的细节（Vue 需要它们），帧里没有它们的位置：
    // 文本折进父节点的 `text`，注释直接丢掉。
    if (isHostOnly(src)) return null;

    let key = forceKey ?? src.key ?? autoKey;
    while (seen.has(key)) key = `${key}~`;
    seen.add(key);

    const props: Record<string, unknown> = {};
    for (const [name, value] of Object.entries(src.props)) {
      if (value === null || value === undefined || typeof value === "function") continue;
      props[name] = value;
    }

    const out: FrameNode = { key, tag: src.tag };
    const text = src.text !== "" ? src.text : textOf(src);
    if (text !== "") out.text = text;
    if (Object.keys(props).length > 0) out.props = props;
    if (src.eventNames.size > 0) out.events = [...src.eventNames].sort();

    const children: FrameNode[] = [];
    src.children.forEach((child, index) => {
      const kid = toFrame(child, `${key}/${child.tag}#${index}`, seen);
      if (kid !== null) children.push(kid);
    });
    if (children.length > 0) out.children = children;
    return out;
  }

  const ops = {
    /**
     * Vue 3.5 的调用形状是 `(type, namespace, is, props)`，`key` 在 props 里
     * ——它不是 `patchProp` 的输入（`key` 属于保留 prop），只能在这里拿到。
     */
    createElement(
      type: string,
      _namespace?: unknown,
      _is?: unknown,
      props?: Record<string, unknown> | null,
    ): HostNode {
      const el = hostNode(type);
      const key = props?.["key"];
      if (typeof key === "string" || typeof key === "number") el.key = String(key);
      return el;
    },
    createText(text: string): HostNode {
      return hostNode("#text", text);
    },
    createComment(text: string): HostNode {
      return hostNode("#comment", text);
    },
    setText(node: HostNode, text: string): void {
      node.text = text;
      mark();
    },
    setElementText(el: HostNode, text: string): void {
      el.text = text;
      el.children = [];
      mark();
    },
    insert(child: HostNode, parent: HostNode, anchor?: HostNode | null): void {
      child.parent = parent;
      if (anchor === null || anchor === undefined) {
        parent.children.push(child);
      } else {
        const at = parent.children.indexOf(anchor);
        if (at < 0) parent.children.push(child);
        else parent.children.splice(at, 0, child);
      }
      mark();
    },
    remove(child: HostNode): void {
      const parent = child.parent;
      if (parent === null) return;
      const at = parent.children.indexOf(child);
      if (at >= 0) parent.children.splice(at, 1);
      child.parent = null;
      mark();
    },
    parentNode(child: HostNode): HostNode | null {
      return child.parent;
    },
    nextSibling(child: HostNode): HostNode | null {
      const parent = child.parent;
      if (parent === null) return null;
      const at = parent.children.indexOf(child);
      return at < 0 ? null : (parent.children[at + 1] ?? null);
    },
    patchProp(el: HostNode, name: string, _prev: unknown, next: unknown): void {
      // 帧的词汇里没有 CSS（props 是类型化数据，不是样式）：class / style 到此为止。
      if (name === "class" || name === "style") return;
      // 事件只留名字。帧里不放函数：按键和输入框的值由 ui/event 上行回来。
      if (name.length > 2 && name.startsWith("on")) {
        const kind = name.slice(2).toLowerCase();
        if (next === null || next === undefined) el.eventNames.delete(kind);
        else el.eventNames.add(kind);
        mark();
        return;
      }
      if (next === null || next === undefined || typeof next === "function") delete el.props[name];
      else el.props[name] = next;
      mark();
    },
  };

  // `RendererOptions` 没有从 "vue" 导出，所以 ops 的形状由用法决定：Vue 只会叫这些操作。
  const { createApp } = createRenderer<HostNode, HostNode>(ops as never);
  return {
    mount(component: unknown): void {
      createApp(component as never).mount(container as never);
      // mount 是同步的（宿主操作已经跑完），推帧排队在微任务里。
      run();
    },
    repaint(): void {
      repaint();
    },
  };
}

/** `#text` / `#comment`：宿主需要，帧不需要。 */
function isHostOnly(node: HostNode): boolean {
  return node.tag === "#text" || node.tag === "#comment";
}

/** 直接文本子节点拼成的文字：`h("text", {}, "hi")` 在宿主树里是一个文本子节点。 */
function textOf(node: HostNode): string {
  let text = "";
  for (const child of node.children) {
    if (child.tag === "#text") text += child.text;
  }
  return text;
}
