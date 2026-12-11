#!/usr/bin/env node
// vuemygo: compile a Vue SFC's <template> into Go that builds mygo controls.
//
// The two halves of a component come from different places on purpose:
//
//	<template>          → Go statements that build controls (this file)
//	<script lang="go">  → pasted verbatim, because the logic IS Go
//
// That split is the whole idea. There is no JS runtime, no frame channel, no
// event protocol: the template names signals, mygo's reactive model drives the
// widgets, and a click is a Go function call.
//
// Usage:
//   node compiler/vuemygo.mjs App.vue --out app_gen.go [--package main] [--view View]
//
// Supported exactly this much, and it says so when it is asked for more:
//   elements     column row card scroll divider spacer
//                text heading caption badge button input switch select
//   attributes   static text (gap, padding, placeholder, label, variant)
//                signal names (value, checked, options)
//   text         "{{ expr }}" interpolation, merged with adjacent text
//   directives   v-if, v-for (needs item-type and :key), @click
import { readFileSync, writeFileSync } from "node:fs";
import { basename } from "node:path";
import { createRequire } from "node:module";
import { pathToFileURL } from "node:url";
import { join } from "node:path";

// @vue/compiler-sfc comes from the plugin's own node_modules (npm install puts
// it there), so this file works in any project rather than only beside vala.
const require_ = createRequire(join(process.cwd(), "noop.js"));

async function loadCompilerSFC() {
	const candidates = [
		() => require_.resolve("vue/compiler-sfc"),
		// The vue-mygo repository's own example has no package.json: it uses the
		// compiler that sits beside vala's node_modules when run from there.
		() => require_.resolve("vue/compiler-sfc", { paths: ["E:/code/vala"] }),
	];
	for (const find of candidates) {
		try {
			return await import(pathToFileURL(find()).href);
		} catch {
			/* try the next one */
		}
	}
	fail("cannot find vue/compiler-sfc: run `npm install` in this project first");
}

const { parse: parseSFC } = await loadCompilerSFC();

const NODE_ELEMENT = 1;
const NODE_TEXT = 2;
const NODE_INTERPOLATION = 5;
const PROP_ATTRIBUTE = 6;
const PROP_DIRECTIVE = 7;

// --- arguments -------------------------------------------------------------

const argv = process.argv.slice(2);
const src = argv.find((a) => !a.startsWith("--"));
if (!src) fail("usage: vuemygo <App.vue> --out <file.go>");
const opt = (name, def) => {
  const i = argv.indexOf("--" + name);
  return i >= 0 && argv[i + 1] ? argv[i + 1] : def;
};
const out = opt("out", src.replace(/\.vue$/, "_gen.go"));
const pkg = opt("package", "main");
const view = opt("view", "View");

const text = readFileSync(src, "utf8");
const { descriptor, errors } = parseSFC(text, { filename: basename(src) });
if (errors.length) fail(errors.map((e) => e.message).join("\n"));
if (!descriptor.template) fail(`${src}: no <template>`);

const script = (descriptor.scriptSetup ?? descriptor.script)?.content ?? "";
const root = descriptor.template.ast.children.find((n) => n.type === NODE_ELEMENT);
if (!root) fail("the template has no element");

// --- emit ------------------------------------------------------------------

// --- template --------------------------------------------------------------

function emit(node, level, isRoot = false) {
  const tag = node.tag;
  if (!KITS[tag]) unsupported(`<${tag}>`, "not in the vocabulary");

  const d = directives(node);
  let e = KITS[tag](node, d, { fill: isRoot });

  // v-if wraps the control: ui.Show keeps the control made while hidden, so a
  // hidden input does not lose what was typed into it.
  if (d.if) {
    e = `ui.Show(func() bool { return ${d.if} }, func() {\n${indent(e, level + 1)}\n${tab(level)}})`;
  }
  // v-for wraps in For, which keeps the rows whose keys stayed.
  if (d.for) {
    const item = d.for.item;
    if (!d.itemType) unsupported(`<${tag} v-for>`, 'needs item-type="Type": Go cannot infer it');
    if (!d.for.key) unsupported(`<${tag} v-for>`, "needs :key, or a row cannot keep its control");
    // The list is passed as a closure, not as a value: `items.Get()` evaluated
    // here would be a read at build time — the rows would never change again.
    // Inside a func, For tracks what the expression reads, which is what makes
    // adding a row update the list.
    e =
      `ui.For(func() []${d.itemType} { return ${d.for.source} }, ` +
      `func(${item} ${d.itemType}) string { return fmt.Sprint(${d.for.key}) }, ` +
      `func(${item} ${d.itemType}) {\n${indent(e, level + 1)}\n${tab(level)}})`;
  }
  return e;
}

