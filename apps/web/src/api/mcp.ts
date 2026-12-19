export type McpServer = {
  id: string;
  name: string;
  url: string;
  enabled: boolean;
  version: number;
  header_names: string[];
  tools: {name: string; description: string}[];
  tools_synced_at: string;
};
export type McpInput = Pick<McpServer, "name" | "url" | "enabled"> & {headers?: Record<string,string>};
export type McpPatch = Partial<McpInput> & {expected_version: number};
export type McpClient = {
  list(): Promise<McpServer[]>;
  create(input: McpInput): Promise<McpServer>;
  update(id: string, patch: McpPatch): Promise<McpServer>;
  refresh(id: string): Promise<McpServer>;
  remove(id: string): Promise<void>;
};

export const mcpPath = "/api/v1/mcp-servers";
export function mcpClient(request: <T>(path:string, method:string, body?:unknown, signal?:AbortSignal)=>Promise<T>): McpClient {
  const path = (id:string) => mcpPath + "/" + encodeURIComponent(id);
  const send = <T>(url:string, method:string, body?:unknown) =>
    request<T>(url, method, body, AbortSignal.timeout(25000));
  return {
    list: () => send(mcpPath,"GET"),
    create: input => send(mcpPath,"POST",input),
    update: (id,patch) => send(path(id),"PATCH",patch),
    refresh: id => send(path(id)+"/refresh","POST"),
    remove: id => send(path(id),"DELETE"),
  };
}

// Validate the raw path before URL can normalize away dot segments. DNS and
// the final public-address check belong to the server, never the browser.
export function mcpEndpoint(raw:string) {
  const value = raw.trim();
  if (new TextEncoder().encode(value).length > 512 ||
      !/^https:\/\/(?:[^:/@%?#\\\s]+|\[[a-f\d:.]+\])(?::443)?(?:\/[a-z\d._~-]+)*\/?$/i.test(value) ||
      /\/\.{1,2}(?:\/|$)/.test(value)) return;
  try {
    const url = new URL(value);
    const host = url.hostname.replace(/\.$/,"");
    if (host.startsWith("[")) {
      const [a,b] = host.slice(1,-1).split(":").map(n=>parseInt(n||"0",16));
      if (a<0x2000 || a>=0x4000 || a===0x2002 || (a===0x2001 && (b<512 || b===0xdb8)) ||
          (a===0x3fff && b<4096)) return;
    } else if (/^\d+(?:\.\d+){3}$/.test(host)) {
      const [a,b,c] = host.split(".").map(Number);
      if ([0,10,127].includes(a) || a>=224 || host==="168.63.129.16" ||
          (a===100 && b>=64 && b<=127) || (a===169 && b===254) || (a===172 && b>=16 && b<=31) ||
          (a===192 && (b===168 || (b===0 && [0,2].includes(c)) || (b===88 && c===99))) ||
          (a===198 && ([18,19].includes(b) || (b===51 && c===100))) ||
          (a===203 && b===0 && c===113)) return;
    } else if (!host.includes(".") || /\.(?:localhost|local|internal)$/.test(host) ||
        host.split(".").some(label=>!/^[a-z\d](?:[a-z\d-]{0,61}[a-z\d])?$/.test(label))) return;
    return url.href.replace(/\/$/,"");
  } catch { return; }
}

const reserved = new Set(("host content-length content-type content-encoding transfer-encoding connection keep-alive te trailer upgrade expect accept accept-encoding origin referer user-agent cookie forwarded via x-real-ip idempotency-key x-idempotency-key").split(" "));
export function mcpHeaders(entries:[string,string][]) {
  if (!entries.length || entries.length > 8) return;
  const names = new Set<string>();
  for (const [name,value] of entries) {
    const key = name.toLowerCase();
    if (!/^[a-z][a-z\d-]{0,63}$/i.test(name) || names.has(key) || reserved.has(key) ||
        /^(proxy|mcp|sec|x-forwarded|x-http-method)-/.test(key) ||
        !/^[ -~]{1,4096}$/.test(value) || value !== value.trim()) return;
    names.add(key);
  }
  return Object.fromEntries(entries);
}

export function mcpPatch(row:McpServer, input:McpInput): McpPatch {
  const patch:McpPatch = {expected_version:row.version};
  if (row.name !== input.name) patch.name = input.name;
  if (row.url !== input.url) patch.url = input.url;
  if (row.enabled !== input.enabled) patch.enabled = input.enabled;
  if (input.headers !== undefined) patch.headers = input.headers;
  return patch;
}
