import type { QuestionCard } from "./models";

// A partially decoded action must never turn into a reply or a task decision.
export function isWorkspaceCard(card?: QuestionCard) {
  return card?.kind === "workspace-action" || card?.target_kind === "working-folder-grant" || !!card?.workspace_action;
}

function readable(value: unknown): value is string {
  return typeof value === "string" && !!value.trim() && !/[\p{Cc}\p{Cf}\p{Cs}\u2028\u2029]/u.test(value);
}

export function validWorkspaceAction(card: QuestionCard) {
  const a = card.workspace_action;
  if (card.kind !== "workspace-action" || !a || !readable(a.proposal_id) || !readable(a.target_id) ||
    !readable(card.task_id) || !readable(card.activity_id) ||
    (card.decision_id !== undefined && card.decision_id !== card.activity_id) ||
    (card.target_id !== undefined && card.target_id !== a.target_id)) return false;
  return !card.target_kind && !("paths" in a || "reason" in a || "node_name" in a) &&
      ["update_skill","delete_skill","disable_device_agent","trigger_update"].includes(a.action);
}
