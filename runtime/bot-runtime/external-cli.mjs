import { mkdir, lstat, readdir, realpath, symlink, copyFile, chmod, rm, writeFile, rename } from "node:fs/promises";
import { constants } from "node:fs";
import { dirname, join, relative, isAbsolute, delimiter, basename } from "node:path";
import { fileURLToPath } from "node:url";
import { agentConfiguration, agentEnv, agentLocation, resolveAgent, validModel, thinkingLevels, agyModelArguments, redactor, recordCodexUsage } from "./cloud-agents.mjs";

export const sessionID = /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/;
export const historyPaths = {
  codex:[".codex/sessions",".codex/session_index.jsonl",".codex/history.jsonl"],
  claude:[".claude/projects"],
  gemini:[".gemini/tmp"],
  agy:[".gemini/antigravity-cli/sessions",".gemini/antigravity-cli/chats",".gemini/tmp"],
  copilot:[".copilot/session-state"],
  cursor:[".cursor/chats"],
  kimi:[".kimi/sessions",".kimi/metadata.json"],
  zcode:[".zcode/sessions"]
};
const pathInside=(root,file)=>{const rel=relative(root,file);return rel===""||!isAbsolute(rel)&&rel!==".."&&!rel.startsWith("../")};
const missing = error=>error.code==="ENOENT";

export async function infoAt(root,rel){
  let path=root;
  const parts=rel.split("/");
  for(let i=0;i<parts.length;i++){
    path=join(path,parts[i]);
    const info=await lstat(path).catch(error=>{if(missing(error))return null;throw error});
    if(!info)return null;
    if(info.isSymbolicLink()||i<parts.length-1&&!info.isDirectory())throw new Error("Invalid external runtime file");
    if(i===parts.length-1)return info;
  }
}
// Non-managed installations and the worker's session state are copied,
// not mounted into another tenant. No external symlinks, devices,
// sockets, or inherited hard links become accessible through the copy.
export async function copyTree(source,dest,{checkQuota,checkAbort,links=false,maxBytes=512<<20}){
  const entries=[];
  let total=0;
  async function walk(src,dst){
    checkAbort();
    if(entries.length>=30000)throw new Error("External runtime file limit exceeded");
    const info=await lstat(src);
    if(info.isDirectory()){
      entries.push({src,dst,info});
      for(const name of await readdir(src))await walk(join(src,name),join(dst,name));
    }else if(info.isFile()){
      total+=info.size;
      if(total>maxBytes)throw new Error("External runtime size limit exceeded");
      entries.push({src,dst,info});
    }else if(links&&info.isSymbolicLink()){
      const resolved=await realpath(src);
      if(!pathInside(source,resolved))throw new Error("External installation symlink leaves package");
      // Rewrite to the corresponding target in the isolated copy.
      entries.push({dst,info,link:relative(dirname(dst),join(dest,relative(source,resolved)))});
    }else throw new Error("Invalid external runtime file");
  }
  await walk(source,dest);
  await checkQuota(total);checkAbort();
  await mkdir(dirname(dest),{recursive:true,mode:0o700});
  for(const {src,dst,info,link} of entries){
    checkAbort();
    if(info.isDirectory())await mkdir(dst,{mode:0o700});
    else if(info.isSymbolicLink())await symlink(link,dst);
    else {
      await copyFile(src,dst,constants.COPYFILE_EXCL);
      await chmod(dst,info.mode&0o111?0o700:0o600);
    }
  }
}
// Agy 1.5.32 keeps one SQLite trajectory and one generated transcript per
// conversation. Never copy the brain tree (artifacts, scratch, other refs).
// Older layouts without either directory still use the legacy roots above.
const agyRoot=".gemini/antigravity-cli";
export async function agyHistoryFiles(root,ref){
  if(typeof ref!=="string"||!sessionID.test(ref)||!(await lstat(root)).isDirectory())throw new Error("Invalid Agy history");
  const db=agyRoot+"/conversations/"+ref+".db";
  const log=agyRoot+"/brain/"+ref+"/.system_generated/logs/transcript_full.jsonl";
  if(!await infoAt(root,agyRoot+"/conversations")&&!await infoAt(root,agyRoot+"/brain"))return;
  const files=[];
  let bytes=0;
  for(const path of [db,db+"-wal",db+"-shm",db+"-journal",log]){
    const info=await infoAt(root,path);
    if(!info)continue;
    if(!info.isFile()||info.nlink!==1||info.mode&0o111)throw new Error("Invalid Agy history file");
    if(path===log&&info.size>32<<20)continue;
    if(!info.size&&path===db)throw new Error("Empty Agy history database");
    bytes+=info.size;
    if(bytes>256<<20)throw new Error("External runtime size limit exceeded");
    files.push(path);
  }
  // A partial snapshot or SQLite recovery files are never continuity proof.
  if(!files.includes(db))return {files:[]};
  return {db,log,files,ready:files.length===2&&files.includes(log)};
}

