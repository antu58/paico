import { useState } from "react";
import { ArrowRight, Check, GitBranch, MessageSquare, Pencil } from "lucide-react";
import type { Bot, Message, Session } from "../api/models";
import { memberDisplayName } from "../api/memberNames";
import { useTopics } from "../api/topics";
import type { Lang } from "../preferences";
import { SessionTitleEditor } from "./SessionTitle";
import { useTopicAction } from "./TopicStatusAction";

export function TopicCard({session,message,bots,lang,offline}: {
  session:Session;message:Message;bots:Bot[];lang:Lang;offline?:boolean;
}) {
  const {open,find,decide} = useTopics();
  const {run,busy,feedback} = useTopicAction(lang);
  const [editing,setEditing] = useState(false);
  const [override,setOverride] = useState<string>();
  const zh = lang === "zh";
  const {topic_context:context,topic_message:note} = message;
  if (context) return <section className="topic-context">
    <small>{zh ? "来自主会话 · 背景摘要" : "From Main · Context"}</small>
    <p>{context.context_summary}</p>
    <button type="button" disabled={busy} onClick={()=>run(()=>open(session.bot_id,context.source_session_id,{proposal:context.proposal_id}))}>
      {zh ? "回看原对话" : "View original messages"}<ArrowRight size={15} aria-hidden/>
    </button>
    {feedback}
  </section>;
  if (note) {
    const source = bots.find(b=>b.bot_id===note.source_bot_id);
    const name = source ? memberDisplayName(source,lang) : zh ? "派派" : "Pai";
    return <section className="topic-context">
      <small>{zh ? "来自 " : "From "}{name} · {note.ask ? (zh ? "提问" : "Question") : (zh ? "结论" : "Conclusion")}</small>
      <p>{note.conclusion ?? message.content}</p>
    </section>;
  }
  const split = message.topic_split!;
  if (split.status === "expired") return <small className="topic-kept">{zh ? "拆分建议已失效" : "Topic suggestion expired"}</small>;
  if (split.status === "declined") return <small className="topic-kept">
    <Check size={15} aria-hidden/>{zh ? "已留在主会话" : "Kept in Main"}
  </small>;
  if (split.status === "accepted") {
    const id = split.session_id!, current = find(id);
    const title = current?.bot_id === session.bot_id && current.is_main === false ? current.title : split.title;
    return <>
      <button className="topic-created" type="button" disabled={busy} onClick={()=>run(()=>open(session.bot_id,id,"split"))}>
        <MessageSquare size={16} aria-hidden/><span>{zh ? "已拆分为话题：" : "Topic created: "}{title}</span><ArrowRight size={16} aria-hidden/>
      </button>
      {feedback}
    </>;
  }
  const title = override ?? split.title;
  const edit = zh ? "微调话题标题" : "Edit topic title";
  return <section className="topic-split" aria-busy={busy}>
    <small><GitBranch size={15} aria-hidden/>{zh ? "要拆成一个独立话题吗？" : "Start a separate topic?"}</small>
    <div className="topic-suggestion">
      <strong>{title}</strong>
      <button className="icon-button topic-edit" type="button" title={edit} aria-label={edit} disabled={busy || offline} onClick={()=>setEditing(true)}>
        <Pencil size={15} aria-hidden/>
      </button>
    </div>
    <p>{split.context_summary}</p>
    <div className="topic-decisions">
      <button className="primary" type="button" disabled={busy || offline}
        onClick={()=>run(()=>decide(session,split.proposal_id,"accept",title.trim()))}>
        {zh ? "拆为话题" : "Create topic"}
      </button>
      <button className="secondary" type="button" disabled={busy || offline}
        onClick={()=>run(()=>decide(session,split.proposal_id,"decline"))}>
        {zh ? "留在主会话" : "Keep in Main"}
      </button>
    </div>
    {feedback}
    {editing && <SessionTitleEditor initial={title} lang={lang} close={()=>setEditing(false)} confirm={setOverride}/>}
  </section>;
}
