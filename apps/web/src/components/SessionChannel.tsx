import type { Session } from "../api/models";
import type { Lang } from "../preferences";

export function sessionChannelLabel(session: Session, lang: Lang) {
  const kind = session.connector_kind;
  if (!kind) return "";
  const channel = {feishu: lang === "zh" ? "飞书" : "Feishu", wechat: lang === "zh" ? "企微" : "WeCom", webhook: "Webhook"}[kind];
  return channel && session.closed_at ? channel + (lang === "zh" ? " · 已关闭" : " · Closed") : channel;
}

export function SessionChannel({session, lang}: {session: Session; lang: Lang}) {
  const label = sessionChannelLabel(session, lang);
  return label ? <span className="session-channel">{label}</span> : null;
}
