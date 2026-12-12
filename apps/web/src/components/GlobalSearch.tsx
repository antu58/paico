import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { ArrowDown, ArrowUp, CornerDownLeft, Folder, LoaderCircle, MessageSquare, Search, X } from "lucide-react";
import type { Bot, SkiffApi } from "../api/models";
import { memberDisplayName } from "../api/memberNames";
import { RemoteRequestError } from "../api/remote";
import { highlightParts, searchGroups, trimSearch, validSearchQuery, type SearchConnector, type SearchGroup, type SearchHit, type SearchRange, type SearchResult, type SearchScope } from "../api/search";
import { DialogSurface } from "./overlays";
import { IconButton } from "./ui";

type Lang = "zh" | "en";
const label = (lang: Lang, zh: string, en: string) => lang === "zh" ? zh : en;
const groupLabels = {all: ["全部", "All"], messages: ["消息", "Messages"], sessions: ["会话", "Chats"], projects: ["项目", "Projects"]} as const;
const localized = (lang: Lang, pair: readonly [string, string]) => pair[lang === "zh" ? 0 : 1];
const groupName = (lang: Lang, group: SearchScope) => localized(lang, groupLabels[group]);
const fieldLabels = {task_code: ["任务编号", "Task code"], code: ["编号", "Code"], name: ["名称", "Name"], description: ["简介", "Description"], context_note: ["共享档案", "Shared context"]} as const;
const channels = {manual: ["工作台", "Workspace"], feishu: ["飞书", "Feishu"], wechat: ["企业微信", "WeCom"], webhook: ["Webhook", "Webhook"]} as const;
const MAX_RESULTS = 20;

export function HighlightedText({text, ranges}: {text: string; ranges?: readonly SearchRange[] | null}) {
  return <>{highlightParts(text, ranges).map(({text, marked}, i) => marked ? <mark key={i}>{text}</mark> : <span key={i}>{text}</span>)}</>;
}
function channelBadge(kind: SearchConnector | null, lang: Lang) {
  return kind && kind !== "manual" ? <span className="search-badge">{localized(lang, channels[kind])}</span> : null;
}
function closedBadge(closed: string | null, lang: Lang) {
  return closed ? <span className="search-badge">{label(lang, "已关闭", "Closed")}</span> : null;
}
function SearchTime({value, lang}: {value: string; lang: Lang}) {
  if (!value || !Number.isFinite(Date.parse(value))) return null;
  const date = new Date(value);
  const locale = lang === "zh" ? "zh-CN" : "en-US";
  return <time dateTime={value} title={date.toLocaleString(locale)}>{date.toLocaleDateString(locale, {month: "short", day: "numeric", ...(date.getFullYear() === new Date().getFullYear() ? {} : {year: "numeric"})})} {date.toLocaleTimeString(locale, {hour: "2-digit", minute: "2-digit"})}</time>;
}
function SearchHitContent({hit, lang, bots}: {hit: SearchHit; lang: Lang; bots: readonly Bot[]}) {
  const member = (id: string, name: string) => {
    const bot = bots.find(b => b.bot_id === id);
    // Respect the server's redacted text. Only localize a name known to be identical.
    return bot && bot.name === name ? memberDisplayName(bot, lang) : name;
  };
  if (hit.group === "messages") {
    const item = hit.item;
    return <>
      <div className="search-hit-head">
        <strong className="search-hit-title">{member(item.bot_id, item.bot_name)} <span className="search-hit-separator">·</span> {item.session_title}</strong>
        {channelBadge(item.connector_kind, lang)}{closedBadge(item.closed_at, lang)}
        <SearchTime value={item.created_at} lang={lang}/>
      </div>
      <div className="search-hit-snippet"><span className="search-role">{item.role === "user" ? label(lang, "你", "You") : label(lang, "派派", "Pai")}:</span> <HighlightedText text={item.snippet} ranges={item.highlights}/></div>
    </>;
  }
  if (hit.group === "sessions") {
    const item = hit.item;
    return <>
      <div className="search-hit-head">
        <strong className="search-hit-title"><HighlightedText text={item.title} ranges={item.highlights}/></strong>
        {channelBadge(item.connector_kind, lang)}{closedBadge(item.closed_at, lang)}
        <SearchTime value={item.last_message_at} lang={lang}/>
      </div>
      <div className="search-hit-snippet"><span className="search-role">{member(item.bot_id, item.bot_name)}</span>{item.last_message_preview && <> · {item.last_message_preview}</>}</div>
    </>;
  }
  const item = hit.item;
  return <>
    <div className="search-hit-head">
      <span className="search-code">{item.code}</span><strong className="search-hit-title">{item.name}</strong>
      <span className="search-badge">{localized(lang, fieldLabels[item.matched_field])}</span>
    </div>
    <div className="search-hit-snippet"><HighlightedText text={item.snippet} ranges={item.highlights}/></div>
  </>;
}

