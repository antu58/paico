// Untrusted data crosses the boundary as bounded JSON text, never a DOM dump.
const bytes = (s: string) => new TextEncoder().encode(s).length;
const revision = (n: number) => Number.isSafeInteger(n) && n >= 0;
const lifetime = 600_000;
export function canvasJSON(raw: string) {
  if (typeof raw !== "string" || raw.length > 4096 || bytes(raw) > 4096) throw Error("TOO_LARGE");
  let nodes = 0, keys = 0;
  function validate(value: unknown, depth: number): boolean {
    if (++nodes > 128) return false;
    if (value === null || typeof value === "boolean") return true;
    if (typeof value === "string") return !value.includes("\0") && bytes(value) <= 512;
    if (typeof value === "number") return Math.abs(value) <= Number.MAX_SAFE_INTEGER;
    if (typeof value !== "object" || depth > 6) return false;
    if (Array.isArray(value)) return value.every(item => validate(item, depth+1));
    keys += Object.keys(value).length;
    return Object.entries(value).every(([key,item]) =>
      /^[A-Za-z][A-Za-z0-9_]{0,39}$/.test(key) &&
      !/^(constructor|prototype|password|passcode|secret|token|credential)$/i.test(key) && validate(item, depth+1));
  }
  const state = JSON.parse(raw);
  if (!state || typeof state !== "object" || Array.isArray(state) || !validate(state,1)) throw Error("INVALID_STATE");
  // JSON.parse collapses duplicate keys. Count complete JSON string tokens used as keys.
  for (const token of raw.matchAll(/"(?:[^"\\]|\\.)*"(\s*:)?/g)) if (token[1]) keys--;
  if (keys) throw Error("INVALID_STATE");
  const json = JSON.stringify(state, (_, v) => v && typeof v === "object" && !Array.isArray(v)
    ? Object.fromEntries(Object.keys(v).sort().map(k => [k,v[k]])) : v);
  if (bytes(json) > 4096) throw Error("TOO_LARGE");
  return json;
}

export type Work = {message_id:string; version:number};
export type Snapshot = Work & {base_rev:number; edit_id:string; state:unknown};
export type Saved = Work & {state_rev:number; edit_id:string; state:string; delivered_rev?:number; saved_at?:number; expires_at?:number};
type Ack = Omit<Saved,"state">;
type Edit = {json:string; id:string; at:number; reserved?:string};
type Entry = {
  work:Work; rev:number; json:string; dirty?:Edit; conflict?:boolean;
  timer?:ReturnType<typeof setTimeout>; saving?:Promise<void>; flush?:()=>Promise<void>;
  pending?:()=>boolean; restore?:(json:string)=>void;
  expires?:number; delivered?:number; finished?:boolean;
  savedId?:string; held?:Map<string,Edit>;
  writing?:Edit; request?:AbortController;
};
export type FrozenCanvas = {
  payload:(owner:string,session:string,key:string)=>Snapshot[];
  accept:(key:string,ack:unknown)=>boolean;
  release:()=>void;
};
const same = (a:Work,b:Work) => a.message_id === b.message_id && a.version === b.version;
const snapshot = (e:Entry):Snapshot => ({...e.work,base_rev:e.rev,edit_id:e.dirty!.id,state:JSON.parse(e.dirty!.json)});
const matches = (s:Snapshot,a:Ack) => a && same(s,a) && s.edit_id === a.edit_id &&
  revision(a.state_rev) && a.state_rev >= s.base_rev && a.state_rev <= s.base_rev+1;

// One instance per authenticated account/session. Only the trusted host owns this object.
export class CanvasState {
  private entries = new Map<string,Entry>();
  private closed = false;
  private opening = new Set<Promise<void>>();
  waitForGrant(grant:Promise<void>,signal:AbortSignal) {
    if(signal.aborted || this.closed)return;
    this.opening.add(grant);
    const done=()=>{this.opening.delete(grant);signal.removeEventListener("abort",done);};
    signal.addEventListener("abort",done,{once:true});
    void grant.then(done,done);
  }
  constructor(readonly owner:string, readonly session:string,
    private current:()=>boolean,
    private put:(snapshot:Snapshot,signal:AbortSignal)=>Promise<Ack>,
    private issue:(reason:"conflict"|"offline"|"expired",id?:string)=>void,
    private latest:(work:Work)=>boolean=()=>true) {}

