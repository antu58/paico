import {createContext} from "react";
import {cloudErrorCode, cloudErrorStatus, type CloudAccount, type CloudAgentsApi, type CloudCatalog, type CloudModel} from "./cloudAgents";

export const directoryKey = (a:CloudAccount)=>JSON.stringify([a.id,a.provider,a.revision]);
export type Snapshot = {rows:CloudModel[];at:number};
export const fresh = (s?:Snapshot)=>!!s && performance.now()-s.at<60_000;

// One instance per gateway client, owner, auth epoch and management mode.
export class CloudDirectory {
  private entries=new Map<string,Snapshot>();
  private requests=new Map<string,{promise:Promise<Snapshot>;abort:AbortController}>();
  private listing?:{revision:number;promise:Promise<CloudCatalog>;abort:AbortController};

  invalidate(error:unknown,key?:string) {
    if(cloudErrorStatus(error)===401||cloudErrorCode(error)==="CLOUD_MODE_PLATFORM_MANAGED")this.reset();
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
    for(const task of this.requests.values())task.abort.abort();
    this.requests.clear();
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
  models(client:CloudAgentsApi,account:CloudAccount,force=false) {
    const key=directoryKey(account),pending=this.requests.get(key);
    if(pending)return pending.promise;
    const cached=this.snapshot(key);
    if(cached && fresh(cached) && !force)return Promise.resolve(cached);
    const abort=new AbortController();
    const promise=client.cloudModels(account.id,abort.signal,force).then(result=>{
      abort.signal.throwIfAborted();
      if(result.id!==account.id||!Array.isArray(result.models))throw new Error("Invalid model directory");
      const snapshot={rows:result.models,at:performance.now()};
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
