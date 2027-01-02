import {useReducer, useRef, useState} from "react";
import {maxLocalFiles, type LocalFileRef, type Session, type ReplyTarget} from "./models";
import {emptySession} from "./sessions";
import type {AttachmentDraft} from "./attachmentDrafts";

export function hasDraftContent(text: string, attachments: readonly AttachmentDraft[], localFiles: readonly LocalFileRef[]) {
  return text.trim().length > 0 || attachments.length > 0 || localFiles.length > 0;
}

export type LocalFileDraft = {
  files: LocalFileRef[];
  beginUpload: () => () => void;
  add: (files: LocalFileRef[]) => boolean | undefined;
  remove: (path: string, nodeId?:string) => void;
  take: () => (ok: boolean) => void;
};
type FileSlot = {id: string; files: LocalFileRef[]; uploads: number};

/** Client-chosen IDs are opaque 128-bit lowercase hex, not UUID strings. */
export function chatID() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), b=>b.toString(16).padStart(2,"0")).join("");
}

export type ChatDraft = {
  accountScope: string;
  botId: string;
  draftSessionId: string;
  session: Session;
  text: string;
  submitting: boolean;
  clientMessageId?: string;
  // The server shell is not a history row. Keep it only as a reservation
  // for uploads (and conventional sends if an upload fails after creation).
  prepared?: Session;
  preparing?: Promise<Session>;
  preparationAttempted?: boolean;
  uploadingFiles?: boolean;
};

export type DraftText = {
  composition?: (active:boolean) => void;
  read: () => string;
  subscribe: (notify: () => void) => () => void;
};

type ReplyDraft = {target:ReplyTarget; attempt?:{key:string; clientMessageId:string; text?:string}};

