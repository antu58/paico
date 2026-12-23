import {useLayoutEffect, useRef, useState} from "react";
import {Camera} from "lucide-react";
import {canonicalAvatarId, jellyImage} from "../api/avatars";
import type {AvatarAsset} from "../api/models";
import {desktop} from "../desktop";
import type {Lang} from "../preferences";
import {Modal} from "./overlays";
import {Avatar, AvatarPicker} from "./ui";

const editorURL = import.meta.env.BASE_URL + "jelly-avatar/editor.html";

type Props = {
  value: string;
  lang: Lang;
  ella: boolean;
  pool?: AvatarAsset[];
  close: () => void;
  save: (avatar: string) => Promise<boolean>;
};

export function PaiAvatarDialog({value, lang, ella, pool = [], close, save}: Props) {
  const zh = lang === "zh";
  const frame = useRef<HTMLIFrameElement>(null);
  const [documentText, setDocumentText] = useState<string>();
  const [offlineSource] = useState(() => !desktop && !!navigator.serviceWorker?.controller);
  const [presets, setPresets] = useState(false);
  const [status, setStatus] = useState<"loading" | "ready" | "error">("loading");
  const [saving, setSaving] = useState(false);
  const locked = useRef(false);

  async function choose(avatar: string) {
    if (locked.current) return;
    locked.current = true;
    setSaving(true);
    if (avatar === value || await save(avatar)) return close();
    locked.current = false;
    setSaving(false);
    frame.current?.contentWindow?.postMessage({type:"result", ok:false}, "*");
  }
  function unavailable() {
    setStatus("error");
    setPresets(true);
  }
  // Sandboxed navigations bypass the service worker in Chrome. Read the
  // public editor through the controlling page so it also opens offline.
  useLayoutEffect(() => {
    if (!offlineSource || presets || documentText) return;
    const controller = new AbortController();
    fetch(editorURL, {signal: controller.signal, redirect: "error", credentials: "omit"})
      .then(response => response.ok ? response.text() : Promise.reject())
      .then(html => {if (!controller.signal.aborted) setDocumentText(html);})
      .catch(() => {if (!controller.signal.aborted) unavailable();});
    return () => controller.abort();
  }, [offlineSource, presets, documentText]);
  useLayoutEffect(() => {
    if (presets || status !== "loading") return;
    const timeout = window.setTimeout(unavailable, 12000);
    return () => window.clearTimeout(timeout);
  }, [presets, status]);
  useLayoutEffect(() => {
    function receive(event: MessageEvent) {
      const source = frame.current?.contentWindow;
      if (!source || event.source !== source || event.origin !== "null" || locked.current) return;
      const data = event.data;
      if (data?.type === "cancel") close();
      if (data?.type === "error") unavailable();
      if (data?.type === "ready") setStatus("ready");
      if (data?.type === "save" && status === "ready") {
        if (jellyImage(data.avatar, ella)) void choose(data.avatar);
        else unavailable();
      }
    }
    window.addEventListener("message", receive);
    return () => window.removeEventListener("message", receive);
  });

  const label = zh ? "调整头像" : "Edit avatar";
  return <Modal className="pai-avatar-modal" dismissible={!saving} close={close} closeLabel={zh?"关闭":"Close"}
    title={<span className="tabs">
      <button type="button" aria-pressed={!presets} className={!presets?"active":""} disabled={saving}
        onClick={()=>{if(presets){setStatus("loading");setPresets(false);}}}>{zh?"3D 拍照":"3D photo"}</button>
      <button type="button" aria-pressed={presets} className={presets?"active":""} disabled={saving}
        onClick={()=>setPresets(true)}>{zh?"预设":"Presets"}</button>
    </span>}>
    {status==="error" && <p role="alert">{zh?"暂时无法拍照，请重试或选择预设。":"3D unavailable. Retry or pick a preset."}</p>}
    {status==="loading" && !presets && <span className="pai-camera-loading" role="status">{zh?"正在加载…":"Loading…"}</span>}
    {presets ? <AvatarPicker value={value} pool={pool} lang={lang} ella={ella} onChange={choose}/> :
      <iframe ref={frame} title={label} sandbox="allow-scripts" src={offlineSource ? undefined : editorURL} srcDoc={offlineSource ? documentText : undefined}
        onLoad={event=>(!offlineSource || documentText) && event.currentTarget.contentWindow?.postMessage({
          type:"open", embedded:true, lang, ella, theme:getComputedStyle(document.documentElement).colorScheme,
          avatar:jellyImage(value, ella) ? value : canonicalAvatarId(value, ella),
        },"*")}/>}
  </Modal>;
}

// Creation forms own their draft. Nothing is written until the form is submitted.
export function NewPaiAvatar({value, lang, ella, disabled, change}: Pick<Props, "value"|"lang"|"ella"> & {
  disabled?: boolean; change: (avatar: string) => void;
}) {
  const [open, setOpen] = useState(false);
  return <>
    <button type="button" className="member-avatar-button" disabled={disabled} onClick={()=>setOpen(true)}
      aria-label={lang==="zh"?"更换头像":"Change avatar"}>
      <Avatar bot={{avatar:value,kind:ella?"secretary":"project",color:"teal"}} variant="circle" size={54}/>
      <Camera size={13} aria-hidden="true"/>
    </button>
    {open && <PaiAvatarDialog value={value} lang={lang} ella={ella} close={()=>setOpen(false)}
      save={async avatar=>{change(avatar);return true;}}/>}
  </>;
}
