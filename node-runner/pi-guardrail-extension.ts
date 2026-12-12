import { lstat, realpath, readdir, open, mkdir, rename, unlink } from "node:fs/promises";
import { realpathSync, constants } from "node:fs";
import { createHash, randomUUID } from "node:crypto";
import { resolve, dirname, basename, relative, isAbsolute, sep, parse } from "node:path";
import { homedir } from "node:os";

const limit=1024*1024;
const same=(a:any,b:any)=>a&&b&&a.dev===b.dev&&a.ino===b.ino&&b.isFile()&&b.nlink===1;
const nofollow=constants.O_NOFOLLOW||0;
export async function readChecked({target,info}:any){
  if(!info||!info.isFile()||info.nlink!==1||info.size>limit)throw new Error("File exceeds text read limit");
  const fh=await open(target,constants.O_RDONLY|nofollow|(constants.O_NONBLOCK||0));
  try{
    const current=await fh.stat();
    if(!same(info,current)||current.size>limit)throw new Error("Permission denied: file identity changed");
    // Read only the verified handle, never reopen by pathname.
    const data=Buffer.alloc(Math.min(limit+1,current.size+1));
    let offset=0;
    while(offset<data.length){
      const {bytesRead}=await fh.read(data,offset,data.length-offset,offset);
      if(!bytesRead)break;offset+=bytesRead;
    }
    if(offset>=data.length)throw new Error("File changed during read or exceeds text limit");
    return data.subarray(0,offset).toString("utf8");
  }finally{await fh.close()}
}