  active(owner:string,session:string) {
    return !!owner && !!session && !this.closed && owner===this.owner && session===this.session && this.current();
  }
  private live(e:Entry) {
    return this.active(this.owner,this.session) && this.entries.get(e.work.message_id) === e && this.latest(e.work) && (!e.expires || Date.now()<e.expires);
  }
  revoke(id:string) {
    const e=this.entries.get(id);
    clearTimeout(e?.timer);
    e?.request?.abort();
    this.entries.delete(id);
  }
  close() {
    this.closed=true;
    this.opening.clear();
    for (const id of this.entries.keys()) this.revoke(id);
  }
  open(work:Work, saved:Saved, flush:()=>Promise<void>, restore:(json:string)=>void, pending?:()=>boolean) {
    if (!this.active(this.owner,this.session) || !same(saved,work) || !revision(saved.state_rev) ||
        !work.message_id || !revision(work.version) || !work.version) throw Error("INVALID_SCOPE");
    const json=canvasJSON(saved.state);
    const prior=this.entries.get(work.message_id);
    if (prior && prior.work.version > work.version) throw Error("STALE_VERSION");
    if (prior && prior.work.version !== work.version) this.revoke(work.message_id);
    const entry:Entry=this.entries.get(work.message_id) ?? {
      work:{message_id:work.message_id,version:work.version},rev:saved.state_rev,json,savedId:saved.edit_id
    };
    this.entries.set(work.message_id,entry);
    entry.expires=saved.expires_at;
    entry.flush=flush; entry.pending=pending; entry.finished=false;
    entry.restore=undefined;
    this.receive(saved);
    entry.restore=restore;
    restore(entry.dirty?.json ?? entry.json);
    return {
      edit:(raw:string)=>{
        if (!this.live(entry) || entry.flush!==flush || entry.conflict) return;
        const next=canvasJSON(raw);
        if (next===(entry.dirty?.json ?? entry.json)) return;
        clearTimeout(entry.timer);
        if(next===entry.json && !entry.writing && !entry.held?.size && (entry.delivered??0)===entry.rev) {
          delete entry.dirty;
          return;
        }
        entry.dirty={json:next,id:crypto.randomUUID(),at:Date.now()};
        entry.timer=setTimeout(()=>void this.save(entry),300);
      },
      detach:(finished=false)=>{
        if(entry.flush===flush) {
          // Explicit close keeps only a drained, undelivered edit, never a live renderer.
          entry.finished=finished && !!entry.dirty && !entry.dirty.reserved;
          clearTimeout(entry.timer);
          entry.flush=undefined; entry.pending=undefined; entry.restore=undefined;
          entry.request?.abort();
        }
      }
    };
  }
  // Called after an authenticated invalidation read, never directly from author messages.
  receive(saved:Saved) {
    const e=this.entries.get(saved.message_id);
    if (!e || !this.live(e) || !same(e.work,saved) || !revision(saved.state_rev) || saved.state_rev<e.rev) return;
    const json=canvasJSON(saved.state), rev=saved.state_rev;
    if (saved.expires_at) e.expires=saved.expires_at;
    const delivered=Math.max(e.delivered??0,saved.delivered_rev??0);
    if(delivered>rev || (rev===e.rev && (json!==e.json || e.savedId!==saved.edit_id))) return;
    e.delivered=delivered;
    if(rev===e.rev) {
      if (e.dirty?.id===saved.edit_id && delivered===rev && !e.dirty.reserved) delete e.dirty;
      if (!e.dirty && saved.saved_at && delivered<rev && Date.now()-saved.saved_at<=lifetime)
        e.dirty={id:saved.edit_id,json,at:saved.saved_at};
      return;
    }
    if (saved.edit_id && e.savedId===saved.edit_id) return;
    const echo=e.writing?.id===saved.edit_id ? e.writing :
      e.dirty?.id===saved.edit_id ? e.dirty : e.held?.get(saved.edit_id);
    if (e.dirty && e.dirty.id===e.savedId && !e.dirty.reserved) delete e.dirty;
    if (e.dirty && (!echo || echo.json!==json || rev!==e.rev+1)) {
      e.conflict=true;
      clearTimeout(e.timer);
      this.issue("conflict",e.work.message_id);
      return;
    }
    e.json=json;
    e.rev=saved.state_rev;
    e.savedId=saved.edit_id;
    if (!e.dirty) {
      e.restore?.(json);
      if (saved.saved_at && delivered<rev && Date.now()-saved.saved_at<=lifetime)
        e.dirty={id:saved.edit_id,json,at:saved.saved_at};
    }
  }
  private async save(e:Entry):Promise<void> {
    while (e.saving) await e.saving;
    if (!this.live(e) || !e.flush || !e.dirty || e.conflict || e.dirty.reserved || e.dirty.id===e.savedId) return;
    const s=snapshot(e), json=e.dirty.json;
    e.writing=e.dirty;
    const request=e.request=new AbortController();
    e.saving=Promise.resolve().then(()=>{
      if (!this.live(e)) throw Error("ACCESS_REVOKED");
      if (e.conflict) throw Error("CONFLICT");
      return this.put(s,request.signal);
    }).then(ack=>{
      if (!this.live(e)) return;
      if (!matches(s,ack) || ack.state_rev!==s.base_rev+1) throw Error("CONFLICT");
      if (ack.state_rev<=e.rev) return;
      e.rev=ack.state_rev;
      e.savedId=ack.edit_id;
      e.json=json; // A saved edit still hasn't been included in a conversation.
    }).catch(error=>{
      if (!this.live(e) || request.signal.aborted) return;
      if (["ACCESS_REVOKED","NOT_FOUND"].includes(error?.message)) return this.revoke(s.message_id);
      if (e.rev>s.base_rev) return;
      if (error?.message==="CONFLICT") e.conflict=true;
      this.issue(e.conflict?"conflict":"offline",e.work.message_id);
    }).finally(()=>{ e.saving=undefined; e.writing=undefined; e.request=undefined; });
    await e.saving;
  }
  async freeze(key:string):Promise<FrozenCanvas|undefined> {
    if (!key || !this.active(this.owner,this.session)) throw Error("INVALID_SCOPE");
    let timer:ReturnType<typeof setTimeout>|undefined;
    const timeout=()=>new Promise<never>((_,reject)=>{
      timer=setTimeout(()=>reject(Error("INTERRUPTED")),1500);
    });
    let entries:Entry[];
    try {
      const deadline=this.opening.size ? timeout() : undefined;
      if (deadline) await Promise.race([Promise.all(this.opening),deadline]);
      // Only the trusted host knows about coalesced inputs not yet reported to edit().
      entries=[...this.entries.values()].filter(e=>(e.flush || e.finished) && this.live(e));
      const waits:Promise<void>[]=[];
      for (const e of entries) {
        if (e.flush && e.pending?.()!==false) waits.push(e.flush().then(()=>e.saving));
        else if (e.saving) waits.push(e.saving);
      }
      if (waits.length) await Promise.race([Promise.all(waits),deadline??timeout()]);
    } finally { clearTimeout(timer); }
    if (!this.active(this.owner,this.session)) throw Error("ACCESS_REVOKED");
    if (entries.some(e=>!this.live(e) && e.dirty)) throw Error("ACCESS_REVOKED");
    const chosen=entries.filter(e=>e.dirty && !e.dirty.reserved && Date.now()-e.dirty.at<=lifetime)
      .sort((a,b)=>b.dirty!.at-a.dirty!.at).slice(0,3);
    if (!chosen.length) return;
    const fresh=(e:Entry,at:number)=>this.live(e) && !!(e.flush || e.finished) && !e.conflict && Date.now()>=at && Date.now()-at<=lifetime;
    const edits=chosen.map(e=>e.dirty!);
    if (chosen.some((e,i)=>!fresh(e,edits[i].at))) {
      this.issue(chosen.some(e=>e.conflict)?"conflict":"expired");
      throw Error("STALE_STATE");
    }
    const frozen=chosen.map(snapshot);
    const expected=chosen.map((e,i)=>e.rev+Number(e.savedId!==edits[i].id));
    chosen.forEach((e,i)=>{
      clearTimeout(e.timer);
      edits[i].reserved=key;
      (e.held??=new Map()).set(edits[i].id,edits[i]);
    });
    const release=()=>edits.forEach((edit,i)=>{
      if(edit.reserved===key) {
        delete edit.reserved;
        chosen[i].held?.delete(edit.id);
      }
    });
    return {
      payload:(owner,session,k)=>{
        if (k!==key || !this.active(owner,session) ||
            chosen.some((e,i)=>!fresh(e,edits[i].at) || edits[i].reserved!==k)) throw Error("STALE_STATE");
        return structuredClone(frozen);
      },
      accept:(k,ack)=>{
        if (k!==key || !Array.isArray(ack) || ack.length!==chosen.length ||
            !chosen.every((e,i)=>this.live(e) && edits[i].reserved===k && ack.some(a=>matches(frozen[i],a) && a.state_rev===expected[i]))) return false;
        chosen.forEach((e,i)=>{
          const a=ack.find(a=>matches(frozen[i],a));
          if (e.rev<a.state_rev) { e.rev=a.state_rev; e.json=edits[i].json; e.savedId=a.edit_id; }
          e.delivered=Math.max(e.delivered??0,a.state_rev);
          if (e.dirty===edits[i]) delete e.dirty;
        });
        release();
        return true;
      },release
    };
  }
}