// KITS makes one control, as one expression.
const KITS = {
  column: (n, _d, ctx) => box("Column", n, ctx),
  row: (n, _d, ctx) => `ui.Row().Style(s.Width(s.Fill), ${style(n)}s.Align(s.Center)${more(ctx)}).Children(func() {\n${kids(n)}\n${tab(1)}})`,
  card: (n) => `ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(6), s.Radius(12), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {\n${kids(n)}\n${tab(1)}})`,
  scroll: (n) =>
    `ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {\n` +
    `${tab(2)}ui.Column().Style(s.Width(s.Fill), ${style(n)}s.Padding(2)).Children(func() {\n${kids(n, 2)}\n${tab(2)}})\n${tab(1)}})`,
  divider: () => `ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(s.Palette.Border))`,
  spacer: () => `ui.Spacer()`,
  text: (n) => line(n, attr(n, "fontSize") ?? "14", "400", "s.Palette.Text"),
  heading: (n) => line(n, "20", "500", "s.Palette.Text"),
  caption: (n) => line(n, "12", "400", "s.Palette.TextMuted"),
  badge: (n) => `ui.Badge(${textValue(n)})`,
  button: (n, d) => {
    const make = (attr(n, "variant") ?? "default") === "default"
      ? `ui.PrimaryButton(${textValue(n)})`
      : `ui.Button(${textValue(n)})`;
    return d.click ? `${make}.OnClick(func() { ${d.click} })` : make;
  },
  input: (n) => {
    const sig = need(n, "value", `<input> needs value="signal"`);
    const ph = attr(n, "placeholder");
    return ph ? `ui.TextInput(${sig}).Placeholder(${quote(ph)})` : `ui.TextInput(${sig})`;
  },
  switch: (n) => `ui.Switch(${need(n, "checked", `<switch> needs checked="signal"`)}, ${quote(attr(n, "label") ?? "")})`,
  select: (n) =>
    `ui.Select(${need(n, "value", `<select> needs value="signal"`)}, ${need(n, "options", `<select> needs options="signal"`)})`,
};

function box(fn, n, ctx) {
  return `ui.${fn}().Style(s.Width(s.Fill), ${style(n)}${more(ctx)}).Children(func() {\n${kids(n)}\n${tab(1)}})`;
}

// more is the root's fill: without a definite height a scroll inside it would
// be as tall as its content and clip nothing.
function more(ctx) {
  return ctx.fill ? "s.Height(s.Fill), s.MinHeight(0), " : "";
}

function line(n, size, weight, color) {
  return `ui.Text(${textValue(n)}).Style(s.FontSize(${size}), s.FontWeight(${weight}), s.TextColor(${color}))`;
}

// kids emits a container's children, indented one level deeper than the
// Children(func() { line above it.
function kids(n, level = 1) {
  const parts = [];
  let buffer = [];
  const flush = () => {
    if (!buffer.length) return;
    // Adjacent strings and interpolations are one paragraph: splitting them
    // would break the line into separate controls.
    parts.push(
      `ui.Text(${buffer.length === 1 && buffer[0].startsWith('"') ? buffer[0] : `func() string { return fmt.Sprint(${buffer.join(", ")}) }`})`
    );
    buffer = [];
  };
  for (const child of n.children) {
    if (child.type === NODE_TEXT) {
      const v = child.content.replace(/[\t\r\n]+\s*/g, " ").replace(/^ /, "");
      if (v.trim()) buffer.push(quote(v));
      continue;
    }
    if (child.type === NODE_INTERPOLATION) {
      buffer.push(child.content.content);
      continue;
    }
    if (child.type !== NODE_ELEMENT) continue;
    flush();
    parts.push(emit(child, level + 1, false));
  }
  flush();
  return parts.map((p) => indent(p, level + 1)).join("\n");
}

