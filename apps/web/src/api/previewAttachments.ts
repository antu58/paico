import type { Attachment, AttachmentContext, Workspace } from "./models";

export type PreviewDraft = AttachmentContext & { attachment: Attachment };
export type PreviewWorkspace = Workspace & { first_chat_receipts?:Record<string,{account:string;bot:string;client:string;messageId:string}>; task_receipts?:Record<string,string>; task_history?:import("./models").Task[]; attachment_drafts?: PreviewDraft[]; recommended_skill_installs?: Record<string, string>; reset_credits?:Record<string,import("./models").ResetCredit[]>; reset_attempts?:Record<string,import("./models").ResetCreditResult> };

export function previewAttachmentIds(state: PreviewWorkspace): Set<string> {
  return new Set([
    ...(state.attachment_drafts || []).map(d => d.attachment.id),
    ...state.sessions.flatMap(s => s.messages.flatMap(m => (m.attachments || []).filter(a => !a.cleared).map(a => a.id))),
  ]);
}

export function releasePreviewAttachments(state: PreviewWorkspace, context: AttachmentContext): PreviewWorkspace {
  const botSessions=new Set(state.sessions.filter(s=>s.bot_id===context.bot_id).map(s=>s.session_id));
  const matches = (value: AttachmentContext) => (context.session_id && value.session_id === context.session_id) ||
    (context.bot_id && (value.bot_id === context.bot_id || (value.session_id && botSessions.has(value.session_id))));
  const drafts = state.attachment_drafts || [];
  return { ...state, attachment_drafts: drafts.filter(d => !matches(d)) };
}

// Local preview persists bytes in IndexedDB rather than base64 in localStorage;
// an ordinary 20 MiB upload must not exhaust the 5–10 MiB localStorage limit.
// Unit tests inject isolated storage and use the same interface in memory.
const memoryStores = new WeakMap<object, Map<string, Blob>>();
export function previewBlobStore(storage: object, persistent: boolean) {
  if (!persistent || typeof indexedDB === "undefined") {
    let blobs = memoryStores.get(storage);
    if (!blobs) { blobs = new Map(); memoryStores.set(storage, blobs); }
    const memory = blobs;
    return {
      async put(id: string, blob: Blob) { memory.set(id, blob); },
      async get(id: string) { return memory.get(id); },
      async delete(id: string) { memory.delete(id); },
    };
  }
  let database: Promise<IDBDatabase> | undefined;
  const open = () => database ||= new Promise<IDBDatabase>((resolve, reject) => {
    const request = indexedDB.open("skiff.preview.attachments", 1);
    request.onupgradeneeded = () => request.result.createObjectStore("blobs");
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
  async function transaction<T>(mode: IDBTransactionMode, operation: (store: IDBObjectStore) => IDBRequest<T>): Promise<T> {
    const db = await open();
    return new Promise((resolve, reject) => {
      const tx = db.transaction("blobs", mode), request = operation(tx.objectStore("blobs"));
      tx.oncomplete = () => resolve(request.result);
      tx.onabort = tx.onerror = () => reject(tx.error || request.error);
    });
  }
  return {
    async put(id: string, blob: Blob) { await transaction("readwrite", store => store.put(blob, id)); },
    async get(id: string): Promise<Blob | undefined> { return transaction("readonly", store => store.get(id)); },
    async delete(id: string) { await transaction("readwrite", store => store.delete(id)); },
  };
}
