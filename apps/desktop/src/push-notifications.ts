export type PushNotice = { title:string; body:string; deepLink:string };
export function validatePushNotice(payload: unknown):PushNotice {
  if (!payload || typeof payload !== "object") throw Error("Invalid push notice");
  const {title,body,deepLink}=payload as Record<string,unknown>;
  if (typeof title!=="string" || title.length>100 || typeof body!=="string" || body.length>500 ||
    typeof deepLink!=="string" || !/^skiff:\/\/(?:home|bot\/[A-Za-z0-9_-]+\/session\/[A-Za-z0-9_-]+)$/.test(deepLink))
    throw Error("Invalid push notice");
  return {title,body,deepLink};
}
export interface NativePushNotice {
  on(event:"click"|"close"|"failed",listener:()=>void):unknown;
  show():void;
  close():void;
}
/** Keep native objects alive for OS click delivery and discard them on logout. */
export class NativePushNotices {
  private readonly active=new Set<NativePushNotice>();
  constructor(private readonly create:(notice:PushNotice)=>NativePushNotice|undefined,
              private readonly navigate:(deepLink:string)=>void) {}
  notify(input:unknown) {
    const payload=validatePushNotice(input), native=this.create(payload);
    if(!native)return;
    this.active.add(native);
    native.on("click",()=>{if(this.active.delete(native))this.navigate(payload.deepLink);});
    native.on("close",()=>this.active.delete(native));
    native.on("failed",()=>this.active.delete(native));
    native.show();
  }
  clear() {
    const notices=[...this.active];this.active.clear();notices.forEach(native=>native.close());
  }
}
