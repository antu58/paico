import { relative, isAbsolute } from "node:path";
import { fileURLToPath } from "node:url";

const pathInside=(root,file)=>{const rel=relative(root,file);return rel===""||!isAbsolute(rel)&&rel!==".."&&!rel.startsWith("../")};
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
