import { useToast } from "./Toast";
import { useEffect, useRef, useState } from "react";
import { CircleCheck, LoaderCircle } from "lucide-react";
import { Field, Modal } from "./ui";

export function DeleteMemberDialog({ name, lang, close, remove, asyncAccepted = false }: {
  name: string;
  asyncAccepted?: boolean;
  lang: "zh" | "en";
  close: () => void;
  remove: (onError: (message: string) => void) => Promise<boolean>;
}) {
  const zh = lang === "zh";
  const phrase = zh ? `我确认删除${name}` : `I confirm deleting ${name}`;
  const [input, setInput] = useState("");
  const [phase, setPhase] = useState<"confirm" | "deleting" | "done">("confirm");
  const {show} = useToast();
  const [closing, setClosing] = useState(false);
  const closeRef = useRef(close);
  closeRef.current = close;
  const submitting = useRef(false);
  useEffect(() => {
    if (phase !== "done") return;
    const timer = setTimeout(() => setClosing(true), 1000);
    return () => clearTimeout(timer);
  }, [phase]);
  useEffect(() => {
    if (!closing) return;
    const timer = setTimeout(() => closeRef.current(), 120);
    return () => clearTimeout(timer);
  }, [closing]);

  async function submit() {
    if (submitting.current || input.trim() !== phrase) return;
    submitting.current = true; setPhase("deleting");
    let reason = "";
    try {
      if (await remove(message => { reason = message; })) {
        if (!asyncAccepted) show(zh ? "派派已删除" : "Pai deleted", {tone:"success"});
        setPhase("done");
        return;
      }
    } catch { /* Leave the confirmation open for another attempt. */ }
    finally { submitting.current = false; }
    show(reason || (zh ? "删除失败，请重试。" : "Could not delete. Try again."), {tone:"error"});
    setPhase("confirm");
  }
  const requestClose = () => { if (phase === "done") setClosing(true); else if (phase === "confirm") close(); };
  return <Modal className={`member-delete-modal${closing ? " member-delete-closing" : ""}`} title={zh ? `删除派派「${name}」` : `Delete Pai "${name}"`} close={requestClose} closeLabel={zh ? "关闭" : "Close"} dismissible={phase !== "deleting" && !closing}
    footer={phase === "confirm" ? <>
      <button type="button" className="secondary ghost" onClick={close}>{zh ? "取消" : "Cancel"}</button>
      <button type="button" className="danger" disabled={input.trim() !== phrase} onClick={() => void submit()}>{zh ? "删除" : "Delete"}</button>
    </> : phase === "done" ? <button type="button" className="secondary" onClick={() => setClosing(true)} disabled={closing}>{zh ? "完成" : "Done"}</button> : <span /> }>
    {phase === "confirm" ? <>
      <p>{zh ? "删除后将永久清空该派派的全部记忆与配置、全部历史会话、会话内上传的图片与文件（同时释放云空间），以及项目关联和派派连接器。已创建的项目本身不会被删除，此操作不可撤销。" : "Permanently removes all memory and settings, conversation history, uploaded chat images and files (freeing cloud storage), plus project links and connectors for this Pai. Existing projects are not deleted. This action cannot be undone."}</p>
      <Field label={zh ? `请在下方输入「${phrase}」以确认删除` : `Type "${phrase}" below to confirm`}><input aria-label={zh ? "删除确认口令" : "Deletion confirmation phrase"} value={input} onChange={e => setInput(e.target.value)} autoComplete="off" /></Field>
    </> : <div className={`member-delete-status ${phase}`} role="status">
      {phase === "deleting" ? <LoaderCircle size={34} className="member-delete-spinner" strokeWidth={1.7} /> : <CircleCheck size={34} strokeWidth={1.7} />}
      <strong>{phase === "deleting" ? (zh ? `正在删除「${name}」…` : `Deleting "${name}"…`) : (asyncAccepted ? (zh ? "删除请求已受理" : "Deletion request accepted") : (zh ? `已删除「${name}」` : `Deleted "${name}"`))}</strong>
    </div>}
  </Modal>;
}
