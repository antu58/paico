import {authGeneration,authIdentity,authorizedFetch,bindSeatGate,getAuth,signOut} from "./auth";
import {SSEFrames} from "./notifications";

export type Seat = {
  status:"pending"|"active"|"evicted"|"cancelled";
  attempt_id:string;
  activation_id?:string;
  reason?:string;
  limit:2|4|20;
  used:number;
  devices:{
    seat_id:string; name:string; kind:"phone"|"tablet"|"desktop"|"web";
    seat_state:"active"|"draining"; connected:boolean; busy:boolean;
    last_used_at:string; recommended:boolean;
  }[];
  waiting?:{seat_id:string;name:string;reservation_id:string};
};
export type SeatView = {seat:Seat; busy:"swap"|"cancel"|"retry"|null; error:boolean};
type Listeners = {
  changed:(view?:SeatView)=>void;
  restrict:()=>void;
  verify:()=>void;
  activate:()=>void;
  evicted:(afterDrain:boolean)=>void;
};
// Share only the local login and pending attempt, never a bearer or device list.
const cancellationKey="skiff.seats.cancelling";
function cancellation(){
  try{
    const value=JSON.parse(localStorage.getItem(cancellationKey)||"null");
    if(value?.login&&value.login===getAuth()?.loginId&&id(value.attempt))return value;
  }catch{/* Storage may be unavailable. */}
}
const id=(value:unknown):value is string=>typeof value==="string"&&!!value.trim();
function snapshot(value:Partial<Seat>):value is Seat {
  return id(value.attempt_id)&&[2,4,20].includes(value.limit!)&&Array.isArray(value.devices)&&
    value.devices.every(d=>id(d?.seat_id)&&id(d.name)&&["phone","tablet","desktop","web"].includes(d.kind)&&
      ["active","draining"].includes(d.seat_state)&&typeof d.recommended==="boolean"&&typeof d.busy==="boolean"&&typeof d.connected==="boolean")&&
    new Set(value.devices.map(d=>d.seat_id)).size===value.devices.length&&value.devices.filter(d=>d.recommended).length<=3&&
    (!value.waiting||id(value.waiting.seat_id)&&id(value.waiting.name)&&id(value.waiting.reservation_id));
}

// One lifetime per login. A bearer rotation within it is not a new login.
export class SeatSession {
  private readonly root:string;
  private listeners?:Listeners;
  private identity="";
  private epoch=-1;
  private lifetime=new AbortController();
  private revoking?:AbortController;
  private watching=false;
  private retry?:ReturnType<typeof setTimeout>;
  private attempt?:string;
  private activation?:string;
  private resuming=false;
  private checking=false;
  view?:SeatView;

