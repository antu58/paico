import { DialogActions } from "./overlays";
import { useState, useSyncExternalStore } from "react";
import type { DraftText, DraftPreviews } from "../api/chatDrafts";
import { Trash2 } from "lucide-react";
import { SessionChannel } from "./SessionChannel";
import { SessionSource } from "./CollaborationCard";
import { type Bot, type Session } from "../api/models";
import { needsDeleteConfirmation, recentSessions, sessionAttentionLabels, sessionDisplayTitle } from "../api/sessions";
import { Modal } from "./ui";
import type { Mutate } from "./BotView";

import { SessionStatusRing } from "./SessionStatusRing";

export function DraftPreview({text, lang}: {text: DraftText; lang: "zh" | "en"}) {
  const preview = useSyncExternalStore(text.subscribe, text.read).trim().replace(/\s+/g, " ");
  return <span className="draft-preview"><span className="draft-prefix">{lang === "zh" ? "[草稿]" : "[Draft]"}</span> {preview}</span>;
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
  draftPreviews?: DraftPreviews;
  localRows?: Session[];
  sessions: Session[];
  bots?: Bot[];
  selected?: string;
  select: (id: string) => void;
  mutate: Mutate;
  draftSessionIds?: string[];
  lang?: "zh" | "en";
}) {
  const zh = lang === "zh";
  const [pendingId, setPendingId] = useState<string>();
  const pending=sessions.find(s=>s.session_id===pendingId);
  const labels = pending ? sessionAttentionLabels(pending, lang) : [];
  const [busy, setBusy] = useState(false);
  const localIds = new Set(localRows.map(row => row.session_id));
  const all = [...localRows, ...recentSessions(sessions.filter(row => !localIds.has(row.session_id)))];
  const hasAttachments = (session: Session) => Boolean(session.draft_attachments?.length) || session.messages.some(m => m.attachments?.length);
  function preview(session: Session) {
    const text = draftPreviews?.get(session.session_id);
    if (text) return <small><DraftPreview text={text} lang={lang}/></small>;
    if (session.source_bot_id) return <SessionSource sourceId={session.source_bot_id} bots={bots} lang={lang}/>;
    return <small>{session.last_message_preview || (lang === "zh" ? "暂无消息" : "No messages")}</small>;
  }
  async function remove(session: Session, confirmed = false) {
    const hasLocalDraft = draftPreviews?.has(session.session_id) || draftSessionIds.includes(session.session_id);
    if (!confirmed && needsDeleteConfirmation(session, hasLocalDraft)) {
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
                  "session-row " + (s.unread_count > 0 ? "unread" : "")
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
                <Trash2 size={16} strokeWidth={1.6} aria-hidden="true" />
              </button>}
            </div>
            {(s.unread_count > 0 || s.needs_you) && (
              <div className="session-recovery-actions">
                {s.unread_count > 0 && (
                  <button
                    className="text-button"
                    onClick={() =>
                      void mutate({
                        type: "session.read",
                        session_id: s.session_id,
                      })
                    }
                  >
                    {zh ? "标为已读" : "Mark as read"}
                  </button>
                )}
                {s.needs_you && !s.collaboration_needs_you && !s.messages.some(m=>m.question_card||m.execution_route) && (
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
                    {zh ? "标为已处理" : "Mark as resolved"}
                  </button>
                )}

              </div>
            )}
          </div>
        ))}
      </div>
      {pending && (
        <Modal
          title={zh ? "确认删除会话" : "Delete chat?"}
          closeLabel={zh ? "关闭" : "Close"}
          dismissible={!busy}
          close={() => {
            if (!busy) setPendingId(undefined);
          }}
        >
          <p>
            {zh
              ? `删除「${sessionDisplayTitle(pending, lang)}」后，对话记录无法恢复。`
              : `After you delete “${sessionDisplayTitle(pending, lang)}”, its messages can’t be recovered.`}
            {hasAttachments(pending) && (zh ? "会话附件也将删除，并释放云空间。" : " Attachments will also be deleted, freeing cloud storage.")}
          </p>
          {labels.length > 0 && <p className="muted">{labels.join(zh ? "、" : ", ")}</p>}
          <DialogActions>
            <button
              className="secondary ghost"
              disabled={busy}
              onClick={() => setPendingId(undefined)}
            >
              {zh ? "取消" : "Cancel"}
            </button>
            <button
              className="danger"
              disabled={busy}
              onClick={() => void remove(pending, true)}
            >
              {zh ? "确认删除" : "Delete"}
            </button>
          </DialogActions>
        </Modal>
      )}
    </>
  );
}