// textValue: a literal, or a closure that reads the signals, so the control
// follows a change without being rebuilt.
function textValue(n) {
  const parts = [];
  for (const c of n.children) {
    if (c.type === NODE_TEXT) {
      const v = c.content.replace(/[\t\r\n]+\s*/g, " ").replace(/^ /, "");
      if (v.trim()) parts.push(quote(v));
    } else if (c.type === NODE_INTERPOLATION) {
      parts.push(c.content.content);
    }
  }
  if (!parts.length) return `""`;
  if (parts.length === 1 && parts[0].startsWith('"')) return parts[0];
  return `func() string { return fmt.Sprint(${parts.join(", ")}) }`;
}

function style(n) {
  const parts = [];
  const gap = attr(n, "gap");
  const pad = attr(n, "padding");
  if (gap) parts.push(`s.Gap(${gap})`);
  if (pad) parts.push(`s.Padding(${pad})`);
  return parts.length ? parts.join(", ") + ", " : "";
}

// --- directives and attributes ---------------------------------------------

function directives(node) {
  const out = {};
  for (const p of node.props) {
    if (p.type === PROP_DIRECTIVE) {
      if (p.name === "for") {
        const r = p.forParseResult;
        out.for = { item: r.value?.content, source: r.source.content, key: out.for?.key };
      }
      if (p.name === "if") out.if = p.exp.content;
      if (p.name === "on" && p.arg?.content === "click") out.click = p.exp?.content ?? "";
      if (p.name === "bind" && p.arg?.content === "key" && out.for) out.for.key = p.exp.content;
    }
    if (p.type === PROP_ATTRIBUTE && p.name === "item-type") out.itemType = p.value.content;
  }
  return out;
}

function attr(node, name) {
  for (const p of node.props) {
    if (p.type === PROP_ATTRIBUTE && p.name === name) return p.value?.content ?? "";
  }
  return undefined;
}

function need(node, name, why) {
  const v = attr(node, name);
  if (v === undefined) unsupported(`<${node.tag}>`, why);
  return v;
}

// --- helpers ---------------------------------------------------------------

const tab = (n) => "\t".repeat(n);
const indent = (s, n) => s.split("\n").map((l) => (l ? tab(n) + l : l)).join("\n");
const quote = (v) => JSON.stringify(v);

function unsupported(what, why) {
  fail(`${what}: ${why}`);
}

function fail(msg) {
  console.error("vuemygo: " + msg);
  process.exit(1);
}

// --- run -------------------------------------------------------------------

// Every element is ONE Go expression. Nesting is done by indenting those
// expressions, which keeps the output readable and gofmt-able.
const expr = emit(root, 1, true);

// Only the packages the file actually uses: Go refuses an unused import, and a
// template that names no signal still compiles.
function importBlock(script, view) {
	const all = script + "\n" + view;
	const lines = [];
	if (/\bfmt\./.test(all)) lines.push('"fmt"');
	if (/\bmygo\./.test(all)) lines.push('"github.com/egoist/mygo"');
	if (/\bs\./.test(all)) lines.push('s "github.com/egoist/mygo/style"');
	lines.push('"github.com/egoist/mygo/ui"');
	const std = lines.filter((l) => l.startsWith('"') && !l.includes(".")).sort();
	const rest = lines.filter((l) => !std.includes(l)).sort();
	// gofmt keeps the standard library apart from the rest; emitting it that way
	// means regenerating never shows a diff that is only whitespace.
	return [...std, rest.length ? "" : "", ...rest].filter((l, i, a) => l !== "" || a.length > 0).join("\n").split("\n").map((l) => "\t" + l).join("\n");
}

const go = `// Code generated by vuemygo from ${basename(src)}. DO NOT EDIT.

package ${pkg}

import (
${importBlock(script, expr)}
)

// ------------------------------------------------------ from <script lang="go">

${script.trimEnd()}

// ------------------------------------------------------------------- view

// ${view} builds this component. Call it inside ui.View: a window is built
// once, and every value below is a signal bound to a control, so a change is a
// signal write rather than a rebuild.
func ${view}() ui.Element {
	${root.tag === "column" ? "" : "var root ui.Element\n\tui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).Children(func() { root = "}
${root.tag === "column" ? "return " : ""}${expr}${root.tag === "column" ? "" : " })\n\treturn root"}
${root.tag === "column" ? "" : ""}}
`;

writeFileSync(out, go);
try {
  require_("node:child_process").execFileSync("gofmt", ["-w", out], { stdio: "inherit" });
} catch {
  console.error("vuemygo: gofmt is not on PATH; the file is written but unformatted");
}

console.log(`wrote ${out}`);
