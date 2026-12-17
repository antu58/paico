import { useLayoutEffect, useRef, useState, type KeyboardEvent, type RefObject } from "react";
import { memberDisplayName } from "../api/memberNames";
import type { Bot, Workspace } from "../api/models";
import type { Lang } from "../preferences";
import { Avatar } from "./ui";

function mentionAt(text: string, cursor: number) {
  const start = text.slice(0, cursor).lastIndexOf("@");
  if (start < 0) return;
  const prev = text[start - 1];
  if (prev && (prev === "@" || !/[\p{P}\s]/u.test(prev))) return;
  const query = text.slice(start + 1, cursor);
  if (!/\s/.test(query)) return {start, end: cursor, query};
}

export function useComposerMentions(
  ref: RefObject<HTMLTextAreaElement | null>, session: string | undefined, text: string,
  workspace: Workspace, current: string, lang: Lang, update: (next: string) => void,
) {
  const [selection, setSelection] = useState<{session?: string; text: string; cursor: number; dismissed?: boolean}>();
  const [index, setIndex] = useState(0);
  const composing = useRef(false);
  const active = useRef<HTMLButtonElement>(null);
  const token = selection && !selection.dismissed && selection.session === session && selection.text === text
    ? mentionAt(text, selection.cursor) : undefined;
  const matches = token ? workspace.bots.filter(bot => [memberDisplayName(bot, lang), bot.name, bot.bot_id]
    .some(value => value.toLowerCase().includes(token.query.toLowerCase())))
    .sort((a,b) => Number(a.bot_id === current) - Number(b.bot_id === current)) : [];
  const names = matches.map(bot => memberDisplayName(bot, lang));
  const counts = new Map<string, number>();
  for (const name of names) counts.set(name, (counts.get(name) ?? 0) + 1);
  const selected = Math.min(index, matches.length - 1);
  useLayoutEffect(() => {
    active.current?.scrollIntoView?.({block: "nearest"});
  }, [selected, token?.query]);

  function track(field: HTMLTextAreaElement) {
    if (!field.value.includes("@") || composing.current || field.selectionStart !== field.selectionEnd ||
        field.readOnly || document.activeElement !== field) {
      if (selection) setSelection(undefined);
      return;
    }
    if (selection?.session === session && selection?.text === field.value && selection.cursor === field.selectionStart) return;
    setIndex(0);
    const cursor = field.selectionStart;
    const dismissed = field.value.length < text.length && field.value[cursor - 1] === "@" &&
      text.slice(0, cursor) === field.value.slice(0, cursor);
    setSelection({session, text: field.value, cursor, dismissed});
  }
  useLayoutEffect(() => {
    const field = ref.current;
    if (!field) return;
    const sync = () => track(field);
    field.addEventListener("selectionchange", sync);
    return () => field.removeEventListener("selectionchange", sync);
  }, [session, selection]);

  function choose(bot: Bot) {
    const field = ref.current;
    if (!field || !token || field.readOnly || composing.current) return;
    field.setRangeText("@" + memberDisplayName(bot, lang) + " ", token.start, token.end, "end");
    update(field.value);
    setSelection(undefined);
    field.focus({preventScroll: true});
  }
  function handleKey(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (!matches.length || e.nativeEvent.isComposing || e.keyCode === 229 || e.shiftKey || e.altKey || e.metaKey || e.ctrlKey) return false;
    switch (e.key) {
      case "ArrowUp": case "ArrowDown":
        setIndex((selected + (e.key === "ArrowUp" ? -1 : 1) + matches.length) % matches.length);
        break;
      case "Escape": setSelection(previous => previous && {...previous, dismissed: true}); break;
      case "Tab": case "Enter":
        if (!e.repeat) choose(matches[selected]);
        break;
      default: return false;
    }
    e.preventDefault();
    e.stopPropagation();
    return true;
  }
  const panel = matches.length ? (
    <div className="mention-panel" role="listbox" id="mention-list" aria-label={lang === "zh" ? "选择派派" : "Choose a Pai"}>
      {matches.map((bot, i) => (
        <button type="button" key={bot.bot_id} tabIndex={-1} role="option" id={"mention-" + i}
          aria-selected={selected === i} ref={selected === i ? active : null}
          onPointerDown={e => e.preventDefault()} onMouseMove={() => setIndex(i)} onClick={() => choose(bot)}>
          <Avatar bot={bot} size={20} /><span>{names[i]}</span>
          {counts.get(names[i])! > 1 && <small>{workspace.projects.find(p => p.bot_ids.includes(bot.bot_id))?.name}</small>}
        </button>
      ))}
    </div>
  ) : null;
  return {panel, handleKey, track, props: {
    "aria-autocomplete": "list" as const,
    "aria-controls": panel ? "mention-list" : undefined,
    "aria-activedescendant": panel ? "mention-" + selected : undefined,
    onFocus: () => ref.current && track(ref.current),
    onBlur: () => { if (selection) setSelection(undefined); },
    onSelect: () => ref.current && track(ref.current),
    onCompositionStart: () => { composing.current = true; setSelection(undefined); },
    onCompositionEnd: () => { composing.current = false; if (ref.current) track(ref.current); },
  }};
}
