import type { McpClient, McpServer } from "./mcp";

// Preview keeps only public metadata in memory. No requests to the supplied URL.
export function previewMcp(): McpClient {
  const rows = new Map<string,McpServer>();
  const save = (row:McpServer) => {
    if ([...rows.values()].some(r=>r.id!==row.id && r.name.toLowerCase()===row.name.toLowerCase()))
      throw {status:409,code:"MCP_NAME_CONFLICT"};
    rows.set(row.id,row);
    return row;
  };
  return {
    list: async () => [...rows.values()],
    async create({headers,...fields}) {
      return save({...fields,id:crypto.randomUUID(),version:1,header_names:Object.keys(headers??{}),
        tools:[],tools_synced_at:new Date().toISOString()});
    },
    async update(id,{expected_version,headers,...patch}) {
      const old = rows.get(id);
      if (!old) throw {status:404};
      if (old.version!==expected_version) throw {status:409,code:"VERSION_CONFLICT"};
      return save({...old,...patch,version:old.version+1,header_names:headers?Object.keys(headers):old.header_names,
        tools_synced_at:headers||patch.url?new Date().toISOString():old.tools_synced_at});
    },
    async refresh(id) {
      const old = rows.get(id);
      if (!old) throw {status:404};
      return save({...old,version:old.version+1,tools_synced_at:new Date().toISOString()});
    },
    async remove(id) { rows.delete(id); },
  };
}
