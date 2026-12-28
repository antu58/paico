// Never navigate the privileged renderer to an address supplied by another app.
export function loginLink(raw: string, expectedState?: string) {
  if (!raw.startsWith("skiff://") || !URL.canParse(raw)) return;
  const url = new URL(raw);
  if (url.username || url.password || url.port || !["", "/"].includes(url.pathname)) return;
  if (url.host === "login") {
    const code = url.searchParams.get("invite")?.replace(/\s/g, "").toUpperCase();
    if (code && /^[A-Z0-9]{1,32}$/.test(code)) return "#invite=" + code;
  }
  if (url.host !== "callback" || !expectedState || url.searchParams.get("state") !== expectedState) return;
  const grant = new URLSearchParams({state:expectedState});
  const code = url.searchParams.get("code");
  if (url.searchParams.has("error")) grant.set("error", "access_denied");
  else if (code) grant.set("code", code);
  else return;
  return "?" + grant;
}
