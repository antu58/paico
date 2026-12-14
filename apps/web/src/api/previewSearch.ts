import type { PreviewWorkspace } from "./previewAttachments";
import { searchGroups, trimSearch, validSearchQuery, type SearchOptions, type SearchRange, type SearchResult } from "./search";
import { RemoteRequestError } from "./remote";

// Go's simple rune lowercasing keeps offsets stable (including capital İ and
// sigma); use one lowercased scalar per input scalar in this local fixture.
const fold = (text: string) => Array.from(text, p => Array.from(p.toLowerCase())[0]).join("");
const needle = (text: string) => fold(text.replaceAll("[已脱敏]", "\0".repeat(5)));
const matches = (text: string, terms: string[]) => terms.every(term => text.includes(term));

// Preview can contain locally entered text too; do not surface common tokens,
// credentialed URLs or private keys in its search excerpts.
function redact(text: string) {
  return text
    .replace(/-----BEGIN [^-]*PRIVATE KEY-----[\s\S]*?(?:-----END [^-]*PRIVATE KEY-----|$)/g, "[已脱敏]")
    .replace(/((?:authorization\s*[:=]\s*(?:basic|oauth|bearer)\s+|(?:access|refresh|oauth)[ _-]?token\s*[:=]\s*|(?:password|secret|token|密码|密钥|令牌)\s*[:=：]\s*))(?:"[^"]*"|'[^']*'|[^\s"',;，；。]+)/gi, "$1[已脱敏]")
    .replace(/\bBearer\s+[^\s"',;，；。]+/gi, "Bearer [已脱敏]")
    .replace(/(\b[a-z][a-z0-9+.-]*:\/\/)[^/\s"<>?#]+@/gi, "$1[已脱敏]@")
    .replace(/\b(?:(?:sk-|github_pat_|gh[pousr]_|AIza|ya29\.|xox[baprs]-)[a-z0-9_.-]+|eyJ[a-z0-9_.-]{8,})/gi, "[已脱敏]");
}

function fullHighlights(text: string, terms: string[]) {
  const points = Array.from(needle(text));
  const ranges: SearchRange[] = [];
  for (const term of terms) {
    const width = Array.from(term).length;
    for (let i = 0; i + width <= points.length; i++) {
      if (points.slice(i, i + width).join("") === term) ranges.push({start: i, end: i + width});
    }
  }
  ranges.sort((a, b) => a.start - b.start || a.end - b.end);
  return ranges;
}
function clipHighlights(ranges: SearchRange[], start: number, end: number, offset: number) {
  const result: SearchRange[] = [];
  for (const range of ranges) {
    if (range.start >= end || range.end <= start) continue;
    const next = {start: Math.max(range.start, start) - start + offset, end: Math.min(range.end, end) - start + offset};
    const previous = result.at(-1);
    if (previous && next.start < previous.end) previous.end = Math.max(previous.end, next.end);
    else result.push(next);
  }
  return result;
}
export function previewSnippet(text: string, terms: string[], title = false) {
  const points = Array.from(text), ranges = fullHighlights(text, terms);
  if (title || points.length <= 160) return {snippet: text, highlights: clipHighlights(ranges, 0, points.length, 0)};
  // Match the server's bound (158 body points + two reserved ellipses).
  const first = ranges[0]?.start ?? 0;
  const width = Math.max(0, ...ranges.filter(r => r.start === first).map(r => r.end - r.start));
  const start = Math.min(Math.max(0, first - Math.max(0, Math.min(48, 158 - width))), points.length - 158);
  const end = start + 158;
  const prefix = start > 0 ? "…" : "", suffix = end < points.length ? "…" : "";
  return {snippet: prefix + points.slice(start, end).join("") + suffix, highlights: clipHighlights(ranges, start, end, prefix.length)};
}
type Ranked<T> = {rank: number; time: string; id: string; item: T};
function sorted<T>(rows: Ranked<T>[], limit: number) {
  return rows.sort((a, b) => a.rank - b.rank || Date.parse(b.time) - Date.parse(a.time) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0)).slice(0, limit).map(r => r.item);
}
export function previewSearch(workspace: PreviewWorkspace, options: SearchOptions): SearchResult {
  const query = trimSearch(options.q), scope = options.scope ?? "all", limit = options.limit ?? 20;
  if (!validSearchQuery(query) || !["all", ...searchGroups].includes(scope) ||
      !Number.isInteger(limit) || limit < 1 || limit > 50 ||
      (options.connector_kind && !["manual", "feishu", "wechat", "webhook"].includes(options.connector_kind))) {
    throw new RemoteRequestError("Invalid search", 400);
  }
  if (!workspace.account) throw new RemoteRequestError("Sign in required", 401);
  const terms = query.split(/\p{White_Space}+/u), folded = terms.map(fold), phrase = fold(query);
  const result: SearchResult = {query, terms, scope, messages: [], sessions: [], projects: [], counts: {messages: 0, sessions: 0, projects: 0}, has_more: {messages: false, sessions: false, projects: false}};
  const members = new Map(workspace.bots.filter(b => !b.deleting_at).map(b => [b.bot_id, b]));
  if (options.bot_id && !members.has(options.bot_id)) return result;
  const messages: Ranked<SearchResult["messages"][number]>[] = [], sessions: Ranked<SearchResult["sessions"][number]>[] = [];
  if (scope !== "projects") for (const s of workspace.sessions) {
    const bot = members.get(s.bot_id);
    if (!bot || s.deleting_at || (options.bot_id && options.bot_id !== s.bot_id) ||
        (options.connector_kind && options.connector_kind !== (s.connector_kind ?? "manual"))) continue;
    const common = {session_id: s.session_id, bot_id: s.bot_id, bot_name: redact(bot.name), connector_kind: s.connector_kind ?? null, closed_at: s.closed_at ?? null};
    const title = redact(s.title), loweredTitle = needle(title);
    if (scope !== "sessions") for (const m of s.messages) {
      if (m.role === "system") continue;
      const card=m.question_card;
      const text=card?.kind==="agent-approval"?[
        workspace.tasks?.find(t=>t.id===card.task_id)?.code,"权限申请",m.content,
        m.card_status==="allowed"?"已允许":m.card_status==="denied"?"已拒绝":m.card_status==="expired"?"已超时失效":"待你处理",
      ].filter(Boolean).join(" "):m.content;
      const content = redact(text), lower = needle(content);
      if (!matches(lower, folded)) continue;
      messages.push({rank: lower.includes(phrase) ? 0 : 1, time: m.created_at, id: m.message_id, item: {...common, message_id: m.message_id, session_title: title, role: m.role, created_at: m.created_at, ...previewSnippet(content, folded)}});
    }
    if (scope !== "messages" && matches(loweredTitle, folded)) {
      sessions.push({rank: loweredTitle.startsWith(phrase) ? 0 : loweredTitle.includes(phrase) ? 1 : 2,
        time: s.last_message_at, id: s.session_id, item: {...common, title, last_message_at: s.last_message_at,
          last_message_preview: Array.from(trimSearch(redact(s.last_message_preview))).slice(0, 160).join(""), highlights: previewSnippet(title, folded, true).highlights}});
    }
  }
  const projects: Ranked<SearchResult["projects"][number]>[] = [];
  if (scope === "all" || scope === "projects") {
    const belongs = (ids: string[] | undefined) => !options.bot_id || ids?.includes(options.bot_id);
    const entities = [
      ...workspace.projects.filter(p => belongs(p.bot_ids) || belongs(workspace.groups.find(g => g.group_id === p.group_id)?.direct_bot_ids))
        .map(p => ({...p, id: p.project_id, kind: "project" as const, updated_at: p.created_at ?? ""})),
      ...workspace.groups.filter(g => belongs(g.direct_bot_ids) || workspace.projects.some(p => p.group_id === g.group_id && belongs(p.bot_ids)))
        .map(g => ({...g, id: g.group_id, kind: "group" as const, updated_at: g.updated_at ?? g.created_at ?? ""})),
    ];
    const task = /^[Tt]-[0-9]+$/.test(query)
      ? [...(workspace.tasks ?? workspace.projects.flatMap(p => p.tasks || [])), ...(workspace.closed_project_tasks ?? [])].find(t => t.code === query.toUpperCase())
      : undefined;
    for (const e of entities) {
      const fields = [e.code ?? "", e.name, e.description, e.context_note ?? ""].map(redact), lower = fields.map(needle);
      if (e.kind === "project" && task?.project_id === e.id) {
        projects.push({rank: 0, time: e.updated_at, id: e.id, item: {
          kind: e.kind, id: e.id, updated_at: e.updated_at, code: fields[0], name: fields[1], description: fields[2],
          matched_field: "task_code", ...previewSnippet(redact(task.code+" "+task.title), folded)
        }});
        continue;
      }
      if (!matches(lower.join("\n"), folded)) continue;
      const exact = lower.findIndex((f, i) => i <= 1 && f === phrase);
      const index = exact >= 0 ? exact : lower.findIndex(f => folded.some(term => f.includes(term)));
      if (index < 0) continue;
      projects.push({rank: exact >= 0 ? 0 : Math.max(1, index), time: e.updated_at, id: e.id, item: {
        kind: e.kind, id: e.id, updated_at: e.updated_at, code: fields[0], name: fields[1], description: fields[2],
        matched_field: (["code", "name", "description", "context_note"] as const)[index], ...previewSnippet(fields[index], folded)
      }});
    }
  }
  result.messages = sorted(messages, limit);
  result.sessions = sorted(sessions, limit);
  result.projects = sorted(projects, limit);
  result.counts = {messages: messages.length, sessions: sessions.length, projects: projects.length};
  for (const group of searchGroups) result.has_more[group] = result.counts[group] > result[group].length;
  return result;
}
