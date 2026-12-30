import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { previewSeed } from "../api/seed";
import { SessionWorkerCard, WorkerCard } from "./BotView";
import { CollaborationCard } from "./CollaborationCard";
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
  it("renders collapsible thinking and real Worker state", () => {
    const state = previewSeed();
    expect(renderToStaticMarkup(<Thinking content="思考摘要" />)).toContain(
      "<details",
    );
    for (const progress_known of [true, false]) {
      const worker = {...state.workers[0], progress: 65, progress_known};
      const html = renderToStaticMarkup(<WorkerCard worker={worker} state={state}/>);
      expect(html).toContain("→ 向 ");
      expect(html).not.toContain("执行中");
      expect(html).not.toMatch(/<progress|65%/);
    }
  });
  it("uses the assigned device even when another device has the same engine",()=>{
    const state=previewSeed();
    const worker={...state.workers[0],node_id:"node-linux"};
    expect(renderToStaticMarkup(<WorkerCard worker={worker} state={state}/>)).toContain("Linux Server");
  });
  it("conversation order keeps the unread mark inside a running ring",()=>{
    const html=renderToStaticMarkup(<SessionStatusRing session={{status:"running",unread_count:2,needs_you:false}}/>);
    expect(html).toContain('data-status="running"');
    expect(html).toContain("有未读消息");
    expect(html.match(/<circle/g)).toHaveLength(2);
  });
  it("only hides the running indicator when the active sidebar ring is visible", () => {
    const status = {status: "running" as const, needs_you: false, unread_count: 0};
    expect(renderToStaticMarkup(<SessionStatusRing session={status} hideRunning />)).toBe("");
    expect(renderToStaticMarkup(<SessionStatusRing session={status} hideRunning={false} />)).toContain("running");
    expect(renderToStaticMarkup(<SessionStatusRing session={{...status, needs_you:true}} hideRunning />)).toContain("attention");
  });
  it("folds details and omits outcome labels on both device card paths", () => {
    const state = previewSeed();
    const detail = "已创建 [report.md](file:///tmp/report.md)";
    const full = {...state.workers[0], detail, status: "completed" as const};
    const legacy = {id: "device", summary: detail, status: "succeeded" as const};
    for (const html of [
      renderToStaticMarkup(<WorkerCard worker={full} state={state}/>),
      renderToStaticMarkup(<SessionWorkerCard worker={legacy}/>),
    ]) {
      expect(html).not.toContain("已创建 report.md");
      expect(html).not.toContain("已完成");
      expect(html).not.toContain("file://");
    }
    const status = "future_status" as typeof legacy.status;
    const unknown = {...full, status: "future_status" as typeof full.status, detail: status};
    const html = renderToStaticMarkup(<WorkerCard worker={unknown} state={state}/>);
    expect(html).not.toContain("未知状态");
    expect(html).not.toContain(status);
    expect(renderToStaticMarkup(<SessionWorkerCard worker={{...legacy, status}} lang="en"/>)).toContain("→ Request to Device");
  });
  it("keeps a collaboration card readable when the server sends an unfamiliar status", () => {
    const order = {status: "future_status", title: "协作", progress_note: "**进展**"} as unknown as
      React.ComponentProps<typeof CollaborationCard>["order"];
    const html = renderToStaticMarkup(<CollaborationCard order={order} lang="zh" select={() => {}}/>);
    expect(html).not.toContain("未知状态");
    expect(html).toContain("→ 向 派派 发起请求");
    expect(html).not.toContain("**进展**");
  });
  it.each([
    ["running", true, true, "attention", "75 25", "需要你", "Needs you"],
    ["running", true, false, "attention", "75 25", "需要你", "Needs you"],
    ["running", false, true, "running", "68 32", "进行中", "Running"],
    ["running", false, false, "running", "68 32", "进行中", "Running"],
    ["idle", true, true, "attention", "75 25", "需要你", "Needs you"],
    ["idle", true, false, "attention", "75 25", "需要你", "Needs you"],
    ["idle", false, true, "complete-unread", undefined, "完成（未读）", "Completed (unread)"],
    ["idle", false, false, "complete-read", undefined, "已完成", "Completed"],
  ] as const)("renders exclusive ring for %s, needs_you=%s, unread=%s", (status, needs_you, unread, state, dash, zh, en) => {
    for (const [lang, label] of [["zh", zh], ["en", en]] as const) {
      const html = renderToStaticMarkup(<SessionStatusRing session={{status, needs_you, unread_count:Number(unread)}} lang={lang} />);
      expect(html).toContain(`class="session-status-ring ${state}"`);
      expect(html).toContain(`data-status="${state}"`);
      expect(html).toContain(`aria-label="${label}"`);
      expect(html).toContain(`<title>${label}</title>`);
      expect(html).toContain('width="15" height="15"');
      expect(html).toContain('stroke-width="1.7"');
      if (dash) expect(html).toContain(`stroke-dasharray="${dash}"`);
      else expect(html).not.toContain("stroke-dasharray");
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
