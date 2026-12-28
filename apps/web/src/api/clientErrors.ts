import type { Lang } from "../preferences";

// Electron wraps exceptions raised by the main process on the IPC boundary.
// Preserve a useful business message, but never expose the IPC channel or wrapper.
const cliErrors = [
  ["CLI_AUTH_REQUIRED","请在设备上登录智能体","Sign in to the agent on the device."],
  ["CLI_NOT_FOUND","智能体无法启动，请在设备上检查是否已启用。","The agent couldn’t start. Check that it’s enabled on the device.","智能体未安装或无法启动，请检查设备"],
  ["CLI_MODEL_UNAVAILABLE","当前模型不可用，请切换模型","This model is unavailable. Choose another model."],
  ["CLI_QUOTA_EXHAUSTED","当前模型额度不足，请切换模型或联系管理员","Model quota exhausted. Switch models or contact your administrator."],
];
export function cleanClientError(error: unknown, lang: Lang): string {
  const code = (error as {code?:string}|null)?.code || (error instanceof Error ? error.message : undefined);
  for(const [key,zh,en,message=zh] of cliErrors)if(code===key||error===message)return lang==="zh"?zh:en;
  if(code==="APPROVAL_EXPIRED" || error==="审批已超时，请重新发起。") return lang==="zh"?"审批已超时，请重新发起。":"Approval timed out. Please request again.";
  if(code==="SESSION_CLOSED") return lang==="zh"?"当前会话已关闭，请选择其他话题。":"This chat is closed. Choose another topic.";
  if(code==="SESSION_ENGINE_UNAVAILABLE" || code==="HOST_AGENT_UNAVAILABLE") return lang==="zh"?"设备上的对话智能体暂不可用，请检查登录状态。":"The chat agent is unavailable. Check sign-in on the device.";
  let message = (error instanceof Error ? error.message : typeof error === "string" ? error : "").trim();
  let previous: string;
  do {
    previous = message;
    message = message.replace(/^(?:Error:\s*|Error invoking remote method ['"][^'"]+['"]:\s*)/i, "").trim();
  } while (message !== previous);
  if (!message || /Error invoking remote method/i.test(message)) {
    return lang === "zh" ? "操作暂时失败，请重试。" : "Something went wrong. Please try again.";
  }
  if (message.startsWith("invalid device alias")) {
    return lang === "zh" ? "设备名称最多 60 个字符，不能包含换行或控制字符。" : "Device names can have at most 60 characters and no line breaks or control characters.";
  }
  if (message === "device not found") {
    return lang === "zh" ? "该设备已不存在。" : "This device no longer exists.";
  }
  if (/^(?:bot|member|pai) not found$/i.test(message) || message === "成员不存在" || message === "派派不存在") {
    return lang === "zh" ? "该派派已不存在。" : "This Pai no longer exists.";
  }
  return message;
}

export class RemoteRequestError extends Error {
  constructor(message:string,readonly status:number,readonly message_id?:string,readonly code?:string,readonly responseStatus?:string){super(message);}
}
