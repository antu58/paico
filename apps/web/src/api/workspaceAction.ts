import { validNodeId } from "./hostSnapshot";
import type { Message, QuestionCard } from "./models";

// A partially decoded action must never turn into a reply or a task decision.
export function isWorkspaceCard(card?: QuestionCard) {
  return card?.kind === "workspace-action" || card?.target_kind === "working-folder-grant" || !!card?.workspace_action;
}

export function grantBlock(reason:string):Message["grant_blocked"] {
  if (reason.includes("FOLDER_GRANT_OFFLINE")) return;
  if (reason.includes("FOLDER_GRANT_CLIENT_UPDATE")) return "update";
  if (reason.includes("FOLDER_GRANT_CHANGED")) return "changed";
  return "conflict";
}

export function grantBlockLabel(reason:Message["grant_blocked"], zh:boolean) {
  switch (reason) {
    case "changed": return zh?"设备已重新连接，请重新申请。":"The device reconnected. Ask again.";
    case "update": return zh?"请更新客户端后核对工作文件夹。":"Update the app to review working folders.";
    case "conflict": return zh?"申请已变化或已处理，请核对最新状态。":"This request changed or was resolved. Check the latest status.";
    default: return zh?"设备离线，未授权。":"Device offline. Access was not granted.";
  }
}

function readable(value: unknown): value is string {
  return typeof value === "string" && !!value.trim() && !/[\p{Cc}\p{Cf}\p{Cs}\u2028\u2029]/u.test(value);
}

function fullPath(path: string) {
  if (!readable(path) || path.trim() !== path || new TextEncoder().encode(path).length > 2048) return false;
  const parts = /^[A-Za-z]:[\\/]/.test(path) ? path.slice(3).split(/[\\/]/) :
    path.startsWith("/") && !path.includes("\\") ? path.slice(1).split("/") : [];
  return parts.length > 0 && parts.every(p => p && p !== "." && p !== ".." && !p.includes(":"));
}

export function validWorkspaceAction(card: QuestionCard) {
  const a = card.workspace_action;
  if (card.kind !== "workspace-action" || !a || !readable(a.proposal_id) || !readable(a.target_id) ||
    !readable(card.task_id) || !readable(card.activity_id) ||
    (card.decision_id !== undefined && card.decision_id !== card.activity_id) ||
    (card.target_id !== undefined && card.target_id !== a.target_id)) return false;
  if (a.action !== "grant_working_folders")
    return !card.target_kind && a.paths === undefined && a.reason === undefined && a.node_name === undefined &&
      ["update_skill","delete_skill","disable_device_agent","trigger_update"].includes(a.action);
  return card.target_kind === "working-folder-grant" && card.target_id === a.target_id &&
    validNodeId(a.target_id) && a.target_id !== "cloud" && readable(a.node_name) &&
    readable(a.reason) && Array.from(a.reason).length <= 300 &&
    Number.isSafeInteger(card.revision) && card.revision! > 0 &&
    typeof card.expires_at === "string" && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/.test(card.expires_at) &&
    Number.isFinite(Date.parse(card.expires_at)) &&
    Array.isArray(a.paths) && a.paths.length > 0 && a.paths.length <= 20 &&
    new Set(a.paths).size === a.paths.length && a.paths.every(fullPath);
}
