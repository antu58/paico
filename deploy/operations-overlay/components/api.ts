import type { AccountClient } from "../identity/auth";

export const ADMIN_CLOUD_STORAGE = "/api/v1/admin/cloud-storage";
export const ADMIN_SKILLS = "/api/v1/admin/recommended-skills";
export const ADMIN_CLOUD_CHAT_DEFAULTS = "/api/v1/admin/cloud-chat-defaults";
export const ADMIN_CLOUD_AGENTS = "/api/v1/admin/cloud-agents";

export function resourcePath(base: string, id: string) {
  return `${base}/${encodeURIComponent(id)}`;
}

export function writeJSON(client: AccountClient, base: string, id: string, payload: object) {
  return client.request(id ? resourcePath(base, id) : base, {
    method: id ? "PATCH" : "POST", body: JSON.stringify(payload)
  });
}

// AccountClient always sets application/json but allows explicit header
// overrides. Let the browser serialize the multipart body and boundary
// together, then pass the immutable Blob back through AccountClient. This
// preserves token refresh, Bearer auth, reauthentication and error handling,
// without accessing private tokens or replaying a consumed stream.
export async function uploadForm(client: AccountClient, path: string, form: FormData) {
  const encoded = new Response(form);
  const contentType = encoded.headers.get("Content-Type");
  if (!contentType) throw new Error("无法生成上传表单");
  return client.request(path, {
    method: "POST", headers: { "Content-Type": contentType }, body: await encoded.blob()
  });
}

export function commaList(value: string) {
  return [...new Set(value.split(/[,，]/).map(item => item.trim()).filter(Boolean))];
}

export function toggleValue<T extends string>(items: T[], item: T, checked: boolean): T[] {
  return checked ? [...new Set([...items, item])] : items.filter(value => value !== item);
}
