import { useEffect, useRef, useState } from "react";
import type { Attachment, SkiffApi, Workspace } from "./models";
import { uid } from "./models";
import {currentLanguage} from "../preferences";
import { maxAttachmentBytes, maxMessageAttachments } from "./attachments";

export type DraftScope = { user_id: string; bot_id: string; session_id: string };
export type AttachmentDraft = DraftScope & {
  key: string;
  filename: string;
  size_bytes: number;
  file?: File;
  attachment?: Attachment;
  removing?: boolean;
};
const matches = (draft: DraftScope, scope: DraftScope) =>
  draft.user_id === scope.user_id && draft.bot_id === scope.bot_id && draft.session_id === scope.session_id;

// The service owns every uploaded draft. Local state exists only to display
// uploads/removals in progress before the next authoritative snapshot arrives.
export function useAttachmentDrafts(api: SkiffApi, workspace: Workspace | null, refresh: (scope?:DraftScope) => void, notify: (message: string) => void) {
  const [drafts, setDrafts] = useState<AttachmentDraft[]>([]);
  const current = useRef(drafts);
  const accountRef=useRef(workspace?.account?.user_id);
  accountRef.current=workspace?.account?.user_id;
  const update = (compute: (drafts: AttachmentDraft[]) => AttachmentDraft[]) => {
    const next = compute(current.current);
    current.current = next;
    setDrafts(next);
  };
  useEffect(()=>{try{sessionStorage.removeItem("skiff.chat.attachment-drafts.v1");}catch{/* storage unavailable */}},[]);
  useEffect(() => {
    const account = workspace?.account?.user_id;
    if(!account) { if(current.current.length)update(()=>[]);return; }
    const bots = new Set(workspace.bots.filter(b=>!b.deleting_at).map(b=>b.bot_id));
    const serverDrafts=workspace.sessions.flatMap(s=>(s.draft_attachments||[]).map(attachment=>({user_id:account,bot_id:s.bot_id,session_id:s.session_id,key:attachment.id,filename:attachment.filename,size_bytes:attachment.size_bytes,attachment})));
    update(old=>[
      // Uploads that have not returned an ID cannot be reconstructed from a snapshot.
      ...old.filter(d=>d.user_id===account&&bots.has(d.bot_id)&&!d.attachment),
      ...serverDrafts.map(d=>{
        const local=old.find(x=>x.attachment?.id===d.attachment.id);
        return local?{...d,key:local.key,removing:local.removing}:d;
      }),
    ]);
  }, [workspace]);

  function consume(attachments: Attachment[]) {
    const ids = new Set(attachments.map(a=>a.id));
    update(drafts=>drafts.filter(d=>!ids.has(d.attachment?.id || "")));
  }

  async function remove(draft: AttachmentDraft) {
    const entry = current.current.find(d=>d.key===draft.key);
    if (!entry || entry.removing) return;
    update(drafts=>drafts.map(d=>d.key===entry.key?{...d,removing:true}:d));
    // Let an unfinished upload settle so we can delete any accepted object.
    if (!entry.attachment) return;
    try {
      await api.deleteAttachment(entry.attachment.id);
      consume([entry.attachment]);
    } catch (error) {
      update(drafts=>drafts.map(d=>d.key===entry.key?{...d,removing:false}:d));
      if(accountRef.current===entry.user_id)notify(error instanceof Error?error.message:String(error));
    } finally { if(accountRef.current===entry.user_id)refresh(entry); }
  }

  async function add(files: File[], scope: DraftScope & {target_node_id:string}, prepare?:()=>Promise<unknown>, uploaded?:(attachment:Attachment)=>void) {
    const valid = files.filter(file=>file.size>0&&file.size<=maxAttachmentBytes);
    if(valid.length!==files.length) notify(currentLanguage()==="zh"?"单个附件大小须在 20 MB 以内。":"Each attachment must be nonempty and at most 20 MB.");
    const available=Math.max(0,maxMessageAttachments-current.current.filter(d=>matches(d,scope)).length);
    if(valid.length>available) notify(currentLanguage()==="zh"?"每条消息最多添加 5 个附件。":"Add up to 5 attachments per message.");
    const entries=valid.slice(0,available).map(file=>({...scope,key:uid("draft"),filename:file.name,size_bytes:file.size,file}));
    if(!entries.length)return;
    update(drafts=>[...drafts,...entries]);
    async function upload(entry:typeof entries[number]):Promise<void>{
      try {
        await prepare?.();
        if(accountRef.current!==scope.user_id)return;
        const attachment=await api.uploadAttachment(entry.file,{bot_id:scope.bot_id,session_id:scope.session_id,client_upload_id:entry.key,target_node_id:scope.target_node_id});
        if(accountRef.current!==scope.user_id)return;
        const active=current.current.find(d=>d.key===entry.key);
        if(!active||active.removing) {
          try { await api.deleteAttachment(attachment.id); consume([attachment]); update(drafts=>drafts.filter(d=>d.key!==entry.key)); }
          catch (error) {
            if(active)update(drafts=>drafts.map(d=>d.key===entry.key?{...d,file:undefined,attachment,removing:false}:d));
            notify(error instanceof Error?error.message:String(error));
          }
        } else {
          update(drafts=>drafts.filter(d=>d.attachment?.id!==attachment.id).map(d=>d.key===entry.key?{...d,file:undefined,attachment,filename:attachment.filename,size_bytes:attachment.size_bytes}:d));
          uploaded?.(attachment);
        }
      } catch (error) {
        const active=current.current.find(d=>d.key===entry.key);
        update(drafts=>drafts.filter(d=>d.key!==entry.key));
        if(active&&!active.removing)notify(error instanceof Error?error.message:String(error));
      } finally { if(accountRef.current===scope.user_id)refresh(scope); }
    }
    await Promise.all(entries.map(upload));
  }

  function hasOtherFiles(session:string,reserved:Set<string>) {
    return current.current.some(d=>d.session_id===session&&!reserved.has(d.attachment?.id??""));
  }
  return { drafts, hasOtherFiles, forScope: (scope?: DraftScope) => scope ? drafts.filter(d=>matches(d,scope)) : [], add, remove, consume };
}
