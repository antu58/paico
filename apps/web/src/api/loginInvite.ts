import { nativeCallback } from "../routes";

const hintKey = "paico.invite";
export const normalizeInvite = (value: string) => value.replace(/\s/g, "").toUpperCase();

// Only the prefill may survive a same-tab SSO round trip. A ticket never enters storage.
export function takeLoginInvite() {
  const url = new URL(location.href), fragment = new URLSearchParams(url.hash.slice(1));
  const query = url.searchParams;
  const ticket = url.pathname === "/login/" && query.get("mode") === "invite"
    ? fragment.get("pending_invite_ticket") : null;
  const hint = fragment.get("invite") ?? query.get("invite");
  if (hint !== null || fragment.has("pending_invite_ticket") || query.has("pending_invite_ticket")) {
    query.delete("invite");
    query.delete("pending_invite_ticket");
    if (fragment.has("invite") || fragment.has("pending_invite_ticket")) url.hash = "";
    history.replaceState(history.state, "", url.pathname + url.search + url.hash);
    if (hint !== null) {
      const code = normalizeInvite(hint);
      clearInviteHint();
      if (/^[A-Z0-9]{1,32}$/.test(code)) {
        sessionStorage.setItem(hintKey, JSON.stringify({code, until: Date.now() + 600_000}));
      }
    }
  }
  return ticket && ticket.length <= 128 ? ticket : "";
}

export function clearInviteHint() {
  sessionStorage.removeItem(hintKey);
}

export function inviteHint(): string {
  try {
    const hint = JSON.parse(sessionStorage.getItem(hintKey) || "null");
    if (hint?.until > Date.now() && typeof hint.code === "string") return hint.code;
  } catch { /* Discard malformed data from a prior visit. */ }
  clearInviteHint();
  return "";
}

// The native app checks its original random state and PKCE verifier. Only the
// final grant (or cancellation) crosses the scheme boundary, never a ticket.
export function nativeSignInLink(url: URL) {
  if (url.pathname !== nativeCallback) return;
  const state = url.searchParams.get("state");
  if (!state || !/^paico-(ios|android|desktop)\.[A-Za-z0-9_-]{32}$/.test(state)) return;
  const code = url.searchParams.get("code"), error = url.searchParams.get("error");
  if (!code && !error) return;
  const params = new URLSearchParams({state});
  if (error) params.set("error", "access_denied");
  else params.set("code", code!);
  return "skiff://callback?" + params;
}