  constructor(base:string){this.root=base.replace(/\/$/,"")+"/api/v1/seats";}
  private current(signal:AbortSignal){
    return !signal.aborted&&this.epoch===authGeneration()&&this.identity===authIdentity();
  }
  get blocked(){return this.checking||!!this.view;}
  get subscriptionSignal(){
    const signal=this.lifetime.signal;
    return this.view&&!this.view.busy&&!this.view.seat.waiting&&this.view.seat.limit!==20&&this.current(signal)?signal:undefined;
  }
  private show(view?:SeatView){
    this.view=view;
    this.listeners?.changed(view);
  }
  reset(){
    this.revoking?.abort();
    this.revoking=undefined;
    this.lifetime.abort();
    clearTimeout(this.retry);
    this.lifetime=new AbortController();
    this.resuming=this.watching=this.checking=false;
    this.attempt=this.activation=undefined;
    this.epoch=authGeneration();
    this.identity=authIdentity();
    this.show();
  }
  listen(listeners:Listeners){
    this.listeners=listeners;
    const unbind=bindSeatGate(this);
    const foreground=()=>{if(!document.hidden&&this.watching)void this.refresh();};
    const cancelled=(event:StorageEvent)=>{
      if(event.key!==cancellationKey||!this.view)return;
      const other=cancellation();
      if(other&&other.attempt===this.attempt)this.freeze(other.failed);
    };
    window.addEventListener("storage",cancelled);
    window.addEventListener("focus",foreground);
    window.addEventListener("online",foreground);
    document.addEventListener("visibilitychange",foreground);
    return ()=>{
      this.listeners=undefined;
      this.reset();
      unbind();
      window.removeEventListener("storage",cancelled);
      window.removeEventListener("focus",foreground);
      window.removeEventListener("online",foreground);
      document.removeEventListener("visibilitychange",foreground);
    };
  }
  verify=()=>{
    if(this.blocked)return;
    this.reset();
    this.checking=true;
    this.listeners?.verify();
  };
  // Only the first workspace load after a committed activation can reuse /me.
  takeActivation(){
    if(!this.resuming||!this.current(this.lifetime.signal))return false;
    this.resuming=false;
    return true;
  }
  async admit(seat?:Partial<Seat>){
    if(this.epoch!==authGeneration()||this.identity!==authIdentity())this.reset();
    if(this.view)return false;
    this.checking=true;
    if(seat===undefined||seat?.status==="active"){
      if(cancellation()){
        this.watching=!!seat;
        await this.logout();
        return false;
      }
      this.checking=false;
      if(seat)this.watch();
      return true;
    }
    if(seat?.status==="pending"){
      if(id(seat.attempt_id))this.attempt=seat.attempt_id;
      const signal=this.lifetime.signal;
      const value=snapshot(seat)?seat:await this.read(signal);
      if(!this.current(signal))return false;
      if(!this.apply(value))throw Error("Invalid seat");
      if(!this.current(signal))return false;
      if(this.view&&cancellation()?.attempt===this.attempt)this.freeze(true);
      else this.watch();
      return !this.blocked;
    }
    if(seat?.status==="evicted"||seat?.status==="cancelled"){
      this.apply(seat);
      return false;
    }
    throw Error("Invalid seat");
  }
  private async request(path:string,signal:AbortSignal,body?:object){
    const stream=path==="/stream";
    const response=await authorizedFetch(this.root+path,{
      method:body?"POST":"GET",cache:"no-store",redirect:"error",
      headers:body?{"Content-Type":"application/json"}:{Accept:stream?"text/event-stream":"application/json"},
      body:body?JSON.stringify(body):undefined,
      signal:stream?signal:AbortSignal.any([signal,AbortSignal.timeout(12000)])
    },false);
    if(!this.current(signal))throw new DOMException("Login changed","AbortError");
    if(response.status===401&&path!=="/cancel"&&path!=="/logout"){
      this.lifetime.abort();
      void signOut();
    }
    return response;
  }
  private async read(signal:AbortSignal):Promise<Partial<Seat>>{
    const response=await this.request("",signal);
    if(!response.ok)throw Error("Seat unavailable");
    return response.json();
  }
  private apply(value:Partial<Seat>){
    if(value.status==="evicted"||value.status==="cancelled"){
      if(value.status==="cancelled"&&(!this.blocked||this.attempt&&value.attempt_id!==this.attempt))return false;
      this.lifetime.abort();
      void signOut();
      if(value.status==="evicted")this.listeners?.evicted(value.reason==="evicted_after_drain");
      return true;
    }
    if(value.status==="active"){
      if(!this.attempt&&!this.blocked)return true;
      if(!this.attempt||value.attempt_id!==this.attempt||!id(value.activation_id))return false;
      if(this.activation)return true;
      if(cancellation()){
        if(this.view)this.freeze(false);
        else void this.logout();
        return false;
      }
      this.resuming=!!this.view;
      this.activation=value.activation_id;
      this.checking=false;
      this.show();
      if(this.resuming)this.listeners?.activate();
      return true;
    }
    if(value.status!=="pending"||!snapshot(value)||this.activation||
       this.attempt&&this.attempt!==value.attempt_id)return false;
    if(this.view?.seat.waiting&&!value.waiting)return false;
    if(!this.view)this.listeners?.restrict();
    this.attempt=value.attempt_id;
    this.checking=false;
    this.show({seat:value,busy:value.waiting?null:this.view?.busy??null,error:false});
    return true;
  }
  private watch(){
    if(!this.listeners||this.watching||this.lifetime.signal.aborted)return;
    this.watching=true;
    void this.stream(this.lifetime.signal,500);
  }
  private async stream(signal:AbortSignal,delay:number){
    if(!this.current(signal))return;
    try{
      const response=await this.request("/stream",signal);
      if(!response.ok||!response.body||!response.headers.get("content-type")?.includes("text/event-stream"))throw Error();
      const reader=response.body.getReader(),parser=new SSEFrames(),decoder=new TextDecoder();
      const stop=()=>void reader.cancel().catch(()=>{});
      signal.addEventListener("abort",stop,{once:true});
      try{
        while(this.current(signal)){
          const {done,value}=await reader.read();
          if(done)break;
          parser.push(decoder.decode(value,{stream:true}),(event,data)=>{
            if(event==="seat"&&this.current(signal))this.apply(JSON.parse(data));
          });
        }
      }finally{signal.removeEventListener("abort",stop);stop();}
    }catch{/* The next connection starts with a snapshot. */}
    if(this.current(signal))this.retry=setTimeout(()=>{
      void this.refresh();
      void this.stream(signal,Math.min(delay*2,15000));
    },delay);
  }
  refresh=async()=>{
    const signal=this.lifetime.signal;
    if(!this.current(signal)||!this.watching)return;
    const previous=this.view;
    try{
      const value=await this.read(signal);
      if(this.current(signal)&&(value.status!=="pending"||previous===this.view))this.apply(value);
    }catch{
      if(this.current(signal)&&this.view)this.show({...this.view,error:true});
    }
  };
  swap=async(seat_id:string)=>{
    const signal=this.lifetime.signal;
    if(!this.current(signal)||!this.view||this.view.busy||this.view.seat.waiting||
       !this.view.seat.devices.some(d=>d.seat_id===seat_id&&d.seat_state==="active"))return;
    this.show({...this.view,busy:"swap",error:false});
    try{
      const response=await this.request("/swap",signal,{attempt_id:this.attempt,seat_id});
      if(response.status===409)await this.refresh();
      else {
        if(!response.ok)throw Error();
        const value=await response.json();
        if(this.current(signal)&&!this.apply(value))throw Error();
      }
    }catch{
      if(this.current(signal)&&this.view)this.show({...this.view,error:true});
    }finally{
      if(this.current(signal)&&this.view)this.show({...this.view,busy:null});
    }
  };
  private freeze(failed:boolean){
    if(!this.view)return;
    this.lifetime.abort();
    clearTimeout(this.retry);
    this.watching=false;
    this.show({...this.view,busy:failed?"retry":"cancel",error:failed});
  }
  cancel=async()=>{
    if(!this.view||this.view.busy==="cancel"||this.identity!==authIdentity()||this.epoch!==authGeneration())return;
    this.freeze(false);
    const login=getAuth()?.loginId,attempt=this.attempt;
    const mark=(failed:boolean)=>{
      if(!login)return;
      try{localStorage.setItem(cancellationKey,JSON.stringify({login,attempt,failed}));}catch{/* In-memory cancellation still applies. */}
    };
    mark(false);
    this.revoking=new AbortController();
    const {signal}=this.revoking;
    try{
      const response=await this.request("/cancel",signal,{attempt_id:attempt});
      if(response.status===409){
        const result=await this.request("/logout",signal,{});
        if(result.status!==204&&result.status!==401)throw Error();
      }else if(response.status!==204&&response.status!==401)throw Error();
      if(this.current(signal)){
        if(cancellation()?.attempt===attempt)localStorage.removeItem(cancellationKey);
        await signOut();
      }
    }catch{
      if(this.current(signal)){mark(true);this.freeze(true);}
    }
  };
  async logout(){
    const identity=authIdentity(),epoch=authGeneration();
    this.lifetime.abort();
    if(getAuth()&&this.watching){
      try{await this.request("/logout",new AbortController().signal,{});}catch{/* Always finish local sign-out. */}
    }
    if(identity===authIdentity()&&epoch===authGeneration())await signOut();
  }
}
