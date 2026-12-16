import type { ScheduledTask } from "./models";
import type { Lang } from "../preferences";

/** Absolute times use the task's own zone, even when the viewer travels. */
export function formatScheduleDate(value: string | null, timezone: string, lang: Lang): string {
  if (!value || !Number.isFinite(Date.parse(value))) return "—";
  const date = new Date(value);
  const format = (timeZone: string) => {
    const locale = lang === "zh" ? "zh-CN" : "en-US";
    const day = new Intl.DateTimeFormat(locale, {month:"short", day:"numeric", timeZone}).format(date);
    const time = new Intl.DateTimeFormat(locale, {hour:"2-digit", minute:"2-digit", hourCycle:"h23", timeZone}).format(date);
    return lang === "zh" ? day + " " + time : day + ", " + time;
  };
  try { return format(timezone || Intl.DateTimeFormat().resolvedOptions().timeZone); }
  catch { return format("UTC") + " UTC"; }
}

const weekdays = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
const weekdayZh = ["日", "一", "二", "三", "四", "五", "六"];
function parseDay(value: string): number | undefined {
  if (/^[0-7]$/.test(value)) return Number(value) % 7;
  const index = weekdays.findIndex(day => day.slice(0, 3).toLowerCase() === value.toLowerCase());
  return index < 0 ? undefined : index;
}
function intervalLabel(seconds: number, lang: Lang): string {
  const units = [[86400,"天","day"],[3600,"小时","hour"],[60,"分钟","minute"],[1,"秒","second"]] as const;
  let remaining = seconds;
  const parts: string[] = [];
  for (const [size, zh, en] of units) {
    const count = Math.floor(remaining / size);
    if (!count) continue;
    remaining -= count * size;
    parts.push(lang === "zh" ? count + " " + zh : count + " " + en + (count === 1 ? "" : "s"));
  }
  return parts.length ? (lang === "zh" ? "每 " + parts.join(" ") : "Every " + parts.join(" ")) : "—";
}

export function formatScheduleFrequency(task: ScheduledTask, lang: Lang): string {
  const zh = lang === "zh";
  if (task.schedule_kind === "interval") return intervalLabel(task.interval_seconds, lang);
  if (task.schedule_kind === "once") return (zh ? "单次" : "Once") + " · " + formatScheduleDate(task.run_at, task.timezone, lang);
  const [minute, hour, monthDay, month, weekDay, extra] = task.cron_expr.trim().split(/\s+/);
  const fallback = [task.cron_expr, task.timezone].filter(Boolean).join(" · ");
  // Interpret only unambiguous common five-field expressions. In particular,
  // cron's day-of-month/day-of-week OR semantics must not be mislabeled.
  if (extra !== undefined || month !== "*" || !/^\d{1,2}$/.test(minute) || Number(minute) > 59) return fallback;
  const mm = minute.padStart(2, "0");
  if (hour === "*" && monthDay === "*" && weekDay === "*") return zh ? `每小时 :${mm}` : `Hourly at :${mm}`;
  if (monthDay === "*" && weekDay === "*") {
    // Two runs a day (e.g. 0 */12 * * *) are common under the interval limit.
    // Expand small hour lists rather than falsely implying a uniform interval.
    const step = hour?.match(/^(\*|\d{1,2})\/(\d{1,2})$/);
    let hours: number[] = [];
    if (step && Number(step[2]) > 0 && Number(step[2]) <= 24) {
      const start = step[1] === "*" ? 0 : Number(step[1]);
      for (let h = start; h < 24; h += Number(step[2])) hours.push(h);
    } else if (/^\d{1,2}(,\d{1,2})+$/.test(hour || "")) {
      hours = [...new Set(hour.split(",").map(Number))].sort((a,b) => a-b);
    }
    if (hours.length > 0 && hours.length <= 4 && hours.every(h => h <= 23)) {
      const times = hours.map(h => String(h).padStart(2, "0") + ":" + mm);
      return zh ? "每天 " + times.join("、") : "Every day at " + times.join(", ");
    }
  }
  if (!/^\d{1,2}$/.test(hour) || Number(hour) > 23) return fallback;
  const time = hour.padStart(2,"0") + ":" + mm;
  if (monthDay === "*" && weekDay === "*") return zh ? "每天 " + time : "Every day at " + time;
  if (monthDay === "*" && /^(1-5|MON-FRI)$/i.test(weekDay)) return zh ? "每周一至周五 " + time : "Weekdays at " + time;
  if (monthDay === "*" && weekDay) {
    const days = weekDay.split(",").map(parseDay);
    if (days.every(day => day !== undefined)) {
      const unique = [...new Set(days as number[])];
      return zh ? "每周" + unique.map(day => weekdayZh[day]).join("、") + " " + time
        : "Every " + unique.map(day => weekdays[day]).join(", ") + " at " + time;
    }
  }
  if (weekDay === "*" && /^\d{1,2}$/.test(monthDay) && Number(monthDay) >= 1 && Number(monthDay) <= 31)
    return zh ? `每月 ${Number(monthDay)} 日 ${time}` : `On day ${Number(monthDay)} of every month at ${time}`;
  return fallback;
}

export function scheduleErrorMessage(error: unknown, lang: Lang, maxActive: number): string {
  const zh = lang === "zh", raw = error instanceof Error ? error.message : String(error);
  const code = ((error as {code?: string} | undefined)?.code || "") + " " + raw;
  if (code.includes("SCHEDULE_LIMIT_REACHED"))
    return zh ? `最多启用 ${maxActive} 个定时任务，请先暂停其他任务。` : `You can enable up to ${maxActive} schedules. Pause another task first.`;
  if (code.includes("SCHEDULE_ALREADY_RUNNING"))
    return zh ? "任务正在执行或等待执行，请稍后重试。" : "This task is running or queued. Try again later.";
  return raw;
}

export function scheduleFailure(raw: string, lang: Lang) {
  const zh = lang === "zh";
  if (/模型|model/i.test(raw) && /不可用|unavailable/i.test(raw)) {
    return zh ? "模型服务暂时不可用，请稍后重试。" : "Model service unavailable. Try again later.";
  }
  if (/超时|timeout|timed out/i.test(raw)) return zh ? "执行超时，请稍后重试。" : "The run timed out. Try again later.";
  const reason = raw.split(" / ").map(s => s.trim()).find(s =>
    s && s.length <= 90 && !/[{}_/\n\r]/.test(s) && /[一-鿿]/.test(s) === zh);
  if (reason) return reason + (zh ? " · 请稍后重试。" : " · Try again later.");
  return zh ? "执行失败，请检查任务设置后重试。" : "Run failed. Check the task settings and retry.";
}
