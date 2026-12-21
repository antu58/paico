import { KeyRound } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { SecretClient, SecretExportCard } from "../api/secrets";
import { Modal } from "./overlays";
import { useToast } from "./Toast";
import "./secrets.css";

type Props = {card: SecretExportCard; client: SecretClient; lang: "zh" | "en"};

export function SecretHandoff({card, client, lang}: Props) {
  const zh = lang === "zh";
  const {show} = useToast();
  const [revealed, setRevealed] = useState<{handle:string; value:string}>();
  const [busy, setBusy] = useState<string>();
  const active = useRef<AbortController | null>(null);
  useEffect(() => {
    const reset = () => {
      active.current?.abort();
      active.current = null;
      setRevealed(undefined);
      setBusy(undefined);
    };
    const hide = () => { if (document.hidden) reset(); };
    document.addEventListener("visibilitychange", hide);
    window.addEventListener("pagehide", reset);
    return () => {
      document.removeEventListener("visibilitychange", hide);
      window.removeEventListener("pagehide", reset);
      reset();
    };
  }, [client]);

  async function read({id, handle}: SecretExportCard["items"][number], copy: boolean) {
    if (active.current) return;
    const request = new AbortController();
    active.current = request;
    setBusy(id);
    try {
      const value = await client.reveal(id, request.signal);
      if (request.signal.aborted) return;
      if (copy) {
        await navigator.clipboard.writeText(value);
        if (!request.signal.aborted) show(zh ? "已复制" : "Copied", {tone:"success",scope:"clipboard"});
      } else setRevealed({handle, value});
    } catch {
      if (!request.signal.aborted) show(copy ? (zh ? "无法复制密钥" : "Couldn’t copy secret") :
        (zh ? "无法读取密钥" : "Couldn’t read secret"), {tone:"error",scope:copy ? "clipboard" : undefined});
    } finally {
      if (active.current === request) {
        active.current = null;
        setBusy(undefined);
      }
    }
  }

  return <section className="secret-handoff">
    <strong><KeyRound size={16} aria-hidden/>{zh ? "密钥交接卡" : "Secret handoff"}</strong>
    {card.note && <p>{card.note}</p>}
    {card.items.map(item => <div className="secret-handoff-row" role="group" aria-label={item.handle} key={item.id}>
      <code>{item.handle}</code>
      {busy === item.id && <span role="status">…</span>}
      <button type="button" disabled={!!busy} onClick={() => void read(item, false)}>{zh ? "查看" : "View"}</button>
      <button type="button" disabled={!!busy} onClick={() => void read(item, true)}>{zh ? "复制" : "Copy"}</button>
    </div>)}
    {revealed && <Modal className="secret-reveal" title={revealed.handle} close={() => setRevealed(undefined)} closeLabel={zh ? "关闭" : "Close"}>
      <pre translate="no">{revealed.value}</pre>
    </Modal>}
  </section>;
}
