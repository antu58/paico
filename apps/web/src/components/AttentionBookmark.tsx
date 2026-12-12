import { useRef, useState } from "react";
import { memberDisplayName } from "../api/memberNames";
import type { Bot } from "../api/models";
import type { AttentionEntry } from "../api/attention";
import type { Lang } from "../preferences";
import { Popover } from "./overlays";
import { Avatar } from "./ui";
import { SessionStatusRing } from "./SessionStatusRing";

export function AttentionBookmark({entries, bots, lang, openEntry}: {
  entries: readonly AttentionEntry[];
  bots: readonly Bot[];
  lang: Lang;
  openEntry: (entry: AttentionEntry) => void;
}) {
  const anchor = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const label = lang === "zh" ? entries.length + " 个需要你" : entries.length + " needs you";
  return <>
    <button ref={anchor} type="button" className="attention-bookmark" aria-expanded={open} onClick={() => setOpen(!open)}>
      <SessionStatusRing session={{status:"idle",needs_you:true,has_unread:false}} lang={lang}/>{label}
    </button>
    {open && <Popover anchor={anchor} label={label} placement="above-center" className="attention-popover" close={() => setOpen(false)}>
      {entries.map(entry => {
        const bot = bots.find(b => b.bot_id === entry.bot);
        return <button type="button" className="running-session-item" key={entry.key}
          onClick={() => {setOpen(false); openEntry(entry);}}>
          {bot && <Avatar bot={bot} size={24}/>}
          <span className="running-session-text"><strong>{entry.title}</strong>{bot && <small>{memberDisplayName(bot,lang)}</small>}</span>
        </button>;
      })}
    </Popover>}
  </>;
}