/** Owned by one App instance. Never serialized or included in Workspace. */
export function useChatDrafts(accountScope: string | undefined) {
  const registry = useRef(new Map<string,ChatDraft>());
  // Replacing this map invalidates pending send callbacks even on re-login as the same user.
  const texts = useRef(new Map<string, string | symbol>());
  const composing = useRef(new Map<string,string[]>());
  const replies = useRef(new Map<string, ReplyDraft>());
  const fileSlots = useRef(new Map<string, FileSlot>());
  const scope = useRef(accountScope);
  if(scope.current!==accountScope) {
    registry.current.clear();
    texts.current = new Map();
    composing.current.clear();
    replies.current.clear();
    fileSlots.current = new Map();
    scope.current=accountScope;
  }
  const [,changed]=useReducer((n:number)=>n+1,0);
  // Only the composer needs the text between presence changes.
  const [edits] = useState(() => new EventTarget());
  function source(id: string, draft?: ChatDraft): DraftText {
    const entries = texts.current;
    return {
      read() {
        const text = draft?.text ?? entries.get(id);
        return typeof text === "string" ? text : "";
      },
      subscribe(notify) {
        edits.addEventListener(id, notify);
        return () => edits.removeEventListener(id, notify);
      },
    };
  }
  function edited(id: string, previous: string | symbol | undefined, next: string) {
    if (typeof previous === "symbol" || Boolean(previous?.trim()) !== Boolean(next.trim())) changed();
    else edits.dispatchEvent(new Event(id));
  }
  // A later delegated send must not take over the member’s existing compose slot.
  function get(botId:string) { return [...registry.current.values()].find(d=>d.botId===botId); }
  function byId(id:string) { return registry.current.get(id); }
  function isCurrent(draft:ChatDraft) { return byId(draft.draftSessionId)===draft && draft.accountScope===scope.current; }
  function update(draft:ChatDraft, patch:Partial<ChatDraft>) {
    if(!isCurrent(draft))return;
    Object.assign(draft,patch);changed();
  }
  function remove(draft:ChatDraft, preserveLocalFiles=false) {
    if(!isCurrent(draft))return;
    registry.current.delete(draft.draftSessionId);
    if(!preserveLocalFiles)fileSlots.current.delete(draft.draftSessionId);
    changed();
  }
  return {
    byId,isCurrent,update,remove,
    hasContent(draft: ChatDraft, attachments: readonly AttachmentDraft[]) {
      // Device uploads produce a local reference only once the transfer finishes.
      return draft.uploadingFiles || hasDraftContent(draft.text, attachments, fileSlots.current.get(draft.draftSessionId)?.files ?? []);
    },
    temporary(draft: ChatDraft) {
      const id = draft.draftSessionId;
      return {
        ...source(id, draft), temporary: true, submitting: draft.submitting,
        setText(text: string) {
          if (!isCurrent(draft)) return;
          const previous = draft.text;
          draft.text = text;
          edited(id, previous, text);
        },
      };
    },
    composer(id:string) {
      const entries=texts.current;
      const setText=(value:string)=>{
        if(entries!==texts.current)return;
        const previous=entries.get(id);
        if(value)entries.set(id,value);else entries.delete(id);
        edited(id,previous,value);
      };
      const restore=(text:string)=>{
        if(entries!==texts.current || !text)return;
        const pending=composing.current.get(id);
        if(pending){pending.push(text);return;}
        const value=entries.get(id);
        setText(typeof value==="string" && value ? text+"\n"+value : text);
      };
      const current=entries.get(id);
      const reply=replies.current.get(id);
      return {
        ...source(id), setText, restore,
        composition(active:boolean) {
          if(entries!==texts.current)return;
          const pending=composing.current.get(id);
          if(active){if(!pending)composing.current.set(id,[]);return;}
          composing.current.delete(id);
          pending?.forEach(restore);
        },
        reply:reply?.target,
        setReply(target?:ReplyTarget) {
          if(entries!==texts.current)return;
          if(target && target.id===reply?.target.id && target.kind===reply.target.kind && target.version===reply.target.version)return;
          if(target)replies.current.set(id,{target});else replies.current.delete(id);
          changed();
        },
        replyKey(key:string) {
          if(!reply)return;
          if(reply.attempt?.key!==key)reply.attempt={key,clientMessageId:chatID(),text:typeof current==="string"?current:undefined};
          return reply.attempt.clientMessageId;
        },
        takeText(retryKey?:string) {
          const original=entries.get(id);
          if(retryKey && (reply?.attempt?.clientMessageId!==retryKey || reply.attempt.text!==original))return;
          replies.current.delete(id);
          // This marker belongs only to this submission; editing (including deleting
          // all newly typed text) removes it, so a late failure cannot undo edits.
          const marker=Symbol();
          entries.set(id,marker);changed();
          return (ok:boolean)=>{
            if(entries!==texts.current||entries.get(id)!==marker)return false;
            const restore=!ok && !replies.current.has(id);
            if(restore){
              if(reply)replies.current.set(id,reply);
              if(typeof original==="string")entries.set(id,original);else entries.delete(id);
            }else entries.delete(id);
            changed();
            return restore;
          };
        },
      };
    },
    localFiles(id:string):LocalFileDraft {
      let current=fileSlots.current.get(id);
      if(!current)fileSlots.current.set(id,current={id,files:[],uploads:0});
      const slot=current;
      const valid=()=>fileSlots.current.get(slot.id)===slot;
      const add=(files:LocalFileRef[], restore=false)=>{
        if(!valid())return undefined;
        if(!files.length)return false;
        const unique = new Map((restore?[...files,...slot.files]:[...slot.files,...files]).map(file=>[JSON.stringify([file.node_id,file.path]),file]));
        slot.files=[...unique.values()].slice(0,maxLocalFiles);changed();
        return unique.size>maxLocalFiles;
      };
      return {
        files:slot.files, add,
        beginUpload() {
          slot.uploads++;
          changed();
          return () => { if (valid()) { slot.uploads--; changed(); } };
        },
        remove(path,nodeId) {if(valid()){slot.files=slot.files.filter(f=>f.path!==path||f.node_id!==nodeId);changed();}},
        take() {
          if(!valid()||!slot.files.length)return ()=>{};
          const original=slot.files;
          slot.files=[];changed();
          return ok=>{if(!ok)add(original,true);};
        },
      };
    },
    reconcile(sessions:Session[]) {
      const ids=new Set(sessions.map(s=>s.session_id));
      for(const [id,{attempt,target}] of replies.current){
        if(!ids.has(id)){replies.current.delete(id);continue;}
        if(attempt && sessions.find(s=>s.session_id===id)?.messages.some(m=>m.role==="user" &&
          m.client_message_id===attempt.clientMessageId && m.quote?.message_id===target.id)){
          replies.current.delete(id);
          if(texts.current.get(id)===attempt.text)texts.current.delete(id);
          changed();
        }
      }
      for(const id of texts.current.keys())if(!ids.has(id))texts.current.delete(id);
      for(const id of fileSlots.current.keys())if(!ids.has(id)&&!registry.current.has(id))fileSlots.current.delete(id);
    },
    values:()=>[...registry.current.values()],
    open(botId:string, fresh=false) {
      if(!scope.current)return undefined;
      const existing=get(botId);
      // Ordinary compose reuses the member's draft. Delegated creation must
      // start a separate conversation without overwriting any unsent text.
      if(existing&&!fresh)return existing;
      const draftSessionId=chatID();
      const draft:ChatDraft={accountScope:scope.current,botId,draftSessionId,
        session:emptySession(draftSessionId,botId),text:"",submitting:false};
      registry.current.set(draftSessionId,draft);changed();return draft;
    },
    clearBot(botId:string) {for(const draft of registry.current.values())if(draft.botId===botId)remove(draft);},
    clear() {texts.current=new Map();composing.current.clear();replies.current.clear();fileSlots.current=new Map();registry.current.clear();changed();},
  };
}
