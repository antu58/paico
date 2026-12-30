import type { Message, Session, Workspace } from "./models";

type Metadata = { name: string; size_bytes: number; mime_type: string };
export type PreviewKind = "markdown" | "image" | "video" | "pdf" | "text" | "none";
export type ResourceFile = Metadata & { id: string; node_id: string; device_name: string; preview_kind?: PreviewKind };

export function previewKind(file: ResourceFile) {
  const kind = file.preview_kind;
  if (!kind || !["markdown","image","video","pdf","text"].includes(kind)) return;
  if (/\.(?:x?html?|svgz?|xml|xsl)$/i.test(file.name.trim()) ||
      /^(?:text\/html|(?:application|text)\/xml|[^;]+\+xml)(?:;|$)/i.test(file.mime_type)) return "text";
  return kind;
}
export type MediaTimeline = {unit:string; initial:number; points:{minute:number; value:number; image?:string; label?:string}[]};
export type ResourceVersion = Metadata & { version: number; status?:"cleared"; canvas?: unknown; timeline?: MediaTimeline };
const itemStates = ["pending", "running", "completed", "failed", "canceled"] as const;
export type TransferStatus = typeof itemStates[number] | "partial";
export type TransferItem = ResourceFile & {
  status: Exclude<TransferStatus, "partial">;
  bytes_done?: number;
  error_code?: string;
  retryable?: boolean;
};
export type ResourceCard = { schema: 1; id: string; rev: number; title: string } & (
  | { kind: "files"; items: (ResourceFile & {status?:"cleared"})[] }
  | { kind: "artifact"; status?:"cleared"; versions: ResourceVersion[] }
  | { kind: "transfer"; operation: "copy" | "move"; target_node_id: string;
      target_name: string; status: TransferStatus; items: TransferItem[] }
);

const text = (value: unknown): value is string => typeof value === "string" && !!value.trim();
export const validResourceId = (value: unknown): value is string => text(value) && value !== "." && value !== ".." &&
  !/[\\/\x00-\x1f\x7f]|%[0-9a-f]{2}/i.test(value);
const count = (value: unknown): value is number => Number.isSafeInteger(value) && Number(value) >= 0;
const metadata = (item: Metadata) => text(item?.name) && typeof item.mime_type === "string" && count(item.size_bytes);

/** Shared boundary for workspace rows, refreshes and action responses. */
export function parseResourceCard(raw: unknown, messageId: string): ResourceCard | undefined {
  const card = raw as ResourceCard;
  if (card?.schema !== 1 || card.id !== messageId || !validResourceId(card.id) ||
      !count(card.rev) || !card.rev || typeof card.title !== "string") return;
  if (card.kind === "artifact") {
    const versions = card.versions;
    if (!("items" in card) && Array.isArray(versions) && versions.length && versions.every((v, i) =>
      metadata(v) && !("id" in v) && count(v.version) && v.version > (versions[i - 1]?.version ?? 0))) return card;
    return;
  }
  if (card.kind !== "files" && card.kind !== "transfer") return;
  const items = card.items;
  if ("versions" in card || !Array.isArray(items) || !items.length ||
      !items.every(item => metadata(item) && !("version" in item) && validResourceId(item.id) &&
      text(item.node_id) && text(item.device_name)) || new Set(items.map(item => item.id)).size !== items.length) return;
  if (card.kind === "files") return card;
  if ((card.operation === "copy" || card.operation === "move") &&
      text(card.target_node_id) && text(card.target_name) &&
      (card.status === "partial" || itemStates.includes(card.status)) &&
      card.items.every(item => item.node_id !== card.target_node_id && itemStates.includes(item.status) &&
        (item.bytes_done === undefined || count(item.bytes_done) && item.bytes_done <= item.size_bytes) &&
        (item.error_code === undefined || typeof item.error_code === "string") &&
        (item.retryable === undefined || typeof item.retryable === "boolean"))) return card;
}

// Publishing sets rev to the version number. Retiring a version keeps that number.
function retired(card?:ResourceCard){
  if(card?.kind==="artifact")return card.versions.filter(v=>v.status).length+Number(!!card.status);
  return card?.kind==="files"?card.items.filter(f=>f.status).length:0;
}

/** An action may resolve after a newer snapshot, account change or session removal. */
export function applyResourceCard(state: Workspace | null, userId: string, sessionId: string, card: ResourceCard): Workspace | null {
  if (state?.account?.user_id !== userId) return state;
  const session = state.sessions.find(s => s.session_id === sessionId);
  const row = session?.messages.find(m => m.message_id === card.id);
  if (!session || row?.role !== "assistant" || row.resource_card?.kind !== card.kind || row.resource_card.rev >= card.rev) return state;
  const messages = session.messages.map(m => m === row ? {...m, resource_card: card} : m);
  return {...state, sessions: state.sessions.map(s => s === session ? {...s, messages} : s)};
}

// Snapshots own membership and ordering. A resource is versioned independently
// of the session timestamp; never resurrect removed sessions or messages.
export function reconcileResources(previous: Session[], next: Session[]): Session[] {
  if (previous === next || !next.length) return next;
  const sessions = new Map(previous.map(s => [s.session_id, s]));
  return next.map(session => {
    const old = sessions.get(session.session_id);
    if(old && (old.created_at!==session.created_at || old.history_cleared_through!==session.history_cleared_through))return session;
    const before = old?.messages;
    if (before === session.messages || !(before?.some(m => m.resource_card) || session.messages.some(m => m.resource_card))) return session;
    const known = new Map(before?.map(m => [m.message_id, m]));
    const rows = new Map<string, Message>();
    for (const message of session.messages) {
      const id = message.message_id;
      const prior = rows.get(id) ?? known.get(id);
      if (message.role === "assistant" && prior?.role === "assistant" && (prior.resource_card || message.resource_card)) {
        const card = message.resource_card;
        const newer = (card?.rev ?? 0) > (prior.resource_card?.rev ?? 0) ||
          card?.rev === prior.resource_card?.rev && retired(card)>retired(prior.resource_card);
        rows.set(id, {...message,
          content: newer ? message.content || prior.content : prior.content || message.content,
          resource_card: newer ? message.resource_card : prior.resource_card});
      } else rows.set(id, message);
    }
    return {...session, messages: [...rows.values()]};
  });
}
