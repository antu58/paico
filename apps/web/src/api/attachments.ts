import { currentLanguage } from "../preferences";

export const maxAttachmentBytes = 20 * 1024 ** 2;
export const maxMessageAttachments = 5;
export const maxMessageImageBytes = 40 * 1024 ** 2;
export const imageMimeTypes = new Set(["image/png", "image/jpeg", "image/webp", "image/gif"]);

export function attachmentErrorMessage(code: unknown, lang = currentLanguage()) {
  if(code!=="CHAT_IMAGE_SIZE_EXCEEDED")return undefined;
  return lang==="en"?"Images in one message must total 40 MB or less.":"单条消息的图片总大小不能超过 40 MB。";
}