// No general-purpose shell or subprocess tool is registered. A text filter on
// arbitrary shell commands cannot enforce filesystem access control.
export default function(pi:any) {
  const home=homedir(), cwd=process.cwd();
  const state=process.env.SKIFF_NODE_STATE_DIR;
  if(!state||!isAbsolute(state))throw new Error("Missing trusted node state directory");
  const router=resolve(state,"router-bot"), memory=resolve(router,"MEMORY.md"), topics=resolve(router,"memory");
  const fold=(s:string)=>s.normalize("NFC").toLowerCase();
  const inside=(root:string,path:string)=>{
    if(!root)return false;
    const rel=relative(fold(root),fold(path));return rel===""||(!isAbsolute(rel)&&rel!==".."&&!rel.startsWith(".."+sep));
  };
  const eq=(a:string,b:string)=>fold(a)===fold(b);
  const topicDirectory=(path:string)=>path===topics;
  const topicFile=(path:string)=>topicDirectory(dirname(path))&&/^[a-z0-9][a-z0-9_-]{0,47}\.md$/.exec(basename(path))?.[0]===basename(path);
  const memoryCredentials=Object.entries(process.env).filter(([key,value])=>value&&/_(KEY|TOKEN|PASSWORD|SECRET)$/i.test(key)).map(([,value])=>value!);
  const credentialText=/\b(?:bearer|basic)\s+[\w+/=.~-]+|(?:api[ _-]?key|password|passwd|token|private[ _-]?key|secret|密码|密钥|令牌)["']?\s*[:=：]\s*\S|-----BEGIN [^-]*PRIVATE KEY|\bAKIA[A-Z0-9]{16}\b|(?:eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+|(?:sk-|github_pat_|ghp_|gho_|AIza)[A-Za-z0-9_-]{12,})|https?:\/\/[^\s/@]+:[^\s/@]+@/i;
  const readOnly=[resolve(router,"AGENTS.md"),resolve(router,"CLAUDE.md"),...JSON.parse(process.env.SKIFF_WORKER_SKILLS||"[]")];
  const configDirectories=[process.env.PI_CODING_AGENT_DIR,process.env.PI_CODING_AGENT_SESSION_DIR].filter(Boolean) as string[];
  const configuredProtected=[
    resolve(home,".pi"),resolve(home,".ssh"),resolve(home,".aws"),resolve(home,".gnupg"),
    resolve(home,".codex"),resolve(home,".claude"),resolve(home,".config"),
    resolve(home,".docker"),resolve(home,".azure"),resolve(home,".password-store"),
    resolve(home,".kube"),resolve(home,".local/share/keyrings"),resolve(home,"Library/Keychains"),
    resolve(home,"Library/Application Support"),resolve(home,"AppData"),
    "/proc","/dev","/sys","/private/etc","/etc","/System","/usr","/bin","/sbin","/var/db","/private/var/db",
    "/Library/Keychains","/private/var/root","/boot","/lib","/lib64",
  ].filter(Boolean) as string[];
  // Both lexical and canonical forms matter on systems with redirected
  // standard directories (including macOS /var and Windows user profiles).
  const canonicalRoots=(roots:string[])=>roots.flatMap(root=>{
    const absolute=resolve(root);
    try{return [absolute,realpathSync(absolute)]}catch{return [absolute]}
  });
  const protectedRoots=canonicalRoots(configuredProtected),authRoots=canonicalRoots(configDirectories);
  const privateNames=new Set(["runner-config.json","desktop-settings.json",".git",".git-credentials",".env",".netrc","_netrc",".npmrc",".pypirc",".yarnrc",".yarnrc.yml","auth.json","credentials.json","secrets.json","id_rsa","id_ed25519","id_ecdsa",".kube",".aws",".ssh",".gnupg",".azure"]);
  const privateSequences=[".gem/credentials",".cargo/credentials",".cargo/credentials.toml",".docker/config.json",".config/gh",".config/gcloud","library/keychains"];
  function permitted(path:string,write:boolean,directory:boolean){
    if(eq(path,parse(path).root))return !write&&directory;
    if(write&&eq(dirname(path),parse(path).root))return false;
    if(authRoots.some(root=>inside(root,path)))return false;
    const parts=path.split(sep).map(fold);
    if(parts.some(part=>privateNames.has(part)||part.startsWith(".env.")||/\.(pem|key|p12|pfx|jks|kdbx)$/i.test(part)))return false;
    const joined="/"+parts.join("/")+"/";
    if(privateSequences.some(sequence=>joined.includes("/"+sequence+"/")))return false;
    if(inside(state,path)){
      // The state directory itself may live below a protected application
      // data directory. Only these exact runtime-owned exceptions are valid.
      if(path===memory)return !directory;
      if(topicDirectory(path))return !write&&directory;
      if(topicFile(path))return !directory;
      if(!write&&readOnly.includes(path))return !directory;
      if(!write&&directory&&path===router)return true;
      return false;
    }else if(protectedRoots.some(root=>inside(root,path)))return false;
    return true;
  }
  const deny=()=>new Error("Permission denied: protected node files or credentials");
  const stat=(file:string)=>lstat(file).catch(e=>{if(e.code==="ENOENT")return null;throw e});
  async function canonical(file:string):Promise<string>{
    try{return await realpath(file)}catch(e:any){
      if(e.code!=="ENOENT")throw e;
      const parent=dirname(file);if(parent===file)throw e;
      return resolve(await canonical(parent),basename(file));
    }
  }
  async function check(input:string,write=false,directory=false,missing=false){
    if(typeof input!=="string"||!input||input.includes("\0")||(process.platform==="win32"&&input.slice(2).includes(":")))throw deny();
    let expanded=input==="~"?home:input.startsWith("~/")?home+sep+input.slice(2):input;
    const skill=/^\$(SKIFF_TASK_SKILL_[1-9][0-9]*)(?:\/(.+))?$/.exec(input);
    if(skill&&process.env.SKIFF_WRITE_ADMISSION){
      const file=process.env[skill[1]], ref=skill[2];
      if(write||directory||!file||!readOnly.includes(file)||ref?.split("/").some(part=>!part||part==="."||part===".."))throw deny();
      expanded=ref?resolve(dirname(file),ref):file;
      if(!readOnly.includes(expanded))throw deny();
    }
    const path=resolve(cwd,expanded);
    // Reject parent traversal into or out of node state before resolve()
    // can erase the components. Outside state, ordinary relative project
    // paths retain their existing behavior.
    const parts=(process.platform==="win32"?expanded.replaceAll("/",sep):expanded).split(sep);
    for(let i=0;i<parts.length;i++){
      if(parts[i]===".."&&(inside(state,path)||inside(state,resolve(cwd,parts.slice(0,i).join(sep)))))throw deny();
    }
    if(!permitted(path,write,directory))throw deny();
    // Check parent entries even for a not-yet-created topic. A dangling or
    // redirected memory directory must not become a writable exception.
    if(topicDirectory(path)||topicFile(path)){
      for(const root of [router,topics]){
        if(!(await stat(root))?.isDirectory()||!eq(await realpath(root),root))throw deny();
      }
    }
    if((await stat(path))?.isSymbolicLink())throw deny();
    const target=await canonical(path);
    if((inside(state,path)||inside(state,target))&&path!==target)throw deny();
    if(!permitted(target,write,directory))throw deny();
    const info=await stat(target);
    if(!eq(await canonical(target),target))throw deny();
    if(!info&&!missing)throw new Error("File not found");
    if(info&&(directory?!info.isDirectory():!info.isFile()||info.nlink!==1))throw deny();
    return {target,info};
  }
  const str={type:"string"};
  const register=(name:string,description:string,properties:any,required:string[],execute:(p:any)=>Promise<string>)=>pi.registerTool({
    name,label:name,description,parameters:{type:"object",properties,required,additionalProperties:false},
    async execute(_id:string,p:any){return {content:[{type:"text",text:await execute(p)}],details:{}}}
  });
  register("read","Read a permitted regular text file.",{path:str},["path"],async p=>readChecked(await check(p.path)));
  async function pinnedDirectory(path:string){
    const baseline=await lstat(path);
    if(!baseline.isDirectory()||!eq(await realpath(path),path))throw deny();
    // On Linux all child operations can be relative to the opened
    // directory, rather than resolving its name again.
    const fh=process.platform!=="win32"?await open(path,constants.O_RDONLY|constants.O_DIRECTORY|nofollow):null;
    const verify=async()=>{
      const now=await lstat(path),opened=fh?await fh.stat():baseline;
      if(!now.isDirectory()||now.dev!==baseline.dev||now.ino!==baseline.ino||opened.dev!==baseline.dev||opened.ino!==baseline.ino||!eq(await realpath(path),path))throw deny();
    };
    try{await verify();return {anchor:process.platform==="linux"&&fh?"/proc/self/fd/"+fh.fd:path,verify,close:()=>fh?.close()}}
    catch(e){await fh?.close();throw e}
  }
  async function ensureDirectory(path:string):Promise<void>{
    if(await stat(path)){const dir=await pinnedDirectory(path);await dir.close();return}
    const parent=dirname(path);
    if(parent===path)throw deny();
    await ensureDirectory(parent);
    const dir=await pinnedDirectory(parent);
    try{
      await dir.verify();
      await mkdir(resolve(dir.anchor,basename(path)),{mode:0o700}).catch(e=>{if(e.code!=="EEXIST")throw e});
      await dir.verify();
    }finally{await dir.close()}
    const created=await pinnedDirectory(path);await created.close();
  }
  async function save(path:string,content:string,baseline?:any){
    const checked=baseline||await check(path,true,false,true);
    const {target,info}=checked;
    if(typeof content!=="string"||Buffer.byteLength(content)>limit)throw new Error("Text write limit exceeded");
    if((target===memory||topicFile(target))&&(content.includes("\0")||credentialText.test(content)||memoryCredentials.some(secret=>content.includes(secret))))throw new Error("Device memory must not contain credentials");
    if(eq(target,memory)&&Buffer.byteLength(content)>64*1024)throw new Error("Memory exceeds 64 KiB");
    const admission=process.env.SKIFF_WRITE_ADMISSION;
    // The cloud sandbox leaves router-bot itself read-only. The supervisor
    // atomically publishes just MEMORY.md, never a caller-selected path.
    if(admission&&eq(target,memory)){
      const original=await readChecked(checked);
      const now=await stat(target);
      if(!same(info,now)||now.size!==info.size||now.mtimeMs!==info.mtimeMs)throw deny();
      const expected=createHash("sha256").update(original).digest("hex");
      const response=await fetch(admission+"/memory-index",{method:"POST",body:JSON.stringify({expected,content}),signal:AbortSignal.timeout(10000)});
      if(response.status===413)throw new Error("CLOUD_STORAGE_QUOTA_EXCEEDED");
      if(!response.ok)throw new Error("Memory write rejected: storage unavailable or index changed");
      return "Saved "+path;
    }
    if(admission){
      const growth=Math.max(0,Buffer.byteLength(content)-(info?.size||0));
      const response=await fetch(admission,{method:"POST",body:String(growth),signal:AbortSignal.timeout(10000)});
      if(!response.ok)throw new Error("CLOUD_STORAGE_QUOTA_EXCEEDED");
    }
    const parent=dirname(target);
    await ensureDirectory(parent);
    const dir=await pinnedDirectory(parent);
    const dest=resolve(dir.anchor,basename(target));
    const temp=info?resolve(dir.anchor,".skiff-write-"+randomUUID()):dest;
    const verifyTarget=async()=>{
      await dir.verify();
      const now=await stat(dest);
      if(info?!same(info,now)||now.size!==info.size||now.mtimeMs!==info.mtimeMs:now!==null)throw deny();
    };
    let original,existingMode;
    try{
      await verifyTarget();
      if(info){
        original=await open(dest,constants.O_RDONLY|nofollow|(constants.O_NONBLOCK||0));
        const current=await original.stat();
        if(!same(info,current))throw deny();
        existingMode=current.mode&0o777;
      }
      const fh=await open(temp,constants.O_CREAT|constants.O_EXCL|nofollow|constants.O_WRONLY,0o600);
      let published=false,created:any;
      try{
        created=await fh.stat();
        if(!created.isFile()||created.nlink!==1)throw deny();
        await dir.verify();
        if(!same(created,await stat(temp)))throw deny();
        await fh.writeFile(content);
        if(existingMode!==undefined)await fh.chmod(existingMode);
        await fh.sync();
        if(info){
          await verifyTarget();
          if(!same(created,await stat(temp)))throw deny();
          await rename(temp,dest);
        }else{
          await dir.verify();
          if(!same(created,await stat(dest)))throw deny();
        }
        published=true;
      }finally{
        await fh.close();
        if(!published&&same(created,await stat(temp).catch(()=>null))){
          await dir.verify().then(()=>unlink(temp)).catch(()=>{});
        }
      }
    }finally{try{await original?.close()}finally{await dir.close()}}
    return "Saved "+path;
  }
  register("write","Write a permitted text file.",{path:str,content:str},["path","content"],p=>save(p.path,p.content));
  register("edit","Replace exactly one matching text span in a permitted file.",{path:str,oldText:str,newText:str},["path","oldText","newText"],async p=>{
    const checked=await check(p.path,true);
    if(typeof p.oldText!=="string"||!p.oldText||typeof p.newText!=="string")throw new Error("Invalid edit");
    const old=await readChecked(checked);
    if(old.split(p.oldText).length!==2)throw new Error("Expected exactly one matching text span");
    return save(p.path,old.replace(p.oldText,()=>p.newText),checked);
  });
  register("delete_file","Delete a permitted regular file, never a directory.",{path:str},["path"],async p=>{
    const {target,info}=await check(p.path,true);
    if(eq(target,memory))throw deny();
    const dir=await pinnedDirectory(dirname(target));
    try{
      const dest=resolve(dir.anchor,basename(target));
      await dir.verify();if(!same(info,await stat(dest)))throw deny();
      const original=await open(dest,constants.O_RDONLY|nofollow|(constants.O_NONBLOCK||0));
      try{
        if(!same(info,await original.stat()))throw deny();
        await dir.verify();if(!same(info,await stat(dest)))throw deny();
        await unlink(dest);
      }finally{await original.close()}
    }finally{await dir.close()}
    return "Deleted "+p.path;
  });
  async function listChecked(path:string){
    const checked=await check(path,false,true);
    const dir=await pinnedDirectory(checked.target);
    try{
      await dir.verify();
      const now=await lstat(checked.target);
      if(now.dev!==checked.info?.dev||now.ino!==checked.info?.ino)throw deny();
      const entries=await readdir(dir.anchor,{withFileTypes:true});
      await dir.verify();
      return entries;
    }finally{await dir.close()}
  }
  register("list_files","List permitted entries in a directory, without following symlinks.",{path:str},[],async p=>{
    const {target}=await check(p.path||".",false,true);
    const names=[];
    for(const ent of await listChecked(target)){
      const child=resolve(target,ent.name);
      if(ent.isSymbolicLink()||!permitted(child,false,ent.isDirectory())||!ent.isDirectory()&&!ent.isFile())continue;
      if(topicFile(child)){
        const info=await stat(child);
        if(!info?.isFile()||info.nlink!==1)continue;
      }
      names.push(ent.name+(ent.isDirectory()?"/":""));if(names.length>=500)break;
    }
    return names.join("\n")||"(empty)";
  });
  register("search_files","Find a literal text string in permitted files under a directory.",{path:str,query:str},["query"],async p=>{
    if(typeof p.query!=="string"||!p.query)throw new Error("Query required");
    const {target}=await check(p.path||".",false,true);
    const hits:string[]=[];let scanned=0;
    async function walk(dir:string,depth:number){
      if(depth>20||hits.length>=500||scanned>=5000)return;
      for(const ent of await listChecked(dir)){
        if(hits.length>=500||scanned++>=5000)break;
        const path=resolve(dir,ent.name);
        if(ent.isSymbolicLink()||!permitted(path,false,ent.isDirectory()))continue;
        if(ent.isDirectory())await walk(path,depth+1);
        else if(ent.isFile()){
          if(topicFile(path)){
            const info=await stat(path);
            if(!info?.isFile()||info.nlink!==1)continue;
          }
          const checked=await check(path);if(!checked.info||checked.info.size>limit)continue;
          const lines=(await readChecked(checked)).split("\n");
          for(let i=0;i<lines.length&&hits.length<500;i++)if(lines[i].includes(p.query))hits.push(relative(target,path)+":"+(i+1)+": "+lines[i].slice(0,500));
        }
      }
    }
    await walk(target,0);return hits.join("\n")||"(no matches)";
  });
}
