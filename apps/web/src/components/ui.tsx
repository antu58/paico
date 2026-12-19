import { useToast } from "./Toast";
import { memo, type ReactNode, useEffect, useRef, useState } from "react";
import { Check, ChevronDown, Copy } from "lucide-react";
import type { Root, Element } from "hast";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import type { Parser, Plugin } from "unified";
import type { AvatarAsset, Bot } from "../api/models";
import { avatarImage, paiScale, canonicalAvatarId, defaultAvatarId, ellaAvatarId, flatAvatar, isFlatAvatarFile, loadAvatar, mascotAvatars, softAvatar, softAvatarImage } from "../api/avatars";
import { softAvatarRenderer, type AvatarState } from "./SoftAvatarRenderer";
export type { AvatarState } from "./SoftAvatarRenderer";

// Retained original 3D component for dedicated animation surfaces.
export function AnimatedSoftAvatar(props: Parameters<typeof LegacyAnimatedSoftAvatar>[0]) {
  if (canonicalAvatarId(props.bot.avatar, props.bot.kind === "secretary") === ellaAvatarId) return <Avatar bot={props.bot} size={props.size} highResolution={props.highResolution}/>;
  return <LegacyAnimatedSoftAvatar {...props}/>;
}
function LegacyAnimatedSoftAvatar({
  bot, size = 34, mode = "static", state = 0, highResolution = false, picker = false,
}: {
  bot: Pick<Bot, "avatar" | "color" | "avatar_file_id" | "avatar_filename"> & {name?: string; kind?: Bot["kind"]};
  size?: 16 | 18 | 19 | 24 | 30 | 32 | 34 | 46 | 54 | 62;
  mode?: "static" | "live";
  state?: AvatarState;
  highResolution?: boolean;
  picker?: boolean;
}) {
  const avatar = softAvatar(bot.avatar);
  const live = mode === "live";
  const source = softAvatarImage(bot.avatar, live || highResolution);
  const [fallback, setFallback] = useState<{source: string; url: string}>();
  const [ready, setReady] = useState(false);
  const element = useRef<HTMLSpanElement>(null), canvas = useRef<HTMLCanvasElement>(null);
  const registration = useRef<ReturnType<typeof softAvatarRenderer.register> | undefined>(undefined);
  const options = useRef({avatar, state, picker});
  options.current = {avatar, state, picker};
  useEffect(() => {
    setReady(false);
    if (!live || !canvas.current || !element.current) return;
    const handle = softAvatarRenderer.register(canvas.current, element.current, options.current, setReady);
    registration.current = handle;
    return () => { registration.current = undefined; handle.dispose(); };
  }, [live]);
  useEffect(() => { registration.current?.update({avatar, state, picker}); }, [avatar, state, picker]);
  const remote = fallback?.source === source ? fallback.url : undefined;
  useEffect(() => {
    if (remote !== "" || !bot.avatar_file_id || !bot.avatar_filename) return;
    let current = true;
    void loadAvatar(bot.avatar_file_id, bot.avatar_filename).then(url => {
      if (current) setFallback({source, url});
    }).catch(() => {});
    return () => { current = false; };
  }, [remote, source, bot.avatar_file_id, bot.avatar_filename]);
  const defaultImage = softAvatarImage(defaultAvatarId, true);
  return (
    <span ref={element} className={"avatar avatar-3d avatar-size-" + size} data-avatar-id={canonicalAvatarId(bot.avatar)}
      data-avatar-mode={mode} data-avatar-state={live ? state : undefined} data-avatar-rendered={live && ready ? "true" : undefined}>
      <img src={remote || (remote === "" ? defaultImage : source)} alt="" draggable={false}
        onError={() => {
          if (remote === undefined) setFallback({source, url: ""});
          else if (remote) setFallback({source, url: defaultImage});
        }}/>
      {live && <canvas ref={canvas} aria-hidden="true"/>}
    </span>
  );
}
export function Avatar({
  bot, size = 34, variant = "transparent", highResolution = false,
}: {
  bot: Pick<Bot, "avatar" | "color" | "avatar_file_id" | "avatar_filename"> & {name?: string; kind?: Bot["kind"]};
  size?: 16 | 18 | 19 | 20 | 24 | 28 | 30 | 32 | 34 | 46 | 54 | 62;
  variant?: "transparent" | "circle";
  highResolution?: boolean;
}) {
  const id = canonicalAvatarId(bot.avatar, bot.kind === "secretary");
  const large = highResolution || size >= 46;
  const source = avatarImage(id, large);
  const [failed, setFailed] = useState<{source: string; stage: number}>();
  const stage = failed?.source === source ? failed.stage : 0;
  // Prefer the approved local artwork even when a persisted server file still
  // points to an older 3D or WebP preset. A decode failure uses the flat PNG.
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
  const src = stage === 0 ? source : stage === 1 ? avatarImage(id, !large) : remoteUrl || avatarImage(defaultAvatarId);
  return <span className={"avatar avatar-size-" + size} data-avatar-id={id} data-avatar-mode="flat" data-variant={variant}>
    <img src={src} alt="" draggable={false}
      style={variant === "transparent" && (id === ellaAvatarId || mascotAvatars.includes(id)) ? {scale: paiScale} : undefined}
      onError={() => {
        if (stage < 2 || remoteUrl) setFailed({source, stage: stage + 1});
      }}/>
  </span>;
}
export function AvatarPicker({
  value, pool, onChange, lang = "zh", ella = false,
}: {
  value: string;
  pool: AvatarAsset[];
  onChange: (avatar: string) => void;
  lang?: "zh" | "en";
  ella?: boolean;
}) {
  const selected = canonicalAvatarId(value, ella);
  return (
    <div className="avatar-picker" role="group" aria-label={lang === "zh" ? "派派头像" : "Pai avatar"}>
      {["pai", "spirit"].map(group => <section key={group}>
        <h3>{group === "pai" ? (lang === "zh" ? "派派组" : "Pais") : (lang === "zh" ? "精灵组" : "Spirits")}</h3>
        {(ella ? [ellaAvatarId, ...mascotAvatars] : mascotAvatars).filter(id => flatAvatar(id).group === group).map(id => {
          const avatar = flatAvatar(id);
          const asset = pool.find(a => a.id === id);
          const name = lang === "zh" ? avatar.name : avatar.id.replace(/(^|-)([a-z])/g, (_, separator, letter) => (separator ? " " : "") + letter.toUpperCase());
          return <button type="button" key={id}
            aria-label={(lang === "zh" ? "头像 " : "Avatar ") + name} title={name}
            aria-pressed={selected === id} className={selected === id ? "selected" : ""}
            onClick={() => onChange(id)}>
            <Avatar bot={{avatar: id, avatar_file_id: asset?.file_id, avatar_filename: asset?.filename, color: "teal"}}
              size={32} variant="circle" highResolution/>
            {selected === id && <span className="avatar-choice-check" aria-hidden="true"><Check size={12}/></span>}
          </button>;
        })}
      </section>)}
    </div>
  );
}
export function Dot({ online = true }: { online?: boolean }) {
  return <span className={"status-dot " + (online ? "online" : "offline")} />;
}
export function IconButton({
  children,
  label,
  onClick,
  className = "",
}: {
  children: ReactNode;
  label: string;
  onClick: () => void;
  className?: string;
}) {
  return (
    <button
      type="button"
      className={"icon-button " + className}
      title={label}
      aria-label={label}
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
  content:string; readOnly?:boolean; lang?:"zh"|"en"; streaming?:boolean; cache?:Plugin;
};

const MarkdownPart = memo(function MarkdownPart({content,readOnly,lang="zh",streaming,cache}:MarkdownProps) {
  return (
      <ReactMarkdown
        rehypePlugins={streaming ? [streamCursor] : []}
        remarkPlugins={cache ? [remarkGfm, cache] : [remarkGfm]}
        components={{
          a: ({ children, href }) => (
            <a href={href} target="_blank" rel="noreferrer">
              {children}
            </a>
          ),
          pre: ({ children }) => <CopyBlock lang={lang}>{children}</CopyBlock>,
          ...(readOnly ? {input: ({checked}: {checked?: boolean}) => <span className="markdown-task-mark" role="img" aria-label={checked ? (lang==="zh"?"已完成":"Completed") : (lang==="zh"?"未完成":"Incomplete")}>{checked?"☑":"☐"}</span>} : {}),
        }}
      >
        {content}
      </ReactMarkdown>
  );
});

export const Markdown = memo(function Markdown({ content, readOnly = false, lang = "zh", streaming = false, cache }: MarkdownProps) {
  // References, HTML, indented blocks, lists and fences can cross blank lines.
  // Fall back to a single document for them and for the durable handoff.
  const parts = streaming && !/^(?:[ \t>]|[-+*]\s|\d+[.)]\s|`{3}|~{3})|<|\[/m.test(content)
    ? content.split(/\n{2,}/).filter(Boolean) : [content];
  const [paused, setPaused] = useState(false);
  useEffect(() => {
    if (!streaming) return;
    setPaused(false);
    const timer = setTimeout(() => setPaused(true), 2000);
    return () => clearTimeout(timer);
  }, [content, streaming]);
  return (
    <div className="markdown">
      {parts.map((part,i)=><MarkdownPart key={i} content={part} lang={lang} readOnly={readOnly}
        streaming={streaming && !paused && i===parts.length-1} cache={cache}/>)}
    </div>
  );
});
export function useCopyText(lang: "zh" | "en") {
  const {show} = useToast();
  return async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      const previous = document.activeElement;
      const field = document.createElement("textarea");
      field.value = text;
      field.readOnly = true;
      field.style.cssText = "position:fixed;top:0;opacity:0";
      document.body.append(field);
      try {
        field.select();
        if (!document.execCommand("copy")) throw new Error();
      } catch {
        show(lang === "zh" ? "复制失败，请手动复制。" : "Copy failed. Copy manually.", {tone:"error"});
        return;
      } finally {
        field.remove();
        if (previous instanceof HTMLElement) previous.focus({preventScroll: true});
      }
    }
    show(lang === "zh" ? "已复制" : "Copied", {tone:"success"});
  };
}

function CopyBlock({ children, lang }: { children: ReactNode; lang: "zh" | "en" }) {
  const ref = useRef<HTMLPreElement>(null);
  const copy = useCopyText(lang);
  return (
    <div className="code-block">
      <button onClick={() => copy(ref.current?.innerText || "")} title={lang==="zh"?"复制代码":"Copy code"} aria-label={lang==="zh"?"复制代码":"Copy code"}>
        <Copy size={14} /> {lang==="zh"?"复制":"Copy"}
      </button>
      <pre ref={ref}>{children}</pre>
    </div>
  );
}
export function Thinking({ content }: { content: string }) {
  return (
    <details className="thinking">
      <summary>
        <ChevronDown size={14} /> 思考过程
      </summary>
      <div>
        <Markdown content={content} />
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
