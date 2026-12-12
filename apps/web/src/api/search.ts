import type { ConnectorKind } from "./types";

export const searchGroups = ["messages", "sessions", "projects"] as const;
export type SearchGroup = typeof searchGroups[number];
export type SearchScope = "all" | SearchGroup;
export type SearchConnector = "manual" | ConnectorKind;
export type SearchOptions = {
  q: string;
  scope?: SearchScope;
  bot_id?: string;
  connector_kind?: SearchConnector;
  limit?: number;
};
export type SearchRange = {start: number; end: number};
type SearchChat = {session_id: string; bot_id: string; bot_name: string; connector_kind: ConnectorKind | null; closed_at: string | null};
export type SearchMessage = SearchChat & {message_id: string; session_title: string; role: "user" | "assistant"; snippet: string; highlights: SearchRange[]; created_at: string};
export type SearchSession = SearchChat & {title: string; last_message_preview: string; last_message_at: string; highlights: SearchRange[]};
export type SearchProject = {kind: "project" | "group"; id: string; code: string; name: string; description: string; matched_field: "task_code" | "code" | "name" | "description" | "context_note"; snippet: string; highlights: SearchRange[]; updated_at: string};
export type SearchResult = {
  query: string;
  terms: string[];
  scope: SearchScope;
  messages: SearchMessage[];
  sessions: SearchSession[];
  projects: SearchProject[];
  counts: Record<SearchGroup, number>;
  has_more: Record<SearchGroup, boolean>;
};
export type SearchHit =
  | {group: "messages"; item: SearchMessage}
  | {group: "sessions"; item: SearchSession}
  | {group: "projects"; item: SearchProject};

export function trimSearch(text: string) {
  return text.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "");
}
export function validSearchQuery(query: string) {
  const points = Array.from(trimSearch(query));
  return points.length > 0 && points.length <= 200 && !points.some(p => p === "\0" || /^[\uD800-\uDFFF]$/.test(p));
}
export function searchParams(options: SearchOptions) {
  const q = trimSearch(options.q);
  if (!validSearchQuery(q)) throw new Error("Invalid search query");
  const params = new URLSearchParams({q});
  if (options.scope) params.set("scope", options.scope);
  if (options.bot_id) params.set("bot_id", options.bot_id);
  if (options.connector_kind) params.set("connector_kind", options.connector_kind);
  if (options.limit !== undefined) params.set("limit", String(options.limit));
  return params;
}

/** The wire offsets count Unicode code points, not UTF-16 units or graphemes.
 * Any invalid range invalidates the whole annotation, leaving the original text intact. */
export function highlightParts(text: string, ranges: readonly SearchRange[] | null | undefined) {
  const points = Array.from(text);
  const plain = [{text, marked: false}];
  if (!Array.isArray(ranges) || ranges.length === 0) return plain;
  let cursor = 0;
  const parts: typeof plain = [];
  for (const range of ranges) {
    if (!range || !Number.isInteger(range.start) || !Number.isInteger(range.end) ||
      range.start < cursor || range.start >= range.end || range.end > points.length) return plain;
    if (range.start > cursor) parts.push({text: points.slice(cursor, range.start).join(""), marked: false});
    parts.push({text: points.slice(range.start, range.end).join(""), marked: true});
    cursor = range.end;
  }
  if (cursor < points.length) parts.push({text: points.slice(cursor).join(""), marked: false});
  return parts;
}
