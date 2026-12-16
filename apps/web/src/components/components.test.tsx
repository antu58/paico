import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { previewSeed } from "../api/seed";
import { ItemCard, WorkerCard } from "./BotView";
import { SessionStatusRing } from "./SessionStatusRing";
import { Markdown, Thinking, Toggle } from "./ui";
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
  it("renders collapsible thinking and real Worker state", () => {
    const state = previewSeed();
    expect(renderToStaticMarkup(<Thinking content="思考摘要" />)).toContain(
      "<details",
    );
    const html = renderToStaticMarkup(
      <WorkerCard worker={state.workers[0]} state={state} />,
    );
    expect(html).toContain("65%");
    expect(html).toContain("派派引擎 · Codex");
    const noPercent = renderToStaticMarkup(
      <WorkerCard
        worker={{ ...state.workers[0], progress_known: false }}
        state={state}
      />,
    );
    expect(noPercent).not.toContain("65%");
  });
  it("only hides the running indicator when the active sidebar ring is visible", () => {
    const status = {status: "running" as const, needs_you: false, has_unread: false};
    expect(renderToStaticMarkup(<SessionStatusRing session={status} hideRunning />)).toBe("");
    expect(renderToStaticMarkup(<SessionStatusRing session={status} hideRunning={false} />)).toContain("running");
    expect(renderToStaticMarkup(<SessionStatusRing session={{...status, needs_you:true}} hideRunning />)).toContain("attention");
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
  ] as const)("renders exclusive ring for %s, needs_you=%s, has_unread=%s", (status, needs_you, has_unread, state, dash, zh, en) => {
    for (const [lang, label] of [["zh", zh], ["en", en]] as const) {
      const html = renderToStaticMarkup(<SessionStatusRing session={{status, needs_you, has_unread}} lang={lang} />);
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
  it("shows decision options only for needs-you", () => {
    const item = previewSeed().items[0];
    const props = {
      mutate: async () => true,
      author: "负责人",
      open: () => {},
    };
    expect(renderToStaticMarkup(<ItemCard item={item} {...props} />)).toContain(
      "确认，按计划推进",
    );
    expect(
      renderToStaticMarkup(
        <ItemCard
          item={{ ...item, status: "completed", resolution: "已确认" }}
          {...props}
        />,
      ),
    ).not.toContain("确认，按计划推进");
    expect(
      renderToStaticMarkup(
        <Toggle checked={false} onChange={() => {}} label="访问权" />,
      ),
    ).toContain('aria-checked="false"');
  });
});
