import { cloudName } from "#workspace";
import type { Node } from "./models";

/** A user nickname never replaces the device-reported name. */
export function nodeDisplayName(node: Pick<Node, "alias" | "name" | "type">, lang?: "zh" | "en"): string {
  if (node.type === "cloud") return cloudName(lang ?? "zh");
  const alias = node.alias?.trim();
  return alias || node.name;
}

export function nodeNameForId(nodes: readonly Node[], id: string | undefined, fallback: string, lang?: "zh" | "en"): string {
  if (id === "cloud") return cloudName(lang ?? "zh");
  const node = nodes.find(n => n.node_id === id);
  return node ? nodeDisplayName(node, lang) : fallback;
}

export function aliasValidationError(value: string, lang: "zh" | "en"): string {
  if (/[\p{Cc}\p{Zl}\p{Zp}]/u.test(value)) {
    return lang === "zh" ? "设备名称不能包含换行或控制字符。" : "Device names cannot contain line breaks or control characters.";
  }
  if ([...value.trim()].length > 60) {
    return lang === "zh" ? "设备名称不能超过 60 个字符。" : "Device names cannot exceed 60 characters.";
  }
  return "";
}
