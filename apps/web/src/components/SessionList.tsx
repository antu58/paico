import { DialogActions } from "./overlays";
import { useState } from "react";
import { X } from "lucide-react";
import { SessionChannel } from "./SessionChannel";
import { SessionSource } from "./CollaborationCard";
import { type Bot, type Session } from "../api/models";
import { needsDeleteConfirmation, recentSessions, sessionAttentionLabels, sessionDisplayTitle } from "../api/sessions";
import { Modal } from "./ui";
import type { Mutate } from "./BotView";

import { SessionStatusRing } from "./SessionStatusRing";

export function DraftPreview({text, lang}: {text: string; lang: "zh" | "en"}) {
  return <span className="draft-preview"><span className="draft-prefix">{lang === "zh" ? "[草稿]" : "[Draft]"}</span> {text}</span>;
}

export function AllSessions({
  draftPreviews,
  localRows = [],
  sessions,
  bots = [],
  selected,
  select,
  mutate,
  draftSessionIds = [],
  lang = "zh",
}: {
  draftPreviews?: ReadonlyMap<string, string>;
  localRows?: Session[];
  sessions: Session[];
  bots?: Bot[];
  selected?: string;
  select: (id: string) => void;
  mutate: Mutate;
  draftSessionIds?: string[];
  lang?: "zh" | "en";
}) {
  const [pendingId, setPendingId] = useState<string>();
  const pending=sessions.find(s=>s.session_id===pendingId);
  const [busy, setBusy] = useState(false);
  const localIds = new Set(localRows.map(row => row.session_id));
  const all = [...localRows, ...recentSessions(sessions.filter(row => !localIds.has(row.session_id)))];
  const hasAttachments = (session: Session) => Boolean(session.draft_attachments?.length) || draftSessionIds.includes(session.session_id) || session.messages.some(m=>m.attachments?.length);
  function preview(session: Session) {
    const text = draftPreviews?.get(session.session_id);
    if (text) return <small><DraftPreview text={text} lang={lang}/></small>;
    if (session.source_bot_id) return <SessionSource sourceId={session.source_bot_id} bots={bots} lang={lang}/>;
    return <small>{session.last_message_preview || (lang === "zh" ? "暂无消息" : "No messages")}</small>;
  }
  async function remove(session: Session, confirmed = false) {
    if (!confirmed && (needsDeleteConfirmation(session)||hasAttachments(session))) {
      setPendingId(session.session_id);
      return;
    }
    setBusy(true);
    try {
      if (
        await mutate({ type: "session.delete", session_id: session.session_id })
      )
        setPendingId(undefined);
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <div className="all-sessions">
        {all.length === 0 && <p className="sessions-empty muted small">{lang === "zh" ? "暂无会话" : "No conversations"}</p>}
        {all.map((s) => (
          <div className="all-session-entry" key={s.session_id}>
            <div className={"all-session-row" + (s.session_id === selected ? " selected" : "")}>
              <button
                type="button"
                className={
                  "session-row " + (s.has_unread ? "unread" : "")
                }
                onClick={() => select(s.session_id)}
                aria-label={`${lang === "zh" ? "打开会话" : "Open chat"} ${sessionDisplayTitle(s,lang)}`}
              >
                <SessionStatusRing session={s} lang={lang} />
                <span className="all-session-text">
                  <strong>{sessionDisplayTitle(s,lang)} <SessionChannel session={s} lang={lang}/></strong>
                  {preview(s)}
                </span>
              </button>
              {!localIds.has(s.session_id) && <button
                type="button"
                className="icon-button session-delete"
                aria-label={`${lang === "zh" ? "删除会话" : "Delete chat"} ${sessionDisplayTitle(s,lang)}`}
                title={lang === "zh" ? "删除会话" : "Delete chat"}
                disabled={busy}
                onClick={event => { event.stopPropagation(); void remove(s); }}
              >
                <X size={15} strokeWidth={1.5} />
              </button>}
            </div>
            {(s.has_unread || s.needs_you) && (
              <div className="session-recovery-actions">
                {s.has_unread && (
                  <button
                    className="text-button"
                    onClick={() =>
                      void mutate({
                        type: "session.read",
                        session_id: s.session_id,
                      })
                    }
                  >
                    标为已读
                  </button>
                )}
                {s.needs_you && !s.collaboration_needs_you && !s.messages.some(m=>m.question_card||m.execution_route||m.item_ids?.length) && (
                  <button
                    className="text-button"
                    onClick={() =>
                      void mutate({
                        type: "session.state",
                        session_id: s.session_id,
                        patch: { needs_you: false },
                      })
                    }
                  >
                    清除需要你
                  </button>
                )}

              </div>
            )}
          </div>
        ))}
      </div>
      {pending && (
        <Modal
          title="确认删除会话"
          dismissible={!busy}
          close={() => {
            if (!busy) setPendingId(undefined);
          }}
        >
          <p>
            「{sessionDisplayTitle(pending,lang)}」
            {sessionAttentionLabels(pending, lang).join("、")}
            。删除后会话及聊天记录无法恢复。{hasAttachments(pending)&&"会话附件也将删除，并释放云空间。"}
          </p>
          <DialogActions>
            <button
              className="secondary"
              disabled={busy}
              onClick={() => setPendingId(undefined)}
            >
              取消
            </button>
            <button
              className="danger"
              disabled={busy}
              onClick={() => void remove(pending, true)}
            >
              确认删除
            </button>
          </DialogActions>
        </Modal>
      )}
    </>
  );
}
