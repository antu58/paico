import {lstat,open,realpath} from "node:fs/promises";
import {constants} from "node:fs";
const denied=()=>Object.assign(new Error("File identity changed"),{code:"EACCES"});
const limit=1024*1024;
const same=(a,b)=>a&&b&&a.dev===b.dev&&a.ino===b.ino&&b.isFile()&&b.nlink===1;
const nofollow=constants.O_NOFOLLOW;
export async function readChecked(target,info,max=limit,raw=false){
  if(!info||!info.isFile()||info.nlink!==1||info.size>max)throw new Error("File exceeds the text read limit");
  const fh=await open(target,constants.O_RDONLY|nofollow|(constants.O_NONBLOCK||0));
  try{
    const current=await fh.stat();
    if(!same(info,current)||current.size>max)throw denied();
    const data=Buffer.alloc(Math.min(max+1,current.size+1));let offset=0;
    while(offset<data.length){
      const {bytesRead}=await fh.read(data,offset,data.length-offset,offset);
      if(!bytesRead)break;offset+=bytesRead;
    }
    if(offset>=data.length)throw new Error("File changed during read or exceeds text limit");
    return raw?data.subarray(0,offset):data.subarray(0,offset).toString("utf8");
  }finally{await fh.close()}
}
// The production runtime is Linux: use the pinned directory handle for
// child path operations. Other hosts used for tests revalidate identity.
export async function pinnedDirectory(path){
  const baseline=await lstat(path);
  if(!baseline.isDirectory()||await realpath(path)!==path)throw denied();
  const fh=process.platform!=="win32"?await open(path,constants.O_RDONLY|constants.O_DIRECTORY|nofollow):null;
  const verify=async()=>{
    const now=await lstat(path),opened=fh?await fh.stat():baseline;
    if(!now.isDirectory()||now.dev!==baseline.dev||now.ino!==baseline.ino||opened.dev!==baseline.dev||opened.ino!==baseline.ino||await realpath(path)!==path)throw denied();
  };
  try{await verify();return {anchor:process.platform==="linux"&&fh?"/proc/self/fd/"+fh.fd:path,verify,close:()=>fh?.close()}}
  catch(e){await fh?.close();throw e}
}
