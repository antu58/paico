import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { CollaborationCard } from "./CollaborationCard";
import { sessionStatusLabel, sidebarSessionStatus } from "../api/sessions";
import { SessionStatusRing } from "./SessionStatusRing";
import { unified } from "unified";
import remarkParse from "remark-parse";
import { chatMarkdownCache, Markdown, Thinking, Toggle } from "./ui";
describe("core components", () => {
  it("renders Markdown and copyable code without raw HTML execution", () => {
    const html = renderToStaticMarkup(
      <Markdown
        content={
          "**重点**\n\n```ts\nconst x = 1\n```\n\n<script>alert(1)</script>"
        }
      />,
    );
    expect(html).toContain("<strong>重点</strong>");
    expect(html).toContain("复制代码");
    expect(html).not.toContain("<script>");
  });
  it("reuses chat Markdown across remounts only for identical text in the same cache", () => {
    const cache = chatMarkdownCache();
    const parse = (text: string, plugin = cache) => unified().use(remarkParse).use(plugin).parse(text);
    const first = parse("**old**");
    expect(parse("**new**")).not.toBe(first);
    expect(parse("**old**")).toBe(first);
    expect(parse("**old**", chatMarkdownCache())).not.toBe(first);
    const long = "x".repeat(4097);
    expect(parse(long)).not.toBe(parse(long));
  });
  it("renders collapsible thinking", () => {
    expect(renderToStaticMarkup(<Thinking content="思考摘要" />)).toContain(
      "<details",
    );
  });
  it("keeps a collaboration card readable when the server sends an unfamiliar status", () => {
    const order = {status: "future_status", title: "协作", progress_note: "**进展**"} as unknown as
      React.ComponentProps<typeof CollaborationCard>["order"];
    const html = renderToStaticMarkup(<CollaborationCard order={order} lang="zh" select={() => {}}/>);
    expect(html).not.toContain("未知状态");
    expect(html).toContain("发给 派派");
    expect(html).not.toContain("**进展**");
  });
  it.each([
    ["running", true, true, "attention", "需要你", "Needs you"],
    ["running", true, false, "attention", "需要你", "Needs you"],
    ["running", false, true, "running", "进行中", "Running"],
    ["running", false, false, "running", "进行中", "Running"],
    ["idle", true, true, "attention", "需要你", "Needs you"],
    ["idle", true, false, "attention", "需要你", "Needs you"],
    ["idle", false, true, "complete-unread", "完成（未读）", "Completed (unread)"],
    ["idle", false, false, "complete-read", undefined, undefined],
  ] as const)("renders exclusive ring for %s, needs_you=%s, unread=%s", (status, needs_you, unread, state, zh, en) => {
    const resolved = sidebarSessionStatus({status, needs_you, unread_count:Number(unread)});
    expect(resolved).toBe(state);
    expect(sessionStatusLabel(resolved,"zh")).toBe(zh);
    expect(sessionStatusLabel(resolved,"en")).toBe(en);
    const html = renderToStaticMarkup(<SessionStatusRing status={resolved}/>);
    expect(html).toContain('aria-hidden="true"');
    expect(html).not.toMatch(/<desc|aria-label/);
    if (state === "complete-read") {
      expect(html).not.toMatch(/svg|data-status/);
    } else {
      expect(html).toContain(`data-status="${state}"`);
      expect(html.match(/<circle/g)).toHaveLength(1);
      if (state === "running") expect(html).toContain('stroke-dasharray="68 32"');
      if (state === "complete-unread") expect(html).toContain('fill="currentColor"');
    }
  });
  it("exposes the toggle state", () => {
    expect(
      renderToStaticMarkup(
        <Toggle checked={false} onChange={() => {}} label="访问权" />,
      ),
    ).toContain('aria-checked="false"');
  });
});
