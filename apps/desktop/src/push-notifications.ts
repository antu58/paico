export type PushNotice = { title:string; body:string; deepLink:string; activityId?:string; noticeId?:string };
export function validatePushNotice(payload: unknown):PushNotice {
  if (!payload || typeof payload !== "object") throw Error("Invalid push notice");
  const {title,body,deepLink,activityId,noticeId}=payload as Record<string,unknown>;
  if (typeof title!=="string" || title.length>100 || typeof body!=="string" || body.length>500 ||
    typeof deepLink!=="string" || !/^skiff:\/\/(?:home|bot\/[A-Za-z0-9_-]+\/session\/[A-Za-z0-9_-]+)$/.test(deepLink))
    throw Error("Invalid push notice");
  if(activityId!==undefined&&(typeof activityId!=="string"||!/^[a-z0-9_-]{1,128}$/i.test(activityId)))throw Error("Invalid decision ID");
  if(noticeId!==undefined&&(typeof noticeId!=="string"||!/^[a-f0-9]{32}$/.test(noticeId)))throw Error("Invalid notice ID");
  return {title,body,deepLink,...(noticeId?{noticeId}:{}),...(activityId?{activityId}:{})};
}
export interface NativePushNotice {
  on(event:"click"|"close"|"failed",listener:()=>void):unknown;
  show():void;
  close():void;
}
/** Keep native objects alive for OS click delivery and discard them on logout. */
export class NativePushNotices {
  private readonly seen=new Set<string>();
  private readonly active=new Map<NativePushNotice,string|undefined>();
  constructor(private readonly create:(notice:PushNotice)=>NativePushNotice|undefined,
              private readonly navigate:(deepLink:string)=>void) {}
  notify(input:unknown) {
    const payload=validatePushNotice(input);
    if(payload.noticeId&&this.seen.has(payload.noticeId))return;
    const native=this.create(payload);
    if(!native)return;
    if(payload.noticeId){this.seen.add(payload.noticeId);if(this.seen.size>1024)this.seen.delete(this.seen.values().next().value!);}
    if(payload.activityId)this.clear(payload.activityId);
    this.active.set(native,payload.noticeId??payload.activityId);
    native.on("click",()=>{if(this.active.delete(native))this.navigate(payload.deepLink);});
    native.on("close",()=>this.active.delete(native));
    native.on("failed",()=>this.active.delete(native));
    native.show();
  }
  clear(activityId?:string) {
    for(const [notice,key] of this.active){
      if(activityId!==undefined&&activityId!==key)continue;
      this.active.delete(notice);notice.close();
    }
  }
}
