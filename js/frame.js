/**
 * 一帧的词汇表，逐字对应 `node.go` 的 `Node`：
 * `{key, tag, text, props, events, children}`。
 *
 * 这个模块故意是**纯 JavaScript**：插件构建（vite）和内建的自检脚本
 * （`scripts/probe.mjs`，直接用 node 跑）读的是同一份校验规则，而不是两份会漂移
 * 的「差不多」。类型在 `frame.d.ts` 里。
 */

/**
 * 控件白名单。不在表里的 tag 会被 Go 那一侧（`Decode`）拒绝，
 * 所以这里先拒：一个拼错的 tag 应该在推帧的人那里报错，而不是画成一个空盒子。
 */
export const TAGS = new Set([
  "column", "row", "card", "scroll",
  "divider", "spacer",
  "text", "heading", "caption", "badge",
  "button",
  "input", "switch", "select",
]);

/** 叶子控件：它们用 `text` 说话，没有 children。 */
export const LEAVES = new Set(["text", "heading", "caption", "badge", "button", "divider", "spacer"]);

/** 与 Go 侧同名同值：超出这些上限的树是 bug，不是布局。 */
export const LIMITS = { depth: 64, nodes: 2000, text: 4096 };

/** 一个 tag 是不是叶子（决定「有 children 就算错」）。 */
export function isLeaf(tag) {
  return LEAVES.has(tag);
}

/**
 * 一帧能不能被 `Decode` 收下。
 *
 * 返回第一处问题的说明（带节点路径），通过则返回 `null`。规则与 Go 的
 * `Node.walk` 一条一条对齐：深度、节点数、tag 白名单、key 非空且不重复、
 * 文本长度、叶子无 children。
 *
 * @param {import("./frame.d.ts").FrameNode} tree
 * @returns {string | null}
 */
export function checkFrame(tree) {
  const seen = new Set();
  let count = 0;

  /** @param {any} node @param {string} path @param {number} depth */
  const walk = (node, path, depth) => {
    if (depth > LIMITS.depth) return `${path}: deeper than ${LIMITS.depth}`;
    if (count >= LIMITS.nodes) return `${path}: more than ${LIMITS.nodes} nodes`;
    const at = `${path}/${node.tag}`;
    if (typeof node.tag !== "string" || node.tag === "") return `${at}: node has no tag`;
    if (!TAGS.has(node.tag)) return `${at}: unknown control ${JSON.stringify(node.tag)}`;
    if (typeof node.key !== "string" || node.key === "") return `${at}: node has no key`;
    if (seen.has(node.key)) return `${at}: key ${JSON.stringify(node.key)} is used twice`;
    seen.add(node.key);
    count += 1;
    const text = typeof node.text === "string" ? node.text : "";
    if (Buffer.byteLength(text, "utf8") > LIMITS.text) {
      return `${at}: text is ${Buffer.byteLength(text, "utf8")} bytes, over ${LIMITS.text}`;
    }
    const children = Array.isArray(node.children) ? node.children : [];
    if (isLeaf(node.tag) && children.length > 0) return `${at}: a ${node.tag} has no children`;
    for (let i = 0; i < children.length; i += 1) {
      const problem = walk(children[i], `${at}/${i}`, depth + 1);
      if (problem !== null) return problem;
    }
    return null;
  };

  if (tree === null || typeof tree !== "object") return "frame is not a tree";
  return walk(tree, "", 0);
}
