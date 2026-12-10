/**
 * 帧的类型面：`frame.js` 是运行时（插件构建与自检脚本共用），这里是它的类型。
 *
 * 与 `node.go` 的 `Node` 一对一。
 */
export interface FrameNode {
  /** 跨帧的身份。Vue 的 vnode.key，没有就退化成渲染器给的路径。 */
  key: string;
  /** 语义控件名，不是 HTML 标签。白名单见 `TAGS`。 */
  tag: string;
  /** 叶子控件的文字。 */
  text?: string;
  /** 类型化数据（gap / placeholder / value / variant…），不是 CSS。 */
  props?: Record<string, unknown>;
  /** 这个控件会往上报的事件名（click / input），只为说明意图。 */
  events?: string[];
  /** 下层控件。 */
  children?: FrameNode[];
}

export declare const TAGS: Set<string>;
export declare const LEAVES: Set<string>;
export declare const LIMITS: { depth: number; nodes: number; text: number };

export declare function isLeaf(tag: string): boolean;

/** 第一处问题（带节点路径），通过则 `null`。 */
export declare function checkFrame(tree: FrameNode): string | null;
