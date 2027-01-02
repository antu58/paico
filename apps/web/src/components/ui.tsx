import { usePaiPresence } from "./PaiPresence";
import { portraitPhotoWidth } from "./jelly/matrix";
import { useCopyText } from "./useCopyText";
import { createContext, Children, isValidElement, memo, type ComponentProps, type ReactNode, useContext, useMemo, useEffect, useRef, useState } from "react";
import { AlignLeft, ChartSpline, ChevronDown, Copy, ImageIcon, Maximize2, PanelsTopLeft } from "lucide-react";
import type { Root, Element } from "hast";
import ReactMarkdown, { defaultUrlTransform, type Components } from "react-markdown";
import { Modal } from "./overlays";
import { AttachmentImage, ChatImageApi } from "./ChatAttachments";
import remarkGfm from "remark-gfm";
import type { Parser, Plugin } from "unified";
import type { Bot } from "../api/models";
import { avatarImage, transparentScale, paiPortrait, isFlatAvatarFile, loadAvatar } from "../api/avatars";

export function CompactTime({value, lang}: {value: string; lang: "zh" | "en"}) {
  if (!value || !Number.isFinite(Date.parse(value))) return null;
  const date = new Date(value);
  const locale = lang === "zh" ? "zh-CN" : "en-US";
  const now = new Date();
  const short = now.toDateString() === date.toDateString()
    ? date.toLocaleTimeString(locale, {hour:"2-digit", minute:"2-digit"})
    : date.toLocaleDateString(locale, {month:"short", day:"numeric", ...(date.getFullYear() === now.getFullYear() ? {} : {year:"numeric"})});
  return <time dateTime={value} title={date.toLocaleString(locale)}>{short}</time>;
}

export function Avatar({
  bot, size = 34, variant = "transparent",
}: {
  bot: Pick<Bot, "avatar" | "color" | "avatar_file_id" | "avatar_filename"> & Partial<Pick<Bot,"name"|"kind"|"bot_id"|"host_node_id">>;
  size?: 16 | 18 | 19 | 20 | 24 | 28 | 30 | 32 | 34 | 36 | 46 | 54 | 62;
  variant?: "transparent" | "circle" | "portrait";
}) {
  const offline = usePaiPresence(bot) === "offline";
  const {id, photo, thumbnail, camera, ornament} = useMemo(() => paiPortrait(bot), [bot.avatar, bot.kind, bot.avatar_filename]);
  const large = size >= 46 && navigator.onLine !== false;
  const source = photo ?? avatarImage(id, large);
  const [failed, setFailed] = useState<{source: string; stage: number}>();
  const stage = failed?.source === source ? failed.stage : 0;
  // Never download or restore a previous artwork revision from the file cache.
  const [remote, setRemote] = useState<{source: string; filename: string; url: string}>();
  useEffect(() => {
    const filename = bot.avatar_filename;
    if (stage !== 2 || !filename || !bot.avatar_file_id || !isFlatAvatarFile(id, filename)) return;
    let current = true;
    void loadAvatar(bot.avatar_file_id, filename).then(url => {
      if (current) setRemote({source, filename, url});
    }).catch(() => {});
    return () => { current = false; };
  }, [stage, id, source, bot.avatar_file_id, bot.avatar_filename]);
  const remoteUrl = stage === 2 && remote?.source === source && remote.filename === bot.avatar_filename ? remote.url : undefined;
  const src = stage === 0 ? source : stage === 1 ? avatarImage(id, !large) : remoteUrl || thumbnail;
  const scale = variant === "transparent" ? transparentScale(photo && !stage ? bot.avatar! : id)
    : variant === "portrait" ? portraitPhotoWidth(Number(ornament), stage ? undefined : camera) / size : undefined;
  return <span className={"avatar avatar-size-" + size} data-avatar-id={photo && !stage ? "jelly" : id} data-avatar-mode={photo && !stage ? "photo" : "preset"} data-variant={variant}>
    <img src={src} alt="" draggable={false} data-offline={offline || undefined}
      style={{scale}}
      onError={() => {
        if (stage < 2 || remoteUrl) setFailed({source, stage: stage + 1});
      }}/>
  </span>;
}
export function Dot({ online = true }: { online?: boolean }) {
  return <span className={"status-dot " + (online ? "online" : "offline")} />;
}
export function IconButton({
  children,
  label,
  onClick,
  className = "",
  keepFocus,
}: {
  children: ReactNode;
  label: string;
  onClick: () => void;
  className?: string;
  keepFocus?: boolean;
}) {
  return (
    <button
      type="button"
      className={"icon-button " + className}
      title={label}
      aria-label={label}
      onMouseDown={keepFocus ? e => e.preventDefault() : undefined}
      onClick={onClick}
    >
      {children}
    </button>
  );
}
export function Field({
  label,
  children,
  hint,
}: {
  label: string;
  children: ReactNode;
  hint?: string;
}) {
  return (
    <label className="field">
      <span>{label}</span>
      {children}
      {hint && <small>{hint}</small>}
    </label>
  );
}
export function Section({
  title,
  action,
  children,
}: {
  title: string;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="section">
      <div className="section-heading">
        <h3>{title}</h3>
        {action}
      </div>
      {children}
    </section>
  );
}
export function Empty({
  icon,
  title,
  children,
}: {
  title: string;
  icon?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className="empty">
      {icon}
      <h3>{title}</h3>
      {children}
    </div>
  );
}
export { Modal } from "./overlays";
// Attach the mark inside the last text container, before any trailing code newline.
function streamCursor() {
  function append(parent: Root | Element): boolean {
    for (let i = parent.children.length - 1; i >= 0; i--) {
      const child = parent.children[i];
      if (child.type === "element" && append(child)) return true;
      if (child.type !== "text" || !child.value.trim()) continue;
      const text = child.value.trimEnd();
      const trailing = child.value.slice(text.length);
      child.value = text;
      parent.children.splice(i + 1, 0, {
        type: "element", tagName: "span", properties: {className: ["stream-cursor"], ariaHidden: "true"}, children: [],
      }, {type: "text", value: trailing});
      return true;
    }
    return false;
  }
  return (tree: Root) => { append(tree); };
}

