import { useToast } from "./Toast";
import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { ArrowDown, ArrowUp, CornerDownLeft, ClipboardList, LoaderCircle, MessageSquare, Search, SlidersHorizontal, X } from "lucide-react";
import type { Bot, SkiffApi } from "../api/models";
import { memberDisplayName } from "../api/memberNames";
import { RemoteRequestError } from "../api/remote";
import { highlightParts, searchGroups, trimSearch, validSearchQuery, type SearchConnector, type SearchGroup, type SearchHit, type SearchRange, type SearchResult, type SearchScope } from "../api/search";
import { DialogSurface } from "./overlays";
import { RiverEmpty } from "./RiverEmpty";
import { Avatar, IconButton, Modal } from "./ui";

type Lang = "zh" | "en";
const label = (lang: Lang, zh: string, en: string) => lang === "zh" ? zh : en;
const groupLabels = {all: ["全部", "All"], messages: ["消息", "Messages"], sessions: ["会话", "Chats"], tasks: ["任务", "Tasks"]} as const;
const localized = (lang: Lang, pair: readonly [string, string]) => pair[lang === "zh" ? 0 : 1];
const groupName = (lang: Lang, group: SearchScope) => localized(lang, groupLabels[group]);
const fieldLabels = {code: ["任务编号", "Task code"], title: ["标题", "Title"], description: ["描述", "Description"], summary: ["摘要", "Summary"]} as const;
const channels = {manual: ["工作台", "Workspace"], feishu: ["飞书", "Feishu"], wechat: ["企业微信", "WeCom"], webhook: ["Webhook", "Webhook"]} as const;
const MAX_RESULTS = 20;

export function HighlightedText({text, ranges}: {text: string; ranges?: readonly SearchRange[] | null}) {
  return <>{highlightParts(text, ranges).map(({text, marked}, i) => marked ? <mark key={i}>{text}</mark> : <span key={i}>{text}</span>)}</>;
}
function SearchTime({value, lang}: {value: string; lang: Lang}) {
  if (!value || !Number.isFinite(Date.parse(value))) return null;
  const date = new Date(value);
  const locale = lang === "zh" ? "zh-CN" : "en-US";
  const now = new Date();
  const short = now.toDateString() === date.toDateString()
    ? date.toLocaleTimeString(locale, {hour:"2-digit", minute:"2-digit"})
    : date.toLocaleDateString(locale, {month:"short", day:"numeric", ...(date.getFullYear() === now.getFullYear() ? {} : {year:"numeric"})});
  return <time dateTime={value} title={date.toLocaleString(locale)}>{short}</time>;
}

function SearchHitContent({hit, lang, bot}: {hit: SearchHit; lang: Lang; bot?: Bot}) {
  if (hit.group !== "tasks") {
    const item = hit.item;
    const message = "message_id" in item;
    // Only localize an exact name match. Keep server redactions intact.
    const name = bot?.name === item.bot_name ? memberDisplayName(bot, lang) : item.bot_name;
    return <>
      <div className="search-hit-head">
        <strong className="search-hit-title">{message ? item.session_title :
          <HighlightedText text={item.title} ranges={item.highlights}/>}</strong>
        <SearchTime value={message ? item.created_at : item.last_message_at} lang={lang}/>
      </div>
      {message ? <div className="search-hit-snippet"><span className="search-role">{item.role === "user" ? label(lang,"你","You") : label(lang,"派派","Pai")}: </span>
        <HighlightedText text={item.snippet} ranges={item.highlights}/></div> :
        item.last_message_preview && <div className="search-hit-snippet">{item.last_message_preview}</div>}
      <div className="search-meta">{name} · {localized(lang, channels[item.connector_kind ?? "manual"])}
        {item.closed_at && label(lang, " · 已关闭", " · Closed")}</div>
    </>;
  }
  const item = hit.item;
  return <>
    <div className="search-hit-head">
      <span className="search-code">{item.code}</span><strong className="search-hit-title">{item.title}</strong>
      <SearchTime value={item.updated_at} lang={lang}/>
    </div>
    <div className="search-hit-snippet"><HighlightedText text={item.snippet} ranges={item.highlights}/></div>
    <div className="search-meta">{localized(lang, fieldLabels[item.matched_field])}</div>
  </>;
}

