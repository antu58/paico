import type { Message, Workspace, WorkspaceAction } from "./models";
import { isWorkspaceCard, validWorkspaceAction } from "./workspaceAction";
import type { Lang } from "../preferences";

export function workspaceActionLabel(action: WorkspaceAction["action"], lang: Lang): string {
  const zh = lang === "zh";
  switch (action) {
    case "update_skill": return zh ? "修改技能" : "Update skill";
    case "delete_skill": return zh ? "删除技能" : "Delete skill";
    case "trigger_update": return zh ? "更新并重启设备" : "Update and restart device";
    case "disable_device_agent": return zh ? "关停设备智能体" : "Disable device agent";
    default: return zh ? "确认更改" : "Review change";
  }
}

export function hasPendingCard(message: Message): boolean {
  if (message.card_status) return false;
  return Boolean(message.execution_route || ["workspace-action", "item-decision", "worker-decision", "agent-approval", "pai-create", "pai-delete"].includes(message.question_card?.kind || ""));
}

export function needsAttention(messages: Message[]): boolean {
  return messages.some(m => {
    const order = m.question_card?.kind === "bot-collaboration" ? m.question_card.collaboration : undefined;
    return hasPendingCard(m) || (order?.status === "waiting_user" && order.expect_reply !== false);
  });
}

export type AttentionEntry = {key: string; session: string; bot: string; title: string; message?: string};

export function attentionEntries(state: Workspace, lang: Lang): AttentionEntry[] {
  const entries: AttentionEntry[] = [];
  const targets = new Set<string>();
  for (const session of state.sessions) {
    for (const m of session.messages) {
      if (m.question_card && isWorkspaceCard(m.question_card) && (m.execution_route || !validWorkspaceAction(m.question_card))) continue;
      const base = {session: session.session_id, bot: session.bot_id, message: m.message_id};
      if (hasPendingCard(m)) {
        const title = m.question_card?.kind==="agent-approval" ? [state.tasks?.find(t=>t.id===m.question_card?.task_id)?.code,m.question_card.description].filter(Boolean).join(" · ") : m.question_card?.kind==="workspace-action" && m.question_card.workspace_action ? workspaceActionLabel(m.question_card.workspace_action.action, lang) : (m.question_card?.kind === "worker-decision" && m.question_card.worker_decision?.title) || m.question_card?.title ||
          (m.execution_route ? (lang === "zh" ? "确认执行任务" : "Review task") : session.title);
        entries.push({...base, key: m.message_id, title});
        targets.add(session.session_id);
      }
    }
  }
  // A waiting collaboration and its target's confirmation describe the same
  // pending decision. Only fall back to the target chat if no card is present.
  for (const c of state.collaborations || []) {
    if (c.status === "waiting_user" && !targets.has(c.target_session_id)) {
      entries.push({key:c.id, session:c.target_session_id, bot:c.to_bot_id, title:c.title});
      targets.add(c.target_session_id);
    }
  }
  return entries;
}