// Only reuse the source tree. Link filtering, code controls and streaming stay per render.
export function chatMarkdownCache(): Plugin {
  const trees = new Map<string, ReturnType<Parser>>();
  return function () {
    const parse = this.parser!;
    this.parser = (text, file) => {
      const hit = trees.get(text);
      if (hit) return hit;
      const tree = parse(text, file);
      if (text.length <= 4096) {
        if (trees.size >= 512) trees.delete(trees.keys().next().value!);
        trees.set(text, tree);
      }
      return tree;
    };
  };
}

type MarkdownProps = {
  content:string; reply?:boolean; readOnly?:boolean; preserveLines?:boolean; lang?:"zh"|"en"; streaming?:boolean; cache?:Plugin;
};

// Format the fresh HTML tree, never the source shared with user messages.
function replyMarkup() {
  const tags=(node:Element)=>node.children.filter(child=>child.type==="element");
  function format(tree:Root|Element) {
    let heading:Element|undefined;
    for(const node of tree.children) {
      if(node.type!=="element") continue;
      if(["ul","ol","li","blockquote"].includes(node.tagName)) format(node);
      const first=node.children[0];
      if(node.tagName==="p" && first?.type==="text" && first.value.startsWith("⚠"))
        node.properties.className=["reply-warning"];
      if(node.tagName==="p") {
        const media=heading && tags(node).find(c=>c.tagName==="img");
        if(heading && media){
          heading.properties["data-media"]=String(media.properties.src).split("#")[1] || "image";
          heading=undefined;
        }
        const images=node.children.filter(c=>c.type!=="text"||c.value.trim());
        if(images.length===2 && images.every(c=>c.type==="element" && c.tagName==="img" &&
            /^\/api\/v1\/message-resources\/[^/]+\/files\//.test(String(c.properties.src))))
          node.properties.className=["reply-pair"];
      }
      if(/^h[1-6]$/.test(node.tagName))heading=node;
      if(node.tagName!=="table") continue;
      const [head,...rows]=tags(node).flatMap(tags).map(tags);
      head.forEach((header,column)=>{
        let numeric=false;
        for(const row of rows) {
          let cell=row[column].children;
          if(!cell.length) continue;
          while(cell.length===1 && cell[0].type==="element") cell=cell[0].children;
          if(cell.length!==1 || cell[0].type!=="text" || !/^[+-]?(?:\d+|\d{1,3}(?:,\d{3})+)(?:\.\d+)?[%％]?$/.test(cell[0].value)) return;
          numeric=true;
        }
        if(!numeric) return;
        header.properties.align="right";
        for(const row of rows) row[column].properties.align="right";
      });
    }
  }
  return format;
}

// The Markdown parser otherwise discards blank lines between plain paragraphs.
function plainLines() {
  return (tree:Root,file:unknown)=>{
    if(tree.children.every(node=>node.type==="text" ||
      (node.type==="element" && node.tagName==="p" && node.children.every(child=>child.type==="text")))) {
      tree.children=[{type:"element",tagName:"p",properties:{},children:[{type:"text",value:String(file)}]}];
    }
  };
}

export const ResourceLinks=createContext<(url:string,label:ReactNode,image:boolean)=>ReactNode>((_,label)=>label);
export const TaskLinks=createContext<((code:string)=>void)|undefined>(undefined);
const taskLink=/^task:(T-[0-9]+)$/i;
function MarkdownLink({href,children}:ComponentProps<"a">) {
  const render=useContext(ResourceLinks),open=useContext(TaskLinks);
  const code=href && taskLink.exec(href)?.[1].toUpperCase();
  if(code) return open
    ? <button type="button" role="link" className="inline-result-link" onClick={()=>open(code)}>{children} ↗</button>
    : <>{children}</>;
  if(href?.startsWith("/api/v1/message-resources/"))return render(href,children,false);
  if(!href || (open && !/^https?:\/\/[^\s/?#@\\]+(?:[/?#]|$)/i.test(href))) return <>{children}</>;
  return <a href={href} target="_blank" rel="noreferrer">{children}</a>;
}
function MarkdownImage({src,alt,title}:ComponentProps<"img">) {
  const api=useContext(ChatImageApi)?.api,render=useContext(ResourceLinks);
  if(typeof src==="string" && src.startsWith("/api/v1/message-resources/"))return render(src,alt||title,true);
  if(api && typeof src==="string") {
    // Pass only an attachment ID to the authenticated client, never a Markdown URL.
    const path=src.startsWith(location.origin+"/") ? src.slice(location.origin.length) : src;
    const id=/^\/api\/v1\/attachments\/([a-zA-Z0-9_-]+)\/content$/.exec(path)?.[1];
    if(id)return <AttachmentImage key={id} api={api} attachment={{id,filename:alt||title||""}}/>;
  }
  return typeof src==="string" && /^\/(?!\/|api\/)/.test(src) ? <img src={src} alt={alt} title={title}/> : <>{alt||title}</>;
}

function ReplyHeading({node,children}:ComponentProps<"h2">&{node?:Element}) {
  const kind=node?.properties["data-media"];
  const Icon=kind==="chart"?ChartSpline:kind==="poster"?PanelsTopLeft:kind==="image"||kind==="cover"?ImageIcon:AlignLeft;
  const Tag=node?.tagName==="h3"?"h3":"h2";
  return <Tag><Icon size={18} strokeWidth={1.75} aria-hidden/><span>{children}</span></Tag>;
}

const MarkdownPart = memo(function MarkdownPart({content,reply,readOnly,preserveLines,lang="zh",streaming,cache,preview}:MarkdownProps & {preview?:boolean}) {
  const components = useMemo<Components>(()=>({
    ...(reply?{h2:ReplyHeading,h3:ReplyHeading}:{}),
    img: MarkdownImage,
    a: MarkdownLink,
    pre: ({children}) => <CopyBlock reply={reply} lang={lang}>{children}</CopyBlock>,
    table: ({children}) => preview
      ? <div className="markdown-table"><TableViewport label={lang==="zh"?"表格":"Table"}>{children}</TableViewport></div>
      : <MarkdownTable reply={reply} lang={lang}>{children}</MarkdownTable>,
    ...(readOnly ? {input: ({checked}: {checked?: boolean}) => <span className="markdown-task-mark" role="img" aria-label={checked ? (lang==="zh"?"已完成":"Completed") : (lang==="zh"?"未完成":"Incomplete")}>{checked?"☑":"☐"}</span>} : {}),
  }),[lang,readOnly,reply,preview]);
  return <ReactMarkdown urlTransform={(url,key)=>key==="href" && taskLink.test(url) ? url : defaultUrlTransform(url)}
    rehypePlugins={[...(preserveLines ? [plainLines] : []), ...(reply ? [replyMarkup] : []), ...(streaming ? [streamCursor] : [])]}
    remarkPlugins={cache ? [remarkGfm, cache] : [remarkGfm]} components={components}>{content}</ReactMarkdown>;
});

// A late link definition or HTML can affect the whole document. Keep lists,
// quotes and code intact, but reuse complete paragraphs before their first block.
function streamParts(content:string) {
  if(/[<\[]/.test(content)) return [content];
  const block=content.search(/^(?:[ \t>]|[-+*]\s|\d+[.)]\s|`{3}|~{3})/m);
  const end=block<0 ? content.length : content.lastIndexOf("\n\n",block);
  if(end<0) return [content];
  const parts=content.slice(0,end).split(/\n{2,}/).filter(Boolean);
  if(block>=0) parts.push(content.slice(end+2));
  return parts;
}

const foldedRows=10, listBatch=32;

// Only the open block changes per token. Keep the first rows and the live
// row of a folded table, and memoize finished batches of flat list items.
// Closing the stream always parses the original, complete document.
function liveParts(content:string) {
  // Keep fenced code, HTML and reference definitions in their original context.
  if(/<[a-z/!?]|^ {0,3}(?:`{3}|~{3}|\[.*?\]:)/im.test(content)) return {parts:streamParts(content),preview:false};
  const blocks=content.trimEnd().split(/(?:\r?\n){2,}/);
  let large=false,preview=false;
  const parts=blocks.flatMap((block,index)=>{
    const lines=block.split(/\r?\n/);
    if(lines.length<=foldedRows+2) return block;
    const body=1+lines.findIndex((line,i)=>i>0 && lines[i-1].includes("|") && /^\s*\|?\s*:?-+:?\s*\|[\s:|-]*$/.test(line));
    if(body && lines.length-body>foldedRows && lines.slice(body,-1).every(line=>line.includes("|"))) {
      large=true;
      if(index!==blocks.length-1) return block;
      preview=true;
      return [...lines.slice(0,body+foldedRows-2),"| … |",lines.at(-1)].join("\n");
    }
    const item=(line:string)=>/^(?:[-+*]|\d{1,9}[.)])\s/.test(line);
    const first=lines.findIndex(item);
    if(first<0 || lines.length-first<=listBatch || !lines.slice(first,-1).every(item)) return block;
    large=true;
    const start=/^(\d+)[.)]/.exec(lines[first]);
    const groups=[];
    for(let i=first;i<lines.length;i+=listBatch) {
      const group=lines.slice(i===first?0:i,i+listBatch);
      if(start && i!==first) group[0]=group[0].replace(/^\d+(?=[.)])/,String(Number(start[1])+i-first));
      groups.push(group.join("\n"));
    }
    return groups;
  });
  return {parts:large ? parts : streamParts(content),preview};
}

export const Markdown = memo(function Markdown({ content, reply, readOnly = false, preserveLines, lang = "zh", streaming = false, cache }: MarkdownProps) {
  const {parts,preview}=streaming ? liveParts(content) : {parts:[content],preview:false};
  const [paused, setPaused] = useState(false);
  useEffect(() => {
    if (!streaming) return;
    setPaused(false);
    const timer = setTimeout(() => setPaused(true), 2000);
    return () => clearTimeout(timer);
  }, [content, streaming]);
  return (
    <div className={reply?"markdown reply-markdown":"markdown"}>
      {parts.map((part,i)=><MarkdownPart key={i} content={part} lang={lang} readOnly={readOnly} reply={reply} preserveLines={preserveLines}
        preview={preview && i===parts.length-1} streaming={streaming && !paused && i===parts.length-1} cache={cache}/>)}
    </div>
  );
});
function elements(children:ReactNode) {
  return Children.toArray(children).filter(isValidElement<{children:ReactNode;alt?:string}>);
}

function cellText(children:ReactNode):string {
  return Children.map(children, child=>isValidElement<{children:ReactNode;alt?:string}>(child)
    ? child.props.alt ?? cellText(child.props.children) : child)?.join("") ?? "";
}

function TableViewport({children,label}:{children:ReactNode;label:string}) {
  const viewport=useRef<HTMLDivElement>(null);
  const [more,setMore]=useState(false);
  useEffect(()=>{
    const view=viewport.current!;
    const update=()=>setMore(view.scrollWidth-view.clientWidth-view.scrollLeft>1);
    const observer=new ResizeObserver(update);
    observer.observe(view);
    observer.observe(view.firstElementChild!);
    view.addEventListener("scroll",update);
    return ()=>{observer.disconnect();view.removeEventListener("scroll",update);};
  },[]);
  return <div className="table-frame" data-more={more||undefined}>
    <div ref={viewport} className="table-viewport" role="region" aria-label={label} tabIndex={0}>
      <table>{children}</table>
    </div>
  </div>;
}

function MarkdownTable({children,lang,reply}:{children:ReactNode;lang:"zh"|"en";reply?:boolean}) {
  const zh=lang==="zh";
  const copy=useCopyText(lang);
  const [expanded,setExpanded]=useState(false);
  const [full,setFull]=useState(false);
  const [head,body]=elements(children);
  const rows=elements(body?.props.children);
  const label=zh?"表格":"Table";
  const copyTable=()=>copy([...elements(head.props.children),...rows].map(row=>
    elements(row.props.children).map(cell=>cellText(cell.props.children).replace(/[\t\r\n]+/g," ")).join("\t")
  ).join("\n"));
  const copyButton=<IconButton label={zh?"复制表格":"Copy table"} onClick={copyTable}><Copy size={15}/></IconButton>;
  return <div className="markdown-table">
    <div className="table-tools">
      {copyButton}
      <IconButton label={zh?"全屏查看表格":"View table full screen"} onClick={()=>setFull(true)}><Maximize2 size={15}/></IconButton>
    </div>
    <TableViewport label={label}>{head}<tbody>{expanded ? rows : rows.slice(0,foldedRows)}</tbody></TableViewport>
    {rows.length>foldedRows && <button type="button" className="table-expand" aria-expanded={expanded} onClick={()=>setExpanded(!expanded)}>
      {expanded ? (zh?"收起":"Collapse") : (zh?"展开全部 "+rows.length+" 行":"Show all "+rows.length+" rows")}
      <ChevronDown size={14}/>
    </button>}
    {full && <Modal className="table-modal" title={label} close={()=>setFull(false)} closeLabel={zh?"关闭":"Close"} back={copyButton}>
      <div className={reply?"markdown reply-markdown":"markdown"}><TableViewport label={label}>{children}</TableViewport></div>
    </Modal>}
  </div>;
}

function CopyBlock({ children, lang, reply }: { children: ReactNode; lang: "zh" | "en"; reply?: boolean }) {
  const ref = useRef<HTMLPreElement>(null);
  const copy = useCopyText(lang);
  const language = isValidElement<{className?:string}>(children) && children.props.className?.replace(/^language-/, "");
  const label = lang==="zh"?"复制代码":"Copy code";
  const button = <button type="button" onClick={() => copy((reply ? ref.current?.textContent : ref.current?.innerText) || "")} title={label} aria-label={label}>
    <Copy size={14} /> {lang==="zh"?"复制":"Copy"}
  </button>;
  return (
    <div className="code-block">
      {reply ? <div className="code-head"><span>{language || (lang==="zh"?"代码":"Code")}</span>{button}</div> : button}
      <pre ref={ref}>{children}</pre>
    </div>
  );
}
export function Thinking({ content, lang }: { content: string; lang?: "zh" | "en" }) {
  return (
    <details className="thinking">
      <summary>
        <ChevronDown size={14} /> 思考过程
      </summary>
      <div>
        <Markdown content={content} lang={lang} />
      </div>
    </details>
  );
}
export function Toggle({
  checked,
  onChange,
  label,
  disabled = false,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label: string;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-label={label}
      aria-checked={checked}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={"toggle " + (checked ? "checked" : "")}
    >
      <span />
    </button>
  );
}
