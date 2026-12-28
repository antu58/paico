export type DeviceTool = {
  id: string;
  name: string;
  installed: boolean;
  manageable?: boolean;
  logged_in: boolean;
  status: "logged_in" | "logged_out" | "not_installed" | "installing" | "install_failed";
  account_label: string;
  account_source: "gh" | "git" | "";
  version?: string;
  supports_remote_login: boolean;
  login_flow: "device_code" | "callback_url";
};
export type DeviceTools = {node_id: string; tools: DeviceTool[]};
export type ToolLogin = {
  session_id: string;
  node_id: string;
  tool: string;
  status: "pending" | "completed" | "succeeded" | "expired" | "failed" | "canceled";
  flow: DeviceTool["login_flow"];
  error_code?: string;
  auth_url?: string;
  user_code?: string;
  expires_at: string;
  tools?: DeviceTool[];
};
export interface DeviceToolsApi {
  manageDeviceTool(node:string, tool:string, action:"install"|"uninstall"): Promise<DeviceTools>;
  listDeviceTools(node: string, signal?: AbortSignal): Promise<DeviceTools>;
  startDeviceToolLogin(node: string, tool: string): Promise<ToolLogin>;
  getDeviceToolLogin(node: string, session: string, signal?: AbortSignal): Promise<ToolLogin>;
  cancelDeviceToolLogin(node: string, session: string): Promise<ToolLogin>;
  logoutDeviceTool(node: string, tool: string): Promise<DeviceTools>;
}

export const githubAuthorizationPage = "https://github.com/login/device";
export function deviceChallenge(value: ToolLogin) {
  return value.tool === "github" && value.status === "pending" && value.flow === "device_code" &&
    value.auth_url === githubAuthorizationPage && /^[A-Z0-9]{4}-[A-Z0-9]{4}$/.test(value.user_code ?? "")
    ? value.user_code : undefined;
}

export function previewGithub(status: DeviceTool["status"]): DeviceTool {
  const logged_in = status === "logged_in", installed = logged_in || status === "logged_out";
  return {id:"github", name:"GitHub", manageable:true, installed, logged_in, status, account_label:logged_in ? "octocat" : "",
    account_source: logged_in ? "gh" : "", supports_remote_login:installed, login_flow:"device_code"};
}

// Never store a challenge in PreviewWorkspace, browser storage or events.
export function previewDeviceTools(read: (node: string) => DeviceTool[], update: (node: string, tools: DeviceTool[]) => void): DeviceToolsApi {
  const pending = new Map<string, {session:ToolLogin; reads:number}>();
  function get(node: string, id: string) {
    const value = pending.get(node);
    if (!value || value.session.session_id !== id) throw Error("Session not found");
    return value;
  }
  function change(node: string, status: DeviceTool["status"]) {
    const tools = [previewGithub(status)];
    update(node, tools);
    return {node_id:node,tools};
  }
  function finish(node: string, id: string, status: "canceled" | "completed" | "expired"): ToolLogin {
    const {session} = get(node, id);
    pending.delete(node);
    const tools = status === "completed" ? change(node,"logged_in").tools : undefined;
    return {...session,status,tools,user_code:undefined,auth_url:undefined};
  }
  return {
    async manageDeviceTool(node,tool,action) {
      if (!read(node).some(t=>t.id===tool && t.manageable)) throw Error("Unavailable");
      pending.delete(node);
      return change(node,action==="install"?"logged_out":"not_installed");
    },
    async listDeviceTools(node) { return {node_id:node,tools:read(node)}; },
    async startDeviceToolLogin(node,tool) {
      if (pending.has(node) || !read(node).some(t => t.id===tool && t.status==="logged_out" && t.supports_remote_login)) throw Error("Unavailable");
      const session: ToolLogin = {node_id:node, tool, session_id:crypto.randomUUID(), status:"pending", flow:"device_code",
        auth_url:githubAuthorizationPage, user_code:"DEMO-1234", expires_at:new Date(Date.now()+300000).toISOString()};
      pending.set(node,{session,reads:0});
      return session;
    },
    async getDeviceToolLogin(node,id,signal) {
      signal?.throwIfAborted();
      const item = get(node,id);
      if (Date.parse(item.session.expires_at)<=Date.now()) return finish(node,id,"expired");
      return ++item.reads<3 ? item.session : finish(node,id,"completed");
    },
    async cancelDeviceToolLogin(node,id) { return finish(node,id,"canceled"); },
    async logoutDeviceTool(node,tool) {
      if (!read(node).some(t => t.id===tool && t.logged_in)) throw Error("Unavailable");
      return change(node,"logged_out");
    },
  };
}
