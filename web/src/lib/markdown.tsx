import type { ReactNode } from "react";

// Markdown renders the small part of Markdown that a model writes in a chat
// answer: paragraphs, lists, headings, tables, bold, italic, inline code,
// code blocks and links. It builds React nodes and never sets HTML, so a model's
// text cannot add a script or an element. A link must be http or https.
export function Markdown({ text }: { text: string }) {
  return <div className="md">{blocks(text)}</div>;
}

type Block =
  | { kind: "p"; lines: string[] }
  | { kind: "ul" | "ol"; items: string[]; start: number }
  | { kind: "h"; text: string }
  | { kind: "code"; lines: string[] }
  | { kind: "table"; head: string[]; align: Align[]; rows: string[][] };

type Align = "left" | "center" | "right" | undefined;

const bullet = /^\s*[-*+]\s+(.*)$/;
const numbered = /^\s*(\d{1,6})[.)]\s+(.*)$/;
const heading = /^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$/;
const fence = /^\s*```/;
const tableRow = /^\s*\|.*\|\s*$/;
const tableRule = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/;

// cells splits a table row on its pipes. A pipe inside backticks or after a
// backslash stays in the cell.
export function cells(row: string): string[] {
  const out: string[] = [];
  let cur = "";
  let code = false;
  const s = row.trim().replace(/^\|/, "").replace(/(?<!\\)\|$/, "");
  for (let i = 0; i < s.length; i++) {
    const c = s[i]!;
    if (c === "\\" && s[i + 1] === "|") {
      cur += "|";
      i++;
    } else if (c === "`") {
      code = !code;
      cur += c;
    } else if (c === "|" && !code) {
      out.push(cur.trim());
      cur = "";
    } else cur += c;
  }
  out.push(cur.trim());
  return out;
}

function alignOf(rule: string): Align {
  const r = rule.trim();
  if (r.startsWith(":") && r.endsWith(":")) return "center";
  if (r.endsWith(":")) return "right";
  if (r.startsWith(":")) return "left";
  return undefined;
}

export function parseBlocks(text: string): Block[] {
  const out: Block[] = [];
  const lines = text.replace(/\r\n?/g, "\n").split("\n");
  let cur: Block | undefined;
  const flush = () => {
    if (cur) out.push(cur);
    cur = undefined;
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]!;
    if (fence.test(line)) {
      flush();
      const code: string[] = [];
      for (i++; i < lines.length && !fence.test(lines[i]!); i++) code.push(lines[i]!);
      out.push({ kind: "code", lines: code });
      continue;
    }
    if (line.trim() === "") {
      flush();
      continue;
    }
    if (tableRow.test(line) && i + 1 < lines.length && tableRule.test(lines[i + 1]!)) {
      flush();
      const head = cells(line);
      const align = cells(lines[i + 1]!).map(alignOf);
      const rows: string[][] = [];
      for (i += 2; i < lines.length && tableRow.test(lines[i]!); i++) {
        const r = cells(lines[i]!);
        rows.push(head.map((_, j) => r[j] ?? ""));
      }
      i--;
      out.push({ kind: "table", head, align, rows });
      continue;
    }
    const h = heading.exec(line);
    if (h) {
      flush();
      out.push({ kind: "h", text: h[1]! });
      continue;
    }
    const b = bullet.exec(line);
    if (b) {
      if (cur?.kind !== "ul") {
        flush();
        cur = { kind: "ul", items: [], start: 1 };
      }
      cur.items.push(b[1]!);
      continue;
    }
    const n = numbered.exec(line);
    if (n) {
      if (cur?.kind !== "ol") {
        flush();
        cur = { kind: "ol", items: [], start: Number(n[1]) };
      }
      cur.items.push(n[2]!);
      continue;
    }
    if ((cur?.kind === "ul" || cur?.kind === "ol") && /^\s{2,}\S/.test(line)) {
      cur.items[cur.items.length - 1] += " " + line.trim();
      continue;
    }
    if (cur?.kind !== "p") {
      flush();
      cur = { kind: "p", lines: [] };
    }
    cur.lines.push(line);
  }
  flush();
  return out;
}

function blocks(text: string): ReactNode[] {
  return parseBlocks(text).map((b, i) => {
    switch (b.kind) {
      case "p":
        return <p key={i}>{b.lines.flatMap((l, j) => (j === 0 ? inline(l) : [<br key={`br${j}`} />, ...inline(l)]))}</p>;
      case "h":
        return <p key={i} className="md-h">{inline(b.text)}</p>;
      case "ul":
        return <ul key={i}>{b.items.map((t, j) => <li key={j}>{inline(t)}</li>)}</ul>;
      case "ol":
        return <ol key={i} start={b.start}>{b.items.map((t, j) => <li key={j}>{inline(t)}</li>)}</ol>;
      case "code":
        return <pre key={i}><code>{b.lines.join("\n")}</code></pre>;
      case "table":
        return (
          <div key={i} className="md-table-wrap">
            <table className="md-table">
              <thead>
                <tr>{b.head.map((h, j) => <th key={j} style={b.align[j] ? { textAlign: b.align[j] } : undefined}>{inline(h)}</th>)}</tr>
              </thead>
              <tbody>
                {b.rows.map((r, k) => (
                  <tr key={k}>{r.map((c, j) => <td key={j} style={b.align[j] ? { textAlign: b.align[j] } : undefined}>{inline(c)}</td>)}</tr>
                ))}
              </tbody>
            </table>
          </div>
        );
    }
  });
}

// One pass over a line: code first, because nothing inside code is Markdown.
const token = /`([^`\n]+)`|\*\*([^*\n]+?)\*\*|__([^_\n]+?)__|\*([^*\s][^*\n]*?)\*|(?<![\w])_([^_\s][^_\n]*?)_(?![\w])|\[([^\]\n]+)\]\(([^)\s]+)\)/g;

export function inline(text: string): ReactNode[] {
  const out: ReactNode[] = [];
  let last = 0;
  let k = 0;
  for (const m of text.matchAll(token)) {
    if (m.index > last) out.push(text.slice(last, m.index));
    const [whole, code, b1, b2, i1, i2, label, href] = m;
    if (code !== undefined) out.push(<code key={k++}>{code}</code>);
    else if (b1 !== undefined || b2 !== undefined) out.push(<strong key={k++}>{inline(b1 ?? b2!)}</strong>);
    else if (i1 !== undefined || i2 !== undefined) out.push(<em key={k++}>{inline(i1 ?? i2!)}</em>);
    else if (label !== undefined && safeHref(href!)) {
      out.push(<a key={k++} href={href} target="_blank" rel="noopener noreferrer">{label}</a>);
    } else out.push(whole);
    last = m.index + whole.length;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}

function safeHref(href: string): boolean {
  try {
    const u = new URL(href);
    return u.protocol === "https:" || u.protocol === "http:";
  } catch {
    return false;
  }
}
