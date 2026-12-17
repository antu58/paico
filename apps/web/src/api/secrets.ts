export type SecretMetadata = {
  id: string; name: string; handle: string; kind: "env" | "file";
  env_var_name: string; file_name: string; description: string;
  enabled: boolean; version: number; authorized_bot_ids: string[];
  created_at: string; updated_at: string; last_used_at: string | null;
};
type Patch = Pick<SecretMetadata, "name"|"description"|"enabled"|"authorized_bot_ids"> &
  {value?: string; if_updated_at?: string};
type Create = Patch & Pick<SecretMetadata,"handle"|"kind"|"env_var_name"|"file_name"> & {value:string};
export type SecretExportCard = {
  note?: string;
  items: Pick<SecretMetadata,"id"|"handle">[];
};
export type SecretClient = {
  reveal(id: string, signal?: AbortSignal): Promise<string>;
  list(): Promise<SecretMetadata[]>;
  create(input: Create): Promise<SecretMetadata>;
  update(id: string, input: Patch): Promise<SecretMetadata>;
  remove(id: string): Promise<void>;
};

export function secretClient(request: <T>(path:string, method?:string, body?:unknown, signal?:AbortSignal)=>Promise<T>): SecretClient {
  const base = "/api/v1/secrets";
  return {
    list: () => request(base),
    async reveal(id, signal) {
      const {value} = await request<{value:string}>(base+"/"+encodeURIComponent(id)+"/reveal", "POST", undefined, signal);
      if(typeof value!=="string" || !value) throw new Error("Secret unavailable");
      return value;
    },
    create: input => request(base, "POST", input),
    update: (id,input) => request(base+"/"+encodeURIComponent(id), "PATCH", input),
    remove: id => request(base+"/"+encodeURIComponent(id), "DELETE"),
  };
}

// No credentials, even dummy values, in preview state or browser storage.
export function previewSecrets(): SecretClient {
  let rows: SecretMetadata[] = [];
  return {
    list: async () => rows,
    async reveal() { throw new Error("Secret unavailable"); },
    async create({value:_, ...fields}) {
      if(rows.some(s=>s.handle===fields.handle)) throw {status:409};
      const now = new Date().toISOString();
      const row = {...fields, id:crypto.randomUUID(), version:1, created_at:now, updated_at:now, last_used_at:null};
      rows = [row, ...rows];
      return row;
    },
    async update(id,{value, if_updated_at, ...fields}) {
      const old = rows.find(s=>s.id===id);
      if(!old || if_updated_at!==old.updated_at) throw {status:409};
      const row = {...old, ...fields, version:old.version+(value ? 1 : 0), updated_at:new Date().toISOString()};
      rows = rows.map(s=>s.id===id ? row : s);
      return row;
    },
    async remove(id) { rows = rows.filter(s=>s.id!==id); },
  };
}
