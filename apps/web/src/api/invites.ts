import { currentLanguage } from "../preferences";

export type RegistrationMode = "open" | "invite_only" | "admin_only";

const statuses = {
  active: ["生效中", "Active"], disabled: ["已停用", "Disabled"], exhausted: ["已用完", "Exhausted"],
  expired: ["已过期", "Expired"], revoked: ["已作废", "Revoked"],
};
export const inviteStatuses = Object.keys(statuses) as (keyof typeof statuses)[];
export function inviteStatus(status: keyof typeof statuses, lang = currentLanguage()) {
  return statuses[status][lang === "zh" ? 0 : 1];
}

export interface InviteCode {
  id: string; code?: string; code_hint: string;
  creator_type: "user" | "admin"; creator_user_id: string;
  created_at: string; expires_at?: string; revoked_at?: string; revoked_by?: string; note: string;
  max_uses: number; effective_max_uses: number; used_count: number; remaining_uses: number;
  status: keyof typeof statuses; active: boolean;
}
export interface InviteUse {
  invite_code_id: string; creator_user_id: string; invited_user_id: string; used_at: string;
}
