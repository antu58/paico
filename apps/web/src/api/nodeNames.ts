import type { Node } from "./models";

/** A user nickname never replaces the device-reported name. */
export function nodeDisplayName(node: Pick<Node, "alias" | "name" | "type">, lang?: "zh" | "en"): string {
  const alias = node.alias?.trim();
  if (alias) return alias;
  // The platform's built-in cloud name is a localized product label.
  return node.type === "cloud" && node.name === "云电脑" && lang === "en" ? "Cloud Computer" : node.name;
}

export function nodeNameForId(nodes: readonly Node[], id: string | undefined, fallback: string, lang?: "zh" | "en"): string {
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