type Filters = {scope: SearchScope; botId: string; connector: SearchConnector | ""};
const defaults: Filters = {scope:"all", botId:"", connector:""};
const scopes = ["all", ...searchGroups] as const;
export type SearchPosition = Filters & {query: string; top: number; active: string};
function hitId(hit:SearchHit) {
  return hit.group === "messages" ? hit.item.message_id : hit.group === "sessions" ? hit.item.session_id : hit.item.id;
}
const selection = (hit:SearchHit) => hit.group + ":" + hitId(hit);

type SearchProps = {
  position: React.RefObject<SearchPosition | null>;
  lang: Lang;
  bots: Bot[];
  search: SkiffApi["search"];
  close: () => void;
  navigate: (hit: SearchHit, signal: AbortSignal) => Promise<void>;
};
export function GlobalSearch({lang, bots, search, close, navigate, position}: SearchProps) {
  const [query, setQuery] = useState(position.current?.query ?? "");
  const [filters, setFilters] = useState<Filters>(() => {
    const saved = position.current;
    return saved ? {scope:saved.scope, botId:saved.botId, connector:saved.connector} : defaults;
  });
  const {scope, botId, connector} = filters;
  const [draft, setDraft] = useState<Filters>();
  const selectedBot = bots.find(b => b.bot_id === botId && !b.deleting_at);
  const filtered = scope !== "all" || !!selectedBot || !!connector;
  const results = useRef<HTMLDivElement>(null);
  const [refresh, setRefresh] = useState(0);
  const [result, setResult] = useState<{key: string; value: SearchResult}>();
  const [failure, setFailure] = useState<{key: string}>();
  const {show} = useToast();
  const [opening, setOpening] = useState(false);
  const [active, setActive] = useState(0);
  const navigateRequest = useRef<AbortController | null>(null);
  const queryRequest = useRef<AbortController | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const dialog = useRef<HTMLDialogElement>(null);
  const trimmed = trimSearch(query);
  const valid = validSearchQuery(query);
  const validBotId = selectedBot?.bot_id ?? "";
  const requestKey = JSON.stringify([trimmed, validBotId, connector, refresh]);
  // Immediately hide obsolete results on any input or filter change, even
  // before the debounce expires or a poorly behaved transport returns.
  const current = result?.key === requestKey ? result.value : undefined;
  const errored = failure?.key === requestKey;
  const counts = current?.counts;
  const groups = (scope === "all" ? searchGroups : [scope]) as readonly SearchGroup[];
  const hits = groups.flatMap((group): SearchHit[] => {
    if (!current) return [];
    if (group === "messages") return current.messages.map(item => ({group, item}));
    if (group === "sessions") return current.sessions.map(item => ({group, item}));
    return current.tasks.map(item => ({group, item}));
  });
  const activeIndex = Math.min(active, hits.length - 1);
  function interruptNavigation() {
    navigateRequest.current?.abort();
    navigateRequest.current = null;
    setOpening(false);
  }
  useEffect(() => {
    if (!valid || botId !== validBotId) return;
    const controller = new AbortController();
    queryRequest.current = controller;
    // The server applies the same limit per group for "all". Switch ranges locally
    // so the three counts and rows always come from the same snapshot.
    const timer = setTimeout(async () => {
      try {
        const value = await search({q: trimmed, scope: "all", ...(validBotId ? {bot_id: validBotId} : {}), ...(connector ? {connector_kind: connector} : {}), limit: MAX_RESULTS}, controller.signal);
        if (controller.signal.aborted) return;
        setResult({key: requestKey, value});
        setFailure(undefined);
        setActive(0);
      } catch {
        if (!controller.signal.aborted) setFailure({key: requestKey});
      }
    }, 225);
    return () => {clearTimeout(timer); controller.abort();};
  }, [search, trimmed, botId, validBotId, connector, requestKey, valid, position]);
  // Abort navigation before closing/unmounting, including a sign-out.
  useLayoutEffect(() => () => {navigateRequest.current?.abort(); queryRequest.current?.abort();}, []);
  useLayoutEffect(() => {
    if (current && results.current) {
      results.current.scrollTop = position.current?.top ?? 0;
      if (position.current) setActive(Math.max(0,hits.findIndex(hit=>selection(hit)===position.current?.active)));
      position.current = null;
    }
  }, [current, position, scope]);
  useEffect(() => {
    input.current?.focus();
    const viewport = window.visualViewport, el = dialog.current;
    if (!viewport || !el) return;
    const resize = () => {
      const keyboard = viewport.scale === 1 && innerHeight - viewport.height > 80;
      el.style.setProperty("--search-height", keyboard ? viewport.height + "px" : "");
      el.style.setProperty("--search-top", keyboard ? viewport.offsetTop + "px" : "");
    };
    resize();
    viewport.addEventListener("resize", resize);
    viewport.addEventListener("scroll", resize);
    return () => {
      viewport.removeEventListener("resize", resize);
      viewport.removeEventListener("scroll", resize);
    };
  }, []);
  useEffect(() => {
    if (botId && !validBotId) {
      changeFilter(() => setFilters({...filters, botId:""}));
      show(label(lang, "此派派已不可访问。", "This Pai is no longer available."), {tone:"error"});
    }
  }, [botId, validBotId]);
  function changeFilter(update: () => void) {
    position.current = null;
    queryRequest.current?.abort();
    interruptNavigation();
    setResult(undefined);
    setFailure(undefined);
    update();
  }
  function apply(next: Filters) {
    setDraft(undefined);
    if (next.botId !== botId || next.connector !== connector) {
      changeFilter(() => setFilters(next));
    } else if (next.scope !== scope) {
      position.current = null;
      interruptNavigation();
      setActive(0);
      setFilters(next);
    }
  }
  function dismiss() {
    position.current = null;
    navigateRequest.current?.abort();
    queryRequest.current?.abort();
    close();
  }
  async function openHit(hit: SearchHit) {
    if (navigateRequest.current) return;
    const controller = new AbortController();
    navigateRequest.current = controller;
    const top = results.current?.scrollTop ?? 0;
    setOpening(true);
    try {
      await navigate(hit, controller.signal);
      if (!controller.signal.aborted) {
        position.current = {scope, botId, connector, query, top, active:selection(hit)};
        close();
      }
    } catch (error) {
      if (controller.signal.aborted) return;
      if (error instanceof RemoteRequestError && [403, 404].includes(error.status)) {
        show(label(lang, "此内容已删除或不可访问。", "This item is no longer available."), {tone:"error"});
        setRefresh(n => n + 1);
      } else {
        show(label(lang, "暂时无法打开，请重试。", "Could not open this item. Please try again."), {tone:"error"});
      }
    } finally {
      if (navigateRequest.current === controller) {
        navigateRequest.current = null;
        setOpening(false);
      }
    }
  }
  function keyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229 || !hits.length || opening) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const index = (activeIndex + (event.key === "ArrowDown" ? 1 : -1) + hits.length) % hits.length;
      setActive(index);
      document.getElementById("search-hit-" + index)?.scrollIntoView?.({block: "nearest"});
    } else if (event.key === "Enter") {
      event.preventDefault();
      void openHit(hits[activeIndex]);
    }
  }
  function chip(name: string, patch: Partial<Filters>) {
    return <button type="button" onClick={()=>apply({...filters,...patch})}
      title={name} aria-label={label(lang,"移除 "+name,"Remove "+name)}><span>{name}</span><X size={13}/></button>;
  }
  let index = 0;
  const allCount = counts && searchGroups.reduce((sum, g) => sum + counts[g], 0);
  const showScopeChip = scope !== "all" && !allCount;
  const loading = valid && !current && !errored;
  return <DialogSurface className="global-search" surfaceRef={dialog} label={label(lang, "全局搜索", "Global search")} close={dismiss}>
    <header className="search-toolbar">
      <h2>{label(lang,"搜索","Search")}</h2>
      <button type="button" className="icon-button search-filter-button" aria-haspopup="dialog" aria-expanded={!!draft}
        aria-label={filtered ? label(lang,"筛选，已生效","Filters applied") : label(lang,"筛选","Filters")}
        title={label(lang,"筛选","Filters")} data-active={filtered}
        onClick={() => { interruptNavigation(); setDraft(filters); }}>
        <SlidersHorizontal size={18}/>
      </button>
      <IconButton label={label(lang, "关闭搜索", "Close search")} onClick={dismiss}><X size={19}/></IconButton>
    </header>
    <div className="search-input-row">
      <Search size={17} aria-hidden="true"/>
      <input ref={input} role="combobox" aria-autocomplete="list" aria-expanded={hits.length > 0} aria-controls="workspace-search-results"
        aria-activedescendant={hits.length ? "search-hit-" + activeIndex : undefined}
        aria-label={label(lang, "搜索工作台", "Search workspace")} placeholder={label(lang, "搜索消息、会话、任务", "Messages, chats, tasks")}
        value={query} onChange={e => {const value=e.target.value; if(trimSearch(value)===trimmed)setQuery(value);else changeFilter(()=>setQuery(value));}} onKeyDown={keyDown} autoComplete="off" spellCheck={false}/>
      {(loading || opening) && <LoaderCircle className="search-spinner" size={17} aria-label={label(lang, "加载中", "Loading")}/>}
      {query && <IconButton label={label(lang,"清除搜索","Clear search")} onClick={()=>{changeFilter(()=>setQuery(""));input.current?.focus();}}><X size={16}/></IconButton>}
    </div>
    {(showScopeChip || selectedBot || connector) && <div className="search-chips">
      {showScopeChip && chip(groupName(lang,scope), {scope:"all"})}
      {selectedBot && chip(memberDisplayName(selectedBot,lang), {botId:""})}
      {connector && chip(localized(lang,channels[connector]), {connector:""})}
      <button type="button" aria-label={label(lang,"清除筛选","Clear filters")} onClick={()=>apply(defaults)}>{label(lang,"清除筛选","Clear filters")}</button>
    </div>}
    {!!allCount && <div className="search-scopes" role="group" aria-label={label(lang, "搜索范围", "Search scope")}>
      {scopes.map(g => {
        const count = g === "all" ? allCount : counts?.[g];
        return <button type="button" key={g} aria-pressed={scope === g} onClick={() => apply({...filters, scope:g})}>
          {groupName(lang, g)}{count !== undefined && <small>{count}</small>}
        </button>;
      })}
    </div>}
    {draft && <Modal title={label(lang,"筛选","Filters")} className="search-options" close={()=>setDraft(undefined)}
      closeLabel={label(lang,"取消","Cancel")} onSubmit={e=>{e.preventDefault();apply(draft);}}
      footer={<>
        <button type="button" className="secondary ghost" onClick={()=>setDraft(defaults)}>{label(lang,"重置","Reset")}</button>
        <button type="submit" className="primary">{label(lang,"应用","Apply")}</button>
      </>}>
      <div className="search-scopes" role="group" aria-label={label(lang,"搜索范围","Search scope")}>
        {scopes.map(g=><button type="button" key={g} aria-pressed={draft.scope===g}
          onClick={()=>setDraft({...draft,scope:g})}>{groupName(lang,g)}</button>)}
      </div>
      <label>{label(lang,"派派","Pai")}
        <select value={draft.botId} aria-label={label(lang,"按派派筛选","Filter by Pai")} onChange={e=>setDraft({...draft,botId:e.target.value})}>
          <option value="">{label(lang, "全部派派", "All Pais")}</option>
          {bots.filter(b => !b.deleting_at).map(b => <option key={b.bot_id} value={b.bot_id}>{memberDisplayName(b, lang)}</option>)}
        </select>
      </label>
      <label>{label(lang,"渠道","Channel")}
        <select value={draft.connector} aria-label={label(lang,"按渠道筛选","Filter by channel")} onChange={e=>setDraft({...draft,connector:e.target.value as SearchConnector | ""})}>
          <option value="">{label(lang, "全部渠道", "All channels")}</option>
          {(Object.keys(channels) as SearchConnector[]).map(c => <option value={c} key={c}>{localized(lang, channels[c])}</option>)}
        </select>
      </label>
    </Modal>}
    <div ref={results} className="search-results" id="workspace-search-results" role="listbox" aria-label={label(lang, "搜索结果", "Search results")} aria-busy={loading || opening}>
      {!trimmed ? <RiverEmpty scene="lookout" title={label(lang,"想找什么？","What are you looking for?")}/>
        : !valid ? <div className="search-empty" role="alert">{label(lang, "请输入 1–200 个有效字符", "Enter 1–200 valid characters")}</div>
        : errored ? <div className="search-empty" role="alert"><span>{label(lang, "搜索失败，请重试。", "Search failed. Please try again.")}</span><button type="button" className="secondary" onClick={() => setRefresh(n => n+1)}>{label(lang, "重试", "Retry")}</button></div>
        : loading ? <div className="search-empty" role="status">{label(lang, "搜索中…", "Searching…")}</div>
        : !hits.length ? <RiverEmpty scene="drift" title={filtered
          ? label(lang,"没有符合条件的结果","No results match these filters")
          : label(lang,"没有找到相关内容","No matching results")}/>
        : groups.map(group => {
          const items = hits.filter(hit => hit.group === group);
          if (!items.length) return null;
          return <section key={group} className="search-group" role="group" aria-label={groupName(lang, group)}>
            {scope === "all" && <h3>{groupName(lang, group)} <span>{current?.counts[group]}</span></h3>}
            {items.map(hit => {
              const i = index++;
              const key = hitId(hit);
              const item = hit.item;
              const bot = bots.find(b=>b.bot_id===item.bot_id);
              return <button key={key} type="button" role="option" id={"search-hit-" + i} data-search-hit={key} data-search-group={group}
                className={"search-hit" + (activeIndex === i ? " active" : "")} aria-selected={activeIndex === i} disabled={opening}
                onMouseMove={() => setActive(i)} onClick={() => void openHit(hit)}>
                {group === "tasks" ? <ClipboardList className="search-hit-icon" size={17} strokeWidth={1.55}/> : bot ? <Avatar size={24} bot={bot}/> : <MessageSquare className="search-hit-icon" size={17} strokeWidth={1.55}/>}
                <div className="search-hit-body"><SearchHitContent hit={hit} lang={lang} bot={bot}/></div>
              </button>;
            })}
            {current?.has_more[group] && <p className="search-more">{label(lang, `仅显示前 ${items.length} 条，请缩小关键词`, `Showing the first ${items.length}. Refine your search.`)}</p>}
          </section>;
        })}
    </div>
    <div className="search-footer"><span><kbd><ArrowUp size={12}/></kbd><kbd><ArrowDown size={12}/></kbd>{label(lang, "选择", "Select")}</span><span><kbd><CornerDownLeft size={12}/></kbd>{label(lang, "打开", "Open")}</span><span><kbd>Esc</kbd>{label(lang, "关闭", "Close")}</span></div>
  </DialogSurface>;
}
