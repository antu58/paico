import { useEffect, useState } from "react";
import { ChevronRight, FileText } from "lucide-react";
import type { SkillReference, SkiffApi } from "../api/models";
import { Markdown } from "./ui";

export function referenceLabel(count: number, lang: "zh" | "en") {
  return lang === "zh" ? `${count} 个参考文件` : `${count} reference file${count === 1 ? "" : "s"}`;
}

type LoadContent = NonNullable<SkiffApi["skillReferenceContent"]>;
type ReferenceState = {status:"loading" | "error" | "binary"} | {status:"ready"; content:string};
function ReferenceContent({file, skillId, loadContent, lang}: {
  file: SkillReference; skillId: string; loadContent: LoadContent; lang: "zh" | "en";
}) {
  const [state, setState] = useState<ReferenceState>({status:"loading"});
  const zh = lang === "zh";
  useEffect(() => {
    const controller = new AbortController();
    setState({status:"loading"});
    void loadContent(skillId, file.path, controller.signal).then(content => {
      if (!controller.signal.aborted) setState(content === null ? {status:"binary"} : {status:"ready",content});
    }).catch(() => {if (!controller.signal.aborted) setState({status:"error"});});
    return () => controller.abort();
  }, [skillId, file.path, file.content_hash, loadContent]);
  return <div className="skill-reference-content">
    {state.status === "loading" && <p role="status">{zh?"正在加载…":"Loading…"}</p>}
    {state.status === "error" && <p role="alert">{zh?"无法读取文件，请重新打开重试。":"Could not read the file. Reopen to retry."}</p>}
    {state.status === "binary" && <p>{zh?"二进制文件无法预览。":"Binary file cannot be previewed."}</p>}
    {state.status === "ready" && (state.content ? /\.(md|markdown)$/i.test(file.path) ?
      <Markdown content={state.content} readOnly lang={lang}/> : <pre>{state.content}</pre>
      : <p>{zh?"空文件":"Empty file"}</p>)}
  </div>;
}

export function SkillReferences({ references, skillId, loadContent, lang = "zh" }: {
  references?: SkillReference[]; skillId?: string; loadContent?: LoadContent; lang?: "zh" | "en";
}) {
  const [expanded, setExpanded] = useState<string>();
  if (!references?.length) return null;
  const sizeLabel = (size: number) => size < 1024 ? `${size} B` : `${(size / 1024).toFixed(1)} KB`;
  return <ul className="skill-reference-list">
    {references.map(file => {
      const open = expanded === file.path;
      return skillId && loadContent ? <li className="skill-reference-expandable" key={file.path}>
        <button type="button" className="skill-reference-row" aria-expanded={open} onClick={()=>setExpanded(open?undefined:file.path)}>
          <FileText size={15}/><span>{file.path}</span><small>{sizeLabel(file.size)}</small><ChevronRight size={14} className="skill-reference-chevron"/>
        </button>
        {open && <ReferenceContent key={file.content_hash} file={file} skillId={skillId} loadContent={loadContent} lang={lang}/>}
      </li> : <li key={file.path}><FileText size={15}/><span>{file.path}</span><small>{sizeLabel(file.size)}</small></li>;
    })}
  </ul>;
}
