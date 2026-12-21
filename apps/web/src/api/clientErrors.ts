import type { Lang } from "../preferences";

// Electron wraps exceptions raised by the main process on the IPC boundary.
// Preserve a useful business message, but never expose the IPC channel or wrapper.
const cliErrors = [
  ["CLI_AUTH_REQUIRED","云端模型不可用，请选择其他模型或联系管理员","Choose another cloud model or contact your administrator."],
  ["CLI_NOT_FOUND","云端智能体未安装或无法启动，请切换智能体或联系管理员","This cloud agent cannot start. Switch agents or contact your administrator."],
  ["CLI_MODEL_UNAVAILABLE","当前模型不可用，请在云端模型设置中切换模型","This model is unavailable. Choose another cloud model."],
  ["CLI_QUOTA_EXHAUSTED","当前模型额度不足，请切换模型或联系管理员","Model quota exhausted. Switch models or contact your administrator."],
];
export function cleanClientError(error: unknown, lang: Lang): string {
  const code = (error as {code?:string}|null)?.code || (error instanceof Error ? error.message : undefined);
  for(const [key,zh,en] of cliErrors)if(code===key||error===zh)return lang==="zh"?zh:en;
  if(code==="APPROVAL_EXPIRED" || error==="审批已超时，请重新发起。") return lang==="zh"?"审批已超时，请重新发起。":"Approval timed out. Please request again.";
  if(code==="SESSION_CLOSED") return lang==="zh"?"当前会话已关闭，请新建或选择其他会话。":"This chat is closed. Start a new chat or select another.";
  if(code==="SESSION_ENGINE_UNAVAILABLE") return lang==="zh"?"当前平台默认对话智能体暂不可用，请稍后重试或联系管理员。":"The platform’s default chat agent is temporarily unavailable. Try again later or contact your administrator.";
  let message = (error instanceof Error ? error.message : typeof error === "string" ? error : "").trim();
  let previous: string;
  do {
    previous = message;
    message = message.replace(/^(?:Error:\s*|Error invoking remote method ['"][^'"]+['"]:\s*)/i, "").trim();
  } while (message !== previous);
  if (!message || /Error invoking remote method/i.test(message)) {
    return lang === "zh" ? "操作暂时失败，请重试。" : "Something went wrong. Please try again.";
  }
  if (message === "无法扫描本机 Agent" || message === "无法扫描本机智能体") {
    return lang === "zh" ? "无法扫描本机智能体，请重试。" : "Could not scan local agents. Please try again.";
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

export type RunnerNotice = { zh: string; en: string; failed: boolean };
