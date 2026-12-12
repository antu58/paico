import { type ReactNode, useEffect, useRef, useState } from "react";
import { Check, ChevronDown, Copy } from "lucide-react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import type { AvatarAsset, Bot } from "../api/models";
import { avatarImage, avatarRasterFallback, canonicalAvatarId, defaultAvatarId, ellaAvatarId, flatAvatar, isFlatAvatarFile, loadAvatar, mascotAvatars, softAvatar, softAvatarImage } from "../api/avatars";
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
  size?: 18 | 24 | 30 | 32 | 34 | 46 | 54 | 62;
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
  bot, size = 34, highResolution = false,
}: {
  bot: Pick<Bot, "avatar" | "color" | "avatar_file_id" | "avatar_filename"> & {name?: string; kind?: Bot["kind"]};
  size?: 18 | 24 | 30 | 32 | 34 | 46 | 54 | 62;
  highResolution?: boolean;
}) {
  const id = canonicalAvatarId(bot.avatar, bot.kind === "secretary");
  const source = avatarImage(id, highResolution || size >= 46);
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
  const src = stage === 0 ? source : stage === 1 ? avatarRasterFallback(id) : remoteUrl || avatarRasterFallback(defaultAvatarId);
  return <span className={"avatar avatar-size-" + size} data-avatar-id={id} data-avatar-mode="flat">
    <img src={src} alt="" draggable={false} onError={() => {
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
      {(ella ? [ellaAvatarId, ...mascotAvatars] : mascotAvatars).map(id => {
        const avatar = flatAvatar(id);
        const asset = pool.find(a => a.id === id);
        const name = lang === "zh" ? avatar.name : avatar.id.replace(/(^|-)([a-z])/g, (_, separator, letter) => (separator ? " " : "") + letter.toUpperCase());
        return <button type="button" key={id}
          aria-label={(lang === "zh" ? "头像 " : "Avatar ") + name} title={name}
          aria-pressed={selected === id} className={selected === id ? "selected" : ""}
          onClick={() => onChange(id)}>
          <Avatar bot={{avatar: id, avatar_file_id: asset?.file_id, avatar_filename: asset?.filename, color: "teal"}}
            size={32} highResolution/>
          {selected === id && <span className="avatar-choice-check" aria-hidden="true"><Check size={12}/></span>}
        </button>;
      })}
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
  title,
  children,
}: {
  title: string;
  children?: ReactNode;
}) {
  return (
    <div className="empty">
      <h3>{title}</h3>
      {children}
    </div>
  );
}
export { Modal } from "./overlays";
export function Markdown({ content, readOnly = false, lang = "zh" }: { content: string; readOnly?: boolean; lang?: "zh" | "en" }) {
  return (
    <div className="markdown">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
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
    </div>
  );
}
function CopyBlock({ children, lang }: { children: ReactNode; lang: "zh" | "en" }) {
  const ref = useRef<HTMLPreElement>(null);
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      clearTimeout(timer.current);
    };
  }, []);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(ref.current?.innerText || "");
      if (!mounted.current) return;
      setCopied(true);
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), 1500);
    } catch {
      setCopied(false);
    }
  };
  return (
    <div className="code-block">
      <button onClick={copy} title={lang==="zh"?"复制代码":"Copy code"} aria-label={lang==="zh"?"复制代码":"Copy code"}>
        {copied ? <Check size={14} /> : <Copy size={14} />}{" "}
        {copied ? (lang==="zh"?"已复制":"Copied") : (lang==="zh"?"复制":"Copy")}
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