type SearchProps = {
  lang: Lang;
  bots: Bot[];
  search: SkiffApi["search"];
  close: () => void;
  navigate: (hit: SearchHit, signal: AbortSignal) => Promise<void>;
};
export function GlobalSearch({lang, bots, search, close, navigate}: SearchProps) {
  const [query, setQuery] = useState("");
  const [scope, setScope] = useState<SearchScope>("all");
  const [botId, setBotId] = useState("");
  const [connector, setConnector] = useState<SearchConnector | "">("");
  const [refresh, setRefresh] = useState(0);
  const [result, setResult] = useState<{key: string; value: SearchResult}>();
  const [failure, setFailure] = useState<{key: string}>();
  const [knownCounts, setKnownCounts] = useState<{key: string; counts: Partial<SearchResult["counts"]>}>();
  const [navigationError, setNavigationError] = useState("");
  const [opening, setOpening] = useState(false);
  const [active, setActive] = useState(0);
  const navigateRequest = useRef<AbortController | null>(null);
  const queryRequest = useRef<AbortController | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const dialog = useRef<HTMLDialogElement>(null);
  const trimmed = trimSearch(query);
  const valid = validSearchQuery(query);
  const validBotId = bots.some(b => b.bot_id === botId && !b.deleting_at) ? botId : "";
  const filterKey = JSON.stringify([trimmed, validBotId, connector, refresh]);
  const requestKey = JSON.stringify([filterKey, scope]);
  // Immediately hide obsolete results on any input or filter change, even
  // before the debounce expires or a poorly behaved transport returns.
  const current = result?.key === requestKey ? result.value : undefined;
  const errored = failure?.key === requestKey;
  const counts = knownCounts?.key === filterKey ? knownCounts.counts : {};
  const groups = (scope === "all" ? searchGroups : [scope]) as readonly SearchGroup[];
  const hits = groups.flatMap((group): SearchHit[] => {
    if (!current) return [];
    if (group === "messages") return current.messages.map(item => ({group, item}));
    if (group === "sessions") return current.sessions.map(item => ({group, item}));
    return current.projects.map(item => ({group, item}));
  });
  function interruptNavigation() {
    navigateRequest.current?.abort();
    navigateRequest.current = null;
    setOpening(false);
    setNavigationError("");
  }
  useEffect(() => {
    if (!valid) return;
    const controller = new AbortController();
    queryRequest.current = controller;
    const timer = setTimeout(async () => {
      try {
        const value = await search({q: trimmed, scope, ...(validBotId ? {bot_id: validBotId} : {}), ...(connector ? {connector_kind: connector} : {}), limit: MAX_RESULTS}, controller.signal);
        if (controller.signal.aborted) return;
        setResult({key: requestKey, value});
        setFailure(undefined);
        setActive(0);
        setKnownCounts(previous => ({key: filterKey, counts: {
          ...(previous?.key === filterKey ? previous.counts : {}),
          ...Object.fromEntries((scope === "all" ? searchGroups : [scope]).map(g => [g, value.counts[g]])),
        }}));
      } catch {
        if (!controller.signal.aborted) setFailure({key: requestKey});
      }
    }, 225);
    return () => {clearTimeout(timer); controller.abort();};
  }, [search, trimmed, scope, validBotId, connector, refresh, filterKey, requestKey, valid]);
  // Abort navigation before closing/unmounting, including a sign-out.
  useLayoutEffect(() => () => {navigateRequest.current?.abort(); queryRequest.current?.abort();}, []);
  useEffect(() => {input.current?.focus();}, []);
  useEffect(() => {
    if (botId && !validBotId) {
      interruptNavigation();
      setBotId("");
      setNavigationError(label(lang, "此派派已不可访问。", "This Pai is no longer available."));
    }
  }, [botId, validBotId]);
  function changeFilter(update: () => void, preserveCounts = false) {
    queryRequest.current?.abort();
    interruptNavigation();
    setResult(undefined);
    setFailure(undefined);
    if (!preserveCounts) setKnownCounts(undefined);
    update();
  }
  function dismiss() {
    navigateRequest.current?.abort();
    queryRequest.current?.abort();
    close();
  }
  async function openHit(hit: SearchHit) {
    if (navigateRequest.current) return;
    const controller = new AbortController();
    navigateRequest.current = controller;
    setOpening(true);
    setNavigationError("");
    try {
      await navigate(hit, controller.signal);
      if (!controller.signal.aborted) close();
    } catch (error) {
      if (controller.signal.aborted) return;
      if (error instanceof RemoteRequestError && [403, 404].includes(error.status)) {
        setNavigationError(label(lang, "此内容已删除或不可访问。", "This item is no longer available."));
        setRefresh(n => n + 1);
      } else {
        setNavigationError(label(lang, "暂时无法打开，请重试。", "Could not open this item. Please try again."));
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
      const index = (active + (event.key === "ArrowDown" ? 1 : -1) + hits.length) % hits.length;
      setActive(index);
      document.getElementById("search-hit-" + index)?.scrollIntoView?.({block: "nearest"});
    } else if (event.key === "Enter") {
      event.preventDefault();
      void openHit(hits[Math.min(active, hits.length - 1)]);
    }
  }
  let index = 0;
  const allCount = searchGroups.every(g => counts[g] !== undefined) ? searchGroups.reduce((sum, g) => sum + counts[g]!, 0) : undefined;
  const loading = valid && !current && !errored;
  return <DialogSurface className="global-search" surfaceRef={dialog} label={label(lang, "全局搜索", "Global search")} close={dismiss}>
    <div className="search-input-row">
      <Search size={21} strokeWidth={1.65} aria-hidden="true"/>
      <input ref={input} role="combobox" aria-autocomplete="list" aria-expanded={hits.length > 0} aria-controls="workspace-search-results"
        aria-activedescendant={hits.length ? "search-hit-" + Math.min(active, hits.length - 1) : undefined}
        aria-label={label(lang, "搜索工作台", "Search workspace")} placeholder={label(lang, "搜索消息、会话、项目…", "Search messages, chats, projects…")}
        value={query} onChange={e => {const value=e.target.value; if(trimSearch(value)===trimmed)setQuery(value);else changeFilter(()=>setQuery(value));}} onKeyDown={keyDown} autoComplete="off" spellCheck={false}/>
      {(loading || opening) && <LoaderCircle className="search-spinner" size={17} aria-label={label(lang, "加载中", "Loading")}/>}
      <IconButton label={label(lang, "关闭搜索", "Close search")} onClick={dismiss}><X size={18}/></IconButton>
    </div>
    <div className="search-filters">
      <div className="search-scopes" role="group" aria-label={label(lang, "搜索范围", "Search scope")}>
        {(["all", ...searchGroups] as const).map(g => {
          const count = g === "all" ? allCount : counts[g];
          return <button type="button" key={g} aria-pressed={scope === g} onClick={() => {if (g !== scope) changeFilter(() => setScope(g), true);}}>
            {groupName(lang, g)}{count !== undefined && <small>{count}</small>}
          </button>;
        })}
      </div>
      <div className="search-selects">
        <select value={validBotId} aria-label={label(lang, "按派派筛选", "Filter by Pai")} onChange={e => changeFilter(() => setBotId(e.target.value))}>
          <option value="">{label(lang, "全部派派", "All Pais")}</option>
          {bots.filter(b => !b.deleting_at).map(b => <option key={b.bot_id} value={b.bot_id}>{memberDisplayName(b, lang)}</option>)}
        </select>
        <select value={connector} aria-label={label(lang, "按渠道筛选", "Filter by channel")} onChange={e => changeFilter(() => setConnector(e.target.value as SearchConnector | ""))}>
          <option value="">{label(lang, "全部渠道", "All channels")}</option>
          {(Object.keys(channels) as SearchConnector[]).map(c => <option value={c} key={c}>{localized(lang, channels[c])}</option>)}
        </select>
      </div>
    </div>
    {navigationError && <div className="search-feedback" role="alert">{navigationError}</div>}
    <div className="search-results" id="workspace-search-results" role="listbox" aria-label={label(lang, "搜索结果", "Search results")} aria-busy={loading || opening}>
      {!trimmed ? <div className="search-empty"><Search size={24} strokeWidth={1.5}/><span>{label(lang, "输入关键词搜索", "Enter a keyword to search")}</span></div>
        : !valid ? <div className="search-empty" role="alert">{label(lang, "请输入 1–200 个有效字符", "Enter 1–200 valid characters")}</div>
        : errored ? <div className="search-empty" role="alert"><span>{label(lang, "搜索失败，请重试。", "Search failed. Please try again.")}</span><button type="button" className="secondary" onClick={() => setRefresh(n => n+1)}>{label(lang, "重试", "Retry")}</button></div>
        : loading ? <div className="search-empty" role="status">{label(lang, "搜索中…", "Searching…")}</div>
        : !hits.length ? <div className="search-empty">{label(lang, "未找到匹配结果", "No matching results")}</div>
        : groups.map(group => {
          const items = hits.filter(hit => hit.group === group);
          if (!items.length) return null;
          return <section key={group} className="search-group" role="group" aria-label={groupName(lang, group)}>
            <h3>{groupName(lang, group)} <span>{current?.counts[group]}</span></h3>
            {items.map(hit => {
              const i = index++;
              const key = hit.group === "messages" ? hit.item.message_id : hit.group === "sessions" ? hit.item.session_id : hit.item.id;
              return <button key={hit.group === "projects" ? hit.item.kind + ":" + key : key} type="button" role="option" id={"search-hit-" + i} data-search-hit={key} data-search-group={group}
                className={"search-hit" + (active === i ? " active" : "")} aria-selected={active === i} disabled={opening}
                onMouseMove={() => setActive(i)} onClick={() => void openHit(hit)}>
                {group === "projects" ? <Folder className="search-hit-icon" size={17} strokeWidth={1.55}/> : <MessageSquare className="search-hit-icon" size={17} strokeWidth={1.55}/>}
                <div className="search-hit-body"><SearchHitContent hit={hit} lang={lang} bots={bots}/></div>
              </button>;
            })}
            {current?.has_more[group] && <p className="search-more">{label(lang, `仅显示前 ${items.length} 条，请缩小关键词`, `Showing the first ${items.length}. Refine your search.`)}</p>}
          </section>;
        })}
    </div>
    <div className="search-footer"><span><kbd><ArrowUp size={12}/></kbd><kbd><ArrowDown size={12}/></kbd>{label(lang, "选择", "Select")}</span><span><kbd><CornerDownLeft size={12}/></kbd>{label(lang, "打开", "Open")}</span><span><kbd>Esc</kbd>{label(lang, "关闭", "Close")}</span></div>
  </DialogSurface>;
}
