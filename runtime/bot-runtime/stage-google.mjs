// Offline only. Never copy a user's HOME, settings, history or scripts.
// The binding marker is written last; Core checks it before publication.
import {randomBytes} from "node:crypto";
import {lstat,mkdir,realpath,writeFile} from "node:fs/promises";
import {dirname,isAbsolute,join} from "node:path";
import {googleBinding,stagedAgyFiles} from "./cloud-agents.mjs";
import {providerPool} from "./pi-models.mjs";

async function stage(){
  const args=process.argv.slice(2);
  const legacy=args.indexOf("--allow-legacy-unbound-google");
  if(legacy!==-1)args.splice(legacy,1);
  const [mode,user,...rest]=args;
  if(rest.length||!["--check","--stage"].includes(mode)||!/^[0-9a-f]{32}$/.test(user)||user===providerPool)throw Error();
  const root=process.env.SKIFF_USER_CLI_HOMES_DIR||"/data/user-cli-homes";
  const source=join(root,user,"agy"),parent=join(root,providerPool),target=join(parent,"agy");
  if(!isAbsolute(root)||root==="/")throw Error();
  for(const path of [root,dirname(source),source]){
    const st=await lstat(path);
    if(!st.isDirectory()||st.uid!==process.getuid()||(st.mode&0o077)||await realpath(path)!==path)throw Error();
  }
  const binding=await googleBinding(source);
  if(!binding&&legacy===-1)throw Error();
  const files=await stagedAgyFiles(source);
  const existing=await lstat(parent).catch(e=>{if(e.code!=="ENOENT")throw e});
  if(existing&&(!existing.isDirectory()||existing.uid!==process.getuid()||(existing.mode&0o077)))throw Error();
  if(await lstat(target).catch(e=>{if(e.code!=="ENOENT")throw e}))throw Error();
  if(mode==="--check"){
    if(!binding)console.log("Unbound Google source: --stage will generate a new 32-hex .paico-binding in the staged copy only");
    return;
  }
  if(!existing)await mkdir(parent,{mode:0o700});
  await mkdir(target,{mode:0o700});
  for(const [name,value] of files){
    const path=join(target,name);
    await mkdir(dirname(path),{recursive:true,mode:0o700});
    await writeFile(path,value,{flag:"wx",mode:0o600});
  }
  await writeFile(join(target,".paico-binding"),binding||randomBytes(16).toString("hex"),{flag:"wx",mode:0o600});
}
stage().then(()=>console.log("Google profile verified"),()=>{
  console.error("Google staging failed; check source, binding, permissions and destination");
  process.exitCode=1;
});
