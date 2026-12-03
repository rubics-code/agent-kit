// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { Markdown, cells, parseBlocks } from "./markdown";

const html = (t: string) => renderToStaticMarkup(<Markdown text={t} />);

describe("Markdown", () => {
  it("renders bold, italic, code and a list", () => {
    const out = html("The users:\n\n- **greg@example.com** – admin\n- *owner* – `owner`");
    expect(out).toContain("<p>The users:</p>");
    expect(out).toContain("<ul><li><strong>greg@example.com</strong> – admin</li><li><em>owner</em> – <code>owner</code></li></ul>");
  });

  it("keeps the number of an ordered list", () => {
    expect(html("3. three\n4. four")).toContain('<ol start="3"><li>three</li><li>four</li></ol>');
  });

  it("puts a line break between lines of one paragraph", () => {
    expect(html("one\ntwo")).toBe('<div class="md"><p>one<br/>two</p></div>');
  });

  it("does not render HTML from the text", () => {
    const out = html('<img src=x onerror="alert(1)"> **<b>x</b>**');
    expect(out).not.toContain("<img");
    expect(out).toContain("&lt;img");
    expect(out).toContain("<strong>&lt;b&gt;x&lt;/b&gt;</strong>");
  });

  it("links only to http and https", () => {
    expect(html("[site](https://example.com)")).toContain('<a href="https://example.com" target="_blank" rel="noopener noreferrer">site</a>');
    const bad = html("[x](javascript:alert(1))");
    expect(bad).not.toContain("<a");
    expect(bad).toContain("[x](javascript:alert(1))");
  });

  it("keeps Markdown inside code as text", () => {
    expect(html("`**not bold**`")).toContain("<code>**not bold**</code>");
    expect(html("```\n- not a list\n```")).toContain("<pre><code>- not a list</code></pre>");
  });

  it("leaves snake_case names alone", () => {
    expect(html("call write_note and put_dashboard_card")).toContain("<p>call write_note and put_dashboard_card</p>");
  });

  it("parses a heading as its own block", () => {
    expect(parseBlocks("## Stock\ntext").map((b) => b.kind)).toEqual(["h", "p"]);
  });

  it("renders a table with its alignment", () => {
    const out = html("Stock:\n\n| Beer | Size | Count |\n|---|---|--:|\n| Oasis | 50 L | 6 |\n| **Hazy** | 30 L | 3 |");
    expect(out).toContain("<p>Stock:</p>");
    expect(out).toContain('<div class="md-table-wrap"><table class="md-table"><thead><tr><th>Beer</th><th>Size</th><th style="text-align:right">Count</th></tr></thead>');
    expect(out).toContain('<tr><td><strong>Hazy</strong></td><td>30 L</td><td style="text-align:right">3</td></tr>');
  });

  it("ends a table at the first line that is not a row", () => {
    expect(parseBlocks("| a | b |\n|---|---|\n| 1 | 2 |\nafter").map((b) => b.kind)).toEqual(["table", "p"]);
  });

  it("keeps a line with pipes but no rule as text", () => {
    expect(parseBlocks("| a | b |\n| 1 | 2 |").map((b) => b.kind)).toEqual(["p"]);
  });

  it("fills a short row and keeps a pipe inside code", () => {
    expect(cells("| `a|b` | x \\| y |")).toEqual(["`a|b`", "x | y"]);
    const t = parseBlocks("| a | b | c |\n|---|---|---|\n| 1 |")[0];
    expect(t).toEqual({ kind: "table", head: ["a", "b", "c"], align: [undefined, undefined, undefined], rows: [["1", "", ""]] });
  });
});
