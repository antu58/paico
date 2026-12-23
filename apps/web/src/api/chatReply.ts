import { isWorkspaceCard } from "./workspaceAction";
import type { Message, ReplyTarget, Session } from "./models";

export function isQuestion(m: Message) {
  return !isWorkspaceCard(m.question_card) && m.reply_kind==="question" && m.role==="assistant";
}

export function replyText(m: Message) {
  const card=m.question_card;
  return m.content.trim() || (isQuestion(m) && (card?.description || card?.worker_decision?.summary || card?.title))
    || m.attachments?.find(file=>!file.deleting)?.filename || m.local_files?.[0]?.name || "";
}

// Keep only identity and the version seen at selection. Never cache a quotation.
export function replyTarget(m: Message): ReplyTarget | undefined {
  if (isWorkspaceCard(m.question_card) || !m.message_id || m.interrupted || m.role==="system" || (m.status && !["sent","completed"].includes(m.status))) return;
  if (m.reply_kind==="message")return {id:m.message_id,kind:"message"};
  if (!isQuestion(m) || m.card_status) return;
  const card=m.question_card;
  if (card?.kind!=="item-decision") return {id:m.message_id,kind:"question"};
  const v=card.version;
  return {id:m.message_id,kind:"question",version:v && Number.isSafeInteger(v) && v>0 ? v : null};
}

export function replySource(session: Session | undefined, reply: ReplyTarget) {
  const row=session?.messages.find(m=>m.message_id===reply.id);
  const current=row && replyTarget(row);
  if (current && current.kind===reply.kind && current.version!==null && current.version===reply.version) return row;
}