export async function copyHistory(engine,source,dest,options,ref){
  const agy=engine==="agy"&&await agyHistoryFiles(source,ref);
  for(const path of agy?.files??historyPaths[engine]){
    if(!await infoAt(source,path))continue;
    await copyTree(join(source,path),join(dest,path),{...options,maxBytes:256<<20});
  }
}
function npmPackage(path){
  const parts=path.split("/");
  const i=parts.lastIndexOf("node_modules");
  if(i<0||!parts[i+1])return "";
  return parts.slice(0,i+(parts[i+1].startsWith("@")?3:2)).join("/");
}
// Only the operator-managed bin tree is an installation. Never grant its
// parent, a symlinked bin, a credential HOME, or an external symlink target.
async function installationRoot(location,executable){
  if(!location?.dir||!isAbsolute(location.dir))return;
  const dir=await realpath(location.dir).catch(error=>{if(!missing(error))throw error});
  if(!dir||dir==="/")return;
  const root=join(dir,"bin");
  if(!pathInside(root,executable)||executable===root)return;
  if(await realpath(root)!==root||!(await lstat(root)).isDirectory())return;
  const privateRoots=[location.home,join(dir,"home"),process.env.SKIFF_USER_CLI_HOMES_DIR||"/data/user-cli-homes",
    process.env.SKIFF_USER_TOOL_HOMES_DIR||"/data/user-tool-homes",process.env.WORKSPACE_ROOT||"/data/bot-workspaces"];
  for(const path of privateRoots){
    const privateRoot=await realpath(path).catch(error=>{if(missing(error))return path;throw error});
    if(pathInside(root,privateRoot)||pathInside(privateRoot,root))return;
  }
  const names=await readdir(root);
  if(names.some(name=>["home","user-cli-homes","user-tool-homes",".ssh",".codex",".gemini",".claude",".env"].includes(name)))return;
  return root;
}
export async function stageExecutable(executable,home,options){
  // The system image is already read-only and contains no tenant data.
  const system=process.platform==="darwin"?["/usr/bin","/bin","/opt/homebrew/Cellar","/opt/homebrew/bin"]:["/usr/bin","/usr/local/bin","/usr/local/lib/node_modules","/bin"];
  if(system.some(dir=>pathInside(dir,executable.resolved)))return executable.resolved;
  const root=await installationRoot(options.location,executable.resolved);
  if(root){
    options.readOnly.push(root);
    return executable.resolved;
  }
  const install=join(home,".skiff-cli");
  const pkg=npmPackage(executable.resolved);
  if(pkg){
    await copyTree(pkg,install,{...options,links:true});
    return join(install,relative(pkg,executable.resolved));
  }
  await mkdir(install,{mode:0o700});
  const dest=join(install,basename(executable.file));
  await copyTree(executable.resolved,dest,options);
  return dest;
}
// Native clients discover linked directories but can skip linked SKILL.md
// files. Only grant directory access after verifying its complete contents.
export async function mountNativeSkills(engine,home,skills,files){
  const configDir={codex:".codex",claude:".claude",gemini:".gemini",agy:".gemini"}[engine];
  const allowed=[];
  for(const [i,file] of files.entries()){
    const skill=skills[i];
    const version=dirname(file);
    const names=new Set(["SKILL.md",...(skill.references||[]).map(ref=>ref.path)]);
    if(!configDir){
      allowed.push(...Array.from(names,name=>join(version,name)));
      continue;
    }
    for(const entry of await readdir(version,{recursive:true,withFileTypes:true})){
      const name=relative(version,join(entry.parentPath,entry.name));
      if(entry.isDirectory())continue;
      if(!entry.isFile()||!names.delete(name))throw new Error("Unexpected Skill cache entry");
    }
    if(names.size)throw new Error("Incomplete Skill cache");
    const nativeDir=join(home,configDir,"skills");
    await mkdir(nativeDir,{recursive:true,mode:0o700});
    await symlink(version,join(nativeDir,skill.skill_id),"dir");
    allowed.push(version);
  }
  return allowed;
}
export const argumentLimit=96<<10;
export function checkArgumentBudget(args){
  if(args.some(arg=>Buffer.byteLength(arg)>argumentLimit))throw Object.assign(new Error("单次输入过长，请分段发送"),{publicCode:"cli_input_too_large"});
}
export function argumentsFor(job,ref,prompt,workspace,agyFamilies,skillDirs=[]){
  checkArgumentBudget(["--prompt="+prompt]);
  const {engine}=job,model=job.model||"",thinking=job.thinking||"";
  if(model&&!validModel(model))throw new Error("Invalid external model");
  let args=[];
  switch(engine){
    case "codex":{
      args=ref?["exec","resume",ref,"--skip-git-repo-check","--json","-c",'sandbox_mode="workspace-write"']:["exec","--skip-git-repo-check","--sandbox","workspace-write","--json"];
      if(model)args.push("-m",model);
      const effort=thinking==="off"?"none":thinking==="max"?"xhigh":["minimal",...thinkingLevels.codex].includes(thinking)?thinking:"";
      if(effort)args.push("-c","model_reasoning_effort="+JSON.stringify(effort));
      break;
    }
    case "claude":
      args=["--print","--output-format","stream-json","--verbose","--permission-mode","default"];
      if(ref)args.push("--resume",ref);
      if(model)args.push("--model",model);
      if(thinkingLevels.claude.includes(thinking))args.push("--effort",thinking);
      break;
    case "gemini":
      args=["--output-format","stream-json"];
      if(ref)args.push("--resume",ref);
      if(model)args.push("--model",model);
      return [...args,"--prompt="+prompt];
    case "agy": {
      args=["--output-format","stream-json"];
      if(ref)args.push("--resume",ref);
      args.push("--add-dir",workspace);
      // Only complete, immutable versions verified by mountNativeSkills.
      for(const dir of skillDirs)args.push("--add-dir",dir);
      const [raw,effort]=agyModelArguments(model,thinking,agyFamilies);
      if(raw)args.push("--model",raw);
      if(effort)args.push("--effort",effort);
      return [...args,"--print="+prompt];
    }
    case "copilot":
    case "cursor":
    case "kimi":
      if(engine==="kimi")args=["--print","--output-format","stream-json","--session",ref];
      else {
        args=engine==="cursor"?["--output-format","stream-json","--approve-mcps","--trust"]:["--output-format","json","--allow-tool","skiff"];
        if(ref)args.push("--resume",ref);
      }
      if(model&&!(engine==="kimi"&&model==="default"))args.push("--model",model);
      return [...args,"-p",prompt];
    case "zcode":
      args=["--print"];
      if(model)args.push("--model",model);
      if(thinkingLevels.zcode.includes(thinking))args.push("--thinking",thinking);
      break;
  }
  return [...args,"--",prompt];
}
export function sandbox(executable,args,{workspace,home,readOnly,workspaceReadOnly=false}){
  if(process.platform==="linux"){
    const helper=fileURLToPath(new URL("./external-sandbox",import.meta.url));
    // Landlock's ro lacks EXECUTE. Only the installation containing the
    // resolved binary gets rx (read + execute, never write); skills stay ro.
    const grants=readOnly.flatMap(path=>[pathInside(path,executable)?"rx":"ro",path]);
    return [helper,[workspaceReadOnly?"ro":"rw",workspace,"rw",home,...grants,"--",executable,...args]];
  }
  if(process.platform==="darwin"){
    // Local development parity. The production image uses Linux Landlock.
    const quoted=path=>JSON.stringify(path);
    const tree=path=>"(subpath "+quoted(path)+")";
    const exact=path=>"(literal "+quoted(path)+")";
    const system=["/usr","/bin","/sbin","/System","/Library/Apple","/opt/homebrew","/private/etc","/dev"];
    const profile=["(version 1)","(deny default)","(allow process*)","(allow sysctl-read)","(allow mach-lookup)","(allow network*)",
      "(allow file-read* "+[...system,workspace,home,...readOnly].map(tree).join(" ")+")",
      "(allow file-write* "+(workspaceReadOnly?[home]:[workspace,home]).map(tree).join(" ")+" "+exact("/dev/null")+")",
      "(allow file-read-metadata)","(allow file-read-data (literal \"/\"))"].join("\n");
    return ["/usr/bin/sandbox-exec",["-p",profile,executable,...args]];
  }
  throw new Error("External CLI isolation unavailable");
}
