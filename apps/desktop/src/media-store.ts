import {createHash, randomUUID} from "node:crypto";
import {lstatSync, mkdirSync, readdirSync, readFileSync, renameSync, rmSync, writeFileSync} from "node:fs";
import {join} from "node:path";
import type {MediaIndex} from "../../web/src/media-store";

const MiB=1024**2;
const hash=(key:string)=>createHash("sha256").update(key).digest("hex");
const filename=(key:string)=>hash(key)+".bin";
const empty=():MediaIndex=>({copies:[],positions:[],time:0});

function validate(index:MediaIndex){
  if(!Array.isArray(index.positions) || !Array.isArray(index.copies) || index.copies.length>256 ||
    !Number.isFinite(index.time) || index.positions.some(([key,m])=>typeof key!=="string" || !Number.isSafeInteger(m.position)))
    throw Error("Invalid media index");
  let total=0;
  for(const {key,type,size,session,grants} of index.copies){
    if(typeof key!=="string" || typeof session!=="string" || grants && !Array.isArray(grants) ||
      !Number.isSafeInteger(size) || size<=0 || (total+=size)>64*MiB ||
      (type==="text/html" ? size>MiB : size>2*MiB || !/^image\/(png|jpe?g|webp|gif|bmp|heic|heif|avif)$/.test(type)))
      throw Error("Invalid media copy");
  }
}

// One active desktop account per session partition. The renderer owns the LRU
// order and sends only metadata plus, on insertion, the newest small body.
export class MediaStore {
  private root:string;
  private id="";
  private request=0;
  private scope="";
  private index=empty();
  constructor(sessionData:string){this.root=join(sessionData,"media-cache");}

  private directory(){
    mkdirSync(this.root,{recursive:true,mode:0o700});
    if(!lstatSync(this.root).isDirectory())throw Error("Invalid media directory");
  }
  private write(name:string,data:string|Uint8Array){
    const tmp=join(this.root,"pending");
    rmSync(tmp,{force:true});
    writeFileSync(tmp,data,{flag:"wx",mode:0o600});
    renameSync(tmp,join(this.root,name));
  }
  private check(id:string){
    if(!this.id || id!==this.id)throw Error("Media access changed");
    this.directory();
  }
  // Recover only our own interrupted writes, never clear Chromium storage.
  private prune(){
    const keep=new Set(this.index.copies.map(c=>filename(c.key)));
    for(const file of readdirSync(this.root)){
      if(file==="pending" || file==="index.json" && !this.id || /^[a-f0-9]{64}\.bin$/.test(file) && !keep.has(file))
        rmSync(join(this.root,file),{force:true});
    }
  }
  forget(){
    this.request++;
    this.id=this.scope="";
    this.index=empty();
    this.directory();
    this.prune();
  }
  open(server:string,owner:string){
    this.directory();
    const scope=hash(JSON.stringify([server,owner]));
    const path=join(this.root,"index.json");
    const info=lstatSync(path,{throwIfNoEntry:false});
    let index=empty();
    if(info?.isFile() && info.nlink===1 && info.size<=4*MiB){
      try {
        const {scope:saved,...data}=JSON.parse(readFileSync(path,"utf8"));
        if(saved===scope){validate(data);index=data;}
      } catch { /* Ignore a corrupt cache, never other application data. */ }
    }
    if(!index.time && !index.copies.length)rmSync(path,{force:true});
    this.scope=scope;
    this.id=randomUUID();
    this.index=index;
    this.prune();
    return {id:this.id,index};
  }
  read(id:string,key:string){
    this.check(id);
    const copy=this.index.copies.find(c=>c.key===key);
    if(!copy)return null;
    const path=join(this.root,filename(key));
    const info=lstatSync(path,{throwIfNoEntry:false});
    return info?.isFile() && info.nlink===1 && info.size===copy.size ? readFileSync(path) : null;
  }
  save(id:string,index:MediaIndex,bytes?:Uint8Array){
    this.check(id);
    validate(index);
    const data=JSON.stringify({...index,scope:this.scope});
    if(Buffer.byteLength(data)>4*MiB)throw Error("Media index too large");
    const last=index.copies.at(-1);
    if(bytes!==undefined && (!last || !(bytes instanceof Uint8Array) || bytes.length!==last.size))
      throw Error("Invalid media body");
    try {
      if(bytes && last)this.write(filename(last.key),bytes);
      if(index.copies.length || index.positions.length)this.write("index.json",data);
      else rmSync(join(this.root,"index.json"),{force:true});
      const keep=new Set(index.copies.map(c=>c.key));
      for(const {key} of this.index.copies){
        if(!keep.has(key))rmSync(join(this.root,filename(key)),{force:true});
      }
      this.index=index;
    } catch {
      // A failed index update must not leave revoked content accessible.
      this.forget();
      throw Error("Could not update media cache");
    }
  }
  install(handle:(channel:string,fn:(...args:any[])=>unknown)=>void,identity:()=>Promise<{server:string;owner:string}>){
    handle("skiff:media-open",async(server:string,owner:string)=>{
      const request=++this.request;
      const current=await identity();
      if(request!==this.request || current.server!==server || current.owner!==owner)throw Error("Media access changed");
      return this.open(server,owner);
    });
    handle("skiff:media-read",this.read.bind(this));
    handle("skiff:media-save",this.save.bind(this));
    handle("skiff:media-forget",()=>this.forget());
  }
}
