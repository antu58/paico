import { describe, expect, it } from "vitest";
import { previewSeed } from "./seed";
import { formatScheduleDate, formatScheduleFrequency, scheduleErrorMessage, scheduleFailure } from "./schedules";
import type { ScheduledTask } from "./models";

const task = previewSeed().schedules[0];
const freq = (patch: Partial<ScheduledTask>, lang: "zh" | "en") => formatScheduleFrequency({...task,...patch},lang);

describe("localized schedule failures", () => {
  it("isolates the current language and keeps technical output out of the summary", () => {
    const raw = "模型服务暂时不可用 / Model service unavailable";
    expect(scheduleFailure(raw,"zh")).toBe("模型服务暂时不可用，请稍后重试。");
    expect(scheduleFailure(raw,"en")).toBe("Model service unavailable. Try again later.");
    expect(scheduleFailure("No access / 无权限","en")).toBe("No access · Try again later.");
    expect(scheduleFailure("No access / 无权限","zh")).toBe("无权限 · 请稍后重试。");
    expect(scheduleFailure("ERR_UNKNOWN","en")).toBe("Run failed. Check the task settings and retry.");
    expect(scheduleFailure("Gateway timeout","zh")).toBe("执行超时，请稍后重试。");
  });
});

describe("localized schedule time", () => {
  it.each([
    [43200, "每 12 小时", "Every 12 hours"],
    [86400, "每 1 天", "Every 1 day"],
    [90000, "每 1 天 1 小时", "Every 1 day 1 hour"],
  ])("uses the correct interval units for %s seconds", (interval_seconds, zh, en) => {
    expect(freq({schedule_kind:"interval", interval_seconds},"zh")).toBe(zh);
    expect(freq({schedule_kind:"interval", interval_seconds},"en")).toBe(en);
  });
  it("formats one-off schedules and their next run in the task's timezone", () => {
    const run_at = "2026-12-08T01:00:00Z";
    expect(freq({schedule_kind:"once",run_at},"zh")).toBe("单次 · 12月8日 09:00");
    expect(freq({schedule_kind:"once",run_at},"en")).toBe("Once · Dec 8, 09:00");
    expect(formatScheduleDate(run_at,"America/New_York","en")).toBe("Dec 7, 20:00");
    expect(formatScheduleDate(null,"Asia/Shanghai","zh")).toBe("—");
    expect(formatScheduleDate(run_at,"invalid-zone","zh")).toBe("12月8日 01:00 UTC");
  });
  it.each([
    ["0 9 * * *", "每天 09:00", "Every day at 09:00"],
    ["0 */12 * * *", "每天 00:00、12:00", "Every day at 00:00, 12:00"],
    ["30 9,21 * * *", "每天 09:30、21:30", "Every day at 09:30, 21:30"],
    ["05 8 * * MON", "每周一 08:05", "Every Monday at 08:05"],
    ["0 9 * * 1", "每周一 09:00", "Every Monday at 09:00"],
    ["0 9 * * 1-5", "每周一至周五 09:00", "Weekdays at 09:00"],
    ["30 20 15 * *", "每月 15 日 20:30", "On day 15 of every month at 20:30"],
    ["0 9 15 * 1", "0 9 15 * 1 · Asia/Shanghai", "0 9 15 * 1 · Asia/Shanghai"],
    ["*/15 9-17 * * *", "*/15 9-17 * * * · Asia/Shanghai", "*/15 9-17 * * * · Asia/Shanghai"],
  ])("recognizes common cron forms and preserves complex forms (%s)", (cron_expr, zh, en) => {
    expect(freq({cron_expr},"zh")).toBe(zh);
    expect(freq({cron_expr},"en")).toBe(en);
  });
  it("localizes both conflict codes and preserves other errors", () => {
    expect(scheduleErrorMessage({code:"SCHEDULE_LIMIT_REACHED"},"en",20)).toContain("up to 20");
    expect(scheduleErrorMessage(Error("SCHEDULE_ALREADY_RUNNING: queued"),"zh",20)).toContain("正在执行或等待执行");
    expect(scheduleErrorMessage(Error("Offline"),"en",20)).toBe("Offline");
  });
});
