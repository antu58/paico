import { authorizedFetch, authGeneration } from "./auth";
import { validNodeId, type HostSnapshot } from "./hostSnapshot";

export type SecretInfo = {name:string; description:string; updated_at:string};
export const variableName = /^[A-Z_][A-Z0-9_]*$/;
export type NodeSecrets = ReturnType<typeof nodeSecrets>;
export class SecretError extends Error {
  constructor(readonly reason:"offline"|"denied"|"duplicate"|"failed") { super(reason); }
}

function metadata(row:SecretInfo) {
  if (typeof row?.name!=="string" || !variableName.test(row.name) ||
      (row.description!=null && typeof row.description!=="string") ||
      typeof row.updated_at!=="string" || !Number.isFinite(Date.parse(row.updated_at)) ||
      Object.keys(row).some(k=>!["name","description","updated_at"].includes(k))) throw new SecretError("failed");
  return {name:row.name,description:row.description ?? "",updated_at:row.updated_at};
}

export function nodeSecrets(base:string,current:()=>HostSnapshot|undefined) {
  async function send(id:string, signal:AbortSignal, name?:string, input?:{value:string;description:string;create_only?:true}) {
    const generation = authGeneration();
    const allowed = () => {
      const page=current(), node=page?.nodes.find(n=>n.node_id===id);
      return node?.owned && node.online && !node.ephemeral && (node.device_type!=="cloud" ||
        node.host_attached && node.managed_models && page?.onboarding.extensions.node_detail);
    };
    signal.throwIfAborted();
    if (!allowed() || !validNodeId(id)) throw new SecretError("denied");
    if ((name!==undefined && !variableName.test(name)) || (input && !input.value.trim())) throw new SecretError("failed");
    const path = "/api/v1/nodes/"+encodeURIComponent(id)+"/secrets"+(name ? "/"+encodeURIComponent(name) : "");
    const method = input ? "PUT" : name ? "DELETE" : "GET";
    const url = base.replace(/\/$/,"")+path;
    const response = await authorizedFetch(url,{
      method, cache:"no-store", redirect:"error", signal:AbortSignal.any([signal,AbortSignal.timeout(30_000)]),
      ...(input && {headers:{"Content-Type":"application/json"}, body:JSON.stringify(input)}),
    },false);
    if (response.redirected || response.url && response.url!==new URL(url,location.href).href) throw new SecretError("failed");
    const data = method==="DELETE" && response.ok ? undefined : await response.json().catch(()=>undefined);
    signal.throwIfAborted();
    if (generation!==authGeneration() || !allowed() || response.status===401 || response.status===403)
      throw new SecretError("denied");
    if (input?.create_only && response.status===409 && data?.code==="secret_exists") throw new SecretError("duplicate");
    if ((response.status===409 || response.status===503) && data?.code==="node_offline") throw new SecretError("offline");
    if (response.status!==200 && !(method==="DELETE" && response.status===204)) throw new SecretError("failed");
    return data;
  }

  return {
    async list(id:string,signal:AbortSignal):Promise<SecretInfo[]> {
      const data = await send(id,signal);
      if (data?.node_id!==id || data.online!==true || !Array.isArray(data.secrets)) throw new SecretError("failed");
      const rows:SecretInfo[] = data.secrets.map(metadata);
      if (new Set(rows.map(row=>row.name)).size!==rows.length) throw new SecretError("failed");
      return rows;
    },
    async put(id:string,name:string,value:string,description:string,signal:AbortSignal,createOnly=false) {
      const row = metadata(await send(id,signal,name,{value,description,create_only:createOnly || undefined}));
      if (row.name!==name) throw new SecretError("failed");
      return row;
    },
    async remove(id:string,name:string,signal:AbortSignal) { await send(id,signal,name); },
  };
}
