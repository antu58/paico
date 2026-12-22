import {createContext} from "react";
import {cloudErrorCode, cloudErrorStatus, type CloudAccount, type CloudAgentsApi, type CloudCatalog, type CloudModel} from "./cloudAgents";

type DirectorySource=CloudAccount&{purpose?:"chat"|"exec"};
export const directoryKey = (a:DirectorySource)=>JSON.stringify([a.purpose,a.id,a.provider,a.revision]);
export type Snapshot = {rows:CloudModel[];at:number;dirty?:boolean};
export const fresh = (s?:{at:number;dirty?:boolean})=>!!s && !s.dirty && performance.now()-s.at<60_000;

type Summary = {catalog:CloudCatalog;at:number;dirty?:boolean};

// One instance per gateway client, owner and auth epoch.
export class CloudDirectory {
  private summaries=new Map<string,Summary>();
  private reads=new Map<string,{promise:Promise<Summary>;abort:AbortController}>();
  private entries=new Map<string,Snapshot>();
  private requests=new Map<string,{promise:Promise<Snapshot>;abort:AbortController}>();
  private listing?:{revision:number;promise:Promise<CloudCatalog>;abort:AbortController};

  summary(bot="") {
    const value=this.summaries.get(bot);
    return value&&performance.now()-value.at<300_000?value:undefined;
  }
  expire(bot?:string) {
    for(const [key,value] of this.summaries)if(bot===undefined||bot===key)value.dirty=true;
    for(const [key,read] of this.reads)if(bot===undefined||bot===key){
      read.abort.abort();
      this.reads.delete(key);
    }
    if(bot===undefined){
      // Revalidate the summary first. A personal change can leave the catalog revision intact.
      for(const task of this.requests.values())task.abort.abort();
      this.requests.clear();
    }
  }
  effective(client:CloudAgentsApi,bot="") {
    const pending=this.reads.get(bot);
    if(pending)return pending.promise;
    const cached=this.summary(bot);
    if(cached&&fresh(cached))return Promise.resolve(cached);
    if(cached)cached.dirty=true;
    const abort=new AbortController();
    const promise=client.listCloudAgents(abort.signal,bot||undefined).then(catalog=>{
      abort.signal.throwIfAborted();
      const target=bot?catalog.effective_bot_chat:catalog.effective_exec;
      if(!catalog.catalog_revision||!target?.thinking||!["ready","invalid","unconfigured"].includes(target.status)||!Array.isArray(catalog.accounts))throw Error("Missing model summary");
      const value={catalog,at:performance.now()};
      for(const [key,old] of this.summaries){
        if(!this.summary(key))this.summaries.delete(key);
        else if(old.catalog.catalog_revision!==catalog.catalog_revision)old.dirty=true;
      }
      this.summaries.set(bot,value);
      return value;
    }).catch(error=>{
      if(!abort.signal.aborted)this.invalidate(error);
      throw error;
    }).finally(()=>{if(!abort.signal.aborted)this.reads.delete(bot);});
    this.reads.set(bot,{promise,abort});
    return promise;
  }
  invalidate(error:unknown,key?:string) {
    if(cloudErrorStatus(error)===401)this.reset();
    else if(key&&["CLI_AUTH_REQUIRED","CLOUD_ACCOUNT_NOT_FOUND","INVALID_CLOUD_SELECTION","CLOUD_DIRECTORY_DENIED","CLOUD_ACCOUNT_CHANGED"].includes(cloudErrorCode(error)??"")){
      this.entries.delete(key);
      this.requests.get(key)?.abort.abort();
      this.requests.delete(key);
    }
  }
  resetListing() {
    this.listing?.abort.abort();
    this.listing=undefined;
  }
  reset() {
    this.resetListing();
    this.expire();
    this.summaries.clear();
    this.entries.clear();
  }
  catalog(client:CloudAgentsApi,revision:number) {
    if(this.listing?.revision===revision)return this.listing.promise;
    this.listing?.abort.abort();
    const abort=new AbortController();
    const promise=client.listCloudAgents(abort.signal).then(data=>{
      abort.signal.throwIfAborted();
      const keys=new Set(data.accounts.filter(a=>a.status==="ready").map(directoryKey));
      for(const key of this.entries.keys())if(!keys.has(key))this.entries.delete(key);
      for(const [key,task] of this.requests)if(!keys.has(key)){
        task.abort.abort();
        this.requests.delete(key);
      }
      return data;
    }).catch(error=>{
      if(!abort.signal.aborted)this.invalidate(error);
      throw error;
    }).finally(()=>{if(this.listing?.abort===abort)this.listing=undefined;});
    this.listing={revision,promise,abort};
    return promise;
  }
  snapshot(key:string) {
    const entry=this.entries.get(key);
    return entry && performance.now()-entry.at<300_000 ? entry : undefined;
  }
  models(client:CloudAgentsApi,account:DirectorySource,force=false) {
    const key=directoryKey(account),pending=this.requests.get(key);
    if(pending)return pending.promise;
    const cached=this.snapshot(key);
    if(cached && fresh(cached) && !force)return Promise.resolve(cached);
    if(cached)cached.dirty=true;
    const abort=new AbortController();
    const promise=client.cloudModels(account.id,abort.signal,force).then(result=>{
      abort.signal.throwIfAborted();
      if(result.id!==account.id||!Array.isArray(result.models))throw new Error("Invalid model directory");
      const snapshot={rows:result.models,at:performance.now()};
      for(const id of this.entries.keys())if(!this.snapshot(id))this.entries.delete(id);
      if(snapshot.rows.length)this.entries.set(key,snapshot);
      else this.entries.delete(key);
      return snapshot;
    }).catch(error=>{
      if(!abort.signal.aborted)this.invalidate(error,key);
      throw error;
    }).finally(()=>{if(!abort.signal.aborted)this.requests.delete(key);});
    this.requests.set(key,{promise,abort});
    return promise;
  }
}

export const DirectoryContext=createContext<CloudDirectory|null>(null);
